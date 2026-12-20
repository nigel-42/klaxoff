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

Influent is handled by pluggable input adapters. For example, an HTTP API and an SQS consumer can run side by side, each with its own handling for its source.

Each adapter converts what it receives into one internal message format.

### Internal message

The internal message carries:

- topic
- severity
- source
- title
- body
- timestamps
- a dedup / correlation key

The outgoing structure will likely depend on the channel.

The exact internal message schema is not yet decided. See [Open questions](#open-questions).

### Standards

- CloudEvents is a candidate envelope at the edges, accepted through an input plugin.
- The Prometheus Alertmanager webhook format could be translated by an input plugin.

These are candidates and possible translations. They are not yet required formats.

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

Plugins are compiled into the binary and registered at startup behind small Go interfaces. That keeps images pure Go.

gRPC or separate plugin processes (for example go-plugin) may come later if channels need to be deployed independently.

### Storage

- SQLite is the store.
- SQLite is kept behind a Go interface so it could move to Postgres later.
- Settings specific to each plugin are stored as JSON blobs that the plugin validates.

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

The core saves each message durably before acknowledging the influent.

- For HTTP, it responds only after the save.
- For SQS, it deletes the queue message only after the save.

### Escalation

Escalation state is kept server-side.

Each escalating message is an incident with:

- a state: open, acknowledged, or resolved
- a current level
- a next-escalation time

A scheduler advances levels over time, following curves that depend on severity, and routes the message again at each level.

Recipients acknowledge or resolve incidents through influent plugins, such as a callback link or a chat bot reply.

Acknowledgements and resolution confirmation are required. Delivery receipts are nice to have for channels that support them. Logging is wanted.

### Muting

Mute settings are per recipient + channel and per topic.

Rules can overlap by day of week, date, or period. They are evaluated in order until a match drops the message. If no rule matches, the message is sent.

Severity can override muting per topic.

The time zone is a server config and can be overridden per schedule.

### Deferred

Deduplication and grouping of repeated alerts will be handled if it becomes a problem.

## Open questions

These items are still undecided.

- How influent messages arrive is undecided, though pluggable input adapters are the direction.
- Whether incoming messages should carry a "resolved" state.
- Whether topics are hierarchical (suspected) or not.
- The exact internal message schema.
