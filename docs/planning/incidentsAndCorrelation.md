# Incidents and correlation

This document records decisions agreed so far for step 5, incidents and correlation (issue #9). Agreed decisions are listed first. Open questions are listed separately. Nothing here should be read as a decision beyond what has been agreed.

The owner uses **influent** for inputs and **effluent** for outputs. Those terms are used below.

## Agreed decisions

### Scope of this step

Step 5 is planning incidents and correlation: opening an incident, repeats, severity changes including the `severitydecrease` flag, source resolves, and user resolves. Matching uses source + subject.

This step records the already-agreed correlation and severity-change decisions from [docs/design.md](../design.md), plus the first new decision: the fixed severity order.

User resolved and ack message types, and their architecture, stay TBD and are covered in #19.

### Correlation keys

The influent source chooses the key, stored as `subject`. It is a plain, stable string, not a hash of the title or body, because that text can change while the problem stays the same. Example: `hypervisor1/disk6/low-space`.

Matching uses source plus subject, so different sources cannot collide.

The cases table holds one open case per source and subject. Lookup of an open case uses source and subject. When a case is resolved, by a user or by the source, the case is removed from the cases table, along with any scheduled messages and outbox entries for that case. A later message with the same source and subject then opens a new case. History of resolved cases lives in the input and output logs and does not affect matching.

Repeats are normal for both system status and reminders, so both should send a subject.

The correlation key only identifies the case. Routing does not depend on it.

### Opening, repeats, and resolves

`klaxoff.notify` is a normal alert or reminder. If no case is open for its source and subject, it opens one, records a start timestamp, and starts routing and escalation. If one is already open, it is a repeat. A repeat only changes the underlying case row if the severity has changed. Otherwise the repeat leaves the open case unchanged, writes only to the input log, and queues no new send.

A routing rule is a topic + severity combination. One-time versus case is decided by Klaxoff from the routing rule when a `klaxoff.notify` arrives. Incoming notices carry no one-time flag or field. A one-time notice is not written to the cases table. It still gets the input log entry and a scheduled message.

`klaxoff.resolve` is a source resolve. It closes the open case with the same source and subject, and clears that case's pending messages, including outbox entries. A resolve with no matching open case is recorded and ignored.

User ack and user resolve are actions on a case. A user resolve closes the case. Their architecture is TBD and is covered in #19.

### Severity order

Severity is a fixed ordered set owned by core, from lowest to highest: `info`, `warning`, `error`, `critical`. A notify whose severity is not one of these is invalid.

The current code still accepts any non-empty severity string. Enforcing the fixed set belongs to the #9 implementation.

### Severity changes

The core message path stores the severity. A repeat only changes the underlying case row if the severity has changed. Otherwise the repeat leaves the open case unchanged, writes only to the input log, and queues no new send.

An unflagged repeat can only raise a case's severity. A repeat at the same or a lower severity leaves the case unchanged. This prevents a badly behaved source, or out-of-order messages, from flip-flopping curves, for example an info message for under 25% disk and a critical message for under 5%.

Incoming messages have a boolean `severitydecrease` flag, which defaults to false. A source sets it when it believes an open case has improved. A flagged message lowers the severity only if its severity is actually lower than the case's current severity. If no case is open for that subject, the message opens one at its own severity.

When severity changes, the case's start timestamp stays the same. The case moves to the curve for the new severity and is positioned by the time elapsed since the start, so it is the same distance along the new curve.

If the elapsed time is past the end of the new curve, the case goes to that curve's final level and notifies right away.

The current code stores severity on a new case and leaves a repeat's case row unchanged. Repeat severity-change handling is not implemented yet.

Core adapter-failure notices use this same path. A failure is `warning` and a dead adapter is `critical`, both with source `klaxoffcore` and subject `influent/<adapterName>`. A dead adapter's `critical` notice does not yet raise an open `warning` case until repeat severity-change handling is implemented.

## Open questions

These items are still undecided, or are left for later.

- Repeat severity-change handling, including raise, `severitydecrease` lower, curve repositioning, and the final-level notify, is not yet implemented.
- User resolved and ack message types, and their architecture, are TBD and covered in #19.
- Architectures for message polling, including timers versus a polling process, will be discussed later.
- Full table schemas will be handled later.
