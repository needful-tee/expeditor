//! Logging setup, on top of the [`tracing`] ecosystem.

use std::io;

use tracing::Level;
use tracing_subscriber::{
    Layer as _,
    filter::Targets,
    fmt,
    layer::SubscriberExt as _,
    util::{SubscriberInitExt as _, TryInitError},
};

/// Crates whose debug-level records `--debug` shows: Expeditor itself (the library and the binary),
/// and the Temporal SDK. All the other dependencies stay at the info level, because their debug
/// records are a flood of protocol details (e.g. every HTTP/2 frame).
const DEBUG_TARGETS: [&str; 3] = ["expeditor", "expo", "temporalio"];

/// Installs the process-wide [`tracing`] subscriber, which all the log records of
/// this process go through, including those of the Temporal SDK and other dependencies.
///
/// By default, records are human-readable text on STDOUT, with ANSI colors unless the `NO_COLOR`
/// environment variable is set. With `json`, they are one JSON object per line on STDERR.
///
/// # Errors
///
/// Fails if this process already has a subscriber, i.e. when this function is called twice.
pub fn init(debug: bool, json: bool) -> Result<(), TryInitError> {
    let level = if debug { Level::DEBUG } else { Level::INFO };
    let filter = DEBUG_TARGETS.into_iter().fold(
        Targets::new().with_default(Level::INFO),
        |filter, target| filter.with_target(target, level),
    );

    let output = if json {
        fmt::layer()
            .json()
            .flatten_event(true)
            .with_file(true)
            .with_line_number(true)
            .with_writer(io::stderr)
            .boxed()
    } else {
        fmt::layer().with_writer(io::stdout).boxed()
    };

    tracing_subscriber::registry()
        .with(filter)
        .with(output)
        .try_init()
}
