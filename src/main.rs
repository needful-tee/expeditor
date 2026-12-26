//! The `expo` binary: command line, startup, signal handling, and process exit.

mod cli;

use std::{io, process::ExitCode, time::Duration};

use anyhow::Context as _;
use clap::Parser as _;
use expeditor::{config::Config, logging, shutdown::within_deadline, temporal};
use tokio::signal::unix::{Signal, SignalKind, signal};
use tokio_util::sync::CancellationToken;
use tracing::{error, info, warn};

use crate::cli::Cli;

/// Version of this binary, which is also the build ID of its Temporal worker.
/// The build script (`build.rs`) computes it.
const VERSION: &str = env!("EXPO_VERSION");

/// How long a graceful shutdown may take, from the request to the exit of the process.
/// It has to be shorter than the time that the runtime environment allows before it
/// kills the process: 30 seconds by default in Kubernetes.
const SHUTDOWN_TIMEOUT: Duration = Duration::from_secs(25);

#[expect(
    clippy::print_stderr,
    reason = "Until logging works, errors are plain text on STDERR."
)]
fn main() -> ExitCode {
    let cli = Cli::parse();

    let config = match init(&cli) {
        Ok(config) => config,
        Err(err) => {
            eprintln!("Error: {}", error_chain(&err));
            return ExitCode::FAILURE;
        }
    };

    // From here on, errors are log records, so they honor the logging flags.
    info!(version = VERSION, "starting Expeditor");
    match run(&config) {
        Ok(()) => ExitCode::SUCCESS,
        Err(err) => {
            error!(error = error_chain(&err), "fatal error");
            ExitCode::FAILURE
        }
    }
}

fn init(cli: &Cli) -> anyhow::Result<Config> {
    let config = Config::load(cli.config.as_deref())?;
    logging::init(cli.debug, cli.json)?;
    Ok(config)
}

/// Formats an error with its causes, like `{:#}`, but without the causes that add nothing: some
/// errors, such as those of the Temporal SDK, already include the text of their cause in their own.
fn error_chain(err: &anyhow::Error) -> String {
    let mut text = String::new();
    for cause in err.chain() {
        let cause = cause.to_string();
        if text.contains(&cause) {
            continue;
        }
        if !text.is_empty() {
            text.push_str(": ");
        }
        text.push_str(&cause);
    }
    text
}

/// Starts the async runtime, and blocks until the process should exit.
fn run(config: &Config) -> anyhow::Result<()> {
    let runtime = tokio::runtime::Builder::new_multi_thread()
        .enable_all()
        .build()
        .context("failed to start the async runtime")?;

    let result = runtime.block_on(async {
        let shutdown = CancellationToken::new();
        listen_for_signals(shutdown.clone()).context("failed to listen for signals")?;

        let worker = temporal::run_worker(&config.temporal, VERSION, shutdown.clone());
        // The outer error is the deadline of the shutdown, and the inner one is the worker's own.
        within_deadline(worker, &shutdown, SHUTDOWN_TIMEOUT).await??;
        Ok(())
    });

    // Dropping the runtime would wait for whatever still runs in the background, without a limit.
    runtime.shutdown_background();
    result
}

/// Handles SIGINT and SIGTERM in a background task, which ends with the async runtime:
/// a signal requests a graceful shutdown, and a signal during a shutdown exits immediately.
fn listen_for_signals(shutdown: CancellationToken) -> io::Result<()> {
    let mut interrupt = signal(SignalKind::interrupt())?;
    let mut terminate = signal(SignalKind::terminate())?;

    tokio::spawn(async move {
        let name = loop {
            let name = next_signal(&mut interrupt, &mut terminate).await;
            if !request_shutdown(name, &shutdown) {
                break name;
            }
        };
        warn!(signal = name, "shutdown interrupted, exiting immediately");
        #[expect(
            clippy::exit,
            reason = "Tokio keeps intercepting these signals for the rest of the process's life, \
                      so without this, nothing but SIGKILL could interrupt a shutdown."
        )]
        std::process::exit(1);
    });
    Ok(())
}

/// Requests a graceful shutdown because of a signal. Returns `false` when a shutdown is already
/// in progress, whoever requested it: then the signal interrupts that shutdown instead.
fn request_shutdown(signal: &'static str, shutdown: &CancellationToken) -> bool {
    if shutdown.is_cancelled() {
        return false;
    }
    info!(signal, "shutdown requested");
    shutdown.cancel();
    true
}

async fn next_signal(interrupt: &mut Signal, terminate: &mut Signal) -> &'static str {
    tokio::select! {
        _ = interrupt.recv() => "SIGINT",
        _ = terminate.recv() => "SIGTERM",
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn error_chain_joins_the_causes() {
        let err = anyhow::anyhow!("no such file").context("failed to read the file");

        assert_eq!(error_chain(&err), "failed to read the file: no such file");
        assert_eq!(error_chain(&err), format!("{err:#}"));
    }

    #[test]
    fn error_chain_skips_causes_that_an_earlier_message_includes() {
        let err = anyhow::anyhow!("not found")
            .context("validation failed: not found")
            .context("the worker failed");

        assert_eq!(
            error_chain(&err),
            "the worker failed: validation failed: not found"
        );
    }

    #[test]
    fn signal_requests_a_shutdown() {
        let shutdown = CancellationToken::new();

        assert!(request_shutdown("SIGTERM", &shutdown));
        assert!(shutdown.is_cancelled());
    }

    #[test]
    fn second_signal_interrupts_the_shutdown() {
        let shutdown = CancellationToken::new();

        assert!(request_shutdown("SIGTERM", &shutdown));
        assert!(!request_shutdown("SIGINT", &shutdown));
    }

    #[test]
    fn signal_interrupts_a_shutdown_that_something_else_requested() {
        let shutdown = CancellationToken::new();
        shutdown.cancel();

        assert!(!request_shutdown("SIGTERM", &shutdown));
    }
}
