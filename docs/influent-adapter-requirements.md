# Influent adapter requirements

This document is the standing requirements list for Klaxoff influent adapters. It includes only decisions already agreed. It does not invent future requirements.

The owner uses **influent** for inputs and **effluent** for outputs. Those terms are used below.

Architecture decisions are also recorded in [docs/design.md](design.md). Planning notes for the HTTP adapter, incidents and correlation, and acknowledgements are in [docs/planning/httpInfluent.md](planning/httpInfluent.md), [docs/planning/incidentsAndCorrelation.md](planning/incidentsAndCorrelation.md), and [docs/planning/acks.md](planning/acks.md).

## Binary and loading

Klaxoff is a single Go executable. Enabled adapters run as in-process goroutines managed by core. There are no separate OS subprocesses, and no distributed IPC or gRPC plugin architecture.

Each influent adapter lives in its own file under `internal/influent/` and self-registers into the compiled registry via `init()`. Adding an adapter file does not require editing core.

Adapters run only when listed in `influent_plugins`. Launch fails when an enabled influent plugin is unknown or unavailable.

## Adapter lifecycle

Both `influent.Adapter` and `effluent.Adapter` share the same lifecycle methods:

- `Name() string`
- `Prepare(ctx context.Context, opts Options) error`
- `Start(ctx context.Context) error`
- `Health(ctx context.Context) error`
- `ValidateConfig(raw json.RawMessage) (json.RawMessage, error)`

`Prepare` runs before the run loop. Startup, config, and bind errors fail launch. `Start(ctx context.Context) error` runs until `ctx` is cancelled. `Health(ctx context.Context) error` reports whether a running adapter is still healthy.

`influent.Sink` lives in `influent.Options`, matching `effluent.Options` holding `ReceiptSink`, so `Start(ctx context.Context) error` has the same signature on both sides. `influent.Options` also holds the config and setup blobs, a scoped environment lookup, storage, a `SourcePublisher`, an `ActionSink`, and an `AckSourcePublisher`.

`influent.Adapter` remains the source-only interface. An optional `influent.UserActionAdapter` interface declares user-action support:

```go
FormatAction(ctx context.Context, req ActionFormatRequest) (string, error)
```

An influent adapter can be source-only, user-action-only, or dual (publishing both `sources` and `ackSources`).

`ValidateConfig` validates raw adapter config JSON, applies adapter-specific defaults, and returns normalized JSON or an error so core only persists valid config. This replaces any earlier `SaveTargetConfig` naming.

The adapter receives messages in its own way, translates them into the internal format, and calls `opts.Sink.Submit(ctx, notice)`.

A nil error from `Submit` means the durable save has committed and it is safe to acknowledge. Distinct error types tell the adapter whether to reject the message as invalid, or ask for a retry because the failure is temporary.

The adapter acknowledges only after `Submit` returns without error.

## Source publishing

`influent.Options` includes a `SourcePublisher` interface with:

```go
PublishSources(ctx context.Context, sources []string) error
```

Core binds the adapter's own name when constructing `Options`. Core owns the single transactional write replacing that adapter's published source list. If the write fails, core emits `klaxoffCore.sourceUpdateFailure` at warning severity and returns the error.

Adapters can invoke `PublishSources` during `Prepare`, on config reload, or on their own at any time while running, for example when a future UI or CLI updates sources.

Published influent sources are stored in the `sources` table. The schema stays at version 1.

An influent adapter can also publish a new target list on its own. Both influent and effluent adapters can trigger a target list publish on their own. See [docs/planning/slogEffluent.md](planning/slogEffluent.md).

## Ack source publishing

`influent.Options` includes an `AckSourcePublisher` interface with:

```go
PublishAckSources(ctx context.Context, ackSources []string) error
```

Core binds the adapter's own name when constructing `Options`. `ack_sources` is stored in its own table, separate from notice `sources`. The schema stays at version 1. Core owns the single transactional write replacing that adapter's published `ackSources`. If `PublishAckSources` fails, core emits `klaxoffCore.ackSourceUpdateFailure` at warning severity and returns the error.

Adapters can invoke `PublishAckSources` during `Prepare`, on config reload, or on their own at any time while running.

## User-action submission

`influent.Options` includes an `ActionSink`. The adapter submits `UserAction{Kind: "ack" | "resolve", Token: string, Actor: string}`. Users authenticate acks and resolves with tokens. Submitting an ack or resolve for an invalid or expired token, or for an already-closed case, returns distinct typed errors (`ErrInvalidActionToken`, `ErrCaseAlreadyClosed`, or matching naming convention) so the adapter can report the exact reason to the user.

## Required message types

The required message types from influent adapters are:

- `klaxoff.notify`: a normal alert or reminder
- `klaxoff.resolve`: a source resolve

Resolve is its own message type. There is no resolved flag.

User ack (`klaxoff.ack`) and user resolve (`klaxoff.userresolve`) are not required influent adapter message types. They are submitted as user actions through `ActionSink`, not as `klaxoff.notify` or `klaxoff.resolve` notices. See [docs/planning/acks.md](planning/acks.md).

## Notice fields and validation

A notice has type `klaxoff.notify`, or `klaxoff.resolve` for a source resolve.

Required fields:

- `id`: unique message ID, for diagnostics and logs
- `source`: who sent it, and part of the correlation match
- `type`: `klaxoff.notify` or `klaxoff.resolve`
- `subject`: the correlation key
- `time`: when the source says it happened

A `klaxoff.notify` also requires `topic` and `severity`.

Optional fields:

- `severitydecrease`: boolean, defaults to false. This is the only field name.
- `title` and `body`

The notice no longer has an extra field for undeclared fields. Extra is rejected like any other unknown field. Klaxoff is a message routing and scheduling system, not for control signals. Someone who wants to carry something else can put JSON in the body. Extra can be added later if it is needed.

`received_at` is set by Klaxoff when the message arrives and is not sent by the source.

A notify whose severity is not one of `info`, `warning`, `error`, or `critical` is invalid.

## Correlation

The influent source chooses the correlation key, stored as `subject`. It is a plain, stable string, not a hash of the title or body. Example: `hypervisor1/disk6/low-space`.

Matching uses source plus subject, so different sources cannot collide.

The cases table holds one open case per source and subject. Lookup of an open case uses source and subject. Repeats are normal, so sources should send a subject.

The correlation key only identifies the case. Routing does not depend on it.

## Severity

Severity is a fixed ordered set owned by core, from lowest to highest: `info`, `warning`, `error`, `critical`. A notify whose severity is not one of these is invalid.

## severitydecrease

`severitydecrease` is a boolean the influent source sets on `klaxoff.notify`. It defaults to false. The only field name is `severitydecrease`. `severitydecrease` stays an input-only flag and is not delivered.

An unflagged repeat can only raise a case. A lower or equal unflagged repeat is ignored for case changes. The reason is that a source may report more than one severity for the same subject, for example `info` for under 25% disk and `critical` for under 5%, and messages can arrive out of order.

A source that knows an open case has improved sets `severitydecrease`. A flagged notify lowers the case only when its severity is actually lower than the case's current severity. If no case is open, the notify opens one at its own severity.

The notify `time` is not used to decide severity changes.

Adapters that care about improvement, such as system-status adapters, are responsible for setting this flag. A system-status adapter that reports a recovered or improved condition on an open case must set `severitydecrease` if it wants Klaxoff to lower that case. Without the flag, a lower or equal repeat does not change the case.

When an open case exists and the incoming notify's severity is less than or equal to the current case severity and `severitydecrease` is not set, processing stops there. It does not go on to the routing-rule or one-time decision. The repeat still writes only the input log.

When severity changes, the case's start timestamp stays the same. The case is placed on the new severity's schedule by the time elapsed since that start. Every pending scheduled message for that case is deleted, and the new severity's schedule is started. There is no grace window that keeps imminent scheduled messages.

The HTTP adapter accepts only `severitydecrease`, not `severity_decrease`. Repeat severity-change handling, including the early exit above, is implemented.

## Resolve

`klaxoff.resolve` says the condition has cleared. It closes the open case with the same source and subject, and clears that case's pending messages, including scheduled messages and outbox entries. A resolve with no matching open case is recorded and ignored. If a resolve arrives after its topic config is gone, log and ignore it. The case should already have been removed.

System status needs clearing from the source. A source resolve is how that happens.

Source `klaxoff.resolve` and user resolve (`klaxoff.userresolve`) funnel into the same internal `closeCase` path. Source resolve is authenticated by the source's credentials and identifies the case by `(source, subject)`. User resolve is authenticated by the action token and identifies the case from the token.

## One-time notices

A routing rule is a topic + severity combination. One-time versus case is decided by Klaxoff from the routing rule. Incoming notices carry no one-time flag. One-time remains a setting on the routing rule. A one-time route declares that flag and defines its targets on level 0. Do not require or consult the repeat intervals on targets for one-time flagged schedules. If a notify's topic and severity has no configuration, log the missing config and write a message to `klaxoffCore.missingTopic`. Do not open a case. Drop the message. This replaces the earlier decision that an unconfigured topic and severity defaults to a case. If an open case receives a higher severity whose config is missing, drop that notify, report `klaxoffCore.missingTopic`, and leave the open case on its current severity.

A one-time notice is not written to the cases table. It still gets the input log entry and a scheduled message for each target on level 0. One-time routes use the same SQL data structure as repeat messages.

If a case is already open and the matching routing rule for the incoming notify is one-time, the open case is closed, including its pending scheduled messages and outbox entries. The routing rule decides this. The one-time notice is still written to the input log and scheduled once. Core already looks up the open case by source and subject, and should reuse that result instead of adding another lookup for one-time routes.

This one-time close happens only when processing continues past the early exit described in [severitydecrease](#severitydecrease). Closing an open case because of a one-time routing rule sends the resolution notice to opted-in targets.

## Adapter config

Core stays completely blind to adapter config schemas. Each adapter owns its own config parsing, defaults, and validation.

- `influent_config.<name>` is static launch-only config, such as `listen`. It is read on every launch and never written to SQLite. It is supported via YAML (`influent_config`), environment (`KLAXOFF_INFLUENT_CONFIG_<UPPER_NAME>`), and flag (`--influent-config <name>=...`).
- `influent_setup.<name>` is runtime or mutable config setup. It is used only to seed an empty SQLite row on first launch. It is supported via YAML (`influent_setup`), environment (`KLAXOFF_INFLUENT_SETUP_<UPPER_NAME>`), and flag (`--influent-setup <name>=...`).

YAML values are nested maps that core converts to JSON bytes. Environment and flag values accept JSON or `@/path`. The `@/path` form reads that file, and the file contents must be valid JSON. A flag value is `<name>=<json|@file>`.

For any enabled plugin `<name>`, core derives the scoped prefix `KLAXOFF_INFLUENT_<UPPER_NAME>_` and passes a scoped lookup function to the adapter. Core does not name adapter-specific environment variables.

Mutable runtime adapter config stays as versioned JSON blobs in `influent_adapter_config`, owned and validated by each adapter.

`ValidateConfig` validates proposed source config, and can fill defaults, on save. If validation fails or required fields are missing, the save writes nothing, leaving the stored config unchanged, returns an error to the caller, and routes that error to `klaxoffCore.sourceUpdateFailure` at warning severity with a subject matching the adapter and source name. Core writes the config only when validation passes.

## Supervision

Use a single shared `Supervisor` codebase, working against a common runnable and health-checked adapter interface, for both influent and effluent adapters. Once running, core wraps each adapter's `Start` in a supervisor loop with panic recovery and backoff. A runtime failure in one adapter restarts that adapter. It does not take down the whole binary.

Core polls `Health(ctx)` every `supervision_health_poll_interval` and cancels and restarts an adapter after `supervision_health_failure_threshold` consecutive healthcheck failures.

Supervision values are core launch-only settings and are not stored in SQLite:

| Setting | Default |
| --- | --- |
| `supervision_health_poll_interval` | 1s |
| `supervision_health_failure_threshold` | 3 |
| `supervision_restart_backoff_initial` | 200ms |
| `supervision_restart_backoff_max` | 5s |
| `supervision_dead_after_failures` | 10 |

Zero or negative values fail launch.

A failed run is a `Start` return or panic, a restart caused by healthchecks, or a failed `Prepare` on a restart attempt. After `supervision_dead_after_failures` consecutive failed runs, the adapter is declared dead and is not restarted. The rest of Klaxoff keeps running. Initial launch `Prepare` failures still fail launch.

A successful healthcheck resets the consecutive-failure count and resets backoff to `supervision_restart_backoff_initial`.

`Supervisor.Restart` clears the failure counter and backoff, clears the dead state, and starts the adapter again, including a dead one. Restarting an adapter that is currently running stops it and starts it again.

Core writes adapter failures and dead states through the normal notice path. The source is `klaxoffCore`, the subject is `influent/<adapterName>`, and the topic is `klaxoffCore.influent.<adapterName>`. A failure is `warning`. Dead is `critical`. Recovery writes `klaxoff.resolve` for that same source and subject. Effluent adapters are supervised the same way, and effluent adapter failures go to `klaxoffCore.effluent.<adapterName>`. Failure to write an internal notice is logged and supervision continues. If an internal `klaxoffCore` topic has no matching route, just write to slog.

A dead adapter's `critical` notice raises an open `warning` case through the same severity-change path.

## Adapter CLI

Adapter CLI commands live in the adapter and register through a generic facility. Core only dispatches. Invocation is `klaxoff <influent|effluent> <adapter> <command>`. Adapter CLI commands work even if the adapter is not enabled and do not need the database. The slog effluent adapter needs no adapter CLI commands.

## HTTP adapter

The first influent adapter is named `http`. It serves plain HTTP on a configurable `listen` address. The default is `:8080`. TLS is left to a reverse proxy for v1. `listen` may be set in `influent_config.http` or by the scoped environment variable `KLAXOFF_INFLUENT_HTTP_LISTEN`.

Endpoints:

- `POST /v1/notices` accepts a strict notice JSON body.
- `GET /healthz` is unauthenticated and returns `{"status":"ok"}`.

The notice JSON is strict. Required fields are `id`, `source`, `type`, `subject`, and `time`. A `klaxoff.notify` also requires `topic` and `severity`. Optional fields are `severitydecrease`, `title`, and `body`. `title` and `body` may be sent at the top level or under `data`. The HTTP influent adapter removes support for extra, both at the top level and inside data, so extra is rejected like any other unknown field. `received_at` is set by Klaxoff and is not sent by the source.

The HTTP adapter accepts only `severitydecrease`, not `severity_decrease`.

The request body size limit is 1 MiB.

Sources authenticate with `Authorization: Bearer <key>`. Keys are stored in `influent_adapter_config` as individually salted SHA-256 hashes. Each key entry is bound to one or more allowed `source` values.

Responses:

- `202 Accepted` with body `{"status":"accepted"}`, only after `sink.Submit` returns nil
- `400 Bad Request` on bad JSON or an invalid notice
- `401 Unauthorized` on a missing or invalid API key
- `403 Forbidden` on a source mismatch
- `503 Service Unavailable` on a temporary failure

Keygen is `klaxoff influent http keygen --source <source>`. `--source` is repeatable. The command prints the generated key and the salted hash entry.

`influent_setup.http` accepts either plaintext keys or pre-hashed entries. A plaintext key is salted and hashed before it is written, so SQLite never stores plaintext.

## `http-ack` adapter

`http-ack` is a separate dual influent adapter. It implements `UserActionAdapter` and publishes both `sources` and `ackSources`. The `http` adapter remains source-only, so both interfaces are exercised.

The default listen address is `:8081`. TLS is left to a reverse proxy for v1. Each `ackSource` has a `base_url` config so `FormatAction` builds full action URLs.

`http-ack` keeps `POST /v1/notices` and `GET /healthz` like `http`.

User-action routes:

- `GET /v1/ack/{token}` and `GET /v1/resolve/{token}` render a small HTML confirmation page that submits `POST /v1/ack/{token}` or `POST /v1/resolve/{token}`. The confirmation page prevents link-preview bots from mutating state on `GET`.
- `POST /v1/ack/{token}` and `POST /v1/resolve/{token}` can also be called directly.

## User actions

Users authenticate acks and resolves with tokens. An ack does not close a case. In v1, an ack token acks only the target that received it. Configurable "this target vs. all targets" acks are deferred to post-1.0. User resolve closes the case through the same internal `closeCase` path as source resolve, and records `klaxoff.userresolve` plus optional `actor` in the input log. See [docs/planning/acks.md](planning/acks.md).
