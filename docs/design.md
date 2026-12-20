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

The internal message carries:

- topic
- severity
- source
- title
- body
- timestamps
- a correlation key
- a boolean severity-decrease flag

Every incoming message carries a correlation key. Incoming messages also have kinds, described in [Incoming message kinds](#incoming-message-kinds).

The outgoing structure will likely depend on the channel.

The exact internal message schema is not yet decided. See [Open questions](#open-questions).

### Incoming message kinds

`notify` is a normal alert or reminder. If no incident is open for its source and correlation key, it opens one, records a start timestamp, and starts routing and escalation. If one is already open, it is a repeat, and the existing incident and its escalation continue.

Source `resolve` says the condition has cleared, which matters for system status. It closes the open incident with the same source and key. A resolve with no matching open incident is recorded and ignored.

User `ack` and `resolve` actions act on an incident. A user resolve closes the incident. For example, a user may resolve a critical incident that has since dropped to warning, and a later report opens a new incident.

Most notifications are one-time, or are cleared by a user ack or resolve. System status needs clearing from the source.

### Correlation keys

The influent source chooses the key. It is a plain, stable string, not a hash of the subject, because subject text can change while the problem stays the same. Example: `hypervisor1/disk6/low-space`.

Matching uses source plus key, so different sources cannot collide.

The active incidents table holds one open incident per source and key. Resolving removes the incident from the active table. A later message with the same source and key then opens a new incident. Keeping resolved incidents elsewhere as history is a separate choice and does not affect matching. See [Open questions](#open-questions).

Repeats are normal for both system status and reminders, so both should send a key.

The correlation key only identifies the incident. Routing does not depend on it.

### Topics

Topics stay coarse, such as `homelab.storage` or `wife.chores`, and are used for routing. Routing is based on severity, with hierarchical topics that inherit configuration and allow overrides, but topics are not very granular.

The details of topic hierarchy, inheritance, and overrides are still open. See [Open questions](#open-questions).

### Severity changes

An unflagged repeat can only raise an incident's severity. A repeat at the same or a lower severity leaves the incident unchanged. This prevents a badly behaved source, or out-of-order messages, from flip-flopping curves, for example an info message for under 25% disk and a critical message for under 5%.

Incoming messages have a boolean severity-decrease flag. A source sets it when it believes an active incident has improved. A flagged message lowers the severity only if its severity is actually lower than the incident's current severity. If no incident is open for that key, the message opens one at its own severity.

When severity changes, the incident's start timestamp stays the same. The incident moves to the curve for the new severity and is positioned by the time elapsed since the start, so it is the same distance along the new curve.

If the elapsed time is past the end of the new curve, the incident goes to that curve's final level and notifies right away.

### Standards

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

### Plugin loading

Plugins are compiled into the binary and registered at startup behind small Go interfaces. That keeps images pure Go. Input adapters use the same approach: every adapter implements one Go interface.

gRPC or separate plugin processes (for example go-plugin) may come later if channels need to be deployed independently.

### Storage

- SQLite is the store.
- SQLite is kept behind a Go interface so it could move to Postgres later.
- Settings specific to each plugin are stored as JSON blobs that the plugin validates.
- The active incidents table holds one open incident per source and correlation key. Resolving removes the incident from that table.

### Configuration

Static settings live in a config file. These include:

- enabled plugins
- ports
- server time zone

The following live in SQLite, so a future GUI or config API project can edit them:

- routing rules
- recipient and channel targets
- mute schedules
- escalation policies

### Reliability

The core saves each message durably, then tells the adapter it is safe to acknowledge.

- An HTTP adapter responds after the save.
- An SQS adapter deletes the queue message after the save.

### Escalation

Escalation state is kept server-side.

Each escalating message is an incident with a current level, a next-escalation time, and a start timestamp. An open incident stays in the active incidents table until it is resolved.

A scheduler advances levels over time, following curves that depend on severity, and routes the message again at each level. Position on a curve is based on elapsed time since the incident start.

A `notify` opens an incident when none is open for that source and correlation key. Repeats continue the existing incident and its escalation. Source `resolve` and user `resolve` close the incident.

Recipients acknowledge or resolve incidents through influent plugins, such as a callback link or a chat bot reply.

Acknowledgements and resolution confirmation are required. Delivery receipts are nice to have for channels that support them. Logging is wanted.

### Acknowledgements

An ack is a temporary mute for one target. Its limits depend on severity and escalation level. These examples are theoretical: a water reminder can be acked for 24 hours at any severity or level, while a core infrastructure alert can be acked for 1 hour during its first 4 escalation levels and after that can only be resolved.

While muted, the escalation clock keeps running, because position is based on elapsed time since the start. When the mute ends, escalation continues from the level the incident has reached by then.

### Muting

Mute settings are per recipient + channel and per topic.

Rules can overlap by day of week, date, or period. They are evaluated in order until a match drops the message. If no rule matches, the message is sent.

Severity can override muting per topic.

The time zone is a server config and can be overridden per schedule.

An ack is a separate, temporary mute for one target. See [Acknowledgements](#acknowledgements).

## Open questions

These items are still undecided.

- The exact internal message schema.
- Whether resolved incidents are kept as history.
- Topics are hierarchical, with inheritance and overrides, but the details of that model are still open.
