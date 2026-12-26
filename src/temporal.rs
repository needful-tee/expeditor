//! Temporal client and worker lifecycle.

use std::time::Duration;

use temporalio_client::{
    Client, ClientOptions, Connection, ConnectionOptions,
    errors::{ClientConnectError, ClientNewError},
};
use temporalio_common::worker::{
    VersioningBehavior, WorkerDeploymentOptions, WorkerDeploymentVersion,
};
use temporalio_sdk::{
    Runtime, Worker, WorkerOptions,
    error::{RuntimeError, WorkerCreateError, WorkerRunError},
    runtime::RuntimeOptions,
};
use tokio::time::{error::Elapsed, timeout};
use tokio_util::sync::CancellationToken;
use tracing::info;
use url::Url;

use crate::config;

pub mod activities;

/// Name of the Worker Deployment that versioned workers belong to.
pub const DEPLOYMENT_NAME: &str = "expeditor";

/// How long connecting to the Temporal server may take, from the TCP handshake to its first answer.
pub const CONNECT_TIMEOUT: Duration = Duration::from_secs(10);

/// Why the Temporal worker couldn't start, or why it stopped by itself.
#[derive(Debug, thiserror::Error)]
pub enum Error {
    #[error("invalid Temporal server address {address:?}")]
    Address {
        address: String,
        source: url::ParseError,
    },
    #[error("failed to initialize the Temporal runtime")]
    Runtime(#[from] RuntimeError),
    #[error("failed to connect to Temporal")]
    Connect(#[from] ClientConnectError),
    #[error("timed out while connecting to Temporal")]
    ConnectTimeout(#[from] Elapsed),
    #[error("failed to create the Temporal client")]
    Client(#[from] ClientNewError),
    #[error("failed to create the Temporal worker")]
    Create(#[from] WorkerCreateError),
    #[error("the Temporal worker failed")]
    Run(#[from] WorkerRunError),
}

/// Connects to the Temporal server, then runs a worker on the configured task queue until
/// a shutdown is requested. It returns when the worker has stopped.
///
/// The worker is versioned unless the configuration says otherwise: it reports `build_id`
/// in the [`DEPLOYMENT_NAME`] Worker Deployment, and receives tasks only after that version
/// is set as the deployment's current (or ramping) one.
///
/// A shutdown request that interrupts the connection attempt is not an error.
///
/// # Errors
///
/// Fails when the server is unreachable or too slow (there are no retries), when the worker
/// can't be created, and when a running worker stops by itself because of an unrecoverable problem.
#[expect(
    clippy::future_not_send,
    reason = "The SDK runs workflows on the thread that awaits the worker, so its future isn't \
              `Send`."
)]
pub async fn run_worker(
    config: &config::Temporal,
    build_id: &str,
    shutdown: CancellationToken,
) -> Result<(), Error> {
    info!(address = config.address, "connecting to Temporal");
    let runtime = Runtime::from_current_tokio(RuntimeOptions::default())?;
    let options = ConnectionOptions::new(server_url(&config.address)?).build();
    let connection = tokio::select! {
        biased; // A shutdown request wins over a connection attempt that ends at the same time.
        () = shutdown.cancelled() => {
            info!("shutdown requested before connecting to Temporal");
            return Ok(());
        }
        // The outer error is the timeout, and the inner one is the connection attempt's own.
        result = timeout(CONNECT_TIMEOUT, Connection::connect(options)) => result??,
    };
    let client = Client::new(connection, ClientOptions::new(&config.namespace).build())?;

    let options = WorkerOptions::new(&config.task_queue)
        .register_activities(activities::Placeholder)
        .deployment_options(deployment_options(config.no_version, build_id))
        .build();
    let mut worker = Worker::new(&runtime, client, options)?;
    info!(
        namespace = config.namespace,
        task_queue = config.task_queue,
        build_id,
        versioned = !config.no_version,
        "starting Temporal worker"
    );

    // Not `Worker::run_until`: when the worker's run fails, that function still waits for the
    // worker's activity poller to shut down, which never happens once the run has ended. So the
    // failure is never reported, and the process hangs (seen in version 1.4.0 of the SDK, with
    // a namespace that doesn't exist, and with one that is deleted while the worker runs). All
    // that it adds to `Worker::run`, which also waits for a graceful shutdown to complete, is
    // bookkeeping for a client that outlives its worker.
    // See https://github.com/temporalio/sdk-rust/issues/1947.
    let stop = worker.shutdown_handle();
    stop_on_shutdown(worker.run(), stop, &shutdown).await?;
    info!("Temporal worker stopped");
    Ok(())
}

/// Waits for the run of a worker to end, and tells that worker to stop when a shutdown is
/// requested. It doesn't give up on a worker that takes long to stop: that is the job of
/// [`within_deadline`](crate::shutdown::within_deadline).
async fn stop_on_shutdown<F: Future>(
    run: F,
    stop: impl FnOnce(),
    shutdown: &CancellationToken,
) -> F::Output {
    tokio::pin!(run);
    tokio::select! {
        output = &mut run => output,
        () = shutdown.cancelled() => {
            stop();
            run.await
        }
    }
}

/// The Temporal SDK wants a URL, but the configuration has a `host:port` address.
/// The scheme is always HTTP, because connections to Temporal don't support TLS yet.
fn server_url(address: &str) -> Result<Url, Error> {
    Url::parse(&format!("http://{address}")).map_err(|source| Error::Address {
        address: address.to_owned(),
        source,
    })
}

fn deployment_options(no_version: bool, build_id: &str) -> WorkerDeploymentOptions {
    if no_version {
        return WorkerDeploymentOptions::from_build_id(build_id.to_owned());
    }

    let version = WorkerDeploymentVersion::builder()
        .deployment_name(DEPLOYMENT_NAME)
        .build_id(build_id)
        .build();
    WorkerDeploymentOptions::new(version)
        .use_worker_versioning(true)
        .default_versioning_behavior(VersioningBehavior::AutoUpgrade)
        .build()
}

#[cfg(test)]
mod tests {
    use std::cell::Cell;

    use tokio::time::{Instant, sleep};

    use super::*;

    const LONG_TIME: Duration = Duration::from_secs(3600);
    const STOP_TIME: Duration = Duration::from_secs(3);

    // The tests of `stop_on_shutdown` run on a paused clock: see the tests of `within_deadline`.
    // Their timeouts turn a worker that is never stopped into a failure, instead of a test that
    // hangs.

    #[tokio::test(start_paused = true)]
    async fn worker_that_fails_by_itself_ends_without_a_shutdown_request() {
        let shutdown = CancellationToken::new();
        let stopped = Cell::new(false);
        let run = async {
            sleep(LONG_TIME).await;
            Err::<(), _>("fatal")
        };
        let start = Instant::now();

        let failed = stop_on_shutdown(run, || stopped.set(true), &shutdown);
        let result = timeout(2 * LONG_TIME, failed).await.unwrap();

        assert_eq!(result, Err("fatal"));
        assert_eq!(start.elapsed(), LONG_TIME);
        assert!(!stopped.get());
    }

    #[tokio::test(start_paused = true)]
    async fn shutdown_request_stops_the_worker_and_waits_for_it() {
        let shutdown = CancellationToken::new();
        let requester = tokio::spawn({
            let shutdown = shutdown.clone();
            async move {
                sleep(LONG_TIME).await;
                shutdown.cancel();
            }
        });
        // A worker that runs until it is told to stop, and then takes some time to do so.
        let stopping = CancellationToken::new();
        let run = async {
            stopping.cancelled().await;
            sleep(STOP_TIME).await;
            "stopped"
        };
        let start = Instant::now();

        let stopped = stop_on_shutdown(run, || stopping.cancel(), &shutdown);
        let result = timeout(2 * LONG_TIME, stopped).await.unwrap();

        assert_eq!(result, "stopped");
        assert_eq!(start.elapsed(), LONG_TIME + STOP_TIME);
        requester.await.unwrap();
    }

    #[tokio::test(start_paused = true)]
    async fn worker_that_fails_while_it_stops_reports_the_failure() {
        let shutdown = CancellationToken::new();
        shutdown.cancel();
        let stopping = CancellationToken::new();
        let run = async {
            stopping.cancelled().await;
            Err::<(), _>("fatal")
        };

        let stopped = stop_on_shutdown(run, || stopping.cancel(), &shutdown);
        let result = timeout(LONG_TIME, stopped).await.unwrap();

        assert_eq!(result, Err("fatal"));
    }

    #[tokio::test]
    async fn shutdown_request_before_connecting_is_not_an_error() {
        let shutdown = CancellationToken::new();
        shutdown.cancel();
        // Nothing listens on this port: a connection attempt would fail.
        let config = config::Temporal {
            address: "127.0.0.1:1".to_owned(),
            ..config::Temporal::default()
        };

        run_worker(&config, "test", shutdown).await.unwrap();
    }

    #[test]
    fn server_url_accepts_host_and_port() {
        let url = server_url("localhost:7233").unwrap();

        assert_eq!(url.as_str(), "http://localhost:7233/");
    }

    #[test]
    fn server_url_rejects_invalid_addresses() {
        for address in ["", ":7233", "localhost:port", "local host:7233"] {
            let result = server_url(address);

            assert!(matches!(result, Err(Error::Address { .. })), "{address:?}");
        }
    }

    #[test]
    fn worker_is_versioned_by_default() {
        let options = deployment_options(false, "1.2.3");

        assert!(options.use_worker_versioning);
        assert_eq!(options.version.deployment_name, DEPLOYMENT_NAME);
        assert_eq!(options.version.build_id, "1.2.3");
        assert_eq!(
            options.default_versioning_behavior,
            Some(VersioningBehavior::AutoUpgrade)
        );
    }

    #[test]
    fn unversioned_worker_still_reports_its_build_id() {
        let options = deployment_options(true, "1.2.3");

        assert!(!options.use_worker_versioning);
        assert_eq!(options.version.build_id, "1.2.3");
        assert_eq!(options.default_versioning_behavior, None);
    }
}
