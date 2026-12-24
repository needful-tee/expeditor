//! Configuration of the `expo` process, read from a TOML file.

use std::{
    fs, io,
    path::{Path, PathBuf},
};

use serde::Deserialize;

/// Path of the configuration file when the command line doesn't name one.
pub const DEFAULT_PATH: &str = "config/expo.toml";

/// Contents of the configuration file. Every section and every key is optional.
#[derive(Debug, Default, PartialEq, Eq, Deserialize)]
#[serde(default, deny_unknown_fields)]
pub struct Config {
    pub webhook: Webhook,
    pub temporal: Temporal,
}

/// The `[webhook]` section: the HTTP server that receives event notifications.
///
/// Nothing reads it yet. It is here so that a configuration file with this section stays valid.
#[derive(Debug, Default, PartialEq, Eq, Deserialize)]
#[serde(default, deny_unknown_fields)]
pub struct Webhook {
    pub address: Option<String>,
    pub tls_cert_file: Option<PathBuf>,
    pub tls_key_file: Option<PathBuf>,
    pub h2c: bool,
}

/// The `[temporal]` section: the Temporal server, and the worker that polls it.
#[derive(Debug, PartialEq, Eq, Deserialize)]
#[serde(default, deny_unknown_fields)]
pub struct Temporal {
    /// Network address of the Temporal server, as `host:port`.
    pub address: String,
    pub namespace: String,
    pub task_queue: String,
    /// Run the worker without Worker Versioning, for local development.
    pub no_version: bool,
}

impl Default for Temporal {
    fn default() -> Self {
        Self {
            address: "localhost:7233".to_owned(),
            namespace: "default".to_owned(),
            task_queue: "expeditor".to_owned(),
            no_version: false,
        }
    }
}

/// Why a configuration file couldn't be loaded.
#[derive(Debug, thiserror::Error)]
pub enum Error {
    #[error("failed to read config file {}", path.display())]
    Read { path: PathBuf, source: io::Error },

    /// The source describes the problem, and quotes the offending line of the file.
    #[error("invalid config file {}", path.display())]
    Parse {
        path: PathBuf,
        source: toml::de::Error,
    },
}

impl Config {
    /// Loads the configuration file at the given path, or the one at [`DEFAULT_PATH`] when there is no path.
    ///
    /// The default file is optional: without it, every key has its default value.
    ///
    /// # Errors
    ///
    /// Fails when a file at an explicit path can't be read (even if that path is the default one),
    /// and when the file isn't valid TOML or has unknown keys.
    pub fn load(path: Option<&Path>) -> Result<Self, Error> {
        match path {
            Some(path) => Self::read(path),
            None => match Self::read(Path::new(DEFAULT_PATH)) {
                Err(Error::Read { source, .. }) if source.kind() == io::ErrorKind::NotFound => {
                    Ok(Self::default())
                }
                result => result,
            },
        }
    }

    fn read(path: &Path) -> Result<Self, Error> {
        let path = path.to_owned();
        match fs::read_to_string(&path) {
            Ok(text) => toml::from_str(&text).map_err(|source| Error::Parse { path, source }),
            Err(source) => Err(Error::Read { path, source }),
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn empty_file_has_default_values() {
        let config: Config = toml::from_str("").unwrap();

        assert_eq!(config, Config::default());
        assert_eq!(config.temporal.address, "localhost:7233");
        assert_eq!(config.temporal.namespace, "default");
        assert_eq!(config.temporal.task_queue, "expeditor");
        assert!(!config.temporal.no_version);
    }

    #[test]
    fn every_key_is_parsed() {
        let text = r#"
            [webhook]
            address = ":8080"
            tls_cert_file = "cert.pem"
            tls_key_file = "key.pem"
            h2c = true

            [temporal]
            address = "temporal.example.com:7233"
            namespace = "reviews"
            task_queue = "expo"
            no_version = true
        "#;
        let want = Config {
            webhook: Webhook {
                address: Some(":8080".to_owned()),
                tls_cert_file: Some(PathBuf::from("cert.pem")),
                tls_key_file: Some(PathBuf::from("key.pem")),
                h2c: true,
            },
            temporal: Temporal {
                address: "temporal.example.com:7233".to_owned(),
                namespace: "reviews".to_owned(),
                task_queue: "expo".to_owned(),
                no_version: true,
            },
        };

        assert_eq!(toml::from_str::<Config>(text).unwrap(), want);
    }

    #[test]
    fn partial_section_keeps_other_defaults() {
        let config: Config = toml::from_str("[temporal]\nno_version = true").unwrap();

        assert!(config.temporal.no_version);
        assert_eq!(config.temporal.task_queue, "expeditor");
    }

    #[test]
    fn unknown_keys_are_rejected() {
        assert!(toml::from_str::<Config>("unknown = 1").is_err());
        assert!(toml::from_str::<Config>("[temporal]\nunknown = 1").is_err());
        assert!(toml::from_str::<Config>("[unknown]").is_err());
    }

    #[test]
    fn explicit_path_must_exist() {
        let result = Config::load(Some(Path::new("no/such/file.toml")));

        assert!(matches!(result, Err(Error::Read { .. })));
    }

    #[test]
    fn directory_is_not_a_config_file() {
        let result = Config::load(Some(Path::new(env!("CARGO_MANIFEST_DIR"))));

        assert!(matches!(result, Err(Error::Read { .. })));
    }

    #[test]
    fn invalid_file_is_a_parse_error() {
        // Any file that isn't a valid configuration will do: the crate's manifest always exists.
        let manifest = Path::new(env!("CARGO_MANIFEST_DIR")).join("Cargo.toml");

        assert!(matches!(
            Config::load(Some(&manifest)),
            Err(Error::Parse { .. })
        ));
    }
}
