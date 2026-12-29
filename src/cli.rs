//! Command-line interface of the `expo` binary.

use std::path::PathBuf;

use clap::{ArgAction, Parser};
use expeditor::config::DEFAULT_PATH;
use tracing::Level;

/// Expeditor unifies SCM, instant messaging, and AI platforms to accelerate code reviews
#[derive(Debug, Parser)]
#[command(name = "expo", version = crate::VERSION)]
pub(crate) struct Cli {
    // The Go code has a single `--debug` flag instead of these two.
    /// Log only warnings and errors [default: info-level messages and above]
    #[arg(short, long, conflicts_with = "verbose")]
    quiet: bool,

    /// Log debug-level messages and above, or trace-level ones with -vv
    #[arg(short, long, action = ArgAction::Count)]
    verbose: u8,

    /// Output logs to stderr in JSON format [default: stdout with ANSI colors]
    #[arg(short, long)]
    pub(crate) json: bool,

    #[arg(
        short,
        long,
        value_name = "FILE",
        help = format!("Path to a TOML configuration file [default: {DEFAULT_PATH}, if it exists]")
    )]
    pub(crate) config: Option<PathBuf>,
}

impl Cli {
    /// Returns the level of the least severe log records that the flags ask for: `--quiet` and
    /// `--verbose` exclude each other, and `--verbose` counts up to two.
    pub(crate) const fn log_level(&self) -> Level {
        match (self.quiet, self.verbose) {
            (true, _) => Level::WARN,
            (false, 0) => Level::INFO,
            (false, 1) => Level::DEBUG,
            (false, _) => Level::TRACE,
        }
    }
}

#[cfg(test)]
mod tests {
    use clap::{CommandFactory as _, error::ErrorKind};

    use super::*;

    #[test]
    fn definition_is_consistent() {
        Cli::command().debug_assert();
    }

    #[test]
    fn no_arguments() {
        let cli = Cli::try_parse_from(["expo"]).unwrap();

        assert_eq!(cli.log_level(), Level::INFO);
        assert!(!cli.json);
        assert_eq!(cli.config, None);
    }

    #[test]
    fn long_flags() {
        let cli =
            Cli::try_parse_from(["expo", "--verbose", "--json", "--config", "a.toml"]).unwrap();

        assert_eq!(cli.log_level(), Level::DEBUG);
        assert!(cli.json);
        assert_eq!(cli.config, Some(PathBuf::from("a.toml")));
    }

    #[test]
    fn short_flags() {
        let cli = Cli::try_parse_from(["expo", "-vj", "-c", "a.toml"]).unwrap();

        assert_eq!(cli.log_level(), Level::DEBUG);
        assert!(cli.json);
        assert_eq!(cli.config, Some(PathBuf::from("a.toml")));
    }

    #[test]
    fn quiet_flag_selects_the_warning_level() {
        for flag in ["--quiet", "-q"] {
            let cli = Cli::try_parse_from(["expo", flag]).unwrap();

            assert_eq!(cli.log_level(), Level::WARN, "{flag}");
        }
    }

    #[test]
    fn verbose_flag_twice_selects_the_trace_level() {
        for flags in [&["--verbose", "--verbose"][..], &["-v", "-v"], &["-vv"]] {
            let cli = Cli::try_parse_from([&["expo"], flags].concat()).unwrap();

            assert_eq!(cli.log_level(), Level::TRACE, "{flags:?}");
        }
    }

    #[test]
    fn verbose_flag_more_than_twice_stays_at_the_trace_level() {
        let cli = Cli::try_parse_from(["expo", "-vvv"]).unwrap();

        assert_eq!(cli.log_level(), Level::TRACE);
    }

    #[test]
    fn quiet_and_verbose_flags_are_mutually_exclusive() {
        for flags in [&["--quiet", "--verbose"][..], &["-v", "-q"], &["-qvv"]] {
            let err = Cli::try_parse_from([&["expo"], flags].concat()).unwrap_err();

            assert_eq!(err.kind(), ErrorKind::ArgumentConflict, "{flags:?}");
        }
    }

    #[test]
    fn version_flags_report_the_version() {
        for flag in ["--version", "-V"] {
            let output = Cli::try_parse_from(["expo", flag]).unwrap_err();

            assert_eq!(output.kind(), ErrorKind::DisplayVersion, "{flag}");
            assert!(output.to_string().contains(crate::VERSION), "{flag}");
        }
    }

    #[test]
    fn invalid_arguments_are_rejected() {
        for argument in ["stray", "--unknown", "--config"] {
            Cli::try_parse_from(["expo", argument]).unwrap_err();
        }
    }
}
