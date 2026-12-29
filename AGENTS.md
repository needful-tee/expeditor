# AI Agent Instructions for the Expeditor Project

## Overview

Expeditor (`expo`) is a single Rust binary that runs a [Temporal](https://temporal.io/) worker. [`README.md`](./README.md) describes the product vision; most of it isn't implemented yet. Today the binary parses its flags and configuration, sets up logging, and runs a worker with only a placeholder activity registered. Its HTTP server (event webhooks, OAuth redirects, and health probes) doesn't exist yet.

Human-oriented setup, commands, and style links are in [`CONTRIBUTING.md`](./CONTRIBUTING.md). This file adds what isn't obvious from there or from the code.

Expeditor is being ported from Go to Rust. This branch (`rust`) has only the Rust code: the Go code lives in the `main` branch, and is the reference for what isn't ported yet. See [Porting From Go](#porting-from-go).

## Keeping This File Useful

Update this file in the same change that makes one of its statements wrong or stale, or that adds an invariant a newcomer couldn't infer from the code. Keep it short. Prefer a pointer to the code over a description of it.

## Layout

One package with a library (`expeditor`) and a binary (`expo`). Update the status column in the same change that ports a component.

| Path | Role | Status |
| --- | --- | --- |
| `src/main.rs`, `src/cli.rs` | Binary: command line, startup, signal handling, process exit | No HTTP server to start yet |
| `build.rs` | Build script: the version that the binary reports, and that its worker uses as its build ID | No release workflow uses it yet |
| `src/config.rs` | TOML configuration file and its defaults | No validation yet, `[webhook]` is parsed but unused |
| `src/logging.rs`, `src/logging/` | `tracing` subscriber: text on STDOUT, or JSON on STDERR | No per-test logger yet |
| `src/shutdown.rs` | The deadline of a shutdown | - |
| `src/temporal.rs`, `src/temporal/` | Temporal client and worker lifecycle, activities | Placeholder activity, no cancellation period for activities yet |
| `tests/expo.rs` | Black-box tests of the binary: its exit statuses and output streams | Only what needs no Temporal server |
| - | HTTP server: event webhooks, OAuth redirects, and health probes | Not started |

## Commands

CI runs all of them, in the jobs of `.github/workflows/ci.yml`.

- Build: `cargo build` (the binary is `target/debug/expo`). Compile without building, for fast feedback: `cargo check`.
- Tests: `cargo nextest run`, with its settings in `.config/nextest.toml`. CI runs `cargo +nightly-2026-12-24 llvm-cov nextest --profile ci --branch`, which also measures coverage and writes a JUnit report: branch coverage is unstable, so CI's tests run on the nightly toolchain of the next command, with its `llvm-tools` component. Install both tools with `cargo install --locked cargo-nextest cargo-llvm-cov`. nextest doesn't run doc tests: when the first one appears, add `cargo test --doc` here and in CI.
- Format: `cargo +nightly-2026-12-24 fmt`, which **modifies files**. Add `--check` to only report. `rustfmt.toml` uses unstable options (import groups, comment wrapping), which a stable rustfmt ignores. The pinned toolchain therefore has no rustfmt, so that plain `cargo fmt` fails instead of formatting differently. Install that toolchain with `rustup toolchain install nightly-2026-12-24 --profile minimal --component rustfmt`.
- Lint: `cargo clippy --all-targets -- -D warnings`. Apply its automatic fixes, which **modifies files**: `cargo clippy --fix --all-targets --allow-dirty --allow-staged`.
- Documentation: `RUSTDOCFLAGS="-D warnings" cargo doc --no-deps --document-private-items`.
- Dependencies (`.config/deny.toml`) and spelling (`_typos.toml`): `cargo deny check` and `typos`. Install them with `cargo install --locked cargo-deny typos-cli`.

## Startup and Shutdown

[`docs/startup-and-shutdown.md`](./docs/startup-and-shutdown.md) describes both flows: the startup order, what triggers a shutdown, the shutdown order, the exit statuses, and the timeouts. Read it before changing `src/main.rs`, `src/shutdown.rs`, or `src/temporal.rs`, and update it in the same change.

Rules for code that takes part in these flows:

- Only `src/main.rs` exits the process: with `Error: ...` on STDERR before `logging::init`, and with a `fatal error` log record after it, so that errors honor `--json`. Everything else returns errors: a `thiserror` type per module in the library, `anyhow` only in the binary.
- Failing fast at startup is intended. Don't add retry loops (e.g., around the connection to Temporal): the supervisor restarts the process.
- A shutdown request is a `tokio_util::sync::CancellationToken`, where the Go code uses a `context.Context`. A long-lived component is an async function that takes the token, starts shutting down when it is cancelled, and returns the outcome once the shutdown is complete (`temporal::run_worker`). A shutdown request that interrupts the startup (e.g., the connection to Temporal) is not an error. This is best effort: don't add logic or tests for rarer races, such as a request that coincides with another startup failure.
- A shutdown has one deadline, unlike in the Go code: `SHUTDOWN_TIMEOUT` in `src/main.rs`, from the request to the exit. `main` runs every long-lived component inside `shutdown::within_deadline`, which drops a component that is still running at the deadline, and the process then exits with status 1. Keep the deadline below the limit of the runtime environment, and don't add per-component budgets that have to add up.
- A task started with `tokio::spawn` must be stopped and awaited before its owner returns, like a goroutine in the Go code. The exception is the signal listener in `src/main.rs`, which lives as long as the async runtime.

## Configuration

- Flags are defined in `src/cli.rs`, with the derive macros of `clap`, which also generate the help text.
- The configuration file defaults to `config/expo.toml` (ignored by Git). A missing file is fine only when `--config` wasn't passed; an explicit path must exist.
- Decoding is strict: unknown keys are errors. Errors include the file path and the offending line.
- To add a key: add the field to its section's struct in `src/config.rs`, with its default in the `Default` implementation (or as an `Option`, when being unset has a meaning), and add it to the `every_key_is_parsed` and `empty_file_has_default_values` tests there.
- Values aren't validated yet. In the Go code, the package that uses a section sets its defaults and validates it in a `CheckConfig` function, and `main` calls every `CheckConfig` before it initializes logging: see [Porting From Go](#porting-from-go).
- [`docs/config`](./docs/config/README.md) is the user-facing reference of the configuration file, with one page per section. Update it in the same change that adds, removes, or changes a key, its default, or its validation.
- Decode errors print the offending line of the file and its neighbors. Before the file can hold secrets, either keep them out of it (reference environment variables or file paths, e.g. `api_key_file`) or redact those lines.
- TLS means TLS 1.3, for servers and clients alike: no code and no configuration key may allow a lower version. `docs/config` promises this to users. Nothing uses TLS yet.
- A configuration value must never be able to crash the process. If a library panics on some input, reject that input when validating the configuration. The Go code does so for task queues that start with `__temporal_`, on which the Temporal Go SDK panics.

## Logging and Errors

- Output streams are intentional: colored text goes to STDOUT, and JSON (`--json`) goes to STDERR.
- Text logs drop the colors when the `NO_COLOR` environment variable is set. They don't detect whether STDOUT is a terminal.
- Text logs neutralize terminal escape sequences in messages and values (`Visitor` in `src/logging/text.rs`), and JSON logs escape them. Neither bounds the size of a value: truncate untrusted input (e.g., an HTTP header) before logging it.
- Log with the `tracing` macros. `logging::init` installs the only subscriber, and the Temporal SDK logs through it too. The level is info by default, warning with `--quiet`, debug with `--verbose`, and trace with `-vv`, and the two flags exclude each other (the Go code has `--debug` instead). The debug and trace levels apply only to the crates in `VERBOSE_TARGETS`, because those records of the HTTP/2 and gRPC crates are a flood. Text records have the parts of the Go logs (time, level, source, message, fields), with a style of their own (`src/logging/text.rs`).
- Log an error as a value in a field named `error` (a `&dyn Error`), not as text: both log formats then list its causes in `error.sources`. For an `anyhow::Error`, see the fatal error in `src/main.rs`.
- Log a string or a path as a plain value or with `%` (e.g., `%path.display()`), not with `?`: text logs would escape the quotes of its debug form again.

## Temporal

- Workers use Worker Versioning: the deployment name is `expeditor`, the build ID is the binary's version, and the default behavior is auto-upgrade.
- The version of a release build is the one in `Cargo.toml`: a release is a clean checkout of the tag of that version (`1.2.3` or `v1.2.3`). Any other build reports the output of `git describe --tags --always --dirty`. Read it with `expo --version`, not from `Cargo.toml`.
- A versioned worker receives no tasks until its version is set as the deployment's current (or ramping) one. This is a manual step today (`temporal worker deployment set-current-version`).
- `no_version = true` in the configuration runs an unversioned worker, which receives tasks right away. It is meant for local development.
- Workflow code must be deterministic. Changing a workflow that may have open executions requires a versioning strategy, not an in-place edit.

Temporal Rust SDK (`temporalio-*` crates):

- It became generally available in September 2026, later than the training data of most models, and its API differs from the pre-release one. Don't write SDK code from memory: read the crate's source and its `examples/` directory at the version in `Cargo.lock`, under `~/.cargo/registry/src/`, or on docs.rs.
- A worker with no workflows and no activities registered is an error, unlike in Go. `temporal::activities::Placeholder` exists only for that, until there is something real to register.
- The `#[activities]` macro expands to code that uses the `futures` and `tokio` crates, so both must stay direct dependencies.
- The macros of the SDK generate code that some lints reject. Keep activities and workflows in modules of their own (`src/temporal/activities.rs`), whose first lines expect those lints.
- The `vendored-protox` feature of `temporalio-client` compiles the Protobuf files in pure Rust. Without it, the build needs `protoc`.
- `default_versioning_behavior` requires `use_worker_versioning(true)`, otherwise the worker fails to start.
- The future of `Worker::run` and `Worker::run_until` isn't `Send`: await it in the root task, don't pass it to `tokio::spawn`.
- Don't use `Worker::run_until` for now: when the worker's run fails (e.g., its namespace doesn't exist, or is deleted while it runs), that function never returns, so the failure isn't reported and the process hangs. `temporal::stop_on_shutdown` drives `Worker::run` instead. This is [temporalio/sdk-rust#1947](https://github.com/temporalio/sdk-rust/issues/1947): before going back to `run_until` with an SDK that fixes it, check both cases against a dev server.
- `ConnectionOptions::connect_timeout` covers only the TCP and TLS handshakes, not the first call to the server. `temporal::CONNECT_TIMEOUT` bounds the whole attempt.

## Testing

- Unit tests live in a `tests` module at the end of the file that they test.
- Tests don't match the text of error messages. A test of an error calls `unwrap_err`, or matches the variant with `matches!`.
- Black-box tests of the binary live in `tests/expo.rs`: they run `expo` as a child process, in real time, and check how it exits and what it prints. They are how the code that only runs in a process (`main`, the signal handling, `logging::init`) gets tested and counted in the coverage. Run `expo` in a directory without a `config/expo.toml`, and always with a configuration file that names a Temporal address where nothing listens: its default address may be a real server on a developer's machine.
- Use `tokio::time` for sleeping, timeouts, and measuring time, so that tests can run on a paused clock (`#[tokio::test(start_paused = true)]`) without waiting in real time. That clock also jumps ahead while a test waits for real I/O, so such tests need in-memory I/O (e.g., `tokio::io::duplex`), not sockets or a Temporal server.
- None of the tests needs a Temporal server yet. The rules of the Go tests that do are the blueprint for the first Rust ones:
  - They share one dev server, and the fast test run skips them.
  - The server is the `temporal` CLI's. CI installs the latest one with `temporalio/setup-temporal` in the "Rust tests" job, ahead of these tests: the action is pinned, the CLI version isn't.
  - The dev server keeps state between runs, including the pollers of stopped workers. Give each run a unique task queue name, or running a test twice fails.

## Lint and Style

- `rust-toolchain.toml` pins the toolchain, so that a new Rust release can't add lints behind CI's back. Dependabot proposes new versions. In that pull request, raise `rust-version` in `Cargo.toml` to the same minor version, and fix what the new lints report. An older `rust-version` isn't an error, but Clippy then holds back its newer suggestions, and Cargo prefers older releases of dependencies. The nightly version for formatting and coverage is updated by hand, in four places: the commands above, `CONTRIBUTING.md`, the CI workflow, and `.vscode/settings.json`.
- The lints are in `Cargo.toml` (`[lints]`), with their settings in `clippy.toml`. Outside tests, they reject `unwrap`, `expect`, `panic!`, and indexing that can panic. Everywhere, they reject `process::exit`, printing (`println!`, `eprintln!`, `dbg!`), and `unsafe`.
- Suppress a lint with `#[expect(lint, reason = "...")]` on the smallest item that needs it, never with `#[allow]`: an expectation fails when it is no longer needed. To change a lint for the whole crate, edit `Cargo.toml` and say why in a comment.
- Line length is 100 columns, for code and comments alike. rustfmt wraps both, and groups imports: the standard library, other crates, then this crate. Don't hand-format around it.
- Avoid new dependencies unless they clearly earn their place. `.config/deny.toml` allows only permissive licenses: a dependency with another license needs a decision, not just a new line there.
- `Cargo.lock` is committed, and CI builds with `--locked`.

## Porting From Go

While both branches exist, the Go code in the `main` branch is the product and the source of truth for behavior. It still receives changes of its own, so read it there, not from memory: `git show main:<path>`, and `git grep <pattern> main -- cmd pkg internal` (`origin/main` when there is no local `main`). Its own instructions and flows are in `main:AGENTS.md` and `main:docs/startup-and-shutdown.md`. This branch is merged back into `main` when the port is complete.

What is left to port, and its blueprint in `main`:

| Missing in Rust | Go blueprint |
| --- | --- |
| HTTP server | `pkg/http`: the lifecycle, the request timeouts and the grace period of a shutdown (`server.go`), TLS 1.3 and HTTP/2 without TLS (`tls.go`), the health probes `GET /livez` and `GET /readyz/{component}` (`probe.go`), the webhooks `POST /webhook/{provider}`, which truncate what they log of a request (`dispatch.go`), and the OAuth redirects `GET /oauth/{provider}` (`oauth.go`) |
| Tests of the HTTP server | `pkg/http/*_test.go`: they inject TLS configurations and listener failures through their own listener, and test time-based behavior (e.g., the grace period) on an in-memory listener with a fake clock. In Rust, that is in-memory I/O on a paused clock: see [Testing](#testing) |
| Validation of the configuration | `CheckConfig` in `pkg/http/config.go` and `pkg/temporal/config.go`, with the cases of their `TestCheckConfig` |
| Cancellation period for activities, and a timeout for calls to the Temporal server | `StopTimeout` and `RPCTimeout` in `pkg/temporal/worker.go`. Their budget (`TestShutdownBudget`) doesn't carry over: see the deadline rule in [Startup and Shutdown](#startup-and-shutdown) |
| Tests that need a Temporal server | `sharedDevServer` in `pkg/temporal/server_test.go`, and the tests that call it |
| Per-test logger | `internal/loggertest`: it writes to the test's own output, and panics if anything logs after the test has completed. The Go code reaches it through a logger in the `context.Context` (`pkg/logger/context.go`), which isn't the way in Rust: see the rules below |

Rules:

- Port the behavior that the documents and the Go tests describe, not the Go code line by line. Where the Rust code differs on purpose, say so where it does: the shutdown deadline and the placeholder activity above are examples.
- Write idiomatic Rust. Signs of transliterated Go: `Arc<Mutex<_>>` or `.clone()` only to satisfy the borrow checker, empty strings or zeros that mean "unset" instead of `Option` or an `enum`, blocking calls in async code, and a context parameter that only carries a logger.
- The documents of this branch describe unported behavior as planned ("not implemented yet"). When a port changes that behavior, update them in the same change, and remove the marker when the behavior exists.

## Known Temporary Gaps

- The connection to the Temporal server has no TLS and no authentication, so it can't use Temporal Cloud.
- [`docs/setup`](./docs/setup/slack/app.md) describes the target Slack setup, ahead of the code: `expo` doesn't read the `EXPO_SLACK_*` environment variables, and has no OAuth flow at startup yet.
- There is no HTTP server, so `expo` receives no third-party event notifications. The Go one reads them and then drops them: their signatures are not verified, and they are not dispatched.
- Temporal workflows and activities are not defined or implemented, except for the placeholder activity.
