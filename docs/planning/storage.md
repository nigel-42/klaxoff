Superseded by [docs/planning/adapterKinds.md](adapterKinds.md). The adapter design in this historical note is no longer the implemented design.

# Storage

This document records decisions agreed so far for step 2, storage (issue #3). Agreed decisions are listed first. Open questions are listed separately. Nothing here should be read as a decision beyond what has been agreed.

The owner uses **influent** for inputs and **effluent** for outputs. Those terms are used below.

## Agreed decisions

### Scope of this step

Step 2 is planning storage: the SQLite Go interface, and the tables for cases, scheduled messages, the outbox, topic configuration, mute rules, and the input and output logs.

Full table schemas are not defined in this step. Tables are named, only the obvious columns are recorded, and the full schema is left as work in progress until the related behavior is designed. Full table schemas will be handled later.

### Store

- SQLite is the store, behind a Go interface so the design stays database-agnostic.
- Use a pure Go SQLite driver. The owner sees no reason to ship a C driver, which also keeps container images pure Go.

### Plugin settings

- Settings specific to each plugin are stored as JSON blobs in `influent_adapter_config` and `effluent_adapter_config`. Those tables were previously named `influent_channels` and `effluent_channels`. The rename is recorded in #7 and is easy before v1.
- Storage exposes the save method. The core passes the new blob to the plugin for validation before calling that save method. Storage does not call the plugin.
- Both influent and effluent plugins validate this way.
- Mutable runtime adapter config stays as versioned JSON blobs, owned and validated by each adapter.
- Target definitions live in the stored SQLite blob in `effluent_adapter_config`, so they can be changed while Klaxoff is running.
- Adapters validate config with `ValidateConfig`. The adapter validates the proposed target config and can fill its own defaults. Core writes the target config only when that validation passes. A failed save writes nothing. The whole list is rejected and the stored list stays as it was. A failed target config save routes to `klaxoffCore.targetUpdateFailure` at warning severity.
- Add `ListInfluentAdapterConfig()` to `storage.Storage`, mirroring `ListEffluentAdapterConfig()`.
- Influent adapters validate proposed source config, and can fill defaults, on save. If validation fails or required fields are missing, the save writes nothing, leaving the stored config unchanged, returns an error to the caller, and routes that error to `klaxoffCore.sourceUpdateFailure` at warning severity with a subject matching the adapter and source name. Core writes the config only when validation passes.
- Static launch-only adapter config, such as `listen`, is not stored in SQLite. `effluent_config.<name>` is static launch-only config and is never written to SQLite.
- Supervision settings are core launch-only settings and are not stored in SQLite.
- The send concurrency cap `send_concurrency_cap` is a core launch-only setting and is not stored in SQLite.

Blobs will be versioned, so that a plugin can migrate a stored blob, similar to a database schema migration, when the plugin has a newer version than the config blob.

Storage does not include a method that asks the plugin to validate or migrate a blob.

### Notices and cases

- The required influent adapter message types are `klaxoff.notify` (notice) and `klaxoff.resolve` (resolved). Users will also need a resolved message type and an ack message type. Their architecture is TBD and is covered in #19.
- Whether a notify is one-time or opens a case is Klaxoff configuration, set per routing rule, not something the influent message distinguishes. A routing rule is a topic + severity combination. The one-time flag is on that routing rule. A one-time route declares the flag and defines its targets on level 0. One-time routes use the same SQL data structure as repeat messages. Do not require or consult the repeat intervals on targets for one-time flagged schedules. If a notify's topic and severity has no configuration, log the missing config and write a message to `klaxoffCore.missingTopic`. Do not open a case. Drop the message. This replaces the earlier decision that an unconfigured topic/severity defaults to a case. See [docs/planning/topicConfigAndRouting.md](topicConfigAndRouting.md).
- A one-time notice has no case and no stored state for persistence, escalation, or user action. Every due message, including a one-time notice, goes to the outbox before the send. A failed send stays in the outbox while it is retried under that adapter's backoff and give-up settings. A give-up writes to `klaxoffCore.deliveryFailed`. See [docs/planning/outboundQueueing.md](outboundQueueing.md).
- Case is an internal Klaxoff core idea only. A case is the stored item that stays open until the source or a user resolves it, and it handles stateful effluent messaging.
- An open case is looked up by source and subject. That lookup is kept and is no longer under discussion.
- The `cases` table stores notice content alongside its identity and escalation state: notice `id`, sender `time`, `received_at`, `title`, and `body`. Every scheduled message for that case, including repeats, escalations, and resolution notices, can be built from the case.
- When a case is resolved, by a user or by the source, the case is removed, along with any scheduled messages and outbox entries for that case.

### Scheduled messages

- The scheduled messages table is adopted. It is the durable queue of messages that are due to be sent later: next escalation sends for a case, and similar later sends. Each scheduled message stores the adapter and target, so each target on a level gets its own scheduled-message row.
- Delivery messages are stored in native SQLite columns and passed to effluent adapters as Go structs. This covers scheduled messages, outbox entries, and held messages. Scheduled messages, outbox entries, and held messages store the case notice content in their own native SQLite columns, plus adapter, target, and delivery kind. Delivery kinds are notice, resolution notice, and digest. `severitydecrease` stays an input-only flag and is not delivered. See [docs/planning/slogEffluent.md](slogEffluent.md).
- The message queue lives in the database.
- Index `scheduled_messages` on `due_at`. Core uses one timer for the earliest due message. When that timer wakes, core checks that the row is still live before sending, then sets the timer for the next due message. The database entry is the source of truth.
- After a send that should happen again later, the next scheduled message is recorded.
- Cases already store `next_escalation_at`. Index `next_escalation_at` so core can find cases whose level is due to change. Only look up a case's pending messages if that case escalated. See [docs/planning/outboundQueueing.md](outboundQueueing.md).

### Outbox

- The outbox table is adopted. It is different from scheduled messages. Every due message goes to the outbox before the send, for all effluent adapters, to account for send failures. Move it in the same transaction that removes it from scheduled messages. A best-effort adapter clears the outbox entry when the send succeeds. An adapter with delivery receipts leaves it until the receipt arrives. Whether an effluent adapter supports delivery confirmation is declared by that adapter. This is the same for one-time notices and for cases. This replaces the earlier decision that adapters without delivery receipt acknowledgement do not go to the outbox. See [docs/planning/outboundQueueing.md](outboundQueueing.md).
- When a case is resolved, by a user or by the source, the corresponding outbox entries are deleted, along with the case and its scheduled messages.
- All effluent adapters define backoff and give-up settings. Those apply to send failures, and to delivery receipts on adapters with receipts. Once the next attempt time is determined, the outbox entry is updated with the new timing. The outbox stores `first_attempt_at` and `attempt_count` with `next_attempt_at`. A give-up writes to `klaxoffCore.deliveryFailed` and clears the outbox entry. The give-up time defined by an adapter serves as both the outbox timeout and the send-call timeout.
- Every due message, including a one-time notice, goes to the outbox before the send. A failed send stays in the outbox while it is retried under that adapter's backoff and give-up settings.

### Configuration stored in full

- Each topic and subtopic stores its own full configuration definition.
- Topics are stored by full dotted name and do not nest in storage.
- Topic configuration is stored in relational tables, not as a JSON document. See [docs/planning/topicConfigAndRouting.md](topicConfigAndRouting.md).
- Escalation definitions are per topic and per severity.
- Each escalation level of each severity curve stores its own full definition, including targets and notification frequency.
- Mute settings are per effluent target at each schedule and escalation level. The mute sits on the target inside the level, in `mute_rules`.
- Inheritance and overrides are convenience features for other projects that edit configuration for people. Klaxoff reads the full definitions.

### Other data stored in SQLite

Also stored in SQLite:

- routing rules
- recipient and effluent targets
- mute rules
- topic configuration, including escalation levels, level targets, and per-target ack timeouts
- scheduled messages
- outbox entries
- held messages
- log retention
- server time zone
- effluent adapter configuration (`effluent_adapter_config`)
- influent adapter configuration (`influent_adapter_config`)
- published influent sources (`sources`)

Effluent adapter configuration belongs in SQLite so it can be changed while Klaxoff is running. Target definitions live in the stored SQLite blob in `effluent_adapter_config`.

Core stays blind to adapter config schemas. Static launch-only adapter config is `influent_config.<name>` and `effluent_config.<name>`, and is not written to SQLite. Runtime setup values in `influent_setup.<name>` seed an empty SQLite row on first launch only. `effluent_setup.<name>` seeds `effluent_adapter_config` only when that adapter has no stored row. Supervision settings are also launch-only and are not written to SQLite. The send concurrency cap `send_concurrency_cap` is also launch-only and is not written to SQLite. The slog adapter's backoff, give-up time, and consecutive-failure count are launch-only config values and are not written to SQLite. Effluent config reuses the influent pattern. See [docs/planning/slogEffluent.md](slogEffluent.md).

### Schema changes

- The current schema version is 1.
- Until Klaxoff 1.0, schema changes stay at version 1. Do not bump the schema version when making changes.
- ETL and migration logic come only after Klaxoff 1.0.
- The storage package handles schema validation.
- Storage operations include validate-schema.
- A fresh database receives the current schema in one application, recorded as version 1, not by replaying earlier development steps.
- One recorded schema version identifies the current schema.
- On launch, a database recorded as version 1 is validated against the current schema and otherwise left unchanged.
- If a database already exists and is not the current v1 schema, launch fails. Storage does not migrate that database, and the original file is left untouched.

### Tables in scope

#### Cases

Obvious from the existing design:

- The cases table holds one open case per source and subject.
- Lookup of an open case uses source and subject.
- The topic is stored on the case so core can find a topic's open cases after a config change. See [docs/planning/topicConfigAndRouting.md](topicConfigAndRouting.md).
- The `cases` table stores notice content alongside its identity and escalation state: notice `id`, sender `time`, `received_at`, `title`, and `body`.
- Cases already store `next_escalation_at`. Index `next_escalation_at` so core can find cases whose level is due to change.
- When a case is resolved, by a user or by the source, the case is removed, along with any scheduled messages and outbox entries for that case.

The rest of the schema is work in progress.

#### Scheduled messages

Obvious from the existing design:

- The table is the durable queue of messages due to be sent later.
- A due time is an obvious column. Index `scheduled_messages` on `due_at`.
- A scheduled message that belongs to a case has a link to that case.
- Each scheduled message stores the adapter and target, so each target on a level gets its own scheduled-message row.
- Scheduled messages store the case notice content in their own native SQLite columns, plus adapter, target, and delivery kind. Delivery kinds are notice, resolution notice, and digest.
- When a case is resolved, by a user or by the source, any scheduled messages for that case are removed.
- When a target dies, any scheduled messages for that target are removed.
- When a target is no longer enumerated, pending scheduled messages for that target are removed. The routing schedule that names that target stays. Held messages for that target are also dropped.

The rest of the schema is work in progress.

#### Outbox

Obvious from the existing design:

- The outbox table is different from scheduled messages.
- Outbox entries store the case notice content in their own native SQLite columns, plus adapter, target, and delivery kind. Delivery kinds are notice, resolution notice, and digest.
- Every due message goes to the outbox before the send, for all effluent adapters, to account for send failures. Move it in the same transaction that removes it from scheduled messages. A best-effort adapter clears the outbox entry when the send succeeds. An adapter with delivery receipts leaves it until the receipt arrives. Whether an effluent adapter supports delivery confirmation is declared by that adapter. This is the same for one-time notices and for cases. This replaces the earlier decision that adapters without delivery receipt acknowledgement do not go to the outbox.
- A next attempt time is used when a send fails, or when a delivery receipt is still outstanding, and the adapter's backoff settings have determined the retry schedule.
- The outbox stores `first_attempt_at` and `attempt_count` with `next_attempt_at` so retry timing is kept on the outbox.
- When a case is resolved, by a user or by the source, the corresponding outbox entries are deleted.
- When a target dies, its outbox entries are removed along with its scheduled messages.
- When a target is no longer enumerated, pending outbox entries for that target are removed.
- A send interrupted by shutdown leaves the outbox entry alone. It does not count as a send failure and does not write a failed output-log row. The next start resends it.

The rest of the schema is work in progress.

One-time notices have no case and no stored state for persistence, escalation, or user action. Every due message, including a one-time notice, goes to the outbox before the send. A failed send stays in the outbox while it is retried under that adapter's backoff and give-up settings. A give-up writes to `klaxoffCore.deliveryFailed`. See [docs/planning/outboundQueueing.md](outboundQueueing.md).

#### Topic configuration

Obvious from the existing design:

- Each topic and subtopic stores its own full configuration.
- Topics are stored by full dotted name and do not nest.
- Escalation definitions are per topic and per severity.
- Ack timeouts are stored on each target of each level.
- Topic configuration is stored in `routing_rules`, `escalation_levels`, `level_targets`, `mute_rules`, and `targets`. Unused tables `topic_configuration` and `mute_schedules` were removed. See [docs/planning/topicConfigAndRouting.md](topicConfigAndRouting.md).
- `targets` stores whether a target is dead so that state survives a restart.
- Removing a target from the published list removes its death status. Re-adding that target treats it as alive until it is marked dead again by consecutive send failures.

The rest of the schema is work in progress.

#### Mute schedules

Obvious from the existing design:

- Mute settings are per effluent target at each schedule and escalation level. The mute sits on the target inside the level.
- Mute rules are stored in `mute_rules`. The old `mute_schedules` table folded into that layout and was removed. Unused table `topic_configuration` was also removed.

The rest of the schema is work in progress.

#### Held messages

Obvious from the existing design:

- `held_messages` holds consolidation messages, separate from scheduled messages, until the digest window ends.
- It stores the target, the case, the held notice, when the consolidation window ends, and `held_at`. Digests keep each held notice's original held time via `held_at`.
- Held messages store the case notice content in their own native SQLite columns, plus adapter, target, and delivery kind.
- When a target dies, its held messages are removed along with its scheduled messages.
- When a target is no longer enumerated, that target's held messages are dropped as well as its pending outbox and scheduled messages. The routing schedule that names that target stays.

The rest of the schema is work in progress.

#### Input and output logs

Obvious from the existing design:

- The logs record inputs and delivery records.
- The output log records one row for each send attempt, including when the delivery is a digest that covers several cases.
- A digest's output-log row leaves `case_id` empty.
- A send interrupted by shutdown does not write a failed output-log row.
- They are pruned by retention settings.

The rest of the schema is work in progress.

## Storage methods

The owner approved these methods. They may be incomplete until the full table schemas are worked out. They are phrased as operations, not as final Go signatures.

The owner stated that plugin settings blobs will be stored in the influent and effluent adapter config tables. Those tables are `influent_adapter_config` and `effluent_adapter_config`.

The owner stated that both influent and effluent plugins should validate the blob before saving to the database. Storage exposes the save method. The core passes the new blob to the plugin for validation before calling that save method. Storage does not call the plugin.

### Cases

Open until resolved.

The owner reviewed opening a case, removing a case when it is resolved, and listing open cases for rebuilding after a restart as good. Updating severity and updating escalation state should be separate methods: escalation levels are advanced by a time-based process, and severity is modified by an influent notice.

Finding the open case by source and subject is kept. Cases already store `next_escalation_at`. Index `next_escalation_at` so core can find cases whose level is due to change. Only look up a case's pending messages if that case escalated. This replaces the earlier decision that listing cases whose next escalation is due was dropped because due work is found only in the scheduled messages table.

- find the open case for a source and subject
- open a case
- update severity
- update escalation state
- remove a case when it is resolved
- list open cases, for recovery after a restart
- list cases whose next escalation is due

### Scheduled messages

The scheduled messages table is adopted.

- add a scheduled message
- list scheduled messages that are due
- check that a scheduled message is still live
- remove the scheduled messages for a case when the case is resolved
- remove the scheduled messages for a target when that target dies
- remove the pending scheduled messages for a target when that target is no longer enumerated
- record the next scheduled message after a send

### Outbox

The outbox table is adopted. It is different from scheduled messages.

- move a scheduled message to the outbox, in the same transaction that removes it from scheduled messages
- successful send on a best-effort adapter, which deletes the outbox entry
- receipt acknowledged, which deletes the outbox entry
- update an outbox entry with the next attempt time
- delete the outbox entries for a case when the case is resolved
- delete the outbox entries for a target when that target dies
- delete the pending outbox entries for a target when that target is no longer enumerated
- list outbox entries that are due for another attempt
- list unconfirmed outbox entries, for resend after a restart

### Topic configuration

Topic configuration is stored in relational tables: `routing_rules`, `escalation_levels`, `level_targets`, `mute_rules`, and `targets`. Adding or removing an escalation path is an edit of that topic's configuration. See [docs/planning/topicConfigAndRouting.md](topicConfigAndRouting.md).

- get the full configuration for a topic
- save the full configuration for a topic
- list topics
- add a topic
- delete a topic
- edit the escalation definition for one topic and severity
- edit the ack timeout for one target on one level

Topic hierarchies are handled at a higher level, so stored topics do not nest. Each topic is stored under its full dotted name, for example `wife.chores.financiallyImpactful`.

### Input log

All good, unchanged.

- append an incoming notice or user action
- read entries for diagnostics
- prune entries past retention

### Output log

All good, unchanged.

Delivery records.

- append a delivery record
- read entries for diagnostics
- prune entries past retention

### Routing rules

A routing rule is a topic + severity combination. One `routing_rules` row is a topic and severity, with columns `topic`, `severity`, and `one_time`.

List and save were reviewed as good.

- list routing rules
- save routing rules
- add a routing rule
- delete a routing rule

### Recipient and effluent targets

Existing methods were reviewed as good.

- get a target
- list targets
- save a target
- create a target
- delete a target
- mark a target dead
- restart a target
- report whether a target is dead

### Mute schedules

Mute settings are per effluent target at each schedule and escalation level. The mute sits on the target inside the level, in `mute_rules`.

Existing methods were reviewed as good.

- list mute schedules
- save a mute schedule
- add a mute schedule
- delete a mute schedule

### Effluent adapter configuration

Existing methods were reviewed as good.

Includes the versioned plugin settings blob. The table is `effluent_adapter_config`.

- get an adapter's configuration and blob version
- save an adapter's configuration
- list configured adapters

Storage exposes the save method. The core passes the new blob to the plugin for validation before calling that save method. Storage does not call the plugin. There is no storage method that asks the plugin to validate or migrate the blob. Blobs remain versioned so a plugin can migrate a stored blob when the plugin is newer than the blob. Target definitions live in this blob. Adapters validate config with `ValidateConfig`. The adapter validates the proposed target config and can fill its own defaults. Core writes the target config only when that validation passes. A failed save writes nothing. The whole list is rejected and the stored list stays as it was.

### Influent adapter configuration

Added to the list because the owner stated that plugin settings blobs will be stored in the influent and effluent adapter config tables. The table is `influent_adapter_config`.

- get an adapter's configuration
- set an adapter's configuration

Storage exposes the save method. The core passes the new blob to the plugin for validation before calling that save method. Storage does not call the plugin. Influent plugins validate this way, as effluent plugins do. Runtime adapter config, including HTTP API key hashes, lives in this table. Influent adapters validate proposed source config, and can fill defaults, on save. If validation fails or required fields are missing, the save writes nothing, leaving the stored config unchanged, returns an error to the caller, and routes that error to `klaxoffCore.sourceUpdateFailure` at warning severity with a subject matching the adapter and source name. Core writes the config only when validation passes.

### Log retention settings

Existing methods were reviewed as good.

The owner's view is that a small settings table makes sense, because more settings will likely be added as the project grows.

Log retention stays in the SQLite settings table so later UI layers can edit it. Mixing that ongoing state with file, environment, and flag sources would be messy. Pruning uses the values stored in settings.

- get retention settings
- save retention settings
- set `message_log_max_days`
- set `message_log_max_size`

### Time zone settings

The server time zone also lives in the settings table.

- get the time zone
- set the time zone

### Database setup values

`setup_timezone`, `setup_message_log_max_days`, and `setup_message_log_max_size` are launch inputs used only to seed an empty database. They are not the ongoing configured state of those settings. Seeding uses the existing order: defaults, then the config file, then environment variables, then flags.

Launch config `setup_topics.<topic>.routes` seeds only a topic that is not already stored. Later launches do not overwrite a topic already stored.

An empty database is one that has just been created and has no previously stored setup. On later launches, when the database is not empty, those launch inputs do not change the stored time zone or log limits.

### Schema version

Existing methods were reviewed as good.

Used on launch to identify the current schema.

- read the schema version
- record the schema version

The storage package handles schema validation. These operations are included:

- validate the schema

A database recorded as version 1 is validated before launch. An existing database that is not the current v1 schema fails launch and is not migrated.

## Open questions

These items are still undecided, or are left for later.

- Full schemas for the tables will be handled later.
