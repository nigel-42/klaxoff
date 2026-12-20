# Klaxoff design

This document records architecture decisions agreed so far for Klaxoff, an alerts and notifications routing core. Agreed decisions are listed first. Open questions are listed separately. Nothing here should be read as a decision beyond what has been agreed.

The owner uses **influent** for inputs and **effluent** for outputs. Those terms are used below.

## Agreed decisions

### Scope

Klaxoff is a core routing service for alerts and notifications.

Initial use cases:

- System status for network infrastructure, hypervisors, and containers
- Personal reminders for chores and personal development

More use cases will be added later.

Separate projects for collecting status and for configuring reminders are out of scope. The reminders project sends a message when a reminder comes due. This service only routes that message.

### Language and deployment

- All core code is in Go.
- Pure Go container images are ideal.
- Deployment is Docker Compose for now, as one core microservice.

### Scale

- About 60 messages per minute would be a lot for expected production volume.
- Production has about 100 recipient + channel + topic targets.
- The design should be able to scale to thousands of those targets, for example behind SQS or similar.
- There is a single operator.

### Influent (inputs)

The core exposes no input of its own. Every input adapter implements one Go interface. An adapter receives messages in its own way, translates them into the internal format, and hands them to the core.

The first version has only the HTTP input adapter, built against the plugin interface so pluggability is validated early. CloudEvents and SQS input adapters come later. Custom message sources will likely use CloudEvents.

Adapters can run side by side, each with its own handling for its source.

### Internal message

The internal schema aligns with CloudEvents naming where reasonable. CloudEvents is not used in the first version, but a later CloudEvents input adapter should mostly pass fields through.

Incoming messages are either notifications or user actions. User actions are kept separate from notifications because they come from recipients and carry different fields.

#### Notification

A notification has type `klaxoff.notify`, or `klaxoff.resolve` for a source resolve.

- `id`: unique message ID, for diagnostics and logs. In CloudEvents, source + id identifies an event.
- `source`: who sent it, and part of the correlation match. CloudEvents source is a URI reference, so URI-style names are preferred.
- `type`: the message kind. Values are `klaxoff.notify`, `klaxoff.resolve`, `klaxoff.ack`, and `klaxoff.userresolve`. CloudEvents recommends a reverse-DNS prefix, which can be adopted later.
- `subject`: the correlation key, a stable string chosen by the source. Matching uses source + subject.
- `time`: when the source says it happened (`occurred_at`).
- `topic`: extension attribute, a dotted path such as `wife.chores`.
- `severity`: extension attribute, required for notify.
- `severitydecrease`: extension attribute, boolean, defaults to false.
- `data`: holds `title`, `body`, and an optional map of extra fields that output channels can use.
- `received_at`: set by Klaxoff when the message arrives, not sent by the source.

#### User action

A user action has type `klaxoff.ack` or `klaxoff.userresolve`.

- `id`, `source`, `type`, `time`, and `received_at`.
- The incident, identified by `source` + `subject`, or by an incident ID that Klaxoff included in the notification.
- `target`: the recipient and channel the ack applies to, since an ack mutes one target.
- `actor`: who took the action, if known.

#### CloudEvents mapping

`id`, `source`, `type`, `subject`, and `time` are built-in CloudEvents attributes. `specversion`, `datacontenttype`, and `dataschema` are CloudEvents plumbing handled by a future CloudEvents adapter. `topic`, `severity`, `severitydecrease`, `target`, and `actor` would be extension attributes. Extension names use lowercase letters and digits only. A target made of two parts may be stored as one string or in `data`.

#### Delivery record

A delivery record is the outgoing log of a send. It holds the incident, the target, the escalation level, the time, and the result (`sent`, `failed`, or dropped by a mute), plus a delivery receipt when the channel provides one. Delivery records are internal logs and do not need to follow CloudEvents.

The outgoing channel structure will likely depend on the channel.

### Incoming message kinds

`klaxoff.notify` is a normal alert or reminder. If no incident is open for its source and subject, it opens one, records a start timestamp, and starts routing and escalation. If one is already open, it is a repeat, and the existing incident and its escalation continue.

`klaxoff.resolve` is a source resolve. It says the condition has cleared, which matters for system status. It closes the open incident with the same source and subject. A resolve with no matching open incident is recorded and ignored.

`klaxoff.ack` and `klaxoff.userresolve` are user actions on an incident. A user resolve closes the incident. For example, a user may resolve a critical incident that has since dropped to warning, and a later report opens a new incident.

Most notifications are one-time, or are cleared by a user ack or resolve. System status needs clearing from the source.

### Authentication

Both influent messages and user acks and resolves must be authenticated. Sources authenticate with an API key. Users authenticate acks and resolves with tokens.

### Correlation keys

The influent source chooses the key, stored as `subject`. It is a plain, stable string, not a hash of the title or body, because that text can change while the problem stays the same. Example: `hypervisor1/disk6/low-space`.

Matching uses source plus subject, so different sources cannot collide.

The active incidents table holds one open incident per source and subject. Resolving removes the incident from the active table. A later message with the same source and subject then opens a new incident. History of resolved incidents lives in the input and output logs and does not affect matching. See [Logs and history](#logs-and-history).

Repeats are normal for both system status and reminders, so both should send a subject.

The correlation key only identifies the incident. Routing does not depend on it.

### Topics

Topics are dotted hierarchies, such as `wife.chores.kitchen`. They stay coarse and are used for routing. Routing is based on severity. Topics are not very granular.

Each topic and subtopic stores its own full configuration definition. Klaxoff reads a topic's full config directly and does not compute inheritance at runtime.

Future UIs will offer inheritance and overrides as a convenience: settings on `wife` become defaults for subtopics, sub-subtopics take defaults from one level up, and any level can override. The UI writes out the full config for each topic. Changing a parent in the UI does not reach children unless the UI copies the change down.

Topic configuration includes routing targets, escalation policies, mute schedules, and ack limits.

### Severity changes

An unflagged repeat can only raise an incident's severity. A repeat at the same or a lower severity leaves the incident unchanged. This prevents a badly behaved source, or out-of-order messages, from flip-flopping curves, for example an info message for under 25% disk and a critical message for under 5%.

Incoming messages have a boolean `severitydecrease` flag, which defaults to false. A source sets it when it believes an active incident has improved. A flagged message lowers the severity only if its severity is actually lower than the incident's current severity. If no incident is open for that subject, the message opens one at its own severity.

When severity changes, the incident's start timestamp stays the same. The incident moves to the curve for the new severity and is positioned by the time elapsed since the start, so it is the same distance along the new curve.

If the elapsed time is past the end of the new curve, the incident goes to that curve's final level and notifies right away.

### Standards

- The internal schema aligns with CloudEvents naming where reasonable. CloudEvents is not used in the first version.
- CloudEvents is a candidate envelope for later input adapters. Custom message sources will likely use CloudEvents.
- The Prometheus Alertmanager webhook format could be translated by an input plugin.

These formats are not required in the first version, which has only the HTTP input adapter.

### Effluent (outputs)

Effluent is handled by modular channel plugins that are easy to add, disable, or remove.

Day-one targets:

- SNS / SQS
- SMTP relay

Targets to add soon after:

- LED matrix
- Chat bot

Targets are mostly people and devices. The modular design should be able to reach anything.

The slog effluent channel, which writes notifications as log messages, is the first effluent channel to build, before SMTP. It is a debug and proof-of-concept channel, and quicker than SMTP for the alpha version.

Each send is recorded as a delivery record. See [Internal message](#internal-message) and [Logs and history](#logs-and-history).

### Plugin loading

Plugins are compiled into the binary and registered at startup behind small Go interfaces. That keeps images pure Go. Input adapters use the same approach: every adapter implements one Go interface.

gRPC or separate plugin processes (for example go-plugin) may come later if channels need to be deployed independently.

### Storage

- SQLite is the store.
- SQLite is kept behind a Go interface so the store stays database-agnostic.
- Settings specific to each plugin are stored as JSON blobs that the plugin validates.
- The active incidents table holds one open incident per source and subject. Resolving removes the incident from that table.
- Each topic and subtopic stores its own full configuration definition.
- Each escalation level of each severity curve stores its own full definition, including its targets and the notification frequency for each target.

### Configuration

Static settings live in a config file. These include:

- enabled plugins
- server time zone

Settings such as the HTTP port belong to the influent plugin, not the core config.

The following live in SQLite, so a future GUI or config API project can edit them:

- routing rules
- recipient and channel targets
- mute schedules
- escalation policies, with a full definition stored on each escalation level of each severity curve
- ack limits
- topic configuration, stored in full on each topic and subtopic

Retention for input and output logs is a setting.

### Reliability

The core saves each message durably, then tells the adapter it is safe to acknowledge.

- An HTTP adapter responds after the save.
- An SQS adapter deletes the queue message after the save.

### Failed deliveries

Escalation alone is not enough to cover a failed send. A critical alert that repeats every hour could go unseen for a full hour if the first send failed.

Failed outbound sends are retried. A background worker, for example a goroutine, waits for a backoff and then sends the message again. Retry details, such as backoff and limits, are defined per effluent channel.

**To consider during implementation:** outbound message queueing has important design consequences. Consider it carefully during implementation. See [Open questions](#open-questions).

### Logs and history

Klaxoff records all inputs and all outputs. Outputs are delivery records.

Records are pruned periodically so the logs do not grow without bound. Retention is a setting, and pruning runs on a schedule inside the core.

These logs are diagnostic in the current design and do not drive incident matching, so pruning does not affect escalation.

History of resolved incidents lives in these input and output logs.

### Escalation

Escalation state is kept server-side.

Each escalating message is an incident with a current level, a next-escalation time, and a start timestamp. An open incident stays in the active incidents table until it is resolved.

A scheduler advances levels over time, following curves that depend on severity, and routes the message again at each level. Position on a curve is based on elapsed time since the incident start.

Each escalation level of each severity curve has a full definition, including its targets and the notification frequency for each target. As with topics, Klaxoff itself stays simple and reads these full definitions directly. Convenience features such as inheritance or overrides belong in a future UI.

Stored timestamps let Klaxoff recover escalation state after a restart, because escalation position is based on elapsed time since the incident start. How that recovery is implemented is left for later. One possible approach, not a decision, is a process that periodically checks the active incidents table and sets or removes timers based on the next messages due.

A `klaxoff.notify` opens an incident when none is open for that source and subject. Repeats continue the existing incident and its escalation. Source `klaxoff.resolve` and user `klaxoff.userresolve` close the incident.

Recipients acknowledge or resolve incidents through influent plugins, such as a callback link or a chat bot reply. User acks and resolves must be authenticated. See [Authentication](#authentication).

Acknowledgements and resolution confirmation are required. Delivery receipts are nice to have for channels that support them. Logging is wanted, and is covered by the input and output logs.

### Acknowledgements

An ack is a temporary mute for one target. Its limits depend on severity and escalation level, and those limits are part of topic configuration. These examples are theoretical: a water reminder can be acked for 24 hours at any severity or level, while a core infrastructure alert can be acked for 1 hour during its first 4 escalation levels and after that can only be resolved.

A user ack names the target it applies to. While muted, the escalation clock keeps running, because position is based on elapsed time since the start. When the mute ends, escalation continues from the level the incident has reached by then.

### Muting

Mute settings are per recipient + channel and per topic.

Rules can overlap by day of week, date, or period. They are evaluated in order until a match drops the message. If no rule matches, the message is sent.

Severity can override muting per topic.

The time zone is a server config and can be overridden per schedule.

An ack is a separate, temporary mute for one target. See [Acknowledgements](#acknowledgements).

## Open questions

These items are still undecided, or are left for implementation.

- Outbound message queueing has important design consequences and should be considered carefully during implementation.
- How Klaxoff recovers escalation timers after a restart is an implementation detail. A process that periodically checks the active incidents table and sets or removes timers based on the next messages due is a possible approach, not a decision.
