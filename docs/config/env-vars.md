# Expeditor Configuration Reference

## Environment Variables

### Secrets

Secrets and credentials are not stored in the [TOML configuration file](./README.md). They are set as environment variables of the `expo` process, which uses them to:

- Verify the signatures of incoming event notifications
- Obtain OAuth tokens for outgoing API calls _(not implemented yet)_

The variables are read once, when the process starts. Restart the process to apply changes.

The [setup guide of each third-party service](../setup/README.md) lists that service's variables.

### Logging

`NO_COLOR` - disable ANSI escape sequences that color log messages in interactive terminals

- Optional
- Default: not set, so text logs are colored when printed to `stdout` in interactive terminals
- Any value that isn't empty disables the coloring (see <https://no-color.org/>)

Regardless:

- Colors are disabled when `stdout` is redirected through/to a non-interactive pipe or file
- JSON logs in `stderr` (the `--json` CLI flag) never have colors
