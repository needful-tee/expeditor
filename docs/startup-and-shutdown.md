# Startup and Shutdown

This document describes how the `expo` process starts, what makes it stop, and in which order it shuts its components down. The code is in [`src/main.rs`](../src/main.rs), [`src/shutdown.rs`](../src/shutdown.rs), and [`src/temporal.rs`](../src/temporal.rs).

The process has three long-lived components:

- **Temporal client:** connection to a Temporal server, used by the other components.
- **Temporal worker:** polls a Temporal task queue and runs workflow and activity tasks.
- **HTTP webhook** _(not implemented yet)_**:** receives event notifications from third parties, and dispatches them to the Temporal task queue.

The order of both flows follows one rule: the HTTP webhook runs only while the connection to Temporal is up. It starts after the worker connects, and stops before that connection closes.

## Startup

```mermaid
flowchart TD
    init[Process initializations] -- error --> stderr([Print error & exit])
    init --> dial[Connect to Temporal server]

    dial -- error --> fatal([Log error & exit])
    dial --> worker[Start Temporal worker]

    worker -- error --> fatal
    worker --> webhook["Run HTTP webhook (not implemented yet)"]

    webhook -- error --> stopworker[Stop Temporal worker]
    stopworker --> fatal
    webhook --> running([Running])
```

1. **Initializations before logging:** CLI flags, and the TOML configuration file. Errors go to STDERR as plain text, and the process exits with status 1 (`Error: ...`), or with status 2 for bad flags or stray arguments (with a usage hint).
2. **Logging initialization:** from here on, errors are log records, so they honor the `--quiet`, `--verbose`, and `--json` CLI flags.
3. **Signals:** the first SIGINT or SIGTERM requests a shutdown. Every later step observes that request.
4. **Temporal worker (`temporal::run_worker`):** connects to the Temporal server, starts the worker, and runs it until a shutdown is requested or the worker fails. It doesn't retry: if the server is unreachable, or doesn't answer within `temporal::CONNECT_TIMEOUT`, the process exits with status 1, and its supervisor is expected to restart it.
5. **HTTP webhook** _(not implemented yet)_**:** starts the HTTP server once the worker has connected, and runs it until a shutdown is requested or the server fails.
   - **Listening:** it loads the TLS certificate and private key, if they are configured, and listens on the configured address. If it can't load them or can't listen, the worker is stopped before the process exits.
   - **Temporal health check:** once the server serves requests, it checks the health of the Temporal server. A failed check is logged as a warning, and is not a startup failure.
   - **Liveness:** the liveness endpoint (`GET /livez`) responds with status 503 until a call to the Temporal server has succeeded. So the server isn't live before the health check succeeds.

A shutdown request during startup is normally not an error: a connection attempt in progress is abandoned, the steps after it don't run, and the process exits with status 0. This is best effort: if a step that can't be interrupted fails, the process still exits with status 1.

## What Triggers a Shutdown

| Trigger | Logged cause | Exit status |
| --- | --- | --- |
| SIGINT or SIGTERM | Signal name | 0 |
| Fatal error from Temporal worker (e.g., namespace deleted) | The error and its causes | 1 |
| HTTP webhook failure (e.g., broken listener, unusable TLS certificate) _(not implemented yet)_ | The error and its causes | 1 |

A signal requests a graceful shutdown, which is the flow below. A fatal error means that the worker has already stopped by itself: the process logs the error and exits.

A failure of the HTTP webhook _(not implemented yet)_ means that the server stopped by itself and can't accept connections anymore. In-flight requests still get time to finish, and then the flow below continues: the worker stops, and the process exits.

A lost connection to the Temporal server is not a trigger. Unlike an unreachable server at startup, it doesn't make the process exit: the Temporal client keeps trying to reconnect indefinitely, the worker logs warnings in the meantime, and it resumes polling when the server is reachable again.

Two things cut a graceful shutdown short, and both make the process exit with status 1:

- **The deadline:** a shutdown that isn't complete `SHUTDOWN_TIMEOUT` after its request is abandoned, see [Timeouts](#timeouts).
- **Another signal:** a SIGINT or SIGTERM during a shutdown makes the process exit immediately.

## Shutdown

```mermaid
sequenceDiagram
    participant OS
    participant main as main()
    participant webhook as HTTP webhook<br/>(not implemented yet)
    participant Worker as Temporal worker

    OS->>main: SIGINT or SIGTERM
    Note over main: Request a shutdown,<br/>start the deadline (SHUTDOWN_TIMEOUT)

    par
        main-->>Worker: Shutdown is requested
        Note over Worker: Stop polling for tasks,<br/>wait for in-flight tasks
    and
        main-->>webhook: Shutdown is requested
        Note over webhook: Stop accepting connections,<br/>close idle connections,<br/>wait for in-flight requests
        webhook->>main: Return
    end

    Note over Worker: Close the Temporal connection
    Worker->>main: Return, with the fatal error if there was one

    alt Everything returned before the deadline
        main->>OS: Process exit (status 0, or 1 after a fatal error)
    else The deadline passed first
        Note over main: Abandon what is still running,<br/>log the error
        main->>OS: Process exit (status 1)
    end
```

1. **Temporal worker.** It starts shutting down as soon as the shutdown is requested: it stops polling for tasks, and waits for in-flight tasks to finish. There is no cancellation period for in-flight activities yet: one that is still running at the deadline is abandoned with the worker.
2. **HTTP webhook** _(not implemented yet)_**, at the same time.** It stops accepting connections, and gives in-flight requests time to finish: a signal doesn't cancel them. The worker takes no new tasks in the meantime: whatever in-flight requests still dispatch waits in the task queue for another worker, or for the next run of this one.
3. **Temporal connection last.** In-flight HTTP requests may still need Temporal, so the connection outlives the HTTP webhook: it closes after the webhook has returned and the worker has stopped.
4. **Exit.** The status is 0 unless the worker reported a fatal error, the HTTP webhook failed, or the shutdown was cut short.

## Timeouts

| Constant | Value | What it bounds |
| --- | --- | --- |
| `SHUTDOWN_TIMEOUT` (in `src/main.rs`) | 25s | A graceful shutdown, from its request to the exit of the process |
| `temporal::CONNECT_TIMEOUT` | 10s | Connecting to the Temporal server at startup, from the TCP handshake to its first answer |

Planned for the HTTP webhook _(not implemented yet)_:

| Timeout | Value | What it bounds |
| --- | --- | --- |
| Reading headers | 1s | Reading the headers of a request |
| Reading | 2s | Reading a whole request, headers and body |
| Writing | 3s | From the end of a request's headers until its response is fully written |
| Idle | 60s | Waiting for the next request on a keep-alive connection |

Notes on the shutdown deadline:

- A shutdown has one deadline for all the components together. They shut down at the same time, and none has a time budget of its own.
- A component that is still running at the deadline is abandoned: the process logs the error and exits with status 1, without waiting any longer for in-flight tasks or requests.
- When the Temporal server is unreachable during a shutdown, the worker doesn't stop in time: it keeps retrying its polls. The shutdown then takes the whole `SHUTDOWN_TIMEOUT`, and the process exits with status 1.
- The deadline has to stay below the time that the runtime environment allows between SIGTERM and SIGKILL. Otherwise the environment kills the process in the middle of its shutdown.
  - Kubernetes allows 30 seconds by default.
  - Docker allows only 10 seconds by default: raise it to at least 30 (`--stop-timeout`, or `stop_grace_period` in Compose).
