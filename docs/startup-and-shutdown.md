# Startup and Shutdown

This document describes how the `expo` process starts, what makes it stop, and in which order it shuts its components down. The code is in [`cmd/expo/main.go`](../cmd/expo/main.go), [`pkg/temporal/worker.go`](../pkg/temporal/worker.go), and [`pkg/http/server.go`](../pkg/http/server.go).

The process has three long-lived components:

- **Temporal client:** connection to a Temporal server, used by the other components.
- **Temporal worker:** polls a Temporal task queue and runs workflow and activity tasks.
- **HTTP webhook:** receives event notifications from third parties, verifies their signatures, and dispatches them to the Temporal task queue _(the dispatching isn't implemented yet)_.

The order of both flows follows one rule: the HTTP webhook runs only while the connection to Temporal is up. It starts after the worker connects, and stops before that connection closes.

## Component Contract

`main` controls the Temporal worker and the HTTP webhook in the same way. Each one receives a `context.Context`, starts shutting down when that context is done, and reports the outcome as an error or nil.

A component takes one of two forms:

- It blocks until its shutdown is complete (`http.RunWebhook`).
- It returns once it runs, and has a `Stop` method that waits for the shutdown and returns the outcome (`temporal.StartWorker`, `Worker.Stop`).

## Startup

```mermaid
flowchart TD
    init[Process initializations] -- error --> stderr([Print error & exit])
    init --> dial[Connect to Temporal server]

    dial -- error --> fatal([Log error & exit])
    dial --> worker[Start Temporal worker]

    worker -- error --> fatal
    worker --> webhook[Run HTTP webhook]

    webhook -- error --> stopworker[Stop Temporal worker]
    stopworker --> fatal
    webhook --> running([Running])
```

1. **Initializations before logging:** Go build info, CLI flags, and the [TOML configuration file](./config/README.md). The secrets in [environment variables](./config/env-vars.md) are read even earlier, when the program loads and before `main` runs, and they aren't validated yet. Errors go to STDERR as plain text (`Error: ...`), and the process exits with status 1, or with status 2 for bad flags or stray arguments.
2. **Logging initialization:** from here on, errors are log records, so they honor the `--quiet`, `--verbose`, and `--json` CLI flags, as well as the `NO_COLOR` environment variable.
3. **Signals:** the first SIGINT or SIGTERM cancels the root context. Every later step observes that context.
4. **Temporal worker (`temporal.StartWorker`):** connects to the Temporal server, starts the worker, and returns. It doesn't retry: if the server is unreachable, the process exits with status 1, and its supervisor is expected to restart it.
5. **HTTP webhook (`http.RunWebhook`):** starts the HTTP server, and blocks until a shutdown is requested or the server fails.
   - **Listening:** it loads the TLS certificate and private key, if they are configured, and listens on the configured address. If it can't load them or can't listen, the worker is stopped before the process exits.
   - **Temporal health check:** once the server serves requests, it checks the health of the Temporal server, which takes up to `temporal.RPCTimeout`. A failed check is logged as a warning, and is not a startup failure.
   - **Liveness:** the liveness endpoint (`GET /livez`) responds with status 503 until a call to the Temporal server has succeeded. So the server isn't live before the health check succeeds.
   - **Server failures during the check:** until the check returns, a failure of the server itself goes unnoticed: it is reported right after the check.

A shutdown request during startup is normally not an error: a connection attempt in progress is abandoned, the steps after it see a canceled context and return right away, and the process exits with status 0. This is best effort. The Temporal SDK ignores the context while the worker starts, so that step runs to its end, and if it fails, the process still exits with status 1.

## What Triggers a Shutdown

| Trigger | Logged cause | Exit status |
| --- | --- | --- |
| SIGINT or SIGTERM | Signal name | 0 |
| Fatal error from Temporal worker (e.g., namespace deleted) | Error string | 1 |
| HTTP webhook failure (e.g., broken listener, unusable TLS certificate) | None, the error is logged | 1 |

The first two triggers cancel the root context right away, so the shutdown flow below is the same for both. A fatal error also makes the worker stop by itself.

A failure of the HTTP webhook means that the server stopped by itself and can't accept connections anymore. `http.RunWebhook` shuts down the server as in the flow below, so in-flight requests still get their grace period, and returns the error. Only then does `main` cancel the root context, and the flow continues from there: the worker stops, and the process exits.

A lost connection to the Temporal server is not a trigger. Unlike an unreachable server at startup, it doesn't make the process exit: the Temporal client keeps trying to reconnect indefinitely, the worker logs warnings in the meantime, and it resumes polling when the server is reachable again. The HTTP webhook keeps running throughout.

Once the root context is done, for any of these reasons, SIGINT and SIGTERM get their default behavior back: a signal during a shutdown kills the process immediately.

## Shutdown

```mermaid
sequenceDiagram
    participant OS
    participant main as main()
    participant webhook as HTTP webhook
    participant Worker as Temporal worker

    OS->>main: SIGINT or SIGTERM
    Note over main: Cancel the root context

    par
        main-->>Worker: Root context is done
        Note over Worker: Stop polling for tasks,<br/>notify the server (RPCTimeout),<br/>wait for in-flight tasks (StopTimeout),<br/>cancel activity contexts,<br/>notify the server again (RPCTimeout)
    and
        main-->>webhook: Root context is done
        Note over webhook: Stop accepting connections,<br/>close idle connections

        alt All in-flight requests finish within ShutdownTimeout
            webhook->>main: Return
        else ShutdownTimeout elapses before all requests finish
            Note over webhook: Cancel the contexts of in-flight requests,<br/>close their connections, log a warning
            webhook->>main: Return
        end
    end

    main->>Worker: Stop
    Note over Worker: Finish stopping,<br/>close the Temporal connection
    Worker->>main: Fatal error, if there was one
    main->>OS: Process exit
```

1. **HTTP webhook and Temporal worker together.** Both start shutting down as soon as the root context is done.
   - **HTTP webhook:** it stops accepting connections, and gives in-flight requests a grace period to finish. Request contexts are detached from the root context (`context.WithoutCancel`): a signal doesn't cancel them, only the end of the grace period does.
   - **Temporal worker:** it watches the context that `temporal.StartWorker` received. It stops polling for tasks, and gives in-flight tasks time to finish. It takes no new tasks during the HTTP grace period: whatever in-flight requests still dispatch waits in the task queue for another worker, or for the next run of this one.
2. **Temporal connection last.** In-flight HTTP requests may still need Temporal, so the connection outlives the HTTP webhook: `Worker.Stop` closes it after the webhook has returned and the worker has stopped.
3. **Exit.** The status is 0 unless the worker reported a fatal error or the HTTP webhook failed. Requests or tasks that were aborted because they ran out of time don't change the exit status.

## Timeouts

| Constant | Value | What it bounds |
| --- | --- | --- |
| `http.ReadHeaderTimeout` | 1s | Reading the headers of a request |
| `http.ReadTimeout` | 2s | Reading a whole request, headers and body |
| `http.WriteTimeout` | 3s | From the end of a request's headers until its response is fully written |
| `http.IdleTimeout` | 60s | Waiting for the next request on a keep-alive connection |
| `http.ShutdownTimeout` | 5s | The grace period of in-flight HTTP requests during a shutdown |
| `temporal.RPCTimeout` | 9s | A call to the Temporal server, including its retries,<br>except long polls (Temporal SDK default = 10s) |
| `temporal.StopTimeout` | 5s | Waiting for in-flight Temporal tasks during a shutdown, before they are canceled |

Notes on the last three:

- The HTTP webhook and the Temporal worker shut down at the same time, so a shutdown takes as long as the slower of the two, not their sum.
- The Temporal SDK notifies the server that the worker is shutting down: once before it stops its internal workers, and once more after that if the server supports worker commands. Each call takes up to `RPCTimeout` when the server is slow or unreachable.
- In between, the SDK applies `StopTimeout` separately to each of its internal workers (workflow, local activity, and activity), one after the other.
  - One whose tasks outlast it takes that long. So does one that still waits for the server to answer its poll (workflow and activity only).
- The expected worst case of a shutdown counts both notifications, and two of the three internal workers: workflow and activity.
  - When the server doesn't answer during a shutdown, both notifications take their whole `RPCTimeout`. The workflow and activity workers then also wait their whole `StopTimeout` for the server to answer their polls, even when they are idle.
  - Local activities in this worker are rare and fast, as a design principle, so the local activity worker isn't counted.
  - Resulting calculation: `max(ShutdownTimeout, 2*RPCTimeout + 2*StopTimeout) = max(5s, 2*9s + 2*5s) = 28s`.
- This is a guideline, not a guarantee: Expeditor doesn't force an exit when a shutdown takes longer, e.g. 33s when a local activity uses up its timeout too.
- The expected worst case should stay below the time that the runtime environment allows between SIGTERM and SIGKILL. Otherwise the environment kills the process in the middle of its shutdown.
  - Kubernetes allows 30 seconds by default.
  - Docker allows only 10 seconds by default: raise it to at least 30 (`--stop-timeout`, or `stop_grace_period` in Compose).
