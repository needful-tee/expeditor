# Expeditor Configuration Reference

The default configuration file path is `config/expo.toml`.

You may use the `--config` (or `-c`) CLI flag to specify a different file path.

For information about the TOML configuration language, refer to: <https://toml.io/>

Expeditor recognizes the following sections. They are all optional, and each one is described in a dedicated page:

- [`[webhook]`](./webhook.md) - the HTTP webhook that receives event notifications from third parties
- [`[temporal]`](./temporal.md) - the connection to the Temporal server, and the Temporal worker

## General Rules

- Every section and every key is optional: a key that isn't specified gets its default value
- The default configuration file is optional too: without it, all the keys get their default values
  - However, a file path that is specified with `--config` (or `-c`) must exist, even if it's the default one
- Unknown sections and keys are errors, so a misspelled name can't be ignored
- Relative file paths in values (e.g., `tls_cert_file`) are relative to the working directory of the process, not to the configuration file
- The file is read once, when the process starts. Restart the process to apply changes

## Environment Variables

Secrets and credentials are not stored in the TOML configuration file. They are set as [environment variables](./env-vars.md) of the `expo` process.

## TOML Examples

Local development, with a Temporal dev server on the same host:

```toml
[temporal]
no_version = true
```

Production, behind a reverse proxy that terminates TLS:

```toml
[webhook]
h2c = true

[temporal]
address = "10.0.0.73:7233"
```

Production, serving HTTPS directly:

```toml
[webhook]
address = ":443"
tls_cert_file = "/etc/expo/tls/cert.pem"
tls_key_file = "/etc/expo/tls/key.pem"

[temporal]
address = "temporal.example.com:7233"
namespace = "prod"
task_queue = "expo"
```
