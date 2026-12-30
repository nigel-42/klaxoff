Superseded by [docs/planning/adapterKinds.md](adapterKinds.md). The adapter design in this historical note is no longer the implemented design.

# Slog effluent adapter

This document records decisions agreed so far for step 8, the slog effluent adapter (issue #15). Agreed decisions are listed first. Open questions are listed separately. Nothing here should be read as a decision beyond what has been agreed.

The owner uses **influent** for inputs and **effluent** for outputs. Those terms are used below.

## Agreed decisions

### Scope of this step

Step 8 is planning the slog effluent adapter, which writes notifications as log messages. This replaces SMTP for this step. SMTP is deferred to a future time. The slog effluent adapter is a debugging and proof-of-concept tool and a very simple effluent adapter used to settle the shape of effluent adapters. It sends through the outbound queue, records delivery results, and retries failed sends. See [docs/planning/outboundQueueing.md](outboundQueueing.md).

This step also records the shared adapter lifecycle, the single shared supervisor, symmetric source and target publishing, storage and registry alignment planned for #16, separate `Notice` and `Delivery` structs, the effluent config split, target publishing, `ValidateConfig`, message splitting, delivery receipts, give-up, unknown or disabled effluent adapters, slog retry settings, shutdown interrupts, failed delivery receipts, output-log rows for digests, slog adapter CLI, dropping extra data, native delivery-message storage, case content, digest summarization, resolution-notice titles, slog file pruning, clearing death status when a target is removed, the `sources` table, and the `klaxoffCore.targetUpdateFailure` and `klaxoffCore.sourceUpdateFailure` topics. Effluent adapter contracts are collected in [docs/reference/effluent-adapter-interface.md](../reference/effluent-adapter-interface.md).

The matching implementation is #16. The current schema version is 1. Until Klaxoff 1.0, schema changes stay at version 1. Do not bump the schema version. See [docs/planning/storage.md](storage.md).

### Shared adapter lifecycle and supervisor

Both `influent.Adapter` and `effluent.Adapter` share the same lifecycle methods:

- `Name() string`
- `Prepare(ctx context.Context, opts Options) error`
- `Start(ctx context.Context) error`
- `Health(ctx context.Context) error`
- `ValidateConfig(raw json.RawMessage) (json.RawMessage, error)`

`ValidateConfig` replaces any earlier `SaveTargetConfig` naming. It validates raw adapter config JSON, applies adapter-specific defaults such as slog's 32 KiB file pruning default, and returns normalized JSON or an error so core only persists valid config.

Move `influent.Sink` into `influent.Options`, matching `effluent.Options` holding `ReceiptSink`, so `Start(ctx context.Context) error` has the same signature on both sides.

`Prepare` runs before the run loop so startup and config errors fail launch. The slog adapter's `Start` can simply wait until shutdown.

Use a single shared `Supervisor` codebase, working against a common runnable and health-checked adapter interface, for both influent and effluent adapters. Effluent adapter failures go to `klaxoffCore.effluent.<adapterName>`.

Effluent adapters keep these effluent-only methods: `Send`, `SupportsDeliveryReceipts`, `Backoff`, `GiveUpAfter`, and `DeadAfterConsecutiveFailures`. Per-target death and `RestartTarget` stay effluent-side requirements.

Effluent adapters self-register through `init()`, and only adapters listed in `effluent_plugins` run. Each adapter lives in its own file under `internal/effluent/`. Adding an adapter file does not require editing core.

### Effluent config split

Reuse the influent pattern. Core stays blind to adapter config schemas. Each adapter owns its own config parsing, defaults, and validation.

`effluent_config.<name>` is static launch-only config, read on every launch and never written to SQLite. It is supported via YAML (`effluent_config`), environment (`KLAXOFF_EFFLUENT_CONFIG_<UPPER_NAME>`), and flag (`--effluent-config <name>=...`).

`effluent_setup.<name>` holds runtime or mutable config setup values and seeds `effluent_adapter_config` only when that adapter has no stored row. It is supported via YAML (`effluent_setup`), environment (`KLAXOFF_EFFLUENT_SETUP_<UPPER_NAME>`), and flag (`--effluent-setup <name>=...`).

Target definitions live in the stored SQLite blob in `effluent_adapter_config`, so they can be changed while Klaxoff is running. Effluent adapter configuration belongs in SQLite so it can be changed while Klaxoff is running.

YAML `effluent_config` and `effluent_setup` values follow the influent encoding: nested maps that core converts to JSON bytes. Environment and flag values accept JSON or `@/path`. The `@/path` form reads that file, and the file contents must be valid JSON. A flag value is `<name>=<json|@file>`.

For any enabled plugin `<name>`, core automatically derives the scoped prefix `KLAXOFF_EFFLUENT_<UPPER_NAME>_` and passes a scoped lookup function to the adapter. Core does not name adapter-specific environment variables.

This settles the earlier open question of how effluent adapter configuration from SQLite, Compose environment variables, a non-core config file, and runtime flags would combine. The influent split is reused. Launch config, environment, and flags supply `effluent_config` and `effluent_setup`. Stored runtime config, including target definitions, lives in `effluent_adapter_config`.

### Target publishing

An adapter, influent or effluent, can publish a new target list on its own. Both adapter types can trigger a target list publish on their own.

`effluent.Options` includes a `TargetPublisher` interface with:

```go
PublishTargets(ctx context.Context, targets []string) error
```

Core binds the adapter's own name when constructing `Options`. Core owns the single transactional write replacing that adapter's published target list and, in the same pass, drops pending `scheduled_messages`, `outbox`, and `held_messages` and clears the dead flag for any removed target. If the write fails, core emits `klaxoffCore.targetUpdateFailure` at warning severity and returns the error.

Adapters can invoke `PublishTargets` during `Prepare`, on config reload, or on their own at any time while running, for example when a future UI adds, updates, or removes a target config.

Level routes still refer to effluent targets by a stable adapter-qualified name, like `smtp/will`. An effluent adapter publishes named targets. If a level names a target its effluent adapter has not published, save that config and write to `klaxoffCore.missingTarget` when attempting to use that adapter.

When a target is no longer defined, meaning it is no longer enumerated in a published target list, or is declared dead, drop that target's consolidated held messages as well as its pending outbox and scheduled messages. The routing schedule that names that target stays, so if a target is re-added later with the same name, that schedule still refers to it.

Removing a target from the published list removes its death status. Re-adding that target treats it as alive until it is marked dead again by consecutive send failures.

### Source publishing

`influent.Options` includes a `SourcePublisher` interface with:

```go
PublishSources(ctx context.Context, sources []string) error
```

Core binds the adapter's own name when constructing `Options`. Core owns the single transactional write replacing that adapter's published source list. If the write fails, core emits `klaxoffCore.sourceUpdateFailure` at warning severity and returns the error.

Adapters can invoke `PublishSources` during `Prepare`, on config reload, or on their own at any time while running, for example when a future UI or CLI updates sources.

Published influent sources are stored in the `sources` table. The schema stays at version 1.

### Slog target config

Slog target config is very simple. Examples: `slog/stderr` points to stderr with text format, and `slog/fileJson` points to a file path with json format. Each slog target names its output (`stderr`, `stdout`, or a file path) and its format (`text` or `json`). Output and format still have no defaults. Target definitions are defined in the setup values or modified while running. This replaces the earlier idea that output and format are adapter-level launch config.

Slog file targets append. Slog file targets have a prune system. Once the file goes over the limit, drop the oldest complete log records until the file is back within the limit. The default limit is 32 KiB. Each slog file target definition can set its own limit. If a single record is larger than that limit, keep that newest record. Stdout and stderr are not pruned by the slog adapter.

`ValidateConfig` validates the proposed target config and can fill the adapter's own defaults. The slog adapter sets the default 32 KiB prune limit for file targets when that limit is not declared. If validation fails or required fields are missing, the adapter returns an error to the caller, such as a UI. Core writes the target config only when that validation passes.

On failure, return an error and route that error to the internal topic `klaxoffCore.targetUpdateFailure`, with a subject matching the adapter and target name. `klaxoffCore.targetUpdateFailure` uses warning severity.

A failed save writes nothing. The whole list is rejected and the stored list stays as it was.

### Message splitting

Splitting is based on channel-specific limitations, such as an SMS character limit, not on whether a message is a digest. A digest indicates the individual message breaks so an adapter can split between those messages if it chooses. A `Send` returns no error only if the entire message passed to it was sent.

Core still owns the density decision and holds the messages. Core summarizes digests, including summarizing repeats, before passing them to the effluent adapter. Effluent adapters format the summarized digest. Most effluent adapters will just join the summarized messages. Effluent adapters split only for channel-specific limits.

### Delivery receipts

Whether an effluent adapter supports delivery confirmation is declared by that adapter. The receipt callback is passed into `Prepare`. Core ignores a receipt from an adapter that does not support delivery receipts. A late receipt after core has given up is ignored.

A best-effort adapter clears the outbox entry when the send succeeds. An adapter with delivery receipts leaves it until the receipt arrives. A receipt-capable effluent adapter can report a failed delivery, and core then retries that send. A failed delivery receipt counts the same as a failed send toward the consecutive send failures that mark a target dead. On restart, unconfirmed outbox entries are resent.

A send interrupted by shutdown leaves the outbox entry alone. It does not count as a send failure and does not write a failed output-log row. The next start resends it.

### Give-up

The give-up time defined by an adapter serves as both the outbox timeout and the send-call timeout. Core waits for up to the give-up time for the adapter, then moves on. That give-up time is one number, owned by the adapter.

All effluent adapters define backoff and give-up settings. Those apply to send failures, and to delivery receipts on adapters with receipts. Backoff shape stays adapter-owned. Core asks the adapter for the backoff and the give-up time. A give-up writes to `klaxoffCore.deliveryFailed` at warning severity and clears the outbox entry.

### Unknown or disabled effluent adapter

Launch fails when an enabled effluent plugin is unknown, matching influent. Messages aimed at an adapter that is not running are dropped.

### Slog retry settings

The slog adapter's backoff, give-up time, and consecutive-failure count are launch-only config values that can be passed to the slog adapter. They live in `effluent_config.slog`.

The slog adapter's launch-only defaults are confirmed:

- backoff starts at 1 second and doubles up to 30 seconds
- give-up after 1 minute
- mark a target dead after 10 consecutive send failures

### Output log

The output log records one row for each send attempt, including when the delivery is a digest that covers several cases. A digest's output-log row leaves `case_id` empty.

### Slog adapter CLI

The slog effluent adapter needs no adapter CLI commands.

### Extra data

Drop extra data. The notice no longer has an extra field for undeclared fields. The HTTP influent adapter removes support for extra, both at the top level and inside data, so extra is rejected like any other unknown field. Klaxoff is a message routing and scheduling system, not for control signals. Someone who wants to carry something else can put JSON in the body. Extra can be added later if it is needed.

### Delivery message storage

Keep `core.Notice` and `effluent.Delivery` as separate structs, using identical top-level field names for shared fields: `ID`, `Source`, `Subject`, `Topic`, `Severity`, `Time`, `ReceivedAt`, `Title`, and `Body`. `Delivery` also carries outbound-specific fields such as `OutboxID`, `Adapter`, `Target`, `CaseID`, `ResolutionNotice`, and digest items.

Delivery messages are stored in native SQLite columns and passed to effluent adapters as Go structs. This covers scheduled messages, outbox entries, and held messages. This replaces the earlier open question of whether the Delivery handed to an effluent adapter is JSON or a typed Go structure.

The `cases` table stores notice content alongside its identity and escalation state: notice `id`, sender `time`, `received_at`, `title`, and `body`. Every scheduled message for that case, including repeats, escalations, and resolution notices, can be built from the case.

Scheduled messages, outbox entries, and held messages store that content in their own native SQLite columns, plus adapter, target, and delivery kind. Delivery kinds are notice, resolution notice, and digest. `severitydecrease` stays an input-only flag and is not delivered.

### Resolution notices

The title of the notice carries over to the resolution notice. Resolution notices carry `title` and drop `body`. The case stores `title` and `body` so every scheduled message for that case can be built from the case.

### Source config saves

Influent adapters use `ValidateConfig` to validate proposed source config, and can fill defaults, on save. If validation fails or required fields are missing, the save writes nothing, leaving the stored config unchanged, returns an error to the caller, and routes that error to `klaxoffCore.sourceUpdateFailure` at warning severity with a subject matching the adapter and source name. Core writes the config only when validation passes. This matches `klaxoffCore.targetUpdateFailure` on the effluent side.

### Storage, registry, and config alignment for #16

Add `ListInfluentAdapterConfig()` to `storage.Storage`, mirroring `ListEffluentAdapterConfig()`.

Remove the unused `influent.Registry.Available()` helper.

Plan the `internal/effluent` registry (`Register`, `Lookup`, `Enable`, `RegisterCompiled`, `CompiledRegistry`) mirroring `internal/influent`, without `Available`.

Plan `effluent_config` and `effluent_setup` (YAML config file, env vars, flags, `internal/config`) mirroring `influent_config` and `influent_setup` for #16.

## Open questions

These items are still undecided, or are left for later.

- User ack transport, and user resolve architecture, are TBD and covered in #19.
- Full table schemas will be handled later.
