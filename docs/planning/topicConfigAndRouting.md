# Topic configuration and routing

This document records decisions agreed so far for step 6, topic configuration and routing (issue #11). Agreed decisions are listed first. Open questions are listed separately. Nothing here should be read as a decision beyond what has been agreed.

The owner uses **influent** for inputs and **effluent** for outputs. Those terms are used below.

## Agreed decisions

### Scope of this step

Step 6 is planning topic configuration and routing: each topic stores its full config, and each escalation level of each severity curve has a full definition of targets and per-target frequency.

This step records the already-agreed topic, routing-rule, escalation, mute, ack, consolidation, and resolution-notice decisions from [docs/design.md](../design.md), plus the #11 decisions for seeding, relational storage, target references, durations, one-time routes, missing topic/severity configuration, mute rule shape, per-target ack timeout, consolidation density, resolution-notice opt-in, time zone, config changes on open cases, the table layout, internal `klaxoffCore` topics, scheduled-message rows, and held messages.

Mutes and escalation are in scope for this topic-configuration plan and its implementation. Acks stay out of this implementation because acks have a user input that is not well defined. Ack transport and user resolve architecture remain for #19. The ack timeout configuration itself is stored on each target of each level.

### Seeding and encoding

Topic configuration can be seeded from the launch config. Launch config `setup_topics.<topic>.routes` seeds only a topic that is not already stored, the same way `setup_timezone` seeds only an empty database. Later launches do not overwrite a topic already stored.

The launch config file stays YAML. Topic configuration is stored in relational tables, not as a JSON document. Core writes those seed values into these rows. This replaces the earlier decision that stored topic configuration is JSON.

### Target references

Level routes refer to effluent targets by a stable name. An effluent adapter publishes named targets. The reference is adapter-qualified, like `smtp/will`, so two adapters can both publish a target with the same name.

An effluent target is still one destination published by an effluent adapter. A level target points at that adapter-qualified name.

If a level names a target its effluent adapter has not published, save that config and write to `klaxoffCore.missingTarget` when attempting to use that adapter.

An adapter, influent or effluent, can publish a new target list on its own. Both adapter types can trigger a target list publish on their own. When a target is no longer defined, meaning it is no longer enumerated in a published target list, or is declared dead, drop that target's consolidated held messages as well as its pending outbox and scheduled messages. The routing schedule that names that target stays, so if a target is re-added later with the same name, that schedule still refers to it. Removing a target from the published list removes its death status. Re-adding that target treats it as alive until it is marked dead again by consecutive send failures. Target definitions live in the stored SQLite blob in `effluent_adapter_config`. Adapters validate config with `ValidateConfig`. The adapter validates the proposed target config and can fill its own defaults. Core writes the target config only when that validation passes. A failed save writes nothing. The whole list is rejected and the stored list stays as it was. See [docs/planning/slogEffluent.md](slogEffluent.md).

### Level duration and repeat interval

A level duration is the number of seconds that the current level's routing rules are used, counted from case open or from when the previous level ended. If the duration is blank, there is no further escalation. Store it as whole seconds.

The repeat interval is the interval at which to notify, in seconds. Each target on a level has its own repeat interval. It is required on schedules for cases that require resolution, which is a system for repeat notification. Do not require or consult the repeat intervals on targets for one-time flagged schedules.

Escalation levels remain 0 through 255. A schedule remains the topic + severity routing definition. Klaxoff still computes the current escalation level from the time elapsed since the case opened.

### One-time routes

One-time versus case stays a setting on the routing rule (topic + severity). The one-time flag is on the topic and severity routing rule in the relational table structure. Incoming notices carry no one-time flag. A one-time notice is not written to the cases table. It still gets the input log entry and a scheduled message for each target on level 0.

A one-time route is a topic and severity that declares the one-time flag and defines its targets on level 0.

One-time routes use the same SQL data structure as repeat messages. The SQL data structure for topic configuration is the same for one-time and repeat messages. Do not require or consult the repeat intervals on targets for one-time flagged schedules.

If a case is already open and the matching routing rule is one-time, that open case is closed.

### Missing topic/severity configuration

If a notify's topic and severity has no configuration, log the missing config and write a message to `klaxoffCore.missingTopic`. Do not open a case. Drop the message. This replaces the earlier decision that an unconfigured topic/severity defaults to a case.

The internal missing-config notice uses warning severity.

When a notice arrives, core looks up the routing rule for that topic and severity. If there is no row, the message is dropped as missing config and `klaxoffCore.missingTopic` is reported.

If an open case receives a higher severity whose config is missing, drop that notify, report `klaxoffCore.missingTopic`, and leave the open case on its current severity.

### Internal topics

Use the capitalization `klaxoffCore` for all internal topics, including the existing adapter topics, so those become `klaxoffCore.influent.<adapterName>` and `klaxoffCore.effluent.<adapterName>`.

`klaxoffCore.missingTopic` reports missing topic/severity configuration. If a level names a target its effluent adapter has not published, save that config and write to `klaxoffCore.missingTarget` when attempting to use that adapter. Later outbound-queueing decisions also write to `klaxoffCore.deliveryFailed` at warning severity and `klaxoffCore.targetUnreachable` at critical severity. See [docs/planning/outboundQueueing.md](outboundQueueing.md). A failed effluent target config save writes to `klaxoffCore.targetUpdateFailure` at warning severity, with a subject matching the adapter and target name. A failed influent source config save writes to `klaxoffCore.sourceUpdateFailure` at warning severity, with a subject matching the adapter and source name. See [docs/planning/slogEffluent.md](slogEffluent.md).

If an internal `klaxoffCore` topic has no matching route, just write to slog.

### Resolve after topic config is gone

If a resolve arrives after its topic config is gone, log and ignore it. The case should already have been removed. Removing a topic from a config removes its cases, so there should be no cases escalating without config.

### Mutes

Mute rules are range rules, simple enough to enter on a future UI. A mute definition for an effluent target on a schedule and escalation level can contain overlapping rules by day of week, date, or period. Rules are evaluated in order until a match drops the message. If no rule matches, the message is sent.

Example shape:

```json
{"days": ["sat", "sun"]}
{"start": "22:00", "end": "07:00"}
{"date": "12-25"}
{"from": "2026-12-24T18:00", "until": "2026-12-26T08:00"}
```

A field left out means any day or any time. A start later than the end crosses midnight. The mute sits on the target inside the level. Cron strings were considered and not chosen. Mutes use the one stored server time zone.

There is still no separate mute-override mechanism. A severity and escalation level that should not be muted simply has no mute set for that target. When a mute ends, Klaxoff waits for the next scheduled repeat, the same way it does when an ack expires.

### Ack timeout

The ack timeout is configured on each target of each level. There is no shared level ack timeout. A future UI can fill in a default. Store it as whole seconds, consistent with the other durations. This replaces the earlier decision that the ack timeout is one value for the whole escalation level.

If a level is 2 days and a target's ack timeout is 8 hours, a later ack can start another timeout for that target on the same level after the previous ack expires, until the next escalation level, at which point that target's timeout on the new level is consulted.

Existing behavior remains: an ack for a target that already has a live ack is ignored; expiry clears the ack and waits for the next scheduled repeat; existing acks are cleared only when severity goes up. A timeout of 0 still means acks are ignored for that target on that level.

Live acks are stored in `case_acks`, one row per case and target, with the ack-received time. An ack still covers only the targets it names.

### Consolidation density

Maximum message density is two values: a quantity and a time period, for example 3 per hour or 30 per week. Record the period in seconds, consistent with the other durations.

The cross-topic consolidation definition is declared on the adapter-side target definition. When the adapter publishes a named target, it also hands core that cross-topic limit, and core keeps it where the consolidation decision can read it. Core stays blind to the rest of the adapter's target definition. The `targets` table holds that cross-topic consolidation limit.

Each target on a level has its own consolidation settings. Those are that target's own density limit on that level.

Opting out of cross-topic consolidation is a flag in the level's definition. A one-time route defines its targets on level 0, so that level's flag lets a one-time route opt out.

Keep the existing consolidation precedence: if the routing rule or schedule declares that it does not want cross-topic consolidation, use that schedule's own consolidation rule. If that schedule has no consolidation rule, there is no consolidation. Otherwise, if the target has a cross-topic consolidation rule, that rule overrides the schedule rule. Otherwise use the schedule's own consolidation rule if one is set.

Held messages for consolidation live in `held_messages`, separate from scheduled messages, until the digest window ends. `held_messages` stores the target, the case, the held notice, when the consolidation window ends, and `held_at`. Digests keep each held notice's original held time via `held_at`. Core summarizes digests, including summarizing repeats, before passing them to the effluent adapter. Effluent adapters format the summarized digest. Most effluent adapters will just join the summarized messages. A digest indicates the individual message breaks so an adapter can split between those messages if it chooses. Splitting is based on channel-specific limitations, not on whether a message is a digest. See [docs/planning/slogEffluent.md](slogEffluent.md).

### Resolution notices

The resolution-notice opt-in is set for each target on each level, not on the target itself.

A mute still blocks a resolution notice. An ack does not. Resolution notices still go through consolidation. When a case closes, resolution notices still use the opt-in flags on the case's current escalation level. The title of the notice carries over to the resolution notice. Resolution notices carry `title` and drop `body`. The case stores `title` and `body` so every scheduled message for that case can be built from the case.

### Time zone

There is no per-schedule time zone override. A future UI can handle that if desired. Mutes use the one stored server time zone.

### Config changes on open cases

Open cases pick up a topic config change immediately. Core pushes the change. Saving a topic's config and updating that topic's open cases happen together through core, so a later GUI cannot write the database behind core's back.

The case's start time stays. Core recomputes the current escalation level from the new durations and rebuilds that case's pending scheduled messages. If the case stays on the same level, do not notify again right away; the next repeat uses the new interval. If the case moves to a different level, or a target is newly added to the current level, that target is notified immediately. Targets removed from the level lose their pending messages. Messages already in the outbox stay.

The cases table stores the topic so core can find those open cases.

If a topic or severity config no longer exists, close its open cases. Removing a topic from a config removes its cases. Closing a case because its topic or severity config no longer exists does not send resolution notices. Normal case closes, and closing because of a one-time routing rule, still send resolution notices when that target opted in.

### Table layout

The basic unit is a topic and severity level. Each level has a level value 0-255, a level duration, a cross-topic consolidation override, and a list of targets. Each target on that level has its own repeat interval, ack timeout, mutes, consolidation settings, and resolution-notice flag.

`routing_rules`: one row is a topic and severity. Columns: `topic`, `severity`, `one_time`.

`escalation_levels`: one row is one level of that topic and severity. Columns: `topic`, `severity`, `level` (0-255), `duration_seconds`, `skip_cross_topic`. `duration_seconds` is blank when there is no further escalation. `skip_cross_topic` is the flag that opts that level out of cross-topic consolidation.

`level_targets`: one row is one target on that level. Columns: `topic`, `severity`, `level`, `adapter`, `target`, `repeat_seconds`, `ack_timeout_seconds`, `resolution_notice`, `consolidation_quantity`, `consolidation_period_seconds`. The consolidation columns are that target's own density limit on that level. One-time routes use this same SQL data structure as repeat messages. Do not require or consult `repeat_seconds` for one-time flagged schedules.

`mute_rules`: one row is one mute rule for that target on that level. Columns: `topic`, `severity`, `level`, `adapter`, `target`, `position`, `days`, `start_time`, `end_time`, `date`, `from_at`, `until_at`.

`targets`: kept as a separate table, keyed by adapter and target name. It holds the cross-topic consolidation limit the adapter publishes, and whether the target is dead. A level target points at that name. The adapter's own target details stay in the adapter's config. Removing a target from the published list removes its death status. Re-adding that target treats it as alive until it is marked dead again by consecutive send failures.

`cases`: add the topic to the case so a config change can find that topic's open cases. The `cases` table stores notice content alongside its identity and escalation state: notice `id`, sender `time`, `received_at`, `title`, and `body`.

`case_acks`: live acks, one row per case and target, with the ack-received time. An ack still covers only the targets it names.

`held_messages`: a held-messages table for consolidation, separate from scheduled messages. It stores the target, the case, the held notice, when the consolidation window ends, and `held_at`.

Scheduled messages stay the durable queue of later sends. Add the adapter and target to each scheduled message, so each target on a level gets its own scheduled-message row.

The queues, logs, adapter config, and settings tables stay as they are, with those scheduled-message columns added.

Fold the old `topic_configuration` columns `configuration`, `escalations`, and `ack_limits`, and the old `mute_schedules` table, into this relational layout. Unused tables `topic_configuration` and `mute_schedules` were removed.

### How core uses the layout

When a notice arrives, core looks up the routing rule for that topic and severity. If there is no row, the message is dropped as missing config and `klaxoffCore.missingTopic` is reported. Otherwise core reads that rule's levels in order, adds up the durations, and picks the level for the time since the case opened. Then it reads that level's targets and their mute rules. Each target on a level gets its own scheduled-message row, with the adapter and target stored on that row. If a level names a target its effluent adapter has not published, save that config and write to `klaxoffCore.missingTarget` when attempting to use that adapter. For one-time flagged schedules, do not require or consult the repeat intervals on targets.

## Implementation steps for #12

Each step is one commit and one sub-issue. Mutes and escalation are in scope. Ack behavior stays in #19/#20. The outbound delivery queue and the slog effluent adapter stay in their later issues, so due messages remain in the scheduled-messages queue rather than being delivered.

- 12.1 Topic configuration tables (#64): add the relational topic-configuration storage and launch-config seeding. `routing_rules` holds `topic`, `severity`, and `one_time`. `escalation_levels` holds `topic`, `severity`, `level` (0-255), `duration_seconds`, and `skip_cross_topic`. `level_targets` holds `topic`, `severity`, `level`, `adapter`, `target`, `repeat_seconds`, `ack_timeout_seconds`, `resolution_notice`, `consolidation_quantity`, and `consolidation_period_seconds`. One-time and repeat routes share this SQL structure. Do not require or consult `repeat_seconds` for one-time flagged schedules. `mute_rules` holds `topic`, `severity`, `level`, `adapter`, `target`, `position`, `days`, `start_time`, `end_time`, `date`, `from_at`, and `until_at`. `targets` is keyed by adapter and target name and holds the cross-topic consolidation limit the adapter publishes. `cases` gains the topic. `case_acks` stores live acks per case and target; ack behavior itself stays in #20. `held_messages` stores the target, the case, the held notice, when the consolidation window ends, and `held_at`. Scheduled messages gain adapter and target. Launch-config seeding only fills a topic that is not already stored. Remove any tables that are no longer used, including the old `topic_configuration` and `mute_schedules` tables. Before counting 12.1 done, run a full test of the storage package, covering fresh databases, because this is a large schema change. A fresh DB gets the current schema, and a database recorded as the current schema is validated. The schema stays version 1 until Klaxoff 1.0. ETL and migration logic come only after Klaxoff 1.0.
- 12.2 Routing (#65): look up the routing rule for each notice's topic and severity. Route one-time notices from level 0. Each target on a level gets its own scheduled-message row. Missing topic/severity config is logged and reported on `klaxoffCore.missingTopic` at warning severity; drop the notify and do not open a case. If an open case receives a higher severity whose config is missing, drop that notify, report `klaxoffCore.missingTopic`, and leave the open case on its current severity. If a level names a target its effluent adapter has not published, keep the saved config and write to `klaxoffCore.missingTarget` when attempting to use that adapter. Use the capitalization `klaxoffCore` for all internal topics, including `klaxoffCore.influent.<adapterName>` and `klaxoffCore.effluent.<adapterName>`. If an internal `klaxoffCore` topic has no matching route, write to slog. If a resolve arrives after its topic config is gone, log and ignore it. Move the resolution-notice opt-in onto each target of each level.
- 12.3 Escalation (#66): advance levels by elapsed time since the case opened, schedule each target's repeats, and recover open cases after a restart. A blank level duration means no further escalation. On a severity change, delete pending scheduled messages for that case and start the new schedule. Leave outbox entries alone. The case start time stays.
- 12.4 Mutes (#67): evaluate the range mute rules for each target on each level before a message is scheduled. Rules are evaluated in order until a match drops the message. Mutes use the stored server time zone. A mute blocks a resolution notice. When a mute ends, wait for the next scheduled repeat.
- 12.5 Consolidation (#68): hold over-limit messages in `held_messages` and produce the digest when the window ends, following the agreed consolidation precedence.
- 12.6 Config changes (#69): push a saved topic config to that topic's open cases through core. Keep the case start time. Recompute the current level and rebuild pending scheduled messages. If the level stays the same, do not notify again right away. If the level changes or a target is newly added, notify immediately. Removed targets lose pending messages. Outbox stays. If the topic or severity config no longer exists, close its open cases and do not send resolution notices. Normal case closes, and closing because of a one-time routing rule, still send resolution notices when that target opted in.

## Open questions

These items are still undecided, or are left for later.

- User ack transport, and user resolve architecture, are TBD and covered in #19.
- Full table schemas will be handled later.
