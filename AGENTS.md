# AI Agent Instructions for the Expeditor Project

## Overview

Expeditor (`expo`) is a single Go binary that runs a [Temporal](https://temporal.io/) worker. [`README.md`](./README.md) describes the product vision; most of it isn't implemented yet. Today the binary parses its flags and configuration, sets up logging, and runs a worker with no workflows or activities registered, next to an HTTP server whose routes (event webhooks, OAuth redirects, and health probes) are mostly stubs.

Human-oriented setup, commands, and style links are in [`CONTRIBUTING.md`](./CONTRIBUTING.md). This file adds what isn't obvious from there or from the code.

Expeditor is being ported from Go to Rust, in this repository: see [Rust Port](#rust-port). Until that section says otherwise, the Go code is the product and the reference for behavior, and the other sections of this file describe it.

## Keeping This File Useful

Update this file in the same change that makes one of its statements wrong or stale, or that adds an invariant a newcomer couldn't infer from the code. Keep it short. Prefer a pointer to the code over a description of it.

## Layout

| Path | Role |
| --- | --- |
| `cmd/expo` | CLI entry point, flags, signal handling, startup & process exit |
| `pkg/config` | TOML config types and file parsing; defaults and validation live in each package's `CheckConfig` |
| `pkg/http` | HTTP server: event webhooks, OAuth redirects, and health probes |
| `pkg/logger` | `slog` setup, logger-in-context helpers, `Fatal` |
| `pkg/temporal` | Temporal client and worker lifecycle |
| `internal/loggertest` | Test-only logger, never import it in non-test code |

## Commands

- Build: `go build ./cmd/expo`
- Fast tests: `go test -short ./...` (skips tests that need a Temporal dev server)
- Full tests, like CI: `go test -race ./pkg/...`
- Lint and format locally: `golangci-lint run` and `golangci-lint fmt`. Both **modify files**: `.golangci.yml` sets `fix: true` on purpose.
- Lint without modifying files (CI, reviews, agents that must not touch the tree): `golangci-lint run --fix=false` and `golangci-lint fmt --diff`.

## Startup and Shutdown

[`docs/startup-and-shutdown.md`](./docs/startup-and-shutdown.md) describes both flows: the startup order, what triggers a shutdown, the shutdown order, the exit statuses, and the timeouts. Read it before changing `cmd/expo/main.go`, `pkg/http/server.go`, or `pkg/temporal/worker.go`, and update it in the same change.

Rules for code that takes part in these flows:

- Only `cmd/expo` exits the process: with `Error: ...` on STDERR before `logger.InitSlogDefault`, and with `logger.Fatal` after it, so that errors honor `--json`. Everything else returns errors: no `os.Exit`, `logger.Fatal`, or `panic`.
- Failing fast at startup is intended. Don't add retry loops (e.g., around the Temporal dial): the supervisor restarts the process.
- A long-lived component is controlled by a `context.Context`: it starts shutting down when the context is done, and reports the outcome as an error or nil. It either blocks until the shutdown is complete (`http.RunWebhook`), or returns once it runs and has a `Stop` method that waits for the shutdown and returns the outcome (`temporal.StartWorker`, `Worker.Stop`). A shutdown request that interrupts the startup (e.g., the Temporal dial) is not an error. This is best effort: don't add logic or tests for rarer races, such as a request that coincides with another startup failure.
- Anything started in a goroutine must be stopped and waited for before its owner returns.
- A new or changed timeout should keep the expected worst case of a shutdown, in the document's [Timeouts](./docs/startup-and-shutdown.md#timeouts) section, below the limit of the runtime environment. `TestShutdownBudget` (in `pkg/temporal`) checks the worker's side of it. This is a guideline, not a guarantee: don't enforce it with a forced exit, because the runtime environment already kills a process that takes too long.

## Configuration

- Flags are defined in `cmd/expo/flags.go`. The help text is custom, so a new flag needs three things: its long form, its short form, and its line in the help text.
- The configuration file defaults to `config/expo.toml` (ignored by Git). A missing file is fine only when `--config` wasn't passed; an explicit path must exist.
- Decoding is strict: unknown keys are errors. Errors include the file path and the offending line.
- To add a key: add the field with a `toml` tag in `pkg/config/parse.go`, set its default and validate it in the `CheckConfig` function of the package that uses it (`pkg/http/config.go`, `pkg/temporal/config.go`), and add cases to that package's `TestCheckConfig`. Also add the key to `validTOML` and its expected value in `pkg/config/parse_test.go`: `TestCheckConfig` builds the structs directly, so only `TestParseFile` catches a wrong `toml` tag. `main` must call every `CheckConfig` before it initializes logging.
- [`docs/config`](./docs/config/README.md) is the user-facing reference of the configuration file, with one page per section. Update it in the same change that adds, removes, or changes a key, its default, or its validation.
- Decode errors print the offending line of the file and its neighbors. Before the file can hold secrets, either keep them out of it (reference environment variables or file paths, e.g. `api_key_file`) or redact those lines.
- TLS means TLS 1.3, for servers and clients alike: every `tls.Config` sets `MinVersion: tls.VersionTLS13`, and no configuration key may lower it. `docs/config` promises this to users.
- A configuration value must never be able to crash the process. If a library panics on some input (e.g., the Temporal SDK on task queues that start with `__temporal_`), reject that input in `CheckConfig`.

## Logging and Errors

- Output streams are intentional: colored text goes to STDOUT, and JSON (`--json`) goes to STDERR.
- Text logs drop the colors when the `NO_COLOR` environment variable is set. They don't detect whether STDOUT is a terminal.
- Text logs neutralize terminal escape sequences in messages and values (`sanitizeAttr` in `pkg/logger`), and JSON logs escape them. Neither bounds the size of a value: truncate untrusted input (e.g., an HTTP header) before logging it.
- Code under `pkg/`, except `pkg/logger` itself, logs through the logger in its context (`logger.FromContext(ctx)`, or `r.Context()` in an HTTP handler), not through the package-level `slog` functions. This keeps the logs of each test in its own output, and leaves room for per-request attributes.
- Temporal ignores loggers attached to a context. Its client, worker, workflow, and activity loggers all derive from the one passed in `client.Options.Logger`, which `StartWorker` sets to the logger in its context (`logger.FromContext`). `main` attaches `slog.Default` to the root context.

## Temporal

- Workers use Worker Versioning: the deployment name is `expeditor`, the build ID is the binary's module version (`debug.BuildInfo.Main.Version`), and the default behavior is auto-upgrade.
- A versioned worker receives no tasks until its version is set as the deployment's current (or ramping) one. This is a manual step today (`temporal worker deployment set-current-version`).
- `no_version = true` in the configuration runs an unversioned worker, which receives tasks right away. It is meant for local development.
- Workflow code must be deterministic. Changing a workflow that may have open executions requires a versioning strategy, not an in-place edit.

## Testing

- `cmd` and `internal` have no tests, and CI tests only `./pkg/...`.
- A test that starts a goroutine must stop it and wait for it in `t.Cleanup`, including on failure paths.
- Tests don't match the text of error messages. They identify an error with `errors.Is` or `errors.AsType` when it has a value or a type to match, and otherwise check only that it isn't nil.
- `loggertest.New(t)` writes to the test's own output, and **panics if anything logs after the test has completed**. The `pkg/http` and `pkg/temporal` tests attach it to the context of the component under test (`logger.WithContext`), so that component must stop logging before the test returns.
- The `pkg/http` tests call `server.run` with their own listener to inject TLS configurations and listener failures. Tests of the server's own settings (e.g., its timeouts) build it with `newServer`, as `RunWebhook` does. Tests of time-based behavior (e.g., the shutdown grace period) run in a `synctest` bubble on the in-memory `pipeListener`, so they don't wait in real time.
- Tests that need a Temporal server call `sharedDevServer(t)` (in `pkg/temporal`). It starts one server for the whole package on first use, skips the test under `-short`, and uses the `temporal` CLI if installed (the SDK downloads it otherwise). CI installs the latest CLI with `temporalio/setup-temporal`: the action is pinned, the CLI version isn't.
- The dev server is shared and keeps state between runs, including the pollers of stopped workers. Give each run a unique task queue name, e.g. `t.Name()` plus `rand.Text()`, or `go test -count=2` fails.

## Lint and Style

- `golangci-lint` handles formatting, import grouping, and line length (130 columns for code, 120 for doc comments). Don't hand-format around it.
- Leave unused parameters unnamed (`func f(*T)`): `revive` reports named ones, and `unused` reports blank ones (`_`). When another parameter needs a name, suppress `unused` with a reason.
- Suppressions need a specific rule and a reason: `//gosec:disable G304 // Reason.` or `//nolint:rule // Reason.`
- Doc comments are full sentences that end with a period, and use doc links (`[pkg.Name]`). A link to a package that the file doesn't import needs the full import path.
- Avoid new dependencies unless they clearly earn their place.

## Rust Port

The Rust code lives next to the Go code: `Cargo.toml` and `src/` at the root, one package with a library (`expeditor`) and a binary (`expo`). It is ported one component at a time, and the Go code is removed only when the port is complete.

| Path | Role | Status |
| --- | --- | --- |
| `src/main.rs`, `src/cli.rs` | Binary: command line, startup, signal handling, process exit | No HTTP server to start yet |
| `build.rs` | Build script: the version that the binary reports, and that its worker uses as its build ID | No release workflow uses it yet |
| `src/config.rs` | TOML configuration file and its defaults | No validation yet, `[webhook]` is parsed but unused |
| `src/logging.rs` | `tracing` subscriber: text on STDOUT, or JSON on STDERR | No per-test logger yet |
| `src/shutdown.rs` | The deadline of a shutdown | - |
| `src/temporal.rs`, `src/temporal/` | Temporal client and worker lifecycle, activities | Placeholder activity, no cancellation period for activities yet |
| - | HTTP server (`pkg/http`) | Not started |

Commands, all of which CI runs in `.github/workflows/ci-rust.yml`, a separate workflow from the Go one:

- Build: `cargo build` (the binary is `target/debug/expo`). Compile without building, for fast feedback: `cargo check`.
- Tests: `cargo test`. None of them needs a Temporal server yet.
- Format: `cargo +nightly-2026-12-23 fmt`, which **modifies files**. Add `--check` to only report. `rustfmt.toml` uses unstable options (import groups, comment wrapping), so plain `cargo fmt` formats differently: don't use it. Install that toolchain with `rustup toolchain install nightly-2026-12-23 --profile minimal --component rustfmt`.
- Lint: `cargo clippy --all-targets -- -D warnings`. Apply its automatic fixes, which **modifies files**: `cargo clippy --fix --all-targets --allow-dirty --allow-staged`.
- Documentation: `RUSTDOCFLAGS="-D warnings" cargo doc --no-deps --document-private-items`.
- Dependencies (`deny.toml`) and spelling (`_typos.toml`): `cargo deny check` and `typos`. Install them with `cargo install --locked cargo-deny typos-cli`.

Rules:

- The rules of this file that aren't about Go apply to the Rust code too: the startup and shutdown flows, the configuration file, the output streams, TLS, and the testing principles. Port the behavior that the documents and the Go tests describe, not the Go code line by line.
- Write idiomatic Rust. Signs of transliterated Go: `Arc<Mutex<_>>` or `.clone()` only to satisfy the borrow checker, empty strings or zeros that mean "unset" instead of `Option` or an `enum`, blocking calls in async code, and a context parameter that only carries a logger.
- Only `src/main.rs` exits the process. Everything else returns errors: a `thiserror` type per module in the library, `anyhow` only in the binary.
- A shutdown request is a `tokio_util::sync::CancellationToken`, where the Go code uses a `context.Context`.
- A shutdown has one deadline, unlike in the Go code: `SHUTDOWN_TIMEOUT` in `src/main.rs`, from the request to the exit. `main` runs every long-lived component inside `shutdown::within_deadline`, which drops a component that is still running at the deadline, and the process then exits with status 1. Keep the deadline below the limit of the runtime environment, and don't add per-component budgets that have to add up.
- Use `tokio::time` for sleeping, timeouts, and measuring time, so that tests can run on a paused clock (`#[tokio::test(start_paused = true)]`) without waiting in real time. That clock also jumps ahead while a test waits for real I/O, so such tests need in-memory I/O (e.g., `tokio::io::duplex`), not sockets or a Temporal server.
- Log with the `tracing` macros. `logging::init` installs the only subscriber, and the Temporal SDK logs through it too. `--debug` lowers the level only for the crates in `DEBUG_TARGETS`, because the debug records of the HTTP/2 and gRPC crates are a flood.
- `Cargo.lock` is committed, and CI builds with `--locked`.
- The version of a release build is the one in `Cargo.toml`: a release is a clean checkout of the tag of that version (`1.2.3` or `v1.2.3`). Any other build reports the output of `git describe --tags --always --dirty`. Read it with `expo --version`, not from `Cargo.toml`.

Lint and style:

- `rust-toolchain.toml` pins the toolchain, so that a new Rust release can't add lints behind CI's back. Dependabot proposes new versions. In that pull request, raise `rust-version` in `Cargo.toml` to the same minor version, and fix what the new lints report. An older `rust-version` isn't an error, but Clippy then holds back its newer suggestions, and Cargo prefers older releases of dependencies. The nightly version for formatting is updated by hand, in three places: the commands above, the CI workflow, and `.vscode/settings.json`.
- The lints are in `Cargo.toml` (`[lints]`), with their settings in `clippy.toml`. Outside tests, they reject `unwrap`, `expect`, `panic!`, and indexing that can panic. Everywhere, they reject `process::exit`, printing (`println!`, `eprintln!`, `dbg!`), and `unsafe`.
- Suppress a lint with `#[expect(lint, reason = "...")]` on the smallest item that needs it, never with `#[allow]`: an expectation fails when it is no longer needed. To change a lint for the whole crate, edit `Cargo.toml` and say why in a comment.
- The macros of the Temporal SDK generate code that some lints reject. Keep activities and workflows in modules of their own (`src/temporal/activities.rs`), whose first lines expect those lints.
- Tests live in a `tests` module at the end of the file that they test. A test of an error calls `unwrap_err`, or matches the variant with `matches!`.
- `deny.toml` allows only permissive licenses. A dependency with another license needs a decision, not just a new line there.
- Line length is 100 columns, for code and comments alike. rustfmt wraps both, and groups imports: the standard library, other crates, then this crate.

Temporal Rust SDK (`temporalio-*` crates):

- It became generally available in September 2026, later than the training data of most models, and its API differs from the pre-release one. Don't write SDK code from memory: read the crate's source and its `examples/` directory at the version in `Cargo.lock`, under `~/.cargo/registry/src/`, or on docs.rs.
- A worker with no workflows and no activities registered is an error, unlike in Go. `temporal::activities::Placeholder` exists only for that, until there is something real to register.
- The `#[activities]` macro expands to code that uses the `futures` and `tokio` crates, so both must stay direct dependencies.
- The `vendored-protox` feature of `temporalio-client` compiles the Protobuf files in pure Rust. Without it, the build needs `protoc`.
- `default_versioning_behavior` requires `use_worker_versioning(true)`, otherwise the worker fails to start.
- The future of `Worker::run` and `Worker::run_until` isn't `Send`: await it in the root task, don't pass it to `tokio::spawn`.
- `ConnectionOptions::connect_timeout` covers only the TCP and TLS handshakes, not the first call to the server. `temporal::CONNECT_TIMEOUT` bounds the whole attempt.

## Known Temporary Gaps

- The connection to the Temporal server has no TLS and no authentication, so it can't use Temporal Cloud.
- [`docs/setup`](./docs/setup/slack/app.md) describes the target Slack setup, ahead of the code: `expo` doesn't read the `EXPO_SLACK_*` environment variables, and has no OAuth flow at startup yet.
- Incoming third-party event notifications are read and then dropped: their signatures are not verified, and they are not dispatched.
- Temporal workflows and activities are not defined or implemented.
