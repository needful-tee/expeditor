//! The `expo` binary: command line, startup, signal handling, and process exit.

mod cli;

use std::{io, process::ExitCode};

use anyhow::Context;
use clap::Parser;
use expeditor::{config::Config, logging, temporal};
use tokio::signal::unix::{Signal, SignalKind, signal};
use tokio_util::sync::CancellationToken;
use tracing::{error, info, warn};

use crate::cli::Cli;

/// Version of this binary, which is also the build ID of its Temporal worker.
/// The build script (`build.rs`) computes it.
const VERSION: &str = env!("EXPO_VERSION");

fn main() -> ExitCode {
    let cli = Cli::parse();

    // Until logging works, errors are plain text on STDERR.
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

    runtime.block_on(async {
        let shutdown = CancellationToken::new();
        listen_for_signals(shutdown.clone()).context("failed to listen for signals")?;

        temporal::run_worker(&config.temporal, VERSION, shutdown).await?;
        Ok(())
    })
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

        // Tokio keeps intercepting these signals for the rest of the process's life, so
        // without this, nothing but SIGKILL could end a shutdown that takes too long.
        let name = next_signal(&mut interrupt, &mut terminate).await;
        warn!(signal = name, "shutdown interrupted, exiting immediately");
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
