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
- Klaxoff is a single Go executable. Enabled adapters run as in-process goroutines managed by core. There are no separate OS subprocesses, and no distributed IPC or gRPC plugin architecture.
- Pure Go container images are ideal. Builds use `CGO_ENABLED=0` and `modernc.org/sqlite`.
- Deployment is Docker Compose for now, as one core microservice.
- The runtime image is `gcr.io/distroless/static-debian12:nonroot`. The image has no shell, so container health checks use a built-in `klaxoff healthcheck` subcommand that calls `GET /core/health` on the configured `api_listen`. Wildcard listen hosts are dialed on loopback. An empty `api_listen` disables the admin API, and the healthcheck then fails with a clear error.
- Published platforms are `linux/amd64` and `linux/arm64`. Images are published to GHCR at `ghcr.io/nigel-42/klaxoff` and stay private. Pulling requires `docker login ghcr.io` with a personal access token that has `read:packages`.
- Image tags are `main` and `sha-<short>` on every push to `main`, and semver tags `1.2.3` and `1.2` on `v*` git tags. There is no `latest` tag before Klaxoff 1.0.
- Contributors can run tests and produce a binary with Docker and no local Go toolchain: `docker build --target test .` and `docker build --target build --output type=local,dest=./bin .`.
- In-container defaults, set by the image environment and not by changing binary defaults: SQLite on a `/data` volume (`/data/klaxoff.db`), config at `/etc/klaxoff/klaxoff.yaml`, and admin API listen `0.0.0.0:8082`. The binary default for `api_listen` stays `127.0.0.1:8082`. Example configs leave values that already have defaults unset. See [docs/planning/dockerization.md](planning/dockerization.md).

### Scale

- About 60 messages per minute would be a lot for expected production volume.
- Production has about 100 recipient + target + topic destinations.
- The design should be able to scale to thousands of those targets, for example behind SQS or similar.
- There is a single operator.

### Influent (inputs)

The core exposes no notice input of its own. A post-launch HTTP configuration and status API is separate from influent notice intake; see [Configuration](#configuration) and [docs/planning/coreAndAdapterConfigInterface.md](planning/coreAndAdapterConfigInterface.md). Both `influent.Adapter` and `effluent.Adapter` share the same lifecycle methods: `Name() string`, `Prepare(ctx context.Context, opts Options) error`, `Start(ctx context.Context) error`, `Health(ctx context.Context) error`, and `ValidateConfig(raw json.RawMessage) (json.RawMessage, error)`. `Prepare` runs before the run loop so startup, config, and bind errors fail launch. `influent.Sink` lives in `influent.Options`, matching `effluent.Options` holding `ReceiptSink`, so `Start(ctx context.Context) error` has the same signature on both sides. An adapter receives messages in its own way, translates them into the internal format, and calls `opts.Sink.Submit(ctx, notice)`. A nil error from Submit means it is safe to acknowledge. Distinct error types tell the adapter whether to reject the message as invalid, or ask for a retry because the failure is temporary, for example for HTTP responses.

`influent.Options` includes a `SourcePublisher` with `PublishSources(ctx context.Context, sources []string) error`. Core binds the adapter's own name when constructing `Options`. Core owns the single transactional write replacing that adapter's published source list. If the write fails, core emits `klaxoffCore.sourceUpdateFailure` at warning severity and returns the error. Adapters can invoke `PublishSources` during `Prepare`, on config reload, or on their own at any time while running.

An optional `ConfigAPIProvider` interface lets an adapter register its own config routes with `RegisterConfigRoutes(mux *http.ServeMux)`. The central API server mounts those routes under `/influent/{name}/` or `/effluent/{name}/` with `http.StripPrefix`. Core stays blind to adapter config schemas. Runtime config changes reload in place under the adapter mutex and publish immediately. They do not drop or rebind the adapter notice listener. A full adapter restart stays available through the core API.

`influent.Adapter` remains the source-only interface. An optional `influent.UserActionAdapter` interface declares user-action support with `FormatAction(ctx context.Context, req ActionFormatRequest) (string, error)`. `influent.Options` also provides `ActionSink`, which submits `UserAction{Kind: "ack" | "resolve", Token: string, Actor: string}`, and `AckSourcePublisher` with `PublishAckSources(ctx context.Context, ackSources []string) error`. Core binds the adapter's own name when constructing `Options`. `ack_sources` is stored in its own table, separate from notice `sources`. Core owns the single transactional write replacing that adapter's published `ackSources`. If `PublishAckSources` fails, core emits `klaxoffCore.ackSourceUpdateFailure` at warning severity and returns the error. An influent adapter can be source-only, user-action-only, or dual. See [docs/planning/acks.md](planning/acks.md).

The first version has the `http` source-only input adapter, built against the plugin interface so pluggability is validated early, and the `http-ack` dual adapter for user actions. CloudEvents and SQS input adapters come later. Custom message sources will likely use CloudEvents.

Adapters can run side by side, each with its own handling for its source.

The HTTP adapter is named `http`. It remains source-only. It serves plain HTTP on a configurable `listen` address, default `:8080`. TLS is left to a reverse proxy for v1. It accepts notices at `POST /v1/notices` as strict `core.Notice` JSON, and exposes unauthenticated `GET /healthz`, which returns `{"status":"ok"}`. The request body size limit is 1 MiB. A successful durable save returns `202 Accepted` with body `{"status":"accepted"}`. Bad JSON or an invalid notice returns `400 Bad Request`. The HTTP influent adapter removes support for extra, both at the top level and inside data, so extra is rejected like any other unknown field. A missing or invalid API key returns `401 Unauthorized`. A source mismatch returns `403 Forbidden`. A temporary failure returns `503 Service Unavailable`.

The `http-ack` adapter is a separate dual influent adapter. It implements `UserActionAdapter` and publishes both `sources` and `ackSources`. The default listen address is `:8081`. Each `ackSource` has a `base_url` so `FormatAction` builds full action URLs. It keeps `POST /v1/notices` and `GET /healthz` like `http`. `GET /v1/ack/{token}` and `GET /v1/resolve/{token}` render a small HTML confirmation page that submits `POST /v1/ack/{token}` or `POST /v1/resolve/{token}`, so link-preview bots do not mutate state on `GET`. Those `POST` routes can also be called directly.

Influent adapter contracts are in [docs/reference/influent-adapter-interface.md](reference/influent-adapter-interface.md). Effluent adapter contracts are in [docs/reference/effluent-adapter-interface.md](reference/effluent-adapter-interface.md). Built-in adapters are in [docs/reference/builtin-adapters.md](reference/builtin-adapters.md). The reference index is [docs/reference/README.md](reference/README.md).

### Internal message

The internal schema aligns with CloudEvents naming where reasonable. CloudEvents is not used in the first version, but a later CloudEvents input adapter should mostly pass fields through.

The required message types from influent adapters are `klaxoff.notify` (notice) and `klaxoff.resolve` (resolved). Users also have a resolved message type and an ack message type. Those user message types are kept separate from adapter notices because they come from recipients and carry different fields. Their architecture is recorded in #19. See [docs/planning/acks.md](planning/acks.md).

#### Notice

A notice has type `klaxoff.notify`, or `klaxoff.resolve` for a source resolve. Resolve is its own message type. There is no resolved flag.

- `id`: unique message ID, for diagnostics and logs. In CloudEvents, source + id identifies an event.
- `source`: who sent it, and part of the correlation match. CloudEvents source is a URI reference, so URI-style names are preferred.
- `type`: the message kind. Required influent adapter values are `klaxoff.notify` and `klaxoff.resolve`. CloudEvents recommends a reverse-DNS prefix, which can be adopted later.
- `subject`: the correlation key, a stable string chosen by the source. Matching uses source + subject.
- `time`: when the source says it happened (`occurred_at`).
- `topic`: extension attribute, a dotted path such as `wife.chores`.
- `severity`: extension attribute, required for notify. Severity is a fixed ordered set owned by core, from lowest to highest: `info`, `warning`, `error`, `critical`. A notify whose severity is not one of these is invalid.
- `severitydecrease`: extension attribute, boolean, defaults to false. This is the only field name. `severitydecrease` stays an input-only flag and is not delivered.
- `data`: holds `title` and `body`. The notice no longer has an extra field for undeclared fields. Extra is rejected like any other unknown field. Klaxoff is a message routing and scheduling system, not for control signals. Someone who wants to carry something else can put JSON in the body. Extra can be added later if it is needed.
- `received_at`: set by Klaxoff when the message arrives, not sent by the source.

#### User action

Users have a resolved message type and an ack message type. The current names are `klaxoff.userresolve` and `klaxoff.ack`. These are not required influent adapter message types. See [docs/planning/acks.md](planning/acks.md).

A user action is submitted through `influent.ActionSink` as `UserAction{Kind: "ack" | "resolve", Token: string, Actor: string}`. The action token identifies the case and the effluent target that received it. In v1, an ack token acks only that target. Configurable "this target vs. all targets" acks are deferred to post-1.0. `actor` is who took the action, if known.

Source resolve is authenticated by the source's credentials and identifies the case by `(source, subject)`. User resolve is authenticated by the action token, identifies the case from the token, and records `klaxoff.userresolve` plus optional `actor` in the input log.

#### CloudEvents mapping

`id`, `source`, `type`, `subject`, and `time` are built-in CloudEvents attributes. `specversion`, `datacontenttype`, and `dataschema` are CloudEvents plumbing handled by a future CloudEvents adapter. `topic`, `severity`, `severitydecrease`, `target`, and `actor` would be extension attributes. Extension names use lowercase letters and digits only. A target made of two parts may be stored as one string or in `data`.

#### Delivery record

A delivery record is the outgoing log of a send. It holds the case, the target, the escalation level, the time, and the result (`sent`, `failed`, or dropped by a mute), plus a delivery receipt when the adapter provides one. Every send attempt, including failures and retries, is written to the output log. The output log records one row for each send attempt, including when the delivery is a digest that covers several cases. A digest's output-log row leaves `case_id` empty. Delivery records are internal logs and do not need to follow CloudEvents.

The outgoing delivery structure will likely depend on the target.

### Incoming message kinds

`klaxoff.notify` is a normal alert or reminder. If no case is open for its source and subject, it opens one, records a start timestamp, and starts routing and escalation. If one is already open, it is a repeat. A repeat only changes the underlying case row if the severity has changed. Otherwise the repeat leaves the open case unchanged, writes only to the input log, and queues no new send.

When an open case exists and the incoming notify's severity is less than or equal to the current case severity and `severitydecrease` is not set, processing stops there. It does not go on to the routing-rule or one-time decision. The repeat still writes only the input log.

A routing rule is a topic + severity combination. One-time versus case is decided by Klaxoff from the routing rule when a `klaxoff.notify` arrives. One-time versus case is set per routing rule, not per topic alone, so for example info on a topic can be one-time while critical on the same topic is a case. Incoming notices carry no one-time flag or field. Klaxoff, as router and scheduler, owns that decision. The only difference is that a one-time notice is not written to the cases table, because there is nothing to resolve. It still gets the input log entry and a scheduled message for each target on level 0.

If a case is already open and the matching routing rule for the incoming notify is one-time, the open case is closed, including its pending scheduled messages and outbox entries. The routing rule decides this. The one-time notice is still written to the input log and scheduled once. Core already looks up the open case by source and subject, and should reuse that result instead of adding another lookup for one-time routes. This close happens only when processing continues past the early exit above.

If a notify's topic and severity has no configuration, log the missing config and write a message to `klaxoffCore.missingTopic`. Do not open a case. Drop the message. The internal missing-config notice uses warning severity. This replaces the earlier decision that an unconfigured topic/severity defaults to a case. If an open case receives a higher severity whose config is missing, drop that notify, report `klaxoffCore.missingTopic`, and leave the open case on its current severity. See [docs/planning/topicConfigAndRouting.md](planning/topicConfigAndRouting.md).

`klaxoff.resolve` is a source resolve. It says the condition has cleared, which matters for system status. It closes the open case with the same source and subject, and clears that case's pending messages, including outbox entries. A resolve with no matching open case is recorded and ignored. If a resolve arrives after its topic config is gone, log and ignore it. The case should already have been removed.

A one-time route is a topic and severity that declares the one-time flag and defines its targets on level 0. One-time routes use the same SQL data structure as repeat messages. Do not require or consult the repeat intervals on targets for one-time flagged schedules.

What the durable save writes depends on the notice. A configured `klaxoff.notify` with no open case gets the input log entry, a new case, and a scheduled message due now for each target on the matching level. A notify whose topic and severity has no configuration is logged, dropped, reported on `klaxoffCore.missingTopic`, and does not open a case. If an open case receives a higher severity whose config is missing, that notify is dropped, `klaxoffCore.missingTopic` is reported, and the open case stays on its current severity. The core message path stores the severity. A repeat only changes the underlying case row if the severity has changed. Otherwise the repeat leaves the open case unchanged, writes only to the input log, and queues no new send. An unflagged repeat whose severity is less than or equal to the current case severity stops after the input log and does not reach the routing-rule or one-time decision. A one-time notice is not written to the cases table, and gets the log entry and a scheduled message for each target on level 0. If a case is already open and the matching routing rule is one-time, that open case is closed, including its pending scheduled messages and outbox entries. A `klaxoff.resolve` closes the case and clears its pending messages, including outbox entries. A resolve with no matching case is recorded and ignored. If a resolve arrives after its topic config is gone, log and ignore it.

User ack and user resolve are actions on a case. A user resolve closes the case. For example, a user may resolve a critical case that has since dropped to warning, and a later report opens a new case. Both source `klaxoff.resolve` and user resolve (`klaxoff.userresolve`) funnel into the same internal `closeCase` path: closing the case, dropping pending scheduled, outbox, and held messages, and sending resolution notices to opted-in targets on the current level. A front end can also ack or resolve an open case through the config API: `POST /core/cases/{id}/ack` names `adapter` and `target` and applies the same ack effects as a token ack, and `POST /core/cases/{id}/resolve` writes `klaxoff.userresolve` and closes the case through `closeCase`. See [docs/planning/acks.md](planning/acks.md) and [docs/planning/coreAndAdapterConfigInterface.md](planning/coreAndAdapterConfigInterface.md).

Most notices are one-time, or are cleared by a source resolve, a user resolve, or a one-time routing rule that closes an open case. An ack does not close a case. System status needs clearing from the source.

### Authentication

Both influent messages and user acks and resolves must be authenticated. Sources authenticate with an API key. Users authenticate acks and resolves with tokens.

The HTTP adapter reads the source API key from `Authorization: Bearer <key>`. Keys are stored in `influent_adapter_config` as individually salted SHA-256 hashes, with a random salt per key and a constant-time compare. Each key entry has a stable `id` and is bound to one or more allowed `source` values. `id` is part of `blob_version` 1. An omitted `id` is generated on load or save so existing configs remain valid. A missing or invalid key is unauthorized. A valid key used with a source it is not bound to is forbidden. Config API reads never return plaintext keys, salts, or hashes.

The post-launch config API uses optional bearer-token auth. Launch setting `api_token` defaults to empty, which means no API auth for same-host Docker. When `api_token` is non-empty, config API routes except `GET /core/health` require `Authorization: Bearer <token>`, checked in constant time, and return `401` otherwise. `GET /core/health` stays unauthenticated so orchestrators can probe it.

The HTTP adapter package can generate a high-entropy random API key and its salted hash entry. Adapter CLI commands live in the adapter and register through a generic facility. Core only dispatches. Invocation is `klaxoff <influent|effluent> <adapter> <command>`. Keygen is `klaxoff influent http keygen --source <source>`. Adapter CLI commands work even if the adapter is not enabled and do not need the database. The slog effluent adapter needs no adapter CLI commands. `influent_setup.http` accepts either plaintext keys or pre-hashed entries. A plaintext key is salted and hashed before it is written, so SQLite never stores plaintext.

### Correlation keys

The influent source chooses the key, stored as `subject`. It is a plain, stable string, not a hash of the title or body, because that text can change while the problem stays the same. Example: `hypervisor1/disk6/low-space`.

Matching uses source plus subject, so different sources cannot collide.

The cases table holds one open case per source and subject. Lookup of an open case uses source and subject. The `cases` table stores notice content alongside its identity and escalation state: notice `id`, sender `time`, `received_at`, `title`, and `body`. Every scheduled message for that case, including repeats, escalations, and resolution notices, can be built from the case. When a case is resolved, by a user or by the source, the case is removed from the cases table, along with any scheduled messages and outbox entries for that case. A later message with the same source and subject then opens a new case. History of resolved cases lives in the input and output logs and does not affect matching. See [Logs and history](#logs-and-history).

Repeats are normal for both system status and reminders, so both should send a subject.

The correlation key only identifies the case. Routing does not depend on it.

### Topics

Topics are dotted hierarchies, such as `wife.chores.kitchen`. They stay coarse and are used for routing. Routing is based on severity. Topics are not very granular.

Each topic and subtopic stores its own full configuration definition. Topics are stored by full dotted name and do not nest in storage. Klaxoff reads a topic's full config directly and does not compute inheritance at runtime.

Future UIs will offer inheritance and overrides as a convenience: settings on `wife` become defaults for subtopics, sub-subtopics take defaults from one level up, and any level can override. The UI writes out the full config for each topic. Changing a parent in the UI does not reach children unless the UI copies the change down.

Topic configuration includes routing targets and escalation schedules. Each topic and subtopic stores its own full configuration definition in SQLite relational tables, not as a JSON document. A schedule is the topic + severity routing definition. Escalation definitions are per topic and per severity. The basic unit is a topic and severity level. Each level has a level value 0-255, a level duration, a cross-topic consolidation override, an `ack_timeout`, associated `ackSources`, and a list of targets. Each target on that level has its own repeat interval, mutes, consolidation settings, and resolution-notice flag. Mutes are defined per effluent target at each schedule and escalation level. The mute sits on the target inside the level.

Topic configuration can be seeded from the launch config. Launch config `setup_topics.<topic>.routes` seeds only a topic that is not already stored, the same way `setup_timezone` seeds only an empty database. Later launches do not overwrite a topic already stored. The launch config file stays YAML. Core writes those seed values into the relational rows. This replaces the earlier decision that stored topic configuration is JSON. Unused tables `topic_configuration` and `mute_schedules` were removed. See [docs/planning/topicConfigAndRouting.md](planning/topicConfigAndRouting.md).

Level routes refer to effluent targets by a stable name. An effluent adapter publishes named targets. The reference is adapter-qualified, like `smtp/will`, so two adapters can both publish a target with the same name. If a level names a target its effluent adapter has not published, save that config and write to `klaxoffCore.missingTarget` when attempting to use that adapter. An adapter, influent or effluent, can publish a new target list on its own. Both adapter types can trigger a target list publish on their own. When a target is no longer defined, meaning it is no longer enumerated in a published target list, or is declared dead, drop that target's consolidated held messages as well as its pending outbox and scheduled messages. The routing schedule that names that target stays, so if a target is re-added later with the same name, that schedule still refers to it. Removing a target from the published list removes its death status. Re-adding that target treats it as alive until it is marked dead again by consecutive send failures. See [docs/planning/slogEffluent.md](planning/slogEffluent.md).

A routing rule is a topic + severity combination. One-time versus case is set per routing rule, not per topic alone. The one-time flag is on the topic and severity routing rule. A one-time route declares that flag and defines its targets on level 0. One-time routes use the same SQL data structure as repeat messages. Do not require or consult the repeat intervals on targets for one-time flagged schedules. If a notify's topic and severity has no configuration, log the missing config and write a message to `klaxoffCore.missingTopic`. Do not open a case. Drop the message. The internal missing-config notice uses warning severity.

Use the capitalization `klaxoffCore` for all internal topics, including the existing adapter topics, so those become `klaxoffCore.influent.<adapterName>` and `klaxoffCore.effluent.<adapterName>`. `klaxoffCore.missingTopic` reports missing topic/severity configuration. If a level names a target its effluent adapter has not published, save that config and write to `klaxoffCore.missingTarget` when attempting to use that adapter. A give-up writes to `klaxoffCore.deliveryFailed` at warning severity. Marking a target dead writes to `klaxoffCore.targetUnreachable` at critical severity, like a dead adapter. A failed effluent target config save writes to `klaxoffCore.targetUpdateFailure` at warning severity, with a subject matching the adapter and target name. A failed influent source config save writes to `klaxoffCore.sourceUpdateFailure` at warning severity, with a subject matching the adapter and source name. A failed influent `ackSources` publish writes to `klaxoffCore.ackSourceUpdateFailure` at warning severity. A log prune failure, or a supervised restart of the log-pruner goroutine after a panic or crash, writes to `klaxoffCore.logPruningFailed` at warning severity. If the supervisor exhausts retries and stops the pruner, `klaxoffCore.logPruningFailed` uses critical severity. If an internal `klaxoffCore` topic has no matching route, just write to slog.

Mutes and escalation were in scope for topic configuration and routing, which is implemented. Ack behavior, user resolve, action tokens, and `ackSources` are recorded in #19. Each escalation level defines an `ack_timeout`. `ackSources` are associated at the escalation level. See [docs/planning/acks.md](planning/acks.md).

Open cases pick up a topic config change immediately. Core pushes the change. Saving a topic's config and updating that topic's open cases happen together through core, so a later GUI cannot write the database behind core's back. The case's start time stays. Core recomputes the current escalation level from the new durations and rebuilds that case's pending scheduled messages. If the case stays on the same level, do not notify again right away; the next repeat uses the new interval. If the case moves to a different level, or a target is newly added to the current level, that target is notified immediately. Targets removed from the level lose their pending messages. Messages already in the outbox stay. The topic is stored on the case so core can find those open cases. If a topic or severity config no longer exists, close its open cases. Removing a topic from a config removes its cases, so there should be no cases escalating without config. Closing a case because its topic or severity config no longer exists does not send resolution notices. Normal case closes, and closing because of a one-time routing rule, still send resolution notices when that target opted in.

### Severity

Severity is a fixed ordered set owned by core, from lowest to highest: `info`, `warning`, `error`, `critical`. A notify whose severity is not one of these is invalid.

### Severity changes

The core message path stores the severity. A repeat only changes the underlying case row if the severity has changed. Otherwise the repeat leaves the open case unchanged, writes only to the input log, and queues no new send.

An unflagged repeat can only raise a case's severity. A repeat at the same or a lower severity leaves the case unchanged. This prevents a badly behaved source, or out-of-order messages, from flip-flopping schedules, for example an info message for under 25% disk and a critical message for under 5%.

Incoming messages have a boolean `severitydecrease` flag, which defaults to false. This is the only field name. A source sets it when it believes an open case has improved. A flagged message lowers the severity only if its severity is actually lower than the case's current severity. If no case is open for that subject, the message opens one at its own severity. The notify `time` is not used to decide severity changes. Adapters that care about improvement, such as system status, are responsible for setting this flag.

When an open case exists and the incoming notify's severity is less than or equal to the current case severity and `severitydecrease` is not set, processing stops there. It does not go on to the routing-rule or one-time decision. The repeat still writes only the input log.

The HTTP adapter accepts only `severitydecrease`, not `severity_decrease`.

When severity changes, the case's start timestamp stays the same. The case is placed on the new severity's schedule by the time elapsed since that start. Every pending scheduled message for that case is deleted, and the new severity's schedule is started. There is no grace window that keeps imminent scheduled messages. Messages already in the outbox are left alone. Severity increases clear existing acks on the case. Same severity and `severitydecrease` keep existing acks.

Starting a schedule for an escalation level schedules a message immediately, unless a mute is in effect or a live ack blocks that target. After that it repeats at the defined intervals. This immediate start applies to opening a case, advancing to the next escalation level, and both severity upgrades and downgrades.

### Standards

- The internal schema aligns with CloudEvents naming where reasonable. CloudEvents is not used in the first version.
- CloudEvents is a candidate envelope for later input adapters. Custom message sources will likely use CloudEvents.
- The Prometheus Alertmanager webhook format could be translated by an input plugin.

These formats are not required in the first version, which has the `http` source-only input adapter and the `http-ack` dual adapter.

### Effluent (outputs)

Effluent is handled by modular effluent adapters that are easy to add, disable, or remove.

Day-one targets:

- SNS / SQS
- SMTP relay

Targets to add soon after:

- LED matrix
- Chat bot

Targets are mostly people and devices. The modular design should be able to reach anything.

The slog effluent adapter, which writes notifications as log messages, is the first effluent adapter to build, before SMTP. It is a debugging and proof-of-concept tool and a very simple effluent adapter used to settle the shape of effluent adapters, and quicker than SMTP for the alpha version. SMTP is deferred to a future time. See [docs/planning/slogEffluent.md](planning/slogEffluent.md).

Every effluent adapter implements the shared lifecycle methods `Name`, `Prepare`, `Start`, `Health`, and `ValidateConfig`, like influent adapters. `Prepare` runs before the run loop so startup and config errors fail launch. `effluent.Options` holds the config and setup blobs, a scoped environment lookup, storage, a `TargetPublisher`, and `ReceiptSink`. `Start(ctx context.Context) error` and `Health` let core supervise the effluent adapter with the same shared `Supervisor` used for influent adapters. The slog adapter's `Start` can simply wait until shutdown. Effluent adapters self-register through `init()`, and only adapters listed in `effluent_plugins` run. Effluent adapters also keep `Send`, `SupportsDeliveryReceipts`, `Backoff`, `GiveUpAfter`, and `DeadAfterConsecutiveFailures`.

Each send is recorded as a delivery record. Every send attempt, including failures and retries, is written to the output log. See [Internal message](#internal-message) and [Logs and history](#logs-and-history).

Whether an effluent adapter supports delivery confirmation is declared by that adapter. The receipt callback is passed into `Prepare`. Core ignores a receipt from an adapter that does not support delivery receipts. A late receipt after core has given up is ignored. A receipt-capable effluent adapter can report a failed delivery, and core then retries that send. A failed delivery receipt counts the same as a failed send toward the consecutive send failures that mark a target dead. A send interrupted by shutdown leaves the outbox entry alone. It does not count as a send failure and does not write a failed output-log row. The next start resends it. All effluent adapters define backoff and give-up settings. Backoff shape stays adapter-owned. Core asks the adapter for the backoff and the give-up time. The give-up time defined by an adapter serves as both the outbox timeout and the send-call timeout. Core waits for up to the give-up time for the adapter, then moves on. The adapter declares the consecutive send-failure count that marks a target dead.

Keep `core.Notice` and `effluent.Delivery` as separate structs, using identical top-level field names for shared fields: `ID`, `Source`, `Subject`, `Topic`, `Severity`, `Time`, `ReceivedAt`, `Title`, and `Body`. `Delivery` also carries outbound-specific fields such as `OutboxID`, `Adapter`, `Target`, `CaseID`, `ResolutionNotice`, digest items, and the formatted ack and resolve action strings (`AckActions` and `ResolveActions` on `Delivery` and on a digest item). The slog effluent adapter logs those action strings when present.

Delivery messages are stored in native SQLite columns and passed to effluent adapters as Go structs. This covers scheduled messages, outbox entries, and held messages. Scheduled messages, outbox entries, and held messages store the case notice content in their own native SQLite columns, plus adapter, target, and delivery kind. Delivery kinds are notice, resolution notice, and digest. `severitydecrease` stays an input-only flag and is not delivered.

A `Send` returns no error only if the entire message passed to it was sent. Splitting is based on channel-specific limitations, such as an SMS character limit, not on whether a message is a digest. A digest indicates the individual message breaks so an adapter can split between those messages if it chooses. Core summarizes digests, including summarizing repeats, before passing them to the effluent adapter. Effluent adapters format the summarized digest. Most effluent adapters will just join the summarized messages. Effluent adapters split only for channel-specific limits.

Slog target config is very simple. Examples: `slog/stderr` points to stderr with text format, and `slog/fileJson` points to a file path with json format. Each slog target names its output (`stderr`, `stdout`, or a file path) and its format (`text` or `json`). Output and format still have no defaults. Target definitions are defined in the setup values or modified while running. This replaces the earlier idea that output and format are adapter-level launch config. Slog file targets append. Slog file targets have a prune system. Once the file goes over the limit, drop the oldest complete log records until the file is back within the limit. The default limit is 32 KiB. Each slog file target definition can set its own limit. If a single record is larger than that limit, keep that newest record. Stdout and stderr are not pruned by the slog adapter.

`ValidateConfig` validates the proposed target config and can fill the adapter's own defaults. The slog adapter sets the default 32 KiB prune limit for file targets when that limit is not declared. If validation fails or required fields are missing, the adapter returns an error to the caller, such as a UI. Core writes the target config only when that validation passes. On failure, return an error and route that error to the internal topic `klaxoffCore.targetUpdateFailure` at warning severity, with a subject matching the adapter and target name. A failed save writes nothing. The whole list is rejected and the stored list stays as it was. The slog adapter exposes runtime target routes under `/effluent/slog/`. A successful target write reloads in place and calls `PublishTargets` immediately.

`effluent.Options` includes a `TargetPublisher` with `PublishTargets(ctx context.Context, targets []string) error`. Core binds the adapter's own name when constructing `Options`. Core owns the single transactional write replacing that adapter's published target list and, in the same pass, drops pending `scheduled_messages`, `outbox`, and `held_messages`, clears the dead flag, and deletes `action_tokens` for any removed target. If the write fails, core emits `klaxoffCore.targetUpdateFailure` at warning severity and returns the error. Adapters can invoke `PublishTargets` during `Prepare`, on config reload, or on their own at any time while running.

The slog adapter's backoff, give-up time, and consecutive-failure count are launch-only config values that can be passed to the slog adapter. The slog adapter's launch-only defaults are confirmed: backoff starts at 1 second and doubles up to 30 seconds; give-up after 1 minute; mark a target dead after 10 consecutive send failures. The slog effluent adapter needs no adapter CLI commands. The output log records one row for each send attempt, including when the delivery is a digest that covers several cases. A digest's output-log row leaves `case_id` empty.

Launch fails when an enabled effluent plugin is unknown, matching influent. Messages aimed at an adapter that is not running are dropped.

Different targets can be sent concurrently. One target's messages stay in order. A server-level configurable cap limits sending concurrency and defaults to 10. Only running sends count against that cap. The launch setting is `send_concurrency_cap`, default 10. It is set through YAML, `KLAXOFF_SEND_CONCURRENCY_CAP`, and `--send-concurrency-cap`. Zero or negative values fail launch. The setting is launch-only and is not stored in SQLite.

### Plugin loading

Plugins are compiled into the binary and registered behind small Go interfaces. That keeps images pure Go. Input adapters use the same approach: every adapter implements one Go interface.

Each adapter lives in its own file under `internal/influent/` or `internal/effluent/` and self-registers into the compiled registry via `init()`. Adding an adapter file does not require editing core. Adapters still run only when listed in `influent_plugins` or `effluent_plugins`. Launch fails when an enabled influent plugin is unknown or unavailable. Launch fails when an enabled effluent plugin is unknown, matching influent.

Startup, config, and bind errors fail launch before the run loop starts. Both influent and effluent adapters share `Name`, `Prepare`, `Start`, `Health`, and `ValidateConfig`. Use a single shared `Supervisor` codebase, working against a common runnable and health-checked adapter interface, for both influent and effluent adapters. Once running, core wraps each adapter's `Start` in a supervisor loop with panic recovery and backoff, so a runtime failure in one adapter restarts that adapter instead of taking down the whole binary. Core polls `Health(ctx)` every `supervision_health_poll_interval` and cancels and restarts an adapter after `supervision_health_failure_threshold` consecutive failures. #16 plans the `internal/effluent` registry (`Register`, `Lookup`, `Enable`, `RegisterCompiled`, `CompiledRegistry`) mirroring `internal/influent`, without `Available`. Remove the unused `influent.Registry.Available()` helper.

Supervision values are core launch-only settings and are not stored in SQLite: `supervision_health_poll_interval` (default 1s), `supervision_health_failure_threshold` (default 3), `supervision_restart_backoff_initial` (default 200ms), `supervision_restart_backoff_max` (default 5s), and `supervision_dead_after_failures` (default 10). They are set through YAML, environment variables named `KLAXOFF_` plus the uppercase key, and hyphenated flags. Zero or negative values fail launch.

After `supervision_dead_after_failures` consecutive failed runs, the adapter is declared dead and is not restarted. A successful healthcheck resets the consecutive-failure count and resets backoff to `supervision_restart_backoff_initial`. `Supervisor.Restart` clears the failure counter and backoff, clears the dead state, and starts the adapter again, including a dead one. The config API exposes supervisor status at `GET /core/adapters` and restart at `POST /core/adapters/{direction}/{name}/restart`. `main.serve` retains the supervisor so those routes can reach it.

Core writes adapter failures and dead states through the normal notice path. The source is `klaxoffCore`, the subject is `influent/<adapterName>` or `effluent/<adapterName>`, and the topic is `klaxoffCore.influent.<adapterName>` or `klaxoffCore.effluent.<adapterName>`. A failure is `warning`. Dead is `critical`. Recovery writes `klaxoff.resolve`. Effluent adapter failures go to `klaxoffCore.effluent.<adapterName>`. Failure to write an internal notice is logged and supervision continues. If an internal `klaxoffCore` topic has no matching route, just write to slog.

Klaxoff stays a single Go executable with in-process adapters. Distributed plugin processes, IPC, and gRPC are not part of this design.

### Storage

- SQLite is the store.
- SQLite is kept behind a Go interface so the store stays database-agnostic.
- Settings specific to each plugin are stored as versioned JSON blobs in `influent_adapter_config` and `effluent_adapter_config`. Those tables were previously named `influent_channels` and `effluent_channels`. Storage exposes the save method. Before calling that save method, the core passes the new blob to the plugin for validation. Storage does not call the plugin. Both influent and effluent plugins validate this way. Because blobs are versioned, a plugin can migrate a stored blob when the plugin is newer than the blob. Storage has no method that asks the plugin to validate or migrate a blob. Mutable runtime adapter config is owned and validated by each adapter. Target definitions live in the stored SQLite blob in `effluent_adapter_config`, so they can be changed while Klaxoff is running. Adapters validate config with `ValidateConfig`. The adapter validates the proposed target config and can fill its own defaults. Core writes the target config only when that validation passes. A failed save writes nothing. The whole list is rejected and the stored list stays as it was. A failed target config save routes to `klaxoffCore.targetUpdateFailure` at warning severity. Influent adapters use `ValidateConfig` to validate proposed source config, and can fill defaults, on save. If validation fails or required fields are missing, the save writes nothing, leaving the stored config unchanged, returns an error to the caller, and routes that error to `klaxoffCore.sourceUpdateFailure` at warning severity with a subject matching the adapter and source name. Core writes the config only when validation passes. Add `ListInfluentAdapterConfig()` to `storage.Storage`, mirroring `ListEffluentAdapterConfig()`.
- The storage package handles schema validation. Storage operations include validate-schema. A fresh database receives the current schema in one application, recorded as version 1. A database recorded as version 1 is validated before launch. If a database already exists and is not the current v1 schema, launch fails, storage does not migrate that database, and the original file is left untouched. The current schema version is 1. Until Klaxoff 1.0, schema changes stay at version 1. ETL and migration logic come only after Klaxoff 1.0.
- The cases table holds one open case per source and subject. Lookup of an open case uses source and subject. The case also stores the topic so a config change can find that topic's open cases. The `cases` table stores notice content alongside its identity and escalation state: notice `id`, sender `time`, `received_at`, `title`, and `body`. Every scheduled message for that case, including repeats, escalations, and resolution notices, can be built from the case. Cases already store `next_escalation_at`. Index `next_escalation_at` so core can find cases whose level is due to change. When a case is resolved, by a user or by the source, the case is removed from that table, along with any scheduled messages and outbox entries for that case.
- The scheduled messages table is the durable queue of messages that are due to be sent later. That includes next escalation sends for a case and similar later sends. The message queue lives in the database. Routing and sending later work from that table. There is no separate inbox table. Index `scheduled_messages` on `due_at`. Delivery messages are stored in native SQLite columns and passed to effluent adapters as Go structs. This covers scheduled messages, outbox entries, and held messages. Scheduled messages, outbox entries, and held messages store that notice content in their own native SQLite columns, plus adapter, target, and delivery kind. Delivery kinds are notice, resolution notice, and digest.
- A single storage method performs all writes for an incoming notice in one database transaction: the input log entry, the case open, update, or close as applicable, and a scheduled message due now for each target on the matching level. Each scheduled message stores the adapter and target. All of those writes succeed, or none of them do.
- The outbox table is adopted. It is different from scheduled messages. Every due message goes to the outbox before the send, for all effluent adapters, to account for send failures. Move it in the same transaction that removes it from scheduled messages. A best-effort adapter clears the outbox entry when the send succeeds. An adapter with delivery receipts leaves it until the receipt arrives. Whether an effluent adapter supports delivery confirmation is declared by that adapter. This is the same for one-time notices and for cases. This replaces the earlier decision that adapters without delivery receipt acknowledgement do not go to the outbox.
- All effluent adapters define backoff and give-up settings. Those apply to send failures, and to delivery receipts on adapters with receipts. Once the next attempt time is determined, the outbox entry is updated with the new timing. The outbox also stores `first_attempt_at` and `attempt_count` so retry timing survives. A give-up writes to `klaxoffCore.deliveryFailed` at warning severity and clears the outbox entry. The give-up time defined by an adapter serves as both the outbox timeout and the send-call timeout. Core waits for up to the give-up time for the adapter, then moves on. That give-up time is one number, owned by the adapter. Backoff shape stays adapter-owned. Core asks the adapter for the backoff and the give-up time. When a target is no longer defined or is declared dead, drop that target's consolidated held messages as well as its pending outbox and scheduled messages. The routing schedule that names that target stays. Removing a target from the published list removes its death status. Re-adding that target treats it as alive until it is marked dead again by consecutive send failures. A send interrupted by shutdown leaves the outbox entry alone. It does not count as a send failure and does not write a failed output-log row.
- Index `scheduled_messages` on `due_at`. Core uses one timer for the earliest due message. When that timer wakes, core checks that the row is still live before sending, then sets the timer for the next due message. The database entry is the source of truth. See [docs/planning/outboundQueueing.md](planning/outboundQueueing.md).
- After a send that should happen again later, the next scheduled message is recorded.
- A scheduled message that belongs to a case has a link to that case, and a due time is an obvious column. Each scheduled message also stores the adapter and target, so each target on a level gets its own scheduled-message row. The rest of the scheduled-messages schema is work in progress. Full table schemas will be handled later.
- One-time notices have no case and no stored state for persistence, escalation, or user action. A one-time notice is not written to the cases table. It still gets the input log entry and a scheduled message for each target on level 0. Every due message, including a one-time notice, goes to the outbox before the send. A failed send stays in the outbox while it is retried under that adapter's backoff and give-up settings. A give-up writes to `klaxoffCore.deliveryFailed`.
- Topic configuration is stored in relational tables, not as a JSON document. Topics are stored by full dotted name and do not nest in storage. A schedule is the topic + severity routing definition. The old `topic_configuration` columns `configuration`, `escalations`, and `ack_limits`, and the old `mute_schedules` table, fold into this relational layout. Unused tables `topic_configuration` and `mute_schedules` were removed.
- `routing_rules`: one row is a topic and severity. Columns: `topic`, `severity`, `one_time`.
- `escalation_levels`: one row is one level of that topic and severity. Columns: `topic`, `severity`, `level` (0-255), `duration_seconds`, `skip_cross_topic`, `ack_timeout_seconds`. `duration_seconds` is blank when there is no further escalation. `skip_cross_topic` opts that level out of cross-topic consolidation. `ack_timeout_seconds` is the level ack timeout; `0` disables acks on that level. Escalation levels also store the `ackSources` associated with that level.
- `level_targets`: one row is one target on that level. Columns: `topic`, `severity`, `level`, `adapter`, `target`, `repeat_seconds`, `resolution_notice`, `consolidation_quantity`, `consolidation_period_seconds`. One-time routes use this same SQL data structure as repeat messages. Do not require or consult `repeat_seconds` for one-time flagged schedules.
- `mute_rules`: one row is one mute rule for that target on that level. Columns: `topic`, `severity`, `level`, `adapter`, `target`, `position`, `days`, `start_time`, `end_time`, `date`, `from_at`, `until_at`.
- `targets` is kept as a separate table, keyed by adapter and target name. It holds the cross-topic consolidation limit the adapter publishes, and whether the target is dead. A level target points at that name. The adapter's own target details stay in the adapter's config. Consecutive send-failure counts stay in memory. The stored dead flag is what lets a dead target survive a restart. Removing a target from the published list removes its death status. Re-adding that target treats it as alive until it is marked dead again by consecutive send failures.
- `sources` stores published influent sources. The schema stays at version 1.
- `ack_sources` stores published influent `ackSources`, separate from notice `sources`. The schema stays at version 1.
- `case_acks` holds live acks, one row per case and target, with the ack-received time. An ack covers only the target that received the token.
- `action_tokens` stores hashed action tokens keyed by `token_hash`, with `case_id`, `adapter`, `target`, `action_kind`, and `created_at`. Tokens are salted SHA-256 hashes, matching HTTP API key hashing.
- `held_messages` holds consolidation messages, separate from scheduled messages, until the digest window ends. It stores the target, the case, the held notice, when the consolidation window ends, and `held_at`, the held notice's original held time. When a target is no longer defined or is declared dead, that target's held messages are dropped.
- The queues, logs, adapter config, and settings tables stay as they are, with the adapter and target added to each scheduled message.
- The cases table stores the topic so core can find a topic's open cases after a config change. Lookup of an open case still uses source and subject. Cases already store `next_escalation_at`.
- Mutes are defined per effluent target at each schedule and escalation level. An effluent target is one destination published by an effluent adapter. The mute sits on the target inside the level.
- Each defined escalation level contains its routes, the level duration, the cross-topic consolidation override, the level `ack_timeout`, and the level `ackSources`. A level duration is the number of seconds that the current level's routing rules are used, counted from case open or from when the previous level ended. If the duration is blank, there is no further escalation. Store durations as whole seconds. Each target on that level has its own repeat interval, stored in seconds. The level `ack_timeout` is stored in seconds. `0` disables acks on that level.

### Configuration

Static settings live in a config file. These include:

- enabled plugins
- opaque per-adapter launch config and setup values
- supervision settings
- send concurrency cap (`send_concurrency_cap`, default 10)
- config API listen address (`api_listen`, default `127.0.0.1:8082`)
- optional config API bearer token (`api_token`, default empty)

Core stays completely blind to adapter config schemas. Each adapter owns its own config parsing, defaults, and validation.

The post-launch configuration and status API is plain HTTP + JSON in `internal/api`, using Go stdlib `net/http` with no new dependencies and `CGO_ENABLED=0`. `api_listen` and `api_token` follow the normal precedence: defaults, then YAML, then environment (`KLAXOFF_API_LISTEN`, `KLAXOFF_API_TOKEN`), then flags (`--api-listen`, `--api-token`). An explicit empty `api_listen` disables the API server. Graceful shutdown is tied to the server context. See [docs/planning/coreAndAdapterConfigInterface.md](planning/coreAndAdapterConfigInterface.md).

`influent_config.<name>` is static launch-only config, such as the HTTP adapter's `listen` address. It is read on every launch and never written to SQLite. It is supported via YAML (`influent_config`), environment (`KLAXOFF_INFLUENT_CONFIG_<UPPER_NAME>`), and flag (`--influent-config <name>=...`).

`influent_setup.<name>` holds runtime or mutable config setup values. It is used only to seed an empty SQLite row on first launch, the same pattern as core's `setup_*` values. It is supported via YAML (`influent_setup`), environment (`KLAXOFF_INFLUENT_SETUP_<UPPER_NAME>`), and flag (`--influent-setup <name>=...`).

Effluent config reuses the influent pattern. `effluent_config.<name>` is static launch-only config, read on every launch and never written to SQLite. It is supported via YAML (`effluent_config`), environment (`KLAXOFF_EFFLUENT_CONFIG_<UPPER_NAME>`), and flag (`--effluent-config <name>=...`). `effluent_setup.<name>` holds runtime or mutable config setup values and seeds `effluent_adapter_config` only when that adapter has no stored row. It is supported via YAML (`effluent_setup`), environment (`KLAXOFF_EFFLUENT_SETUP_<UPPER_NAME>`), and flag (`--effluent-setup <name>=...`). Target definitions live in the stored SQLite blob in `effluent_adapter_config`, so they can be changed while Klaxoff is running. #16 plans `effluent_config` and `effluent_setup` in the YAML config file, env vars, flags, and `internal/config`, mirroring `influent_config` and `influent_setup`.

YAML `influent_config`, `influent_setup`, `effluent_config`, and `effluent_setup` values are nested maps that core converts to JSON bytes. Environment and flag values accept JSON or `@/path`. The `@/path` form reads that file, and the file contents must be valid JSON. A flag value is `<name>=<json|@file>`.

For any enabled plugin `<name>`, core automatically derives `KLAXOFF_INFLUENT_<UPPER_NAME>_` or `KLAXOFF_EFFLUENT_<UPPER_NAME>_` and passes a scoped lookup function to the adapter. Core does not name adapter-specific environment variables.

Settings such as the HTTP `listen` address belong to the influent plugin, not the core config. Slog backoff, give-up time, and consecutive-failure count belong to the slog adapter's launch-only config, not the core config.

The following live in SQLite and are edited through the post-launch config API, which writes through core so open cases reconcile live:

- routing rules
- recipient and effluent targets
- topic configuration, including routing rules, escalation levels, level targets, mute rules, and named targets, stored in relational tables
- scheduled messages, the durable queue of later sends
- outbox entries, for due messages that have been moved from scheduled messages and are waiting for a successful send or a delivery receipt
- server time zone
- retention for input and output logs (`message_log_max_days` and `message_log_max_size`)
- log prune interval (`message_log_prune_interval_seconds`, default `3600`, must be `>= 1`)
- action token retention (`action_token_max_per_target` or `action_token_ttl`, mutually exclusive)

The ongoing configured state of the time zone, the log retention limits, and the log prune interval is the SQLite settings table. Pruning uses those stored log limits and re-reads the stored interval so a runtime change takes effect without restart.

Launch inputs named `setup_timezone`, `setup_message_log_max_days`, `setup_message_log_max_size`, and `setup_message_log_prune_interval_seconds` are database setup values only. They seed an empty database on first launch, using the existing order: defaults, then the config file, then environment variables, then flags. An empty database is one that has just been created and has no previously stored setup. On later launches, when the database is not empty, those launch inputs do not change the stored time zone, log limits, or prune interval. When `message_log_prune_interval_seconds` is unset, read the default `3600`.

Validate log retention and the prune interval at launch (`config.Validate`) and at storage save time. Reject negative `message_log_max_days` and `message_log_max_size`. Reject `message_log_prune_interval_seconds < 1`. Reject `message_log_max_days` above `106751`, the largest whole number of days for which `time.Duration(days) * 24h` does not overflow. Accept `0` for `message_log_max_days` and `message_log_max_size`.

Topic configuration can also be seeded from the launch config. Launch config `setup_topics.<topic>.routes` seeds only a topic that is not already stored. Later launches do not overwrite a topic already stored. The launch config file stays YAML. Core writes those seed values into the relational topic-configuration rows.

### Reliability

The core saves each message durably, then tells the adapter it is safe to acknowledge.

A single storage method performs all writes for an incoming notice in one database transaction: the input log entry, the case open, update, or close as applicable, and a scheduled message due now for each target on the matching level. Each scheduled message stores the adapter and target. All of those writes succeed, or none of them do. The adapter acknowledges only after that method returns without error. There is no new table for this, and no separate inbox table. Routing and sending later work from the scheduled messages table.

- An HTTP adapter responds after the save. A committed save returns `202 Accepted` with body `{"status":"accepted"}`. A temporary failure returns `503 Service Unavailable`.
- An SQS adapter deletes the queue message after the save.

If an acknowledgement is lost and the source retries, a one-time notice may be sent twice. That is accepted for v1.

### Failed deliveries

Escalation alone is not enough to cover a failed send. A critical alert that repeats every hour could go unseen for a full hour if the first send failed.

Every due message goes to the outbox before the send, for all effluent adapters, to account for send failures. Move it in the same transaction that removes it from scheduled messages. A send fails when the effluent adapter returns an error. A `Send` returns no error only if the entire message passed to it was sent. A best-effort adapter clears the outbox entry when the send succeeds. An adapter with delivery receipts leaves it until the receipt arrives. Whether an effluent adapter supports delivery confirmation is declared by that adapter. This is the same for one-time notices and for cases. This replaces the earlier decision that adapters without delivery receipt acknowledgement do not go to the outbox. See [docs/planning/outboundQueueing.md](planning/outboundQueueing.md). Messages aimed at an adapter that is not running are dropped.

The receipt callback is passed into `Prepare`. The adapter reports a delivery receipt back to core, and core then clears the outbox entry. Core ignores a receipt from an adapter that does not support delivery receipts. A late receipt after core has given up is ignored. A receipt-capable effluent adapter can report a failed delivery, and core then retries that send. A failed delivery receipt counts the same as a failed send toward the consecutive send failures that mark a target dead. A send interrupted by shutdown leaves the outbox entry alone. It does not count as a send failure and does not write a failed output-log row. The next start resends it. On restart, unconfirmed outbox entries are resent.

All effluent adapters define backoff and give-up settings. Those apply to send failures, and to delivery receipts on adapters with receipts. A give-up writes to `klaxoffCore.deliveryFailed` at warning severity and clears the outbox entry. The give-up time defined by an adapter serves as both the outbox timeout and the send-call timeout. Core waits for up to the give-up time for the adapter, then moves on. That give-up time is one number, owned by the adapter. Backoff shape stays adapter-owned. Core asks the adapter for the backoff and the give-up time. Once the next attempt time is determined, the outbox entry is updated with the new timing.

Check mutes before reattempting outbox entries. If a mute is in effect, the outbox entry is dropped.

Index `scheduled_messages` on `due_at`. Core uses one timer for the earliest due message. When that timer wakes, core checks that the row is still live before sending, then sets the timer for the next due message. The database entry is the source of truth.

A one-time notice has no case and no stored state for persistence, escalation, or user action. Every due message, including a one-time notice, goes to the outbox before the send. A failed send stays in the outbox while it is retried under that adapter's backoff and give-up settings. A give-up writes to `klaxoffCore.deliveryFailed`.

A target that gets a declared number of consecutive send failures is marked dead, much like a dead adapter, and can be restarted like a dead adapter. The adapter declares that consecutive-failure count. A failed delivery receipt counts the same as a failed send toward those consecutive send failures. Marking a target dead writes to `klaxoffCore.targetUnreachable` at critical severity, like a dead adapter. A dead target stays dead across a Klaxoff restart until someone restarts that target. A dead target is restarted through core, like a dead adapter. The implementation uses `Handler.RestartTarget`. There is no restart CLI. The config API exposes that restart at `POST /core/targets/{adapter}/{target}/restart`. Consecutive failure counts stay in memory. The dead flag is stored so a dead target survives a restart. When a target dies, later messages for it are dropped and its scheduled messages are deleted. Its outbox and held messages are removed along with those scheduled messages. Only live targets are sent and consolidated. When a dead target is restarted, it waits for the next scheduled repeat. Removing a target from the published list removes its death status. Re-adding that target treats it as alive until it is marked dead again by consecutive send failures.

### Logs and history

Klaxoff records all inputs and all outputs. Outputs are delivery records. Every send attempt, including failures and retries, is written to the output log. The output log records one row for each send attempt, including when the delivery is a digest that covers several cases. A digest's output-log row leaves `case_id` empty. A send interrupted by shutdown does not write a failed output-log row.

Records are pruned periodically so the logs do not grow without bound. Retention is a setting, and pruning runs on a schedule inside the core. See [docs/planning/logPruning.md](planning/logPruning.md).

The prune interval is the SQLite setting `message_log_prune_interval_seconds` (default `3600`, must be `>= 1`). Launch input `setup_message_log_prune_interval_seconds` seeds that setting only on an empty database. Re-read the stored interval on each cycle so a runtime change takes effect without restart. Run one prune pass immediately on startup, then repeat on the configured interval. Pruning runs in its own dedicated goroutine, supervised by reusing or mirroring core's supervisor restart and backoff pattern. Graceful shutdown on context cancellation waits for any in-progress pass to finish.

`PruneInputLog` and `PruneOutputLog` run independently on each pass, so a failure on one does not skip the other. Each pass also calls `PruneExpiredActionTokens` for TTL-mode action tokens. A prune error, or a supervised restart after a panic or crash, writes `klaxoffCore.logPruningFailed` at warning severity. If the supervisor exhausts retries and stops the pruner, that topic uses critical severity. An unrouted `klaxoffCore.logPruningFailed` falls back to slog.

Age pruning runs first (`now - message_log_max_days * 24h`), then size pruning (`message_log_max_size`, per log, measured as the sum of byte lengths across all columns via `length(CAST(col AS BLOB))`, oldest rows first with `id` tie-breaking). Accept `0` for `message_log_max_days` and `message_log_max_size`: `0` wipes the log on every prune pass and does not disable log writes. When `message_log_max_size > 0`, always keep the single newest row even if it alone exceeds `message_log_max_size`, matching slog file pruning. When `message_log_max_size == 0`, wipe all rows on every pass.

Add composite indexes on `input_log(received_at, id)` and `output_log(recorded_at, id)` with `CREATE INDEX IF NOT EXISTS`. Storage schema version stays at `1`. Wrap each log's age and size delete in a single transaction so a failure in the size step does not leave age deletes committed. Stick with SQLite's normal freelist reuse and do not `VACUUM` during pruning. No foreign keys reference `input_log` or `output_log`.

These logs are diagnostic in the current design and do not drive case matching, so pruning does not affect escalation. Rows tied to open cases are pruned normally.

History of resolved cases lives in these input and output logs.

### Escalation

Escalation state is kept server-side.

Escalation levels are 0 through 255. A schedule is the topic + severity routing definition. Each defined escalation level contains its routes (effluent targets), the level duration, the cross-topic consolidation override, the level `ack_timeout`, and the level `ackSources`. A level duration is the number of seconds that the current level's routing rules are used, counted from case open or from when the previous level ended. If the duration is blank, there is no further escalation. Store it as whole seconds. Each target on that level has its own repeat interval, in seconds. The level `ack_timeout` is stored in seconds. `0` disables acks on that level. The repeat interval is required on schedules for cases that require resolution, which is a system for repeat notification. Do not require or consult the repeat intervals on targets for one-time flagged schedules. Many production schedules are expected to define only level 0. An effluent target is one destination published by an effluent adapter. Level routes refer to effluent targets by a stable adapter-qualified name, like `smtp/will`.

Each escalating message is a case with a current level and a start timestamp. An open case stays in the cases table until it is resolved. When a case is resolved, by a user or by the source, or closed because a one-time routing rule matched, the case is removed, along with any scheduled messages and outbox entries for that case.

When a notice arrives, core looks up the routing rule for that topic and severity. If there is no row, the message is dropped as missing config and `klaxoffCore.missingTopic` is reported. Otherwise core reads that rule's levels in order, adds up the durations, and picks the level for the time since the case opened. Then it reads that level's targets and their mute rules. Each target on a level gets its own scheduled-message row, with the adapter and target stored on that row. If a level names a target its effluent adapter has not published, save that config and write to `klaxoffCore.missingTarget` when attempting to use that adapter. Klaxoff computes the current escalation level from the time elapsed since the case opened. When a schedule for an escalation level is started, it schedules a message immediately, unless a mute is in effect or a live ack blocks that target. After that it repeats at the defined intervals. This immediate start applies to opening a case, advancing to the next escalation level, and both severity upgrades and downgrades.

On a severity change, delete every pending scheduled message for that case and start the new severity's schedule. There is no grace window that keeps imminent scheduled messages. Messages already in the outbox are left alone. The case start timestamp still stays the same on a severity change, and the case is placed on the new severity's schedule by elapsed time since that start.

Escalation definitions are per topic and per severity, and they live in the relational topic-configuration tables. As with topics, Klaxoff itself stays simple and reads these full definitions directly. Convenience features such as inheritance or overrides belong in a future UI.

Stored timestamps let Klaxoff recover escalation state after a restart, because escalation position is based on elapsed time since the case start. Due work is found in the scheduled messages table. Cases already store `next_escalation_at`. Index `next_escalation_at` so core can find cases whose level is due to change. Optimize the escalation loop: only look up a case's pending messages if that case escalated. After a restart, open cases are listed and escalation is recomputed from elapsed time since each case opened. Index `scheduled_messages` on `due_at`. Core uses one timer for the earliest due message. When that timer wakes, core checks that the row is still live before sending, then sets the timer for the next due message. The database is the source of truth. On restart, unconfirmed outbox entries are resent.

A configured `klaxoff.notify` opens a case when none is open for that source and subject. A notify whose topic and severity has no configuration does not open a case. A repeat only changes the underlying case row if the severity has changed. Otherwise the repeat leaves the open case unchanged, writes only to the input log, and queues no new send. Source `klaxoff.resolve` closes the case. User resolve also closes the case. Both funnel into the same internal `closeCase` path. See [docs/planning/acks.md](planning/acks.md).

Recipients acknowledge or resolve cases through influent plugins, such as a callback link or a chat bot reply. User acks and resolves must be authenticated. See [Authentication](#authentication). A front end can also ack or resolve an open case through `POST /core/cases/{id}/ack` and `POST /core/cases/{id}/resolve`.

Acknowledgements and resolution confirmation are required. Delivery receipts are nice to have for adapters that support them. Logging is wanted, and is covered by the input and output logs.

### Acknowledgements

Users send acks to Klaxoff through influent adapters that implement the optional `UserActionAdapter` interface. Recipients acknowledge or resolve cases through those adapters, such as a callback link or a chat bot reply. User acks and resolves are authenticated with tokens. See [Authentication](#authentication) and [docs/planning/acks.md](planning/acks.md). The config API can also ack one target on an open case, or resolve that case, without an action token. Manual ack still silences only that target, drops that target's held messages, leaves escalation running, and does not block resolution notices. Manual resolve writes `klaxoff.userresolve` and closes the case through `closeCase`.

Acks silence repeats to the acked target only. They never pause escalation. An ack covers only the case that was acked. In v1, an ack token acks only the target that received it. Configurable "this target vs. all targets" acks are deferred to post-1.0. A topic can have many open cases. A case is still identified by source + subject.

Store an ack-received timestamp with the case for each acked target, in `case_acks`. Each escalation level defines an `ack_timeout` (duration; `0` disables acks on that level). Store it as whole seconds. An ack recorded at `acked_at` silences repeats for `(case_id, adapter, target)` while `now - acked_at < level.ack_timeout`. Once `now - acked_at >= level.ack_timeout`, repeats resume on that level. Escalating to a higher level with a shorter or `0` timeout immediately notifies again. Ack tokens remain valid until case close. A repeated ack is idempotent and updates `acked_at`. This replaces the earlier decisions that the ack timeout is configured on each target of each level, that an ack for a target that already has a live ack is ignored, and that an ack can name specific effluent targets or all effluent targets.

Held messages for an acked target are dropped and are not placed in a digest. An ack does not block resolution notices.

Severity increases clear existing acks on the case. Same severity and `severitydecrease` keep existing acks. The escalation clock keeps running while an ack is live, because escalation position is based on elapsed time since the case opened.

`ackSources` are associated at the escalation level. All targets on that level receive the strings from all `ackSources` configured on that level. For any non-one-time message, core attaches a resolve string from each configured `ackSource`, and an ack string from each configured `ackSource` when the current escalation level has `ack_timeout > 0`. One-time messages do not receive ack or resolve strings. In a digest, only the newest eligible item receives ack and resolve strings. If a level references an `ackSource` whose adapter is not currently running, or `FormatAction` fails at delivery time, core logs a warning and still sends the alert without that adapter's action string.

Core mints opaque random tokens at delivery time, right before calling `FormatAction` and `Send`. Tokens are stored hashed in `action_tokens`. All tokens for a case are deleted when the case closes. All tokens for `(adapter, target)` are deleted when a target is removed via `PublishTargets`. Token retention in `settings` is either count mode (`action_token_max_per_target`, default `10`) or TTL mode (`action_token_ttl`), never both.

The `http` influent adapter remains source-only. The separate `http-ack` adapter implements `UserActionAdapter`, publishes both `sources` and `ackSources`, and serves user-action confirmation pages and `POST` routes. See [docs/planning/acks.md](planning/acks.md).

### Muting

Mutes are defined per effluent target at each schedule and escalation level. An effluent target is one destination published by an effluent adapter.

A mute definition for an effluent target on a schedule and escalation level can contain overlapping range rules by day of week, date, or period. Those rules are simple enough to enter on a future UI. They are evaluated in order until a match drops the message. If no rule matches, the message is sent. The mute sits on the target inside the level. Cron strings were considered and not chosen.

Example mute rule shapes are `{"days": ["sat", "sun"]}`, `{"start": "22:00", "end": "07:00"}`, `{"date": "12-25"}`, and `{"from": "2026-12-24T18:00", "until": "2026-12-26T08:00"}`. A field left out means any day or any time. A start later than the end crosses midnight.

There is no separate mute-override mechanism. A severity and escalation level that should not be muted simply has no mute set for that target.

If the matching schedule and escalation level has a mute in effect for that target, no message is sent to that target. Check mutes before reattempting outbox entries. If a mute is in effect on a reattempt, the outbox entry is dropped.

When a mute ends, Klaxoff waits for the next scheduled repeat, the same way it does when an ack expires.

The time zone is stored in SQLite. There is no per-schedule time zone override. A future UI can handle that if desired. Mutes use the one stored server time zone.

An ack is separate from a mute. See [Acknowledgements](#acknowledgements).

### Consolidation

Consolidation is an optional maximum message density. It is per effluent target. Maximum message density is two values: a quantity and a time period, for example 3 per hour or 30 per week. Record the period in seconds, consistent with the other durations.

A target can have a cross-topic consolidation rule that applies across all topics. The cross-topic consolidation definition is declared on the adapter-side target definition. When the adapter publishes a named target, it also hands core that cross-topic limit, and core keeps it on the `targets` row for that adapter and target name. Core stays blind to the rest of the adapter's target definition. Each target on a level can have its own consolidation rule.

Precedence: if the routing rule or schedule declares that it does not want cross-topic consolidation, use that schedule's own consolidation rule. If that schedule has no consolidation rule, there is no consolidation. Otherwise, if the target has a cross-topic consolidation rule, that rule overrides the schedule rule. Otherwise use the schedule's own consolidation rule if one is set.

Opting out of cross-topic consolidation is a flag in the level's definition. A one-time route defines its targets on level 0, so that level's flag lets a one-time route opt out. A higher severity does not skip consolidation automatically. It can be configured to skip by having no schedule-level consolidation and opting out of cross-topic consolidation.

Messages beyond the density are held in `held_messages`, separate from scheduled messages, until the digest window ends, and a digest is produced. `held_messages` stores the target, the case, the held notice, when the consolidation window ends, and `held_at`. Digests keep each held notice's original held time via `held_at`. Duplicate messages in a digest are written once, with all of their timestamps noted. Core owns the density decision and holds the messages. Core summarizes digests, including summarizing repeats, before passing them to the effluent adapter. Effluent adapters format the summarized digest. Most effluent adapters will just join the summarized messages. Effluent adapters split only for channel-specific limits. Splitting is based on channel-specific limitations, such as an SMS character limit, not on whether a message is a digest. A digest indicates the individual message breaks so an adapter can split between those messages if it chooses.

A consolidation window is a fixed window that starts with the first message to that target under that consolidation rule. The digest is sent when the consolidation window ends. The digest counts as one message in the next consolidation window. If only one held message is left when the consolidation window ends, it is sent as a normal message rather than as a digest.

Held messages are dropped if the target is muted, if the target is acked, or if the case is closed. A held message can carry a resolution-notice flag. Closing the case does not drop a held resolution notice. Only live targets are sent and consolidated.

One-time notices go through consolidation. One-time remains a setting on the routing rule. A one-time route defines its targets on level 0. If a notify's topic and severity has no configuration, log the missing config and write a message to `klaxoffCore.missingTopic`. Do not open a case. Drop the message.

### Resolution notices

The resolution-notice opt-in is set for each target on each level, not on the target itself. A mute blocks a resolution notice. An ack does not. Resolution notices go through consolidation. The title of the notice carries over to the resolution notice. Resolution notices carry `title` and drop `body`. The case stores `title` and `body` so every scheduled message for that case can be built from the case.

When a case closes, resolution notices use the opt-in flags on the case's current escalation level. Closing an open case because of a one-time routing rule sends the resolution notice to opted-in targets. Closing a case because its topic or severity config no longer exists does not send resolution notices. Normal case closes still send resolution notices when that target opted in.

## Open questions

These items are still undecided, or are left for later.

- Configurable "this target vs. all targets" acks are deferred to post-1.0.
