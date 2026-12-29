# Expeditor Configuration Reference

## `[temporal]` Section

This section configures the connection to the [Temporal](https://temporal.io/) server, and the Temporal worker that runs Expeditor's workflows.

It is entirely optional. By default, Expeditor connects to a Temporal server on the same host.

`address` - network address of the Temporal server

- Optional
- Default: `"localhost:7233"`
- If the server is unreachable when the process starts, the process logs the error and exits with status `1`, without retrying
- If the connection is lost later during runtime, the process doesn't exit: the Temporal client keeps trying to reconnect indefinitely, and the worker resumes when the server is reachable again

`namespace` - [Temporal namespace](https://docs.temporal.io/namespaces) to work in

- Optional
- Default: `"default"`

`task_queue` - [Temporal task queue](https://docs.temporal.io/task-queue) for the worker to poll

- Optional
- Default: `"expeditor"`
- Names that start with `__temporal_` are reserved by Temporal, and rejected _(not implemented yet: they are accepted)_

`no_version` (boolean) - run the worker without [Worker Versioning](https://docs.temporal.io/worker-versioning)

- Optional
- Default: `false`
- Options:
  - `false` = the worker is versioned
    - Deployment name: `expeditor`
    - Build ID: the version of the Expeditor binary (see `expo --version`)
  - `true` = the worker is unversioned, and receives tasks right away
    - Meant for local development

> [!NOTE]
> A versioned worker receives no tasks until its version is set as the version of its deployment.
> This is a manual step, with the Temporal CLI or UI.
>
> Either make it the current version, which receives all the tasks:
>
> ```shell
> temporal worker deployment set-current-version \
>     --deployment-name expeditor --build-id <version>
> ```
>
> Or make it the ramping version, which receives only a percentage of them:
>
> ```shell
> temporal worker deployment set-ramping-version \
>     --deployment-name expeditor --build-id <version> --percentage <0-100>
> ```
