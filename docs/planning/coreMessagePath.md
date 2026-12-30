Superseded by [docs/planning/adapterKinds.md](adapterKinds.md). The adapter design in this historical note is no longer the implemented design.

# Core message path

This document records decisions agreed so far for step 3, the core message path (issue #5). Agreed decisions are listed first. Open questions are listed separately. Nothing here should be read as a decision beyond what has been agreed.

The owner uses **influent** for inputs and **effluent** for outputs. Those terms are used below.

## Agreed decisions

### Scope of this step

Step 3 is planning the core message path: internal message types, the influent plugin interface, and the durable save that happens before the adapter is told it may acknowledge.

This step, and the matching implementation in #6, cover only the required influent adapter message types: `klaxoff.notify` (notice) and `klaxoff.resolve` (resolved). Users will also need a resolved message type and an ack message type. Their architecture is TBD and is covered in #19. HTTP adapter details and authentication were planned in #7 and implemented in #8.

Resolve is its own message type. There is no resolved flag.

#6 stores the severity. A repeat only changes the underlying case row if the severity has changed. Severity change handling was planned in #9 and implemented in #10. Otherwise the repeat leaves the open case unchanged, writes only to the input log, and queues no new send.

A routing rule is a topic + severity combination. One-time versus case is set per routing rule, not per topic alone, so for example info on a topic can be one-time while critical on the same topic is a case. A one-time route declares the one-time flag and defines its targets on level 0. If a notify's topic and severity has no configuration, log the missing config and write a message to `klaxoffCore.missingTopic`. Do not open a case. Drop the message. This replaces the earlier decision that an unconfigured topic/severity defaults to a case. See [docs/planning/topicConfigAndRouting.md](topicConfigAndRouting.md).

#6 read only a one-time setting from topic configuration. The fuller topic configuration format was planned in #11 and implemented in #12. Topic configuration is stored in relational tables, not JSON.

### Influent plugin interface

Each input adapter implements the shared lifecycle methods `Name`, `Prepare`, `Start`, `Health`, and `ValidateConfig`. `influent.Sink` lives in `influent.Options`. The adapter calls `opts.Sink.Submit(ctx, notice)`. Core also writes adapter failure, dead, and recovery notices through this same sink.

A nil error from Submit means it is safe to acknowledge. Distinct error types tell the adapter whether to reject the message as invalid, or ask for a retry because the failure is temporary, for example for HTTP responses.

### Save before acknowledge

A single storage method performs all writes for an incoming notice in one database transaction. Those writes are the input log entry, the case open, update, or close as applicable, and a scheduled message due now for each target on the matching level. Each scheduled message stores the adapter and target. All of those writes succeed, or none of them do.

The adapter acknowledges only after that method returns without error.

There is no new table, and no separate inbox table. Routing and sending later work from the scheduled messages table. Index `scheduled_messages` on `due_at`. Core uses one timer for the earliest due message. When that timer wakes, core checks that the row is still live before sending, then sets the timer for the next due message. The database is the source of truth. See [docs/planning/outboundQueueing.md](outboundQueueing.md).

### One-time notices and cases

One-time versus case is decided by Klaxoff from the routing rule when a `klaxoff.notify` arrives. A routing rule is a topic + severity combination. Incoming notices carry no one-time flag or field. Klaxoff, as router and scheduler, owns that decision.

The only difference is that a one-time notice is not written to the cases table, because there is nothing to resolve. It still gets the input log entry and a scheduled message for each target on level 0. One-time routes use the same SQL data structure as repeat messages. Do not require or consult the repeat intervals on targets for one-time flagged schedules.

### What the save writes

What the save writes depends on the notice:

- A `klaxoff.notify` with no open case gets the log entry, a new case, and a scheduled message due now for each target on the matching level. #6 stores the severity on that case.
- A repeat only changes the underlying case row if the severity has changed. Otherwise the repeat leaves the open case unchanged, writes only to the input log, and queues no new send. If an open case receives a higher severity whose config is missing, drop that notify, report `klaxoffCore.missingTopic`, and leave the open case on its current severity.
- A one-time notice has no case. It is not written to the cases table. It gets the log entry and a scheduled message for each target on level 0.
- A `klaxoff.resolve` closes the case and clears its pending messages, including outbox entries, per the existing design.
- A resolve with no matching case is recorded and ignored.
- If a resolve arrives after its topic config is gone, log and ignore it.

### Duplicates

If an acknowledgement is lost and the source retries, a one-time notice may be sent twice. That is accepted for v1.

### Implementation steps for #6

Each step is one commit and one sub-issue.

- 6.1 Message types: define the notify and resolve notice and validate required fields.
- 6.2 Plugin interface: adapter interface, sink, invalid and temporary errors, registration of enabled adapters.
- 6.3 Single-transaction save: storage method, with tests that a mid-way failure leaves nothing behind.
- 6.4 Core handling: implement the sink for new alerts, repeats, one-time notices and resolves. One-time versus case is decided per routing rule (topic and severity).
- 6.5 Wiring and end-to-end test: start and stop adapters from main, prove the path with a test-only adapter. HTTP is #7 and #8.

## Open questions

These items are still undecided, or are left for later.

- User resolved and ack message types, and their architecture, are TBD and covered in #19.
- Full table schemas will be handled later.
