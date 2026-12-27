//! Logging setup and customization on top of the [`tracing`] ecosystem.

use std::io;

use tracing::Level;
use tracing_subscriber::{
    Layer as _,
    filter::Targets,
    fmt,
    layer::SubscriberExt as _,
    util::{SubscriberInitExt as _, TryInitError},
};

use self::text::{TextFields, TextFormat};

mod text;

/// The crates that the `--debug` flag applies to: Expeditor itself (the library and the binary),
/// and the Temporal SDK. All the other dependencies stay at the info level, because their debug
/// records are a flood of protocol details (e.g. every HTTP/2 frame).
const DEBUG_TARGETS: [&str; 3] = ["expeditor", "expo", "temporalio"];

/// Installs the process-wide [`tracing`] subscriber, which all the log records of this process go
/// through, including those of the Temporal SDK and other dependencies.
///
/// By default, records are human-readable text on STDOUT, in the format of the `text` module, with
/// ANSI colors unless the `NO_COLOR` environment variable is set. With `json`, they are one JSON
/// object per line on STDERR.
///
/// # Errors
///
/// Fails if this process already has a subscriber, i.e. when this function is called twice.
pub fn init(debug: bool, json: bool) -> Result<(), TryInitError> {
    let output = if json {
        fmt::layer()
            .json()
            .flatten_event(true)
            .with_file(true)
            .with_line_number(true)
            .with_writer(io::stderr)
            .boxed()
    } else {
        fmt::layer()
            .event_format(TextFormat::new())
            .fmt_fields(TextFields)
            .with_writer(io::stdout)
            .boxed()
    };

    tracing_subscriber::registry()
        .with(filter(debug))
        .with(output)
        .try_init()
}

/// Returns the level of the records that get through, for each crate that they come from: the info
/// level, except for the crates in [`DEBUG_TARGETS`] when `debug` is set.
fn filter(debug: bool) -> Targets {
    let level = if debug { Level::DEBUG } else { Level::INFO };
    DEBUG_TARGETS.into_iter().fold(
        Targets::new().with_default(Level::INFO),
        |filter, target| filter.with_target(target, level),
    )
}

#[cfg(test)]
mod tests {
    use super::*;

    const OURS_AND_TEMPORAL: [&str; 6] = [
        "expeditor",
        "expeditor::temporal",
        "expo",
        "expo::cli",
        "temporalio_sdk_core::worker",
        "temporalio_client",
    ];
    const OTHERS: [&str; 4] = [
        "h2::codec::framed_read",
        "hyper_util",
        "tonic::transport",
        "tokio",
    ];

    #[test]
    fn info_level_by_default() {
        let filter = filter(false);

        for target in OURS_AND_TEMPORAL.into_iter().chain(OTHERS) {
            assert!(filter.would_enable(target, &Level::INFO), "{target}");
            assert!(!filter.would_enable(target, &Level::DEBUG), "{target}");
        }
    }

    #[test]
    fn debug_flag_applies_to_expeditor_and_the_temporal_sdk() {
        let filter = filter(true);

        for target in OURS_AND_TEMPORAL {
            assert!(filter.would_enable(target, &Level::DEBUG), "{target}");
            assert!(!filter.would_enable(target, &Level::TRACE), "{target}");
        }
    }

    #[test]
    fn debug_flag_leaves_other_crates_at_the_info_level() {
        let filter = filter(true);

        for target in OTHERS {
            assert!(filter.would_enable(target, &Level::INFO), "{target}");
            assert!(!filter.would_enable(target, &Level::DEBUG), "{target}");
        }
    }
}
