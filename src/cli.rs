//! Command-line interface of the `expo` binary.

use std::path::PathBuf;

use clap::Parser;
use expeditor::config::DEFAULT_PATH;

/// Expeditor unifies SCM, instant messaging, and AI platforms to accelerate code reviews
#[derive(Debug, Parser)]
#[command(name = "expo", version = crate::VERSION)]
pub struct Cli {
    /// Log debug-level messages and above [default: info-level and above]
    #[arg(short, long)]
    pub debug: bool,

    /// Output logs to stderr in JSON format [default: stdout with ANSI colors]
    #[arg(short, long)]
    pub json: bool,

    #[arg(
        short,
        long,
        value_name = "FILE",
        help = format!("Path to a TOML configuration file [default: {DEFAULT_PATH}, if it exists]")
    )]
    pub config: Option<PathBuf>,
}

#[cfg(test)]
mod tests {
    use clap::CommandFactory;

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
    fn invalid_arguments_are_rejected() {
        assert!(Cli::try_parse_from(["expo", "stray"]).is_err());
        assert!(Cli::try_parse_from(["expo", "--unknown"]).is_err());
        assert!(Cli::try_parse_from(["expo", "--config"]).is_err());
    }
}
