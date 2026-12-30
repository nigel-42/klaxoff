Superseded by [docs/planning/adapterKinds.md](adapterKinds.md). The adapter design in this historical note is no longer the implemented design.

# HTTP influent adapter

This document records decisions agreed so far for step 4, the HTTP influent adapter (issue #7). Agreed decisions are listed first. Open questions are listed separately. Nothing here should be read as a decision beyond what has been agreed.

The owner uses **influent** for inputs and **effluent** for outputs. Those terms are used below.

## Agreed decisions

### Scope of this step

Step 4 is planning the HTTP influent adapter, including API key authentication for sources. This is the first input and validates the influent plugin interface.

This step, and the matching implementation in #8, also record how compiled-in adapters are loaded, supervised, and configured. Influent plugin config handling was left open in the project skeleton and is decided here.

User resolved and ack message types, and their architecture, stay TBD and are covered in #19. TLS for the HTTP adapter is left to a reverse proxy for v1.

### Single binary and drop-in adapters

Klaxoff is a single Go executable. Enabled adapters run as in-process goroutines managed by core. There are no separate OS subprocesses, and no distributed IPC or gRPC plugin architecture.

Each adapter lives in its own file under `internal/influent/` or `internal/effluent/` and self-registers into the compiled registry via `init()`. Adding an adapter file does not require editing core.

Adapters still run only when listed in `influent_plugins` or `effluent_plugins`.

Launch fails when an enabled influent plugin is unknown or unavailable. That restores the hard launch failure from #47, switching back from `registry.Available` to `registry.Enable`. Remove the unused `influent.Registry.Available()` helper. Launch fails when an enabled effluent plugin is unknown, matching influent.

### Core supervision and healthchecks

Startup, config, and bind errors fail launch before the run loop starts.

Once running, core wraps each adapter's `Start` in a supervisor loop with panic recovery and backoff. A runtime failure in one adapter restarts that adapter. It does not take down the whole binary.

The `Adapter` interface gains `Prepare` and `Health(ctx) error`. `Prepare` runs before the run loop so startup, config, and bind errors fail launch. Core polls `Health` every `supervision_health_poll_interval` and cancels and restarts an adapter after `supervision_health_failure_threshold` consecutive healthcheck failures.

Supervision values are core launch-only settings. They are not stored in SQLite. They use the existing precedence: defaults, then the config file, then environment variables, then flags. Duration values use Go duration strings such as `1s` and `200ms`. Zero or negative values fail launch.

| Setting | Default | Config file field | Environment variable | Launch flag |
| --- | --- | --- | --- | --- |
| Health poll interval | 1s | supervision_health_poll_interval | KLAXOFF_SUPERVISION_HEALTH_POLL_INTERVAL | --supervision-health-poll-interval |
| Consecutive healthcheck failures before restart | 3 | supervision_health_failure_threshold | KLAXOFF_SUPERVISION_HEALTH_FAILURE_THRESHOLD | --supervision-health-failure-threshold |
| Initial restart backoff | 200ms | supervision_restart_backoff_initial | KLAXOFF_SUPERVISION_RESTART_BACKOFF_INITIAL | --supervision-restart-backoff-initial |
| Max restart backoff | 5s | supervision_restart_backoff_max | KLAXOFF_SUPERVISION_RESTART_BACKOFF_MAX | --supervision-restart-backoff-max |
| Consecutive adapter failures before dead | 10 | supervision_dead_after_failures | KLAXOFF_SUPERVISION_DEAD_AFTER_FAILURES | --supervision-dead-after-failures |

A failed run is a `Start` return or panic, a restart caused by healthchecks, or a failed `Prepare` on a restart attempt. After `supervision_dead_after_failures` consecutive failed runs, the adapter is declared dead and is not restarted. The rest of Klaxoff keeps running. Initial launch `Prepare` failures still fail launch.

A successful healthcheck resets the consecutive-failure count and resets backoff to `supervision_restart_backoff_initial`.

`Supervisor.Restart` clears the failure counter and backoff, clears the dead state, and starts the adapter again, including a dead one. Restarting an adapter that is currently running stops it and starts it again. There is no UI or HTTP admin endpoint for this yet.

Core writes adapter failures and dead states through the normal notice path. The source is `klaxoffCore`, the subject is `influent/<adapterName>` or `effluent/<adapterName>`, and the topic is `klaxoffCore.influent.<adapterName>` or `klaxoffCore.effluent.<adapterName>`. A failure is `warning`. Dead is `critical`. Recovery writes `klaxoff.resolve` for that same source and subject. Effluent adapters are supervised like influent adapters. Effluent adapter failures go to `klaxoffCore.effluent.<adapterName>`. Failure to write an internal notice is logged and supervision continues. If an internal `klaxoffCore` topic has no matching route, just write to slog.

### Opaque adapter config

Core stays completely blind to adapter config schemas. Each adapter owns its own config parsing, defaults, and validation.

Each adapter has two opaque config keys:

- `influent_config.<name>` is static launch-only config, such as network or bind settings like `listen`. It is read on every launch and never written to SQLite. It is supported via YAML (`influent_config`), environment (`KLAXOFF_INFLUENT_CONFIG_<UPPER_NAME>`), and flag (`--influent-config <name>=...`).
- `influent_setup.<name>` is runtime or mutable config setup. It is used only to seed an empty SQLite row on first launch, the same pattern as core's `setup_*` values. It is supported via YAML (`influent_setup`), environment (`KLAXOFF_INFLUENT_SETUP_<UPPER_NAME>`), and flag (`--influent-setup <name>=...`).

YAML `influent_config` and `influent_setup` values are nested maps. Core converts each adapter subtree to JSON bytes and does not parse the adapter schema. Environment and flag values accept JSON or `@/path`. The `@/path` form reads that file, and the file contents must be valid JSON. A flag value is `<name>=<json|@file>`. `<UPPER_NAME>` is the plugin name in uppercase, with hyphens replaced by underscores.

For any enabled plugin `<name>`, core automatically derives the scoped prefix `KLAXOFF_INFLUENT_<UPPER_NAME>_` or `KLAXOFF_EFFLUENT_<UPPER_NAME>_` and passes a scoped lookup function to the adapter. Core does not name adapter-specific environment variables.

Effluent config reuses this influent pattern. `effluent_config.<name>` is static launch-only config. `effluent_setup.<name>` seeds `effluent_adapter_config` only when that adapter has no stored row. See [docs/planning/slogEffluent.md](slogEffluent.md).

### Runtime adapter config storage

Mutable runtime adapter config stays as versioned JSON blobs in SQLite, owned and validated by each adapter. Storage exposes the save method. The core passes the new blob to the plugin for validation before calling that save method. Storage does not call the plugin.

Influent adapters use `ValidateConfig` to validate proposed source config, and can fill defaults, on save. If validation fails or required fields are missing, the save writes nothing, leaving the stored config unchanged, returns an error to the caller, and routes that error to `klaxoffCore.sourceUpdateFailure` at warning severity with a subject matching the adapter and source name. Core writes the config only when validation passes.

The tables `influent_channels` and `effluent_channels` are renamed to `influent_adapter_config` and `effluent_adapter_config`. The new names are clearer, and the rename is easy before v1.

### HTTP influent adapter

The first influent adapter is named `http`. It serves plain HTTP on a configurable `listen` address. The default is `:8080`. TLS is left to a reverse proxy for v1.

Endpoints:

- `POST /v1/notices` accepts a strict `core.Notice` JSON body.
- `GET /healthz` is unauthenticated and returns `{"status":"ok"}`.

The notice JSON is strict. Required fields are `id`, `source`, `type`, `subject`, and `time`. A `klaxoff.notify` also requires `topic` and `severity`. Optional fields are `severitydecrease`, `title`, and `body`. `title` and `body` may be sent at the top level or under `data`. The HTTP influent adapter removes support for extra, both at the top level and inside data, so extra is rejected like any other unknown field. `received_at` is set by Klaxoff and is not sent by the source. The only severity-decrease field name is `severitydecrease`. The HTTP adapter accepts only `severitydecrease`, not `severity_decrease`. See [docs/planning/slogEffluent.md](slogEffluent.md).

The request body size limit is 1 MiB.

Responses:

- `202 Accepted` with body `{"status":"accepted"}`, only after `sink.Submit` returns nil, meaning the durable save has committed.
- `400 Bad Request` on bad JSON or `core.IsInvalid`.
- `401 Unauthorized` on a missing or invalid API key.
- `403 Forbidden` on a source mismatch.
- `503 Service Unavailable` on `core.IsTemporary`. That failure is retryable.

### API keys

Sources authenticate with `Authorization: Bearer <key>`.

Keys are stored in `influent_adapter_config` as individually salted SHA-256 hashes. Each key has a random salt. Comparison is constant-time. Each key entry is bound to one or more allowed `source` values.

The HTTP adapter package has a Go method that generates a high-entropy random API key and its salted hash entry.

Adapter CLI commands live in the adapter and register through a generic facility. Core only dispatches. Invocation is `klaxoff <influent|effluent> <adapter> <command>`. Keygen is `klaxoff influent http keygen --source <source>`. `--source` is repeatable. The command prints the generated key and the salted hash entry. Adapter CLI commands work even if the adapter is not enabled and do not need the database.

`influent_setup.http` accepts either plaintext keys or pre-hashed entries. When a plaintext key is given, the adapter immediately salts and hashes it before writing to SQLite, so SQLite never stores plaintext.

## Implementation steps for #8

Each step is one commit and one sub-issue.

- 8.1 Rename adapter config tables: rename `influent_channels` / `effluent_channels` to `influent_adapter_config` / `effluent_adapter_config` in schema v1 and storage methods, with tests.
- 8.2 Opaque adapter config and scoped env: add `influent_config` and `influent_setup` opaque JSON maps to core config (YAML, env, flags) plus automatic `KLAXOFF_INFLUENT_<UPPER_NAME>_` scoped env lookup passed to adapters, keeping core blind to adapter schemas.
- 8.3 Drop-in registry, supervision, healthchecks, and #47: support `init()` self-registration in `CompiledRegistry()`, add `Health(ctx) error` to `Adapter`, add core supervision (fail fast on startup/config errors, panic recovery and backoff restart on runtime failures, periodic healthcheck restarts), and restore hard launch failure for unknown enabled influent plugins (#47).
- 8.4 API keys, salted hashes, seeding, and CLI keygen: implement the HTTP adapter's runtime config blob (source-bound keys as individually salted SHA-256 hashes with constant-time compare, `influent_setup.http` seeding accepting plaintext or pre-hashed entries without storing plaintext in SQLite), the Go keygen method, and the CLI keygen command.
- 8.5 HTTP adapter and end-to-end tests: add `internal/influent/http.go` (`POST /v1/notices` with strict `core.Notice` JSON, 1 MiB limit, `202`/`400`/`401`/`403`/`503`, `GET /healthz`, configurable `listen` defaulting to `:8080`, graceful shutdown) and end-to-end tests.

Later #8 follow-up commits recorded configurable supervision, dead adapters, core failure topics, healthy backoff reset, and moving keygen into the adapter CLI facility. Those behaviors are recorded above.

## Open questions

These items are still undecided, or are left for later.

- User resolved and ack message types, and their architecture, are TBD and covered in #19.
- Full table schemas will be handled later.
