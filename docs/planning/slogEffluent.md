# Slog effluent adapter

This document records decisions agreed so far for step 8, the slog effluent adapter (issue #15). Agreed decisions are listed first. Open questions are listed separately. Nothing here should be read as a decision beyond what has been agreed.

The owner uses **influent** for inputs and **effluent** for outputs. Those terms are used below.

## Agreed decisions

### Scope of this step

Step 8 is planning the slog effluent adapter, which writes notifications as log messages. This replaces SMTP for this step. SMTP is deferred to a future time. The slog effluent adapter is a debugging and proof-of-concept tool and a very simple effluent adapter used to settle the shape of effluent adapters. It sends through the outbound queue, records delivery results, and retries failed sends. See [docs/planning/outboundQueueing.md](outboundQueueing.md).

This step also records the effluent adapter lifecycle, the effluent config split, target publishing, target config save validation, message splitting, delivery receipts, give-up, unknown or disabled effluent adapters, slog retry settings, shutdown interrupts, failed delivery receipts, output-log rows for digests, and slog adapter CLI.

The matching implementation is #16. The current schema version is 1. Until Klaxoff 1.0, schema changes stay at version 1. Do not bump the schema version. See [docs/planning/storage.md](storage.md).

### Effluent adapter lifecycle

Every effluent adapter implements `Prepare`, `Start`, and `Health`, like influent adapters. `Prepare` runs before the run loop so startup and config errors fail launch. `Start` and `Health` let core supervise the effluent adapter the same way influent adapters are supervised. The slog adapter's `Start` can simply wait until shutdown.

Effluent adapters self-register through `init()`, and only adapters listed in `effluent_plugins` run. Each adapter lives in its own file under `internal/effluent/`. Adding an adapter file does not require editing core.

Effluent adapters are supervised like influent adapters. Effluent adapter failures go to `klaxoffCore.effluent.<adapterName>`.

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

Level routes still refer to effluent targets by a stable adapter-qualified name, like `smtp/will`. An effluent adapter publishes named targets. If a level names a target its effluent adapter has not published, save that config and write to `klaxoffCore.missingTarget` when attempting to use that adapter.

When a target is no longer defined, meaning it is no longer enumerated in a published target list, or is declared dead, drop that target's consolidated held messages as well as its pending outbox and scheduled messages. The routing schedule that names that target stays, so if a target is re-added later with the same name, that schedule still refers to it.

### Slog target config

Slog target config is very simple. Examples: `slog/stderr` points to stderr with text format, and `slog/fileJson` points to a file path with json format. Each slog target names its output (`stderr`, `stdout`, or a file path) and its format (`text` or `json`). There are no defaults for slog targets. Target definitions are defined in the setup values or modified while running. This replaces the earlier idea that output and format are adapter-level launch config.

Effluent adapters own their own validation on a target config save. Wrap that validation in the save-target-config-list method. On failure, return an error and route that error to the internal topic `klaxoffCore.effluentAdapterTargetUpdateFailure`, with a subject matching the adapter and target name. `klaxoffCore.effluentAdapterTargetUpdateFailure` uses warning severity.

The save-target-config-list method writes nothing if validation fails. The whole list is rejected and the stored list stays as it was.

### Message splitting

Splitting is based on channel-specific limitations, such as an SMS character limit, not on whether a message is a digest. A digest indicates the individual message breaks so an adapter can split between those messages if it chooses. A `Send` returns no error only if the entire message passed to it was sent. Effluent adapters format the digest.

Core still owns the density decision and holds the messages. Effluent adapters format the digest and split it for length or API limits.

### Delivery receipts

Whether an effluent adapter supports delivery confirmation is declared by that adapter. The receipt callback is passed into `Prepare`. Core ignores a receipt from an adapter that does not support delivery receipts. A late receipt after core has given up is ignored.

A best-effort adapter clears the outbox entry when the send succeeds. An adapter with delivery receipts leaves it until the receipt arrives. A receipt-capable effluent adapter can report a failed delivery, and core then retries that send. On restart, unconfirmed outbox entries are resent.

A send interrupted by shutdown leaves that outbox entry in place and does not count as a send failure, so the next start resends it.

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

The output log records one row for each send attempt, including when the delivery is a digest that covers several cases.

### Slog adapter CLI

The slog effluent adapter needs no adapter CLI commands.

## Open questions

These items are still undecided, or are left for later.

- Whether the Delivery handed to an effluent adapter is JSON or a typed Go structure. Storing delivery messages in native SQLite columns and passing Go structs, versus storing JSON, is still open.
- User ack transport, and user resolve architecture, are TBD and covered in #19.
- Full table schemas will be handled later.
