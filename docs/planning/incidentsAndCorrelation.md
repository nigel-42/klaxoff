# Incidents and correlation

This document records decisions agreed so far for step 5, incidents and correlation (issue #9). Agreed decisions are listed first. Open questions are listed separately. Nothing here should be read as a decision beyond what has been agreed.

The owner uses **influent** for inputs and **effluent** for outputs. Those terms are used below.

## Agreed decisions

### Scope of this step

Step 5 is planning incidents and correlation: opening a case, repeats, severity changes including the `severitydecrease` flag, source resolves, and user resolves. Matching uses source + subject.

This step records the already-agreed correlation and severity-change decisions from [docs/design.md](../design.md), plus the fixed severity order and later #9 decisions for the `severitydecrease` field name, one-time routes that close an open case, the unflagged lower-or-equal early exit, escalation schedules, mutes, acks, consolidation, and resolution notices.

User ack transport, and user resolve architecture, stay TBD and are covered in #19. Users will be able to send acks to Klaxoff.

### Correlation keys

The influent source chooses the key, stored as `subject`. It is a plain, stable string, not a hash of the title or body, because that text can change while the problem stays the same. Example: `hypervisor1/disk6/low-space`.

Matching uses source plus subject, so different sources cannot collide.

The cases table holds one open case per source and subject. Lookup of an open case uses source and subject. When a case is resolved, by a user or by the source, the case is removed from the cases table, along with any scheduled messages and outbox entries for that case. A later message with the same source and subject then opens a new case. History of resolved cases lives in the input and output logs and does not affect matching.

Repeats are normal for both system status and reminders, so both should send a subject.

The correlation key only identifies the case. Routing does not depend on it.

### Opening, repeats, and resolves

`klaxoff.notify` is a normal alert or reminder. If no case is open for its source and subject, it opens one, records a start timestamp, and starts routing and escalation. If one is already open, it is a repeat. A repeat only changes the underlying case row if the severity has changed. Otherwise the repeat leaves the open case unchanged, writes only to the input log, and queues no new send.

A routing rule is a topic + severity combination. One-time versus case is decided by Klaxoff from the routing rule when a `klaxoff.notify` arrives. Incoming notices carry no one-time flag or field. A one-time notice is not written to the cases table. It still gets the input log entry and a scheduled message for each target on level 0.

If a case is already open and the matching routing rule for the incoming notify is one-time, the open case is closed, including its pending scheduled messages and outbox entries. The routing rule decides this. The one-time notice is still written to the input log and scheduled once. Core already looks up the open case by source and subject, and should reuse that result instead of adding another lookup for one-time routes. Closing an open case because of a one-time routing rule sends the resolution notice to opted-in targets.

One-time remains a setting on the routing rule. A one-time route is a topic and severity that declares the one-time flag and defines its targets on level 0. If a notify's topic and severity has no configuration, log the missing config and write a message to `klaxoffCore.missingTopic`. Do not open a case. Drop the message. This replaces the earlier decision that an unconfigured topic and severity defaults to a case. One-time notices go through consolidation.

When an open case exists and the incoming notify's severity is less than or equal to the current case severity and `severitydecrease` is not set, processing stops there. It does not go on to the routing-rule or one-time decision. The repeat still writes only the input log. The one-time close above happens only when processing continues past this early exit.

If an open case receives a higher severity whose config is missing, drop that notify, report `klaxoffCore.missingTopic`, and leave the open case on its current severity.

`klaxoff.resolve` is a source resolve. It closes the open case with the same source and subject, and clears that case's pending messages, including outbox entries. A resolve with no matching open case is recorded and ignored. If a resolve arrives after its topic config is gone, log and ignore it. The case should already have been removed.

User ack and user resolve are actions on a case. A user resolve closes the case. Their architecture is TBD and is covered in #19.

### Severity order

Severity is a fixed ordered set owned by core, from lowest to highest: `info`, `warning`, `error`, `critical`. A notify whose severity is not one of these is invalid.

### Severity changes

The core message path stores the severity. A repeat only changes the underlying case row if the severity has changed. Otherwise the repeat leaves the open case unchanged, writes only to the input log, and queues no new send.

An unflagged repeat can only raise a case's severity. A repeat at the same or a lower severity leaves the case unchanged. This prevents a badly behaved source, or out-of-order messages, from flip-flopping schedules, for example an info message for under 25% disk and a critical message for under 5%.

Incoming messages have a boolean `severitydecrease` flag, which defaults to false. The only field name is `severitydecrease`. A source sets it when it believes an open case has improved. A flagged message lowers the severity only if its severity is actually lower than the case's current severity. If no case is open for that subject, the message opens one at its own severity. The notify `time` is not used to decide severity changes. Adapters that care about improvement, such as system status, are responsible for setting this flag.

When an open case exists and the incoming notify's severity is less than or equal to the current case severity and `severitydecrease` is not set, processing stops there. It does not go on to the routing-rule or one-time decision. The repeat still writes only the input log.

The HTTP adapter accepts only `severitydecrease`, not `severity_decrease`.

When severity changes, the case's start timestamp stays the same. The case is placed on the new severity's schedule by the time elapsed since that start. Every pending scheduled message for that case is deleted, and the new severity's schedule is started. There is no grace window that keeps imminent scheduled messages. Messages already in the outbox are left alone. Existing acks on a case are cleared only when the case's severity goes up. A severity decrease keeps the existing ack.

Repeat severity-change handling is implemented.

Core adapter-failure notices use this same path. A failure is `warning` and a dead adapter is `critical`, both with source `klaxoffCore` and subject `influent/<adapterName>`. A dead adapter's `critical` notice raises an open `warning` case.

### Escalation levels and scheduling

Escalation levels are 0 through 255. A schedule is the topic + severity routing definition. Each defined escalation level contains its routes (effluent targets) and the corresponding repeat timing, and the time from case open until the case moves to the next level. Many production schedules are expected to define only level 0. An effluent target is one destination published by an effluent adapter.

Klaxoff computes the current escalation level from the time elapsed since the case opened. When a schedule for an escalation level is started, it schedules a message immediately, unless a mute is in effect or a live ack blocks that target. After that it repeats at the defined intervals. This immediate start applies to opening a case, advancing to the next escalation level, and both severity upgrades and downgrades.

On a severity change, delete every pending scheduled message for that case and start the new severity's schedule. There is no grace window that keeps imminent scheduled messages. Messages already in the outbox are left alone. The case start timestamp still stays the same on a severity change, and the case is placed on the new severity's schedule by elapsed time since that start.

### Mutes

Mutes are defined per effluent target at each schedule and escalation level. An effluent target is one destination published by an effluent adapter.

A mute definition for an effluent target on a schedule and escalation level can contain rules. Those rules can overlap by day of week, date, or period. They are evaluated in order until a match drops the message. If no rule matches, the message is sent.

There is no separate mute-override mechanism. A severity and escalation level that should not be muted simply has no mute set for that target.

If the matching schedule and escalation level has a mute in effect for that target, no message is sent to that target. Check mutes before reattempting outbox entries.

When a mute ends, Klaxoff waits for the next scheduled repeat, the same way it does when an ack expires.

The time zone is stored in SQLite. There is no per-schedule time zone override. A future UI can handle that if desired. Mutes use the one stored server time zone.

### Acks

Users will be able to send acks to Klaxoff. The ack transport is still TBD in #19.

An ack covers only the case that was acked, on the effluent targets it names. It can name specific effluent targets or all effluent targets for that case. A topic can have many open cases. A case is still identified by source + subject.

Store an ack-received timestamp with the case for each acked target. An ack for a target that already has a live ack is ignored. The ack timeout is configured on each target of each level. There is no shared level ack timeout. A future UI can fill in a default. When the ack is older than that timeout, the ack is ignored and cleared. A timeout of 0 means acks are ignored for that target on that level. This replaces the earlier decision that the ack timeout is one value for the whole escalation level. See [docs/planning/topicConfigAndRouting.md](topicConfigAndRouting.md).

When an ack expires, Klaxoff waits for the next scheduled repeat. It does not notify immediately. Messages that would have been sent during a live ack are dropped and are not placed in a digest.

Existing acks on a case are cleared only when the case's severity goes up. A severity decrease keeps the existing ack.

### Consolidation

Consolidation is an optional maximum message density. It is per effluent target.

A target can have a cross-topic consolidation rule that applies across all topics. A schedule and escalation level can have its own consolidation rule for a target.

Precedence: if the routing rule or schedule declares that it does not want cross-topic consolidation, use that schedule's own consolidation rule. If that schedule has no consolidation rule, there is no consolidation. Otherwise, if the target has a cross-topic consolidation rule, that rule overrides the schedule rule. Otherwise use the schedule's own consolidation rule if one is set.

The routing rule itself can opt out of cross-topic consolidation, so a one-time routing rule can use that choice. A higher severity does not skip consolidation automatically. It can be configured to skip by having no schedule-level consolidation and opting out of cross-topic consolidation.

Messages beyond the density are held in `held_messages`, and a digest is produced. Digests keep each held notice's original held time via `held_at`. Duplicate messages in a digest are written once, with all of their timestamps noted. Core owns the density decision and holds the messages. Core summarizes digests, including summarizing repeats, before passing them to the effluent adapter. Effluent adapters format the summarized digest. Most effluent adapters will just join the summarized messages. Effluent adapters split only for channel-specific limits. Splitting is based on channel-specific limitations, such as an SMS character limit, not on whether a message is a digest. A digest indicates the individual message breaks so an adapter can split between those messages if it chooses. Only live targets are sent and consolidated.

A consolidation window is a fixed window that starts with the first message to that target under that consolidation rule. The digest is sent when the consolidation window ends. The digest counts as one message in the next consolidation window. If only one held message is left when the consolidation window ends, it is sent as a normal message rather than as a digest.

Held messages are dropped if the target is muted, if the target is acked, or if the case is closed. When a target is no longer defined or is declared dead, that target's held messages are also dropped. A held message can carry a resolution-notice flag. Closing the case does not drop a held resolution notice.

One-time notices go through consolidation. One-time remains a setting on the routing rule. If a notify's topic and severity has no configuration, log the missing config and write a message to `klaxoffCore.missingTopic`. Do not open a case. Drop the message.

### Resolution notices

The resolution-notice opt-in is set for each target on each level, not on the target itself. A mute blocks a resolution notice. An ack does not. Resolution notices go through consolidation. The title of the notice carries over to the resolution notice. Resolution notices carry `title` and drop `body`. The case stores `title` and `body` so every scheduled message for that case can be built from the case.

When a case closes, resolution notices use the opt-in flags on the case's current escalation level. Closing an open case because of a one-time routing rule sends the resolution notice to opted-in targets. Closing a case because its topic or severity config no longer exists does not send resolution notices. Normal case closes still send resolution notices when that target opted in.

## Implementation steps for #10

Each step is one commit and one sub-issue. Leave mutes, acks, user resolves, and consolidation to their later issues. If a small storage field is needed so later work can honor an existing decision, keep it minimal.

- 10.1 Fixed severity: accept only `info`, `warning`, `error`, and `critical`, lowest to highest. A notify whose severity is not one of these is invalid. Remove the `severity_decrease` alias from the HTTP adapter. The only field name is `severitydecrease`.
- 10.2 Severity changes: raise an open case on a higher severity. Lower it only when `severitydecrease` is set and the new severity is lower. When an open case exists and the incoming notify's severity is less than or equal to the current case severity and `severitydecrease` is not set, stop after writing the input log. Do not go on to the routing-rule or one-time decision. Keep the case's start timestamp. If no case is open, a flagged notify opens one at its own severity. Do not use notify time to decide severity changes. Core adapter-failure notices use this same path, so a dead adapter's `critical` notice should raise an open `warning` case.
- 10.3 One-time close: when an allowed notify matches a one-time routing rule and a case is open, close that case using the open-case lookup core already did. Clear that case's pending scheduled messages and outbox entries. The one-time notice is still logged and scheduled once. This happens only after the early exit in 10.2.
- 10.4 Schedule placement: escalation levels are 0 through 255. Compute the current escalation level from the time elapsed since the case opened. Starting a level schedules a message immediately. On a severity change, delete every pending scheduled message for that case and start the new severity's schedule immediately. Leave messages already in the outbox alone. Until #11 defines the full schedule configuration, read only the minimum needed from the existing interim topic configuration, and a case with no schedule stays on level 0. Do not build the full escalation scheduler (#17/#18) or the full topic configuration (#11/#12).
- 10.5 Resolution notices: the resolution-notice opt-in is set for each target on each level, off by default. When a source resolve or a one-time route closes a case, queue a resolution notice for the opted-in targets on the case's current escalation level. A held resolution notice carries a resolution-notice flag so closing the case does not drop it. The #10 implementation still read a flag on the target itself; moving that opt-in onto each target on each level was later work in #12, and that move is implemented.

## Open questions

These items are still undecided, or are left for later.

- User ack transport, and user resolve architecture, are TBD and covered in #19.
- Full table schemas will be handled later.
