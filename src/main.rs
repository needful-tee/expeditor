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

/// How long a graceful shutdown may take, from the request to the exit of the process. It has to
/// be shorter than the time that the runtime environment allows before it kills the process:
/// 30 seconds by default in Kubernetes.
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
            eprintln!("Error: {err:#}");
            return ExitCode::FAILURE;
        }
    };

    // From here on, errors are log records, so they honor the logging flags.
    info!(version = VERSION, "starting Expeditor");
    match run(&config) {
        Ok(()) => ExitCode::SUCCESS,
        Err(err) => {
            error!(error = format!("{err:#}"), "fatal error");
            ExitCode::FAILURE
        }
    }
}

fn init(cli: &Cli) -> anyhow::Result<Config> {
    let config = Config::load(cli.config.as_deref())?;
    logging::init(cli.debug, cli.json)?;
    Ok(config)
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

/// Handles SIGINT and SIGTERM in a background task, which ends with the async runtime: the first
/// signal requests a graceful shutdown, and a second one during that shutdown exits immediately.
fn listen_for_signals(shutdown: CancellationToken) -> io::Result<()> {
    let mut interrupt = signal(SignalKind::interrupt())?;
    let mut terminate = signal(SignalKind::terminate())?;

    tokio::spawn(async move {
        let name = next_signal(&mut interrupt, &mut terminate).await;
        info!(signal = name, "shutdown requested");
        shutdown.cancel();

        let name = next_signal(&mut interrupt, &mut terminate).await;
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

async fn next_signal(interrupt: &mut Signal, terminate: &mut Signal) -> &'static str {
    tokio::select! {
        _ = interrupt.recv() => "SIGINT",
        _ = terminate.recv() => "SIGTERM",
    }
}
