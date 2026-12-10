# AI Agent Instructions for the Expeditor Project

Expeditor (`expo`) is a single Go binary that runs a [Temporal](https://temporal.io/) worker. [`README.md`](./README.md) describes the product vision; most of it isn't implemented yet. Today the binary parses its flags and configuration, sets up logging, and runs a worker with no workflows or activities registered.

Human-oriented setup, commands, and style links are in [`CONTRIBUTING.md`](./CONTRIBUTING.md). This file adds what isn't obvious from there or from the code.

## Layout

| Path | Role |
| --- | --- |
| `cmd/expo` | `main`: flags, startup order, signal handling. The only place that may exit the process (`os.Exit` or `logger.Fatal*`). |
| `pkg/config` | TOML configuration: types, defaults, validation. |
| `pkg/temporal` | Temporal client and worker lifecycle (`RunWorker`). |
| `internal/logger` | `slog` setup, logger-in-context helpers, `Fatal`/`FatalContext`. |
| `internal/loggertest` | Test-only logger. Never import it from non-test code (it imports `testing`). |

## Commands

- Build: `go build ./cmd/expo`
- Fast tests: `go test -short ./...` (skips tests that need a Temporal dev server)
- Full tests, like CI: `go test -race ./pkg/...`
- Lint and format locally: `golangci-lint run` and `golangci-lint fmt`. Both **modify files**: `.golangci.yml` sets `fix: true` on purpose.
- Lint without modifying files (CI, reviews, agents that must not touch the tree): `golangci-lint run --fix=false` and `golangci-lint fmt --diff`.

## Startup and Shutdown

Startup order in `main` matters:

1. Read build info, parse flags, parse the configuration file. Failures here happen before logging exists, so they print `Error: ...` to STDERR and exit with status 1 (bad flags or stray arguments exit with status 2).
2. `logger.InitSlogDefault`. From here on, report fatal errors with `logger.FatalContext`, so they honor `--json`.
3. `waitForInterrupt`, then `temporal.RunWorker`.

Failing fast is intended: if the Temporal server is unreachable at startup, the process exits with status 1 and relies on its supervisor to restart it. No need for a retry loop around the dial within the process.

Shutdown invariants:

- The first SIGINT/SIGTERM cancels the root context, with the signal as its cause. A second signal kills the process immediately (the handler unregisters itself).
- Long-running components take a `context.Context`, block until it is done, clean up, and return an error or nil. They don't call `os.Exit`, `logger.Fatal*`, or `panic`.
- `RunWorker` returns nil after a graceful shutdown. The worker waits up to `workerStopTimeout` for in-flight tasks before it cancels them. Keep that below the time the runtime environment allows before it kills the process.
- Anything started in a goroutine must be stopped and waited for before its owner returns.

## Configuration

- Flags are defined in `cmd/expo/flags.go`. The help text is custom, so a new flag needs three things: its long form, its short form, and its line in the help text.
- The configuration file defaults to `config/expo.toml` (ignored by Git). A missing file is fine only when `--config` wasn't passed; an explicit path must exist.
- Decoding is strict: unknown keys are errors. Errors include the file path and the offending line.
- To add a key: add the field with a `toml` tag in `pkg/config/parse.go`, set its default and validate it in `checkDetails`, and add cases to `TestParseFile`.
- Decode errors print the offending line of the file and its neighbors. Before the file can hold secrets, either keep them out of it (reference environment variables or file paths, e.g. `api_key_file`) or redact those lines.
- A configuration value must never be able to crash the process. If a library panics on some input (e.g., the Temporal SDK on task queues that start with `__temporal_`), reject that input in `checkDetails`.

## Logging and Errors

- Output streams are intentional: colored text goes to STDOUT, and JSON (`--json`) goes to STDERR.
- Text logs drop the colors when the `NO_COLOR` environment variable is set. They don't detect whether STDOUT is a terminal.
- Temporal ignores loggers attached to a context. Its client, worker, workflow, and activity loggers all derive from the one passed in `client.Options.Logger`, which `RunWorker` takes from its context.

## Temporal

- Workers use Worker Versioning: the deployment name is `expeditor`, the build ID is the binary's module version (`debug.BuildInfo.Main.Version`), and the default behavior is auto-upgrade.
- A versioned worker receives no tasks until its version is set as the deployment's current (or ramping) one. This is a manual step today (`temporal worker deployment set-current-version`).
- `no_version = true` in the configuration runs an unversioned worker, which receives tasks right away. It is meant for local development.
- Workflow code must be deterministic. Changing a workflow that may have open executions requires a versioning strategy, not an in-place edit.

## Testing

- `cmd` and `internal` have no tests, and CI tests only `./pkg/...`.
- Use `loggertest.New(t)` for loggers. It writes to the test's own output, and **panics if anything logs after the test has completed**. So a test that starts a goroutine must stop it and wait for it in `t.Cleanup`, including on failure paths.
- Tests that need a Temporal server call `sharedDevServer(t)` (in `pkg/temporal`). It starts one server for the whole package on first use, skips the test under `-short`, and uses the `temporal` CLI if installed (the SDK downloads it otherwise). CI installs a pinned CLI version with `temporalio/setup-temporal`.
- The dev server is shared and keeps state between runs, including the pollers of stopped workers. Give each run a unique task queue name, e.g. `t.Name()` plus `rand.Text()`, or `go test -count=2` fails.

## Lint and Style

- `golangci-lint` handles formatting, import grouping, and line length (130 columns for code, 120 for doc comments). Don't hand-format around it.
- Suppressions need a specific rule and a reason: `//gosec:disable G304 // Reason.` or `//nolint:rule // Reason.`
- Doc comments are full sentences that end with a period, and use doc links (`[pkg.Name]`). A link to a package that the file doesn't import needs the full import path.
- Avoid new dependencies unless they clearly earn their place.

## Known Gaps

- [`CONTRIBUTING.md`](./CONTRIBUTING.md) refers to a `docs/` directory that doesn't exist yet, and the configuration keys aren't documented outside the code.
- Setting the current Worker Deployment version isn't automated.

## Keeping This File Useful

Update this file in the same change that makes one of its statements wrong, or that adds an invariant a newcomer couldn't infer from the code. Keep it short: prefer a pointer to the code over a description of it.
