# AI Agent Instructions for the Expeditor Project

## Overview

Expeditor (`expo`) is a single Go binary that runs a [Temporal](https://temporal.io/) worker next to an HTTP server. [`README.md`](./README.md) describes the product vision; most of it isn't implemented yet: see [Known Temporary Gaps](#known-temporary-gaps).

Human-oriented setup, commands, and style links are in [`CONTRIBUTING.md`](./CONTRIBUTING.md). This file adds what isn't obvious from there or from the code.

Expeditor is being ported from Go to Rust in the `rust` branch, which has only the Rust code. This branch has only the Go code: it is the product, and the reference for the behavior that the port follows, until that branch is merged back.

## Keeping This File Useful

Update this file in the same change that makes one of its statements wrong or stale, or that adds an invariant a newcomer couldn't infer from the code, and trim statements that turn out to be inefficient. Keep it short. Prefer a pointer to the code over a description of it.

## Layout

| Path | Role |
| --- | --- |
| `cmd/expo` | CLI entry point, process startup & shutdown, OS signal trapping |
| `pkg/config` | Parsing of CLI flags and the TOML config file; defaults and validation live in each package's `CheckConfig` |
| `pkg/http` | HTTP server: event webhooks, OAuth redirects, and health probes |
| `pkg/logger` | `slog` setup, customized handlers, and helper functions |
| `pkg/temporal` | Temporal client and worker lifecycle |
| `internal/fakefs` | Test helper: file systems that fail on purpose |

## Commands

- Build: `go build ./cmd/expo`
- Fast tests: `go test -short ./...` (skips tests that need a Temporal dev server)
- Full tests, like CI: `go test -race ./pkg/...`
- Lint and format: `golangci-lint run` **modifies files**, because `.golangci.yml` sets `fix: true` on purpose. Without modifying them (CI, reviews, agents that must not touch the tree): `golangci-lint run --fix=false` and `golangci-lint fmt --diff`.
- Spelling: CI runs [`typos`](https://github.com/crate-ci/typos) on the whole repository, in the same job as the lint and the tests. Its settings are in `_typos.toml`.

## Startup and Shutdown

[`docs/startup-and-shutdown.md`](./docs/startup-and-shutdown.md) describes both flows: the startup order, what triggers a shutdown, the shutdown order, the exit statuses, and the timeouts. Read it before changing `cmd/expo/main.go`, `pkg/http/server.go`, or `pkg/temporal/worker.go`, and update it in the same change.

Rules for code that takes part in these flows:

- Only `cmd/expo` exits the process: with `Error: ...` on STDERR before `logger.InitSlogDefault`, and with `logger.Fatal` after it, so that errors honor `--json`. Everything else returns errors: no `os.Exit`, `logger.Fatal`, or `panic`.
- Failing fast at startup is intended. Don't add retry loops (e.g., around the Temporal dial): the supervisor restarts the process.
- A long-lived component is controlled by a `context.Context`: it starts shutting down when the context is done, and reports the outcome as an error or nil. It either blocks until the shutdown is complete (`http.RunWebhook`), or returns once it runs and has a `Stop` method that waits for the shutdown and returns the outcome (`temporal.StartWorker`, `Worker.Stop`). A shutdown request that interrupts the startup (e.g., the Temporal dial) is not an error. This is best effort: don't add logic or tests for rarer races, such as a request that coincides with another startup failure.
- Anything started in a goroutine must be stopped and waited for before its owner returns.
- A new or changed timeout should keep the expected worst case of a shutdown, in the document's [Timeouts](./docs/startup-and-shutdown.md#timeouts) section, below the limit of the runtime environment. `TestShutdownBudget` (in `pkg/temporal`) checks the worker's side of it. This is a guideline, not a guarantee: don't enforce it with a forced exit, because the runtime environment already kills a process that takes too long.

## Configuration

- Flags are defined in `pkg/config/flags.go`, which returns errors and the usage text: `cmd/expo` prints them and exits.
- `--help` and `-h` are the exception: they aren't defined, so that parsing stops at them with `flag.ErrHelp`, and help wins over whatever follows it.
- The help text is custom, so a new flag needs four things: its long form, its short form, its line in the help text, and its cases in `TestParseFlags` and `TestUsage`.
- The `flag` package can't combine short flags in one argument (`-qj`), so `-qq` and `-vv` are registered as flags of their own. `--quiet` and `--verbose` exclude each other, take no value (`-v=false`), and may be repeated only once: a third `--quiet` would hide `Error` records, and a third `--verbose` is rejected for symmetry.
- The default configuration file path is `config/expo.toml` (which is ignored by Git). A missing file is fine only when `--config` wasn't specified; an explicit path must exist.
- Decoding is strict: unknown keys are errors. Errors include the file path and the offending line.
- To add a key: add the field with a `toml` tag in `pkg/config/file.go`, set its default and validate it in the `CheckConfig` function of the package that uses it (`pkg/http/config.go`, `pkg/temporal/config.go`), and add cases to that package's `TestCheckConfig`. Also add the key to `validTOML` and its expected value in `pkg/config/file_test.go`: `TestCheckConfig` builds the structs directly, so only `TestParseFile` catches a wrong `toml` tag. `main` must call every `CheckConfig` before it initializes logging.
- [`docs/config`](./docs/config/README.md) is the user-facing reference of the configuration file, with one page per section. Update it in the same change that adds, removes, or changes a key, its default, or its validation.
- Decode errors print the offending line of the file and its neighbors. Before the file can hold secrets, either keep them out of it (reference environment variables or file paths, e.g. `api_key_file`) or redact those lines.
- TLS means TLS 1.3, for servers and clients alike: every `tls.Config` sets `MinVersion: tls.VersionTLS13`, and no configuration key may lower it. `docs/config` promises this to users.
- A configuration value must never be able to crash the process. If a library panics on some input (e.g., the Temporal SDK on task queues that start with `__temporal_`), reject that input in `CheckConfig`.

## Logging

- Colored text goes to STDOUT, and JSON (`--json`) goes to STDERR, on purpose. Text has no ANSI sequences when the `NO_COLOR` environment variable is set, or when its output isn't a terminal, so never in tests.
- Text logs neutralize terminal escape sequences in messages and values (`sanitizeAttr` in `pkg/logger`), and JSON logs escape them.
- When recording an error, its attribute must always be the first one in the call: `tint.Err(err)` or `logger.ErrAttr(msg)`. Both use the key `"err"`, and `sloglint` rejects that key and `"error"` anywhere else.
- Levels:
  - `logger.LevelTrace` (no record is logged at it yet): Noisy debug data, off unless `--verbose` is passed twice (`-vv`).
  - `Debug`: Details for diagnosing a problem, off unless `--verbose` is passed.
  - `Info`: Useful(!) status updates that convey more than just "time has passed", off when `--quiet` is passed.
  - `Warn`: Config/data/runtime issues that the user should be aware of (although the app is functioning as expected), off when `--quiet` is passed twice (`-qq`).
  - `Error`: Unexpected app issues, usually bugs (at least in the sense that they should be handled better in order to recover/ignore), and unrecoverable issues that make the process exit (`logger.Fatal`).
- Security & privacy:
  - Text and JSON logs don't bound the size of a value: truncate untrusted input (e.g., an HTTP header) before logging it.
  - If logging URLs, use `url.Redacted()` to prevent credential leakage, or `url.EscapedPath()`, i.e. without the query which isn't redacted.
  - Never log secrets or potentially sensitive input: tokens, signing secrets, OAuth codes, HTTP headers and query parameters that may carry them (e.g., `Authorization`, a webhook's signature), or TLS key material.
- Code under `pkg/`, except `pkg/logger` itself, logs through the logger in its context (`logger.FromContext(ctx)`, or `r.Context()` in an HTTP handler), not through the package-level `slog` functions. This keeps the logs of each test in its own output, and leaves room for per-request attributes.
- Temporal ignores loggers attached to a context. Its client, worker, workflow, and activity loggers all derive from the one passed in `client.Options.Logger`, which `StartWorker` sets to the logger in its context (`logger.FromContext`). `main` attaches `slog.Default` to the root context.

## Temporal

- Workers use Worker Versioning unless `no_version = true`, with auto-upgrade as the default behavior. [`docs/config/temporal.md`](./docs/config/temporal.md) has the deployment name, the build ID (`debug.BuildInfo.Main.Version` in the code), and the manual step that a versioned worker needs before it receives any tasks.
- Workflow code must be deterministic. Changing a workflow that may have open executions requires a versioning strategy, not an in-place edit.

## Testing

- `cmd` and `internal` have no tests, and CI tests only `./pkg/...`. The tests of `pkg` cover the helpers in `internal` by using them.
- To test file system failures that can happen but are hard to reproduce, use a fake file system: `internal/fakefs`. For example, see `TestParseFileStatFailure` in `pkg/config`.
- A test that starts a goroutine must stop it and wait for it in `t.Cleanup`, including on failure paths.
- Tests don't match the text of error messages. They identify an error with `errors.Is` or `errors.AsType` when it has a value or a type to match, and otherwise check only that it isn't nil.
  - One exception: `TestParseFile` checks that the message of a decoding error shows the file path and the offending line.
- A test's logger is `slog.New(logger.NewTextHandler(t.Output(), slog.LevelDebug))`: it writes to the test's own output, and **panics if anything logs after the test has completed**. The `pkg/http` and `pkg/temporal` tests attach it to the context of the component under test (`logger.WithContext`), so that component must stop logging before the test returns.
- The `pkg/http` tests call `server.run` with their own listener (or `newServer`, to check the server's own settings), and tests of time-based behavior run in a `synctest` bubble on the in-memory `pipeListener`, so they don't wait in real time.
- Tests that need a Temporal server call `sharedDevServer(t)` (in `pkg/temporal`). It starts one server for the whole package on first use, skips the test under `-short`, and uses the `temporal` CLI if installed (the SDK downloads it otherwise). CI installs the latest CLI with `temporalio/setup-temporal`: the action is pinned, the CLI version isn't.
- The dev server is shared and keeps state between runs, including the pollers of stopped workers. Give each run a unique task queue name, e.g. `t.Name()` plus `rand.Text()`, or `go test -count=2` fails.

## Lint and Style

- `golangci-lint` handles formatting, import grouping, and line length (130 columns for code, 120 for doc comments). Don't hand-format around it.
- Leave unused parameters unnamed (`func f(*T)`): `revive` reports named ones, and `unused` reports blank ones (`_`). When another parameter needs a name, suppress `unused` with a reason.
- Logging uses only `log/slog`, with attribute functions (e.g., `slog.String("key", val)`), never bare `"key", value` pairs, and with `snake_case` keys.
- Suppressions need a specific rule and a reason: `//gosec:disable G304 // Reason.` or `//nolint:rule // Reason.`
- Doc comments are full sentences that end with a period, and use doc links (`[pkg.Name]`). A link to a package that the file doesn't import needs the full import path.
- Don't check or handle errors that are verifiably impossible to reach.
- Avoid new dependencies unless they clearly earn their place.

## Agent Skills

Before the work that a skill below covers, load it if your agent has it. If it doesn't, say so and continue with the vendor's documentation. A skill is guidance, not proof: when it disagrees with the source of a dependency at the version in `go.mod` (e.g., the Temporal SDK), the source wins.

- Writing, changing, or reviewing Temporal workflows, activities, workers, or clients: Temporal's developer skill (`temporal-developer`).
- Writing, changing, or reviewing Slack app code, such as API calls, Block Kit, or the app's manifest: Slack's developer skills (`slack-api`, `block-kit`, `slack-docs`).

Claude Code gets these skills from the vendors' plugins, which prefix the names (e.g., `temporal:temporal-developer`, `slack:slack-api`). A plugin is enabled in two places: [`.claude/settings.json`](./.claude/settings.json) for local sessions, and the review workflow (`.github/workflows/claude-code-review.yml`) for PR reviews. Other agents (Copilot, Gemini, Antigravity) don't get these skills from this repository yet.

## Known Temporary Gaps

- The connection to the Temporal server has no TLS and no authentication, so it can't use Temporal Cloud.
- [`docs/setup`](./docs/setup/slack/app.md) describes the target Slack setup, ahead of the code: `expo` doesn't read the `EXPO_SLACK_*` environment variables, and has no OAuth flow at startup yet.
- Incoming third-party event notifications are read and then dropped: their signatures are not verified, and they are not dispatched.
- Temporal workflows and activities are not defined or implemented.
- `pkg/logger` works around two issues that the next release of `tint` fixes (the first one with its pull requests 126 and 127). After upgrading to it, follow the comments that start with `"After the next release of [tint]"` in `handler.go` and `handler_test.go`.
