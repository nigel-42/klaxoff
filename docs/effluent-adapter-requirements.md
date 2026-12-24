# Effluent adapter requirements

This document is the standing requirements list for Klaxoff effluent adapters. It includes only decisions already agreed. It does not invent future requirements.

The owner uses **influent** for inputs and **effluent** for outputs. Those terms are used below.

Architecture decisions are also recorded in [docs/design.md](design.md). Planning notes for the slog effluent adapter, outbound queueing, and acknowledgements are in [docs/planning/slogEffluent.md](planning/slogEffluent.md), [docs/planning/outboundQueueing.md](planning/outboundQueueing.md), and [docs/planning/acks.md](planning/acks.md).

## Binary and loading

Klaxoff is a single Go executable. Enabled adapters run as in-process goroutines managed by core. There are no separate OS subprocesses, and no distributed IPC or gRPC plugin architecture.

Each effluent adapter lives in its own file under `internal/effluent/` and self-registers into the compiled registry via `init()`. Adding an adapter file does not require editing core.

Adapters run only when listed in `effluent_plugins`. Launch fails when an enabled effluent plugin is unknown, matching influent. Messages aimed at an adapter that is not running are dropped.

## Adapter lifecycle

Both `influent.Adapter` and `effluent.Adapter` share the same lifecycle methods:

- `Name() string`
- `Prepare(ctx context.Context, opts Options) error`
- `Start(ctx context.Context) error`
- `Health(ctx context.Context) error`
- `ValidateConfig(raw json.RawMessage) (json.RawMessage, error)`

`Prepare` runs before the run loop. Startup and config errors fail launch. `Start(ctx context.Context) error` runs until shutdown. The slog adapter's `Start` can simply wait until shutdown. `Health(ctx context.Context) error` reports whether a running adapter is still healthy.

`effluent.Options` holds the config and setup blobs, a scoped environment lookup, storage, a `TargetPublisher`, and `ReceiptSink`. `influent.Sink` lives in `influent.Options`, matching `effluent.Options` holding `ReceiptSink`, so `Start(ctx context.Context) error` has the same signature on both sides.

`ValidateConfig` validates raw adapter config JSON, applies adapter-specific defaults such as slog's 32 KiB file pruning default, and returns normalized JSON or an error so core only persists valid config. This replaces any earlier `SaveTargetConfig` naming.

Effluent adapters also keep these effluent-only methods: `Send`, `SupportsDeliveryReceipts`, `Backoff`, `GiveUpAfter`, and `DeadAfterConsecutiveFailures`. Per-target death and `RestartTarget` stay effluent-side requirements.

## Supervision

Use a single shared `Supervisor` codebase, working against a common runnable and health-checked adapter interface, for both influent and effluent adapters. Effluent adapters are supervised like influent adapters. Once running, core wraps each adapter's `Start` in a supervisor loop with panic recovery and backoff. A runtime failure in one adapter restarts that adapter. It does not take down the whole binary.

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

Core writes adapter failures and dead states through the normal notice path. The source is `klaxoffCore`, the subject is `effluent/<adapterName>`, and the topic is `klaxoffCore.effluent.<adapterName>`. A failure is `warning`. Dead is `critical`. Recovery writes `klaxoff.resolve` for that same source and subject. Failure to write an internal notice is logged and supervision continues. If an internal `klaxoffCore` topic has no matching route, just write to slog.

## Adapter config

Core stays completely blind to adapter config schemas. Each adapter owns its own config parsing, defaults, and validation.

- `effluent_config.<name>` is static launch-only config. It is read on every launch and never written to SQLite. It is supported via YAML (`effluent_config`), environment (`KLAXOFF_EFFLUENT_CONFIG_<UPPER_NAME>`), and flag (`--effluent-config <name>=...`).
- `effluent_setup.<name>` holds runtime or mutable config setup values and seeds `effluent_adapter_config` only when that adapter has no stored row. It is supported via YAML (`effluent_setup`), environment (`KLAXOFF_EFFLUENT_SETUP_<UPPER_NAME>`), and flag (`--effluent-setup <name>=...`).

YAML values are nested maps that core converts to JSON bytes. Environment and flag values accept JSON or `@/path`. The `@/path` form reads that file, and the file contents must be valid JSON. A flag value is `<name>=<json|@file>`.

For any enabled plugin `<name>`, core derives the scoped prefix `KLAXOFF_EFFLUENT_<UPPER_NAME>_` and passes a scoped lookup function to the adapter. Core does not name adapter-specific environment variables.

Target definitions live in the stored SQLite blob in `effluent_adapter_config`, so they can be changed while Klaxoff is running.

## Target publishing and target config saves

An adapter, influent or effluent, can publish a new target list on its own. Both adapter types can trigger a target list publish on their own.

`effluent.Options` includes a `TargetPublisher` interface with:

```go
PublishTargets(ctx context.Context, targets []string) error
```

Core binds the adapter's own name when constructing `Options`. Core owns the single transactional write replacing that adapter's published target list and, in the same pass, drops pending `scheduled_messages`, `outbox`, and `held_messages`, clears the dead flag, and deletes `action_tokens` for any removed target. If the write fails, core emits `klaxoffCore.targetUpdateFailure` at warning severity and returns the error.

Adapters can invoke `PublishTargets` during `Prepare`, on config reload, or on their own at any time while running, for example when a future UI adds, updates, or removes a target config.

Level routes refer to effluent targets by a stable adapter-qualified name, like `smtp/will`. An effluent adapter publishes named targets. If a level names a target its effluent adapter has not published, save that config and write to `klaxoffCore.missingTarget` when attempting to use that adapter.

When a target is no longer defined, meaning it is no longer enumerated in a published target list, or is declared dead, drop that target's consolidated held messages as well as its pending outbox and scheduled messages. The routing schedule that names that target stays, so if a target is re-added later with the same name, that schedule still refers to it.

Removing a target from the published list removes its death status. Re-adding that target treats it as alive until it is marked dead again by consecutive send failures.

`ValidateConfig` validates the proposed target config and can fill the adapter's own defaults. If validation fails or required fields are missing, the adapter returns an error to the caller, such as a UI. Core writes the target config only when that validation passes. A failed save writes nothing. The whole list is rejected and the stored list stays as it was. A failed save also routes that error to `klaxoffCore.targetUpdateFailure` at warning severity, with a subject matching the adapter and target name.

## Delivery structure and digests

Keep `core.Notice` and `effluent.Delivery` as separate structs, using identical top-level field names for shared fields: `ID`, `Source`, `Subject`, `Topic`, `Severity`, `Time`, `ReceivedAt`, `Title`, and `Body`. `Delivery` also carries outbound-specific fields such as `OutboxID`, `Adapter`, `Target`, `CaseID`, `ResolutionNotice`, digest items, and the formatted ack and resolve action strings (`AckActions []string` and `ResolveActions []string` on `Delivery` and on a digest item).

Delivery messages are stored in native SQLite columns and passed to effluent adapters as Go structs. This covers scheduled messages, outbox entries, and held messages.

The `cases` table stores notice content alongside its identity and escalation state: notice `id`, sender `time`, `received_at`, `title`, and `body`. Every scheduled message for that case, including repeats, escalations, and resolution notices, can be built from the case.

Scheduled messages, outbox entries, and held messages store that content in their own native SQLite columns, plus adapter, target, and delivery kind. Delivery kinds are notice, resolution notice, and digest.

`severitydecrease` is an input-only flag and is not delivered.

Resolution notices carry `title` and drop `body`.

Core summarizes digests, including summarizing repeats, before passing them to the effluent adapter. Effluent adapters format the summarized digest. Most effluent adapters will just join the summarized messages. Digests indicate individual message breaks so adapters can split for channel-specific limits. Splitting is based on those channel-specific limitations, such as an SMS character limit, not on whether a message is a digest.

A `Send` returns no error only if the entire message passed to it was sent.

## Ack and resolve action strings

For any non-one-time message, core attaches a resolve string from each configured `ackSource` on the current escalation level, and an ack string from each configured `ackSource` when that level has `ack_timeout > 0`. One-time messages do not receive ack or resolve strings. In a digest, only the newest eligible item receives ack and resolve strings. Older items in the digest do not.

If a level references an `ackSource` whose adapter is not currently running, or `FormatAction` fails at delivery time, core logs a warning and still sends the alert without that adapter's action string, so alerting is never blocked by a down ack adapter.

`effluent.Delivery` carries the formatted strings. The slog effluent adapter logs them when present. See [docs/planning/acks.md](planning/acks.md).

## Delivery receipts, retries, give-up, dead targets, shutdown, and the output log

Whether an effluent adapter supports delivery confirmation is declared by that adapter. The receipt callback is passed into `Prepare`. Core ignores a receipt from an adapter that does not support delivery receipts.

All effluent adapters define backoff and give-up settings. Backoff shape stays adapter-owned. Core asks the adapter for the backoff and the give-up time. The give-up time defined by an adapter serves as both the outbox timeout and the send-call timeout. Core waits for up to the give-up time for the adapter, then moves on. The adapter declares the consecutive send-failure count that marks a target dead.

A best-effort adapter clears the outbox entry when the send succeeds. An adapter with delivery receipts leaves it until the receipt arrives. A receipt-capable effluent adapter can report a failed delivery, and core then retries that send. A failed delivery receipt counts the same as a failed send toward the consecutive send failures that mark a target dead. A late receipt after core has given up is ignored.

A send interrupted by shutdown leaves the outbox entry alone. It does not count as a send failure and does not write a failed output-log row. The next start resends it.

The output log records one row for each send attempt, including when the delivery is a digest that covers several cases. A digest's output-log row leaves `case_id` empty.

A give-up writes to `klaxoffCore.deliveryFailed` at warning severity and clears the outbox entry. Marking a target dead writes to `klaxoffCore.targetUnreachable` at critical severity, like a dead adapter.

## Adapter CLI

Adapter CLI commands live in the adapter and register through a generic facility. Core only dispatches. Invocation is `klaxoff effluent <adapter> <command>`. Adapter CLI commands work even if the adapter is not enabled and do not need the database. The slog effluent adapter needs no adapter CLI commands.

## Slog adapter

The slog effluent adapter is a debugging and proof-of-concept tool and a very simple effluent adapter used to settle the shape of effluent adapters.

Each slog target names its output (`stderr`, `stdout`, or a file path) and its format (`text` or `json`). Output and format have no defaults. Target definitions are defined in the setup values or modified while running.

Slog file targets append. Slog file targets have a prune system. Once the file goes over the limit, drop the oldest complete log records until the file is back within the limit. The default limit is 32 KiB. Each slog file target definition can set its own limit. The slog adapter sets that default 32 KiB prune limit for file targets when the limit is not declared. If a single record is larger than that limit, keep that newest record. Stdout and stderr are not pruned by the slog adapter.

The slog adapter's backoff, give-up time, and consecutive-failure count are launch-only config values that can be passed to the slog adapter. The slog adapter's launch-only defaults are: backoff starts at 1 second and doubles up to 30 seconds; give-up after 1 minute; mark a target dead after 10 consecutive send failures.

The slog effluent adapter logs `AckActions` and `ResolveActions` when present, including on the newest eligible digest item.
