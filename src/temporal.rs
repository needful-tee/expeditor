//! Temporal client and worker lifecycle.

use std::time::Duration;

use temporalio_client::{
    Client, ClientOptions, Connection, ConnectionOptions,
    errors::{ClientConnectError, ClientNewError},
};
use temporalio_common::worker::{
    VersioningBehavior, WorkerDeploymentOptions, WorkerDeploymentVersion,
};
use temporalio_macros::activities;
use temporalio_sdk::{
    Runtime, Worker, WorkerOptions,
    activities::{ActivityContext, ActivityError},
    error::{RuntimeError, WorkerCreateError, WorkerRunError},
    runtime::RuntimeOptions,
};
use tokio::time::{error::Elapsed, timeout};
use tokio_util::sync::CancellationToken;
use tracing::info;
use url::Url;

use crate::config;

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
pub async fn run_worker(
    config: &config::Temporal,
    build_id: &str,
    shutdown: CancellationToken,
) -> Result<(), Error> {
    info!(address = config.address, "connecting to Temporal");
    let runtime = Runtime::from_current_tokio(RuntimeOptions::default())?;
    let options = ConnectionOptions::new(server_url(&config.address)?).build();
    let connection = tokio::select! {
        // The outer error is the timeout, and the inner one is the connection attempt's own.
        result = timeout(CONNECT_TIMEOUT, Connection::connect(options)) => result??,
        () = shutdown.cancelled() => {
            info!("shutdown requested before connecting to Temporal");
            return Ok(());
        }
    };
    let client = Client::new(connection, ClientOptions::new(&config.namespace).build())?;

    let options = WorkerOptions::new(&config.task_queue)
        .register_activities(Placeholder)
        .deployment_options(deployment_options(config.no_version, build_id))
        .build();
    let worker = Worker::new(&runtime, client, options)?;
    info!(
        namespace = config.namespace,
        task_queue = config.task_queue,
        build_id,
        versioned = !config.no_version,
        "Temporal worker started"
    );

    worker.run_until(shutdown.cancelled()).await?;
    info!("Temporal worker stopped");
    Ok(())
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

/// Stands in for Expeditor's workflows and activities until they exist:
/// the Temporal SDK refuses to create a worker with nothing registered.
pub struct Placeholder;

#[activities]
impl Placeholder {
    /// Does nothing.
    ///
    /// # Errors
    ///
    /// Never fails.
    #[activity]
    pub fn noop(_ctx: ActivityContext) -> Result<(), ActivityError> {
        Ok(())
    }
}

#[cfg(test)]
mod tests {
    use super::*;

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
