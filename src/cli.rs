//! Command-line interface of the `expo` binary.

use std::path::PathBuf;

use clap::Parser;
use expeditor::config::DEFAULT_PATH;

/// Expeditor unifies SCM, instant messaging, and AI platforms to accelerate code reviews
#[derive(Debug, Parser)]
#[command(name = "expo", version = crate::VERSION)]
pub(crate) struct Cli {
    /// Log debug-level messages and above [default: info-level and above]
    #[arg(short, long)]
    pub(crate) debug: bool,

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

        assert!(!cli.debug);
        assert!(!cli.json);
        assert_eq!(cli.config, None);
    }

    #[test]
    fn long_flags() {
        let cli = Cli::try_parse_from(["expo", "--debug", "--json", "--config", "a.toml"]).unwrap();

        assert!(cli.debug);
        assert!(cli.json);
        assert_eq!(cli.config, Some(PathBuf::from("a.toml")));
    }

    #[test]
    fn short_flags() {
        let cli = Cli::try_parse_from(["expo", "-dj", "-c", "a.toml"]).unwrap();

        assert!(cli.debug);
        assert!(cli.json);
        assert_eq!(cli.config, Some(PathBuf::from("a.toml")));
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
