# Adapter kinds

This document records decisions agreed so far for the adapter redesign (issue #152). Agreed decisions are listed first. Open questions are listed separately. Nothing here should be read as a decision beyond what has been agreed.

The owner uses **influent** for inputs and **effluent** for outputs. Those terms are used below.

## Agreed decisions

### Scope of this step

This step replaces the runtime-plugin adapter model with compiled-in kinds. Core owns row storage, validation, the admin API, reconciliation, and seeding. The release ships as `0.2.0`.

The matching implementation stays on branch `feat/adapter-kinds`. Parent issue: #152.

All core code stays pure Go. Builds use `CGO_ENABLED=0` and `modernc.org/sqlite`. Storage schema stays at version 1 and is rewritten in place. There is no migration code.

Existing core behavior stays intact except where this design changes it: routing, escalation, acks that silence only the acked target, consolidation, mutes, cases, action tokens, logs, pruning, and the version endpoint.

### Kinds

Adapters are compiled-in kinds. There are no runtime plugins, no enabled-adapter lists, and no "unknown adapter fails launch" rule.

Each kind declares:

- Typed Go structs for kind-wide settings and for each supported row type. Effluent kinds have targets. Influent and ack kinds have sources and/or ack sources.
- Field types inferred from Go types: `string`, `int`, `bool`, `time.Duration` (stored and serialized as integer seconds, shown as a duration), and `[]string`.
- Tags for machine rules: json key, required, default, secret, format (`url|email|hostport|path`), pattern, min/max, min_length/max_length, min_items/max_items, enum options with value and label, and unit.
- `Describe()` returning label, help, placeholder, group, and advanced per field. A shared test fails if any field lacks a label or `Describe()` names a nonexistent field.
- No nested objects or maps.
- `Validate()` for cross-field rules, returning per-field errors.
- Behavior: `Send(ctx, target, delivery)` for effluent; a listener for influent kinds; ack/action-link handling for ack kinds; an optional background worker.
- Actions: name, label, help, scope (`item|kind`), optional input fields. Actions run synchronously with a ~15s timeout and return `{ok, message}`. Each run is logged.
- Raw HTTP routes only on the kind's own listener. The admin API never mounts adapter routes.
- One-line registration in a compiled-in registry.

### Core-owned storage

Core owns `targets`, `sources`, and `ack_sources`. Each row has a numeric id, a name unique per kind, kind, enabled, created/updated timestamps, `settings_version`, `settings` JSON for non-secret fields, and `secrets` JSON for secret fields. Secrets are never returned by the API.

`kind_settings` is keyed by kind and stores `settings_version`, `settings`, and `secrets`.

A field gets a relational column only if core reads it. Topic levels reference targets and ack sources by id. Per-kind `settings_version` stays 1. An upgrade-function hook exists and is unused before 1.0.

The old adapter blob tables and target/source list publishing are removed.

### Config service

The config service validates against the kind schema plus `Validate()`, returning per-field errors `{field, message}` with paths such as `settings.topic`.

Secret reads show `{"set": true|false}`. On PUT, an omitted secret keeps the stored value and `""` clears it. Names are unique per kind. Deleting a referenced row returns 409 with the referencing topic, severity, and level. Disabled rows keep references. Deliveries to a disabled target are skipped and logged.

Listen-address (`hostport`) collisions across kind settings and the admin API listen address are rejected with a per-field error naming the other owner.

Workers read rows from an in-memory snapshot refreshed after every write.

### Admin API

Token protection stays as today. Routes:

- `GET /core/kinds` and `GET /core/kinds/{kind}`: name, label, description, directions, row types, settings schema, row schemas, actions, live status `{state, last_error}`
- `GET/PUT /core/kinds/{kind}/settings`
- CRUD on `/core/targets`, `/core/sources`, `/core/ack-sources` with `?kind=`, POST create, GET/PUT/DELETE `/{id}`. PUT is a full replace except the secrets rule.
- Actions at `POST /core/kinds/{kind}/actions/{name}` and `POST /core/{targets|sources|ack-sources}/{id}/actions/{name}`

Topic/level config accepts `kind/name` references and returns both id and `kind/name`.

Kind listener routes stay on the kind. The admin API no longer mounts those listener routes. `GET /core/adapters` and adapter restart routes are replaced by kind status and the Restart action.

### Reconciler

The reconciler replaces start-everything supervision.

- Influent and ack kinds run their listener while they have at least one enabled row. `http` needs sources. `http-ack` needs sources or ack sources.
- Effluent kinds run a background worker only if they declare one and have at least one enabled target. Otherwise sends run on core delivery workers.
- Reconcile at startup, after every committed config write, and on a 60s safety resync.
- A kind settings change restarts that kind's worker with a short graceful drain. Row changes never restart the worker.
- Failures keep the existing backoff and give up after 10 consecutive failures, marking the kind failed and writing the existing core failure topic. Saving that kind's settings resets the count and retries.
- Every kind has a built-in `restart` kind-scope action.
- Status is `idle|starting|running|failed` plus `last_error`.

### Seeding

The config file gets `kinds:` (kind -> `{settings, secrets}`), plus `targets:`, `sources:`, and `ack_sources:` lists of `{kind, name, enabled?, settings, secrets}`.

Levels reference rows as `kind/name`.

Seed only what is missing. Create a row only if its kind+name does not exist. Create kind settings only if none are stored. Never overwrite.

`${ENV_VAR}` expansion happens only inside `secrets:` blocks. An unknown kind or invalid entry fails launch with per-field errors.

Environment variables cover only core settings. They no longer seed rows or adapter settings. Retry and backoff move from launch-only config into live-editable kind settings.

### Actions

- Send test: every effluent kind. Sends a fixed test message directly, bypassing routing, mutes, and cases.
- Prune now: slog file targets.
- Rotate key: `http` and `http-ack` sources. Generates a new key, stores it, and returns it once.
- Revoke action links: ack sources. Invalidates outstanding action tokens for that ack source.
- Restart: every kind.

## Implementation steps for #152

Each step is one commit.

- 152.1 Planning doc and `docs/design.md` adapter sections.
- 152.2 Kind contract, registry, schema generation, completeness test.
- 152.3 Storage for core-owned rows. First breaking commit.
- 152.4 Core config service.
- 152.5 Generic admin API.
- 152.6 Reconciler.
- 152.7 Port slog.
- 152.8 Port http.
- 152.9 Port http-ack.
- 152.10 Port ntfy and remove the per-adapter secret hook.
- 152.11 Config seeding.
- 152.12 Per-kind reference pages, examples, and container docs.

## What was built

The implementation on `feat/adapter-kinds` matches the decisions above.

- Kinds live in `internal/kinds/slog`, `internal/kinds/ntfy`, `internal/kinds/http`, and `internal/kinds/httpack`, with shared helpers in `internal/kinds/shared` and `internal/kinds/httpio`.
- Core stores `targets`, `sources`, `ack_sources`, and `kind_settings`. The config service validates writes. The admin API exposes kind, row, and action routes and does not mount kind listeners.
- The reconciler starts and stops kind listeners from the config snapshot.
- Launch seeding reads `kinds`, `targets`, `sources`, and `ack_sources`. Legacy adapter launch keys, flags, and environment variables fail launch and name the replacement sections.
- Temporary storage shims and the old adapter registries were removed after the kind ports landed.

## Open questions

No open questions remain for the adapter kind redesign.
