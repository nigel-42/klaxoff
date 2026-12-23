# Outbound queueing

This document records decisions agreed so far for step 7, outbound message queueing and retries (issue #13). Agreed decisions are listed first. Open questions are listed separately. Nothing here should be read as a decision beyond what has been agreed.

The owner uses **influent** for inputs and **effluent** for outputs. Those terms are used below.

## Agreed decisions

### Scope of this step

Step 7 is planning outbound message queueing and retries: how due scheduled messages are found, how escalation due times are found, how every due message moves to the outbox before a send, how send failures and delivery receipts are retried or given up, how mutes apply to outbox reattempts, how send attempts are logged, how a target is marked dead, and how sends run concurrently.

This step records the #13 decisions below. It replaces the earlier decision that channels without delivery receipt acknowledgement do not go to the outbox. Every due message goes to the outbox before the send, for all effluent adapters, to account for send failures.

### Due scheduled messages

Index `scheduled_messages` on `due_at`. Core uses one timer for the earliest due message. When that timer wakes, core checks that the row is still live before sending, then sets the timer for the next due message. The database entry remains the source of truth.

### Escalation due times

Optimize the escalation loop. Only look up a case's pending messages if that case escalated. Cases already store `next_escalation_at`, so index that too so core can find cases whose level is due to change.

### Outbox before the send

Every due message goes to the outbox before the send, for all effluent adapters, to account for send failures. Move it in the same transaction that removes it from scheduled messages. A send fails when the effluent adapter returns an error. A `Send` returns no error only if the entire message passed to it was sent. A send interrupted by shutdown leaves the outbox entry alone. It does not count as a send failure and does not write a failed output-log row. The next start resends it. A best-effort adapter clears the outbox entry when the send succeeds. An adapter with delivery receipts leaves it until the receipt arrives. Whether an effluent adapter supports delivery confirmation is declared by that adapter. Messages aimed at an adapter that is not running are dropped. Delivery messages are stored in native SQLite columns and passed to effluent adapters as Go structs. This covers scheduled messages, outbox entries, and held messages. Scheduled messages, outbox entries, and held messages store the case notice content in their own native SQLite columns, plus adapter, target, and delivery kind. Delivery kinds are notice, resolution notice, and digest.

This is the same for one-time notices and for cases. This replaces the earlier decision that the outbox holds only messages whose delivery receipt has not been confirmed, and that channels without delivery receipt acknowledgement do not go to the outbox.

### Delivery receipts

The receipt callback is passed into `Prepare`. The adapter reports a delivery receipt back to core, and core then clears the outbox entry. Core ignores a receipt from an adapter that does not support delivery receipts. A late receipt after core has given up is ignored. A receipt-capable effluent adapter can report a failed delivery, and core then retries that send. A failed delivery receipt counts the same as a failed send toward the consecutive send failures that mark a target dead. A send interrupted by shutdown leaves the outbox entry alone. It does not count as a send failure and does not write a failed output-log row. The next start resends it. On restart, unconfirmed outbox entries are resent. See [docs/planning/slogEffluent.md](slogEffluent.md).

### Backoff and give-up

All effluent adapters define backoff and give-up settings. Those apply to send failures, and to delivery receipts on adapters with receipts. A give-up writes to `klaxoffCore.deliveryFailed`. The give-up time defined by an adapter serves as both the outbox timeout and the send-call timeout. Core waits for up to the give-up time for the adapter, then moves on. That give-up time is one number, owned by the adapter.

Backoff shape stays adapter-owned. Core asks the adapter for the backoff and the give-up time. The give-up clock starts from the first attempt. A give-up clears the outbox entry. `klaxoffCore.deliveryFailed` uses warning severity. If that internal topic has no matching route, write to slog.

This replaces the earlier possibility of a discard timeout that was not a firm requirement.

### Mutes on outbox reattempts

Check mutes before reattempting outbox entries. If a mute is in effect, the outbox entry is dropped and the drop is written to the output log. When the mute ends, Klaxoff waits for the next scheduled repeat.

### Output log

Every send attempt, including failures and retries, is written to the output log. The output log records one row for each send attempt, including when the delivery is a digest that covers several cases. A digest's output-log row leaves `case_id` empty. A send interrupted by shutdown does not write a failed output-log row.

### Dead targets

A target that gets a declared number of consecutive send failures is marked dead, much like a dead adapter, and can be restarted like a dead adapter. The adapter declares that consecutive-failure count. A failed delivery receipt counts the same as a failed send toward those consecutive send failures. Marking a target dead writes to `klaxoffCore.targetUnreachable`. A dead target stays dead across a Klaxoff restart until someone restarts that target. When a target dies, later messages for it are dropped and its scheduled messages are deleted. Only live targets are sent and consolidated. When a dead target is restarted, it waits for the next scheduled repeat.

A dead target is restarted through core, like a dead adapter. The implementation uses `Handler.RestartTarget`. There is no restart CLI. Consecutive failure counts stay in memory. The dead flag is stored so a dead target survives a restart. A successful send resets that target's consecutive-failure count. When a target dies, its outbox and held messages are removed along with its scheduled messages. `klaxoffCore.targetUnreachable` uses critical severity, like a dead adapter. Removing a target from the published list removes its death status. Re-adding that target treats it as alive until it is marked dead again by consecutive send failures.

### Concurrent sends

Different targets can be sent concurrently. One target's messages stay in order. A server-level configurable cap limits sending concurrency and defaults to 10. Only running sends count against that cap.

The server-level send concurrency cap is the launch setting `send_concurrency_cap`, default 10. It is set through YAML, `KLAXOFF_SEND_CONCURRENCY_CAP`, and `--send-concurrency-cap`. Zero or negative values fail launch. The setting is launch-only and is not stored in SQLite.

### Storage from #14

The current schema version is 1. `scheduled_messages` is indexed on `due_at`, `cases` is indexed on `next_escalation_at`, `targets` stores whether a target is dead, and the outbox keeps retry timing in `first_attempt_at` and `attempt_count` along with `next_attempt_at`. Until Klaxoff 1.0, schema changes stay at version 1. ETL and migration logic come only after Klaxoff 1.0. See [docs/planning/storage.md](storage.md).

## Implementation steps for #14

Each step is one commit and one sub-issue. Ack behavior stays in #19/#20. The slog effluent adapter stays in #16. Until a real effluent adapter exists, the send path is proved with a test adapter. Later slog effluent decisions are recorded in [docs/planning/slogEffluent.md](slogEffluent.md).

- 14.1 Storage (#72): Index `scheduled_messages` on `due_at` and `cases` on `next_escalation_at`. Store whether a target is dead so that state survives a restart. Run a full test of the storage package before counting this step done, covering fresh databases. The schema stays version 1 until Klaxoff 1.0.
- 14.2 Due-message timer (#73): Core uses one timer for the earliest due scheduled message. When that timer wakes, check that the row is still live before sending, then set the timer for the next due message. The database entry remains the source of truth. Find cases whose level is due to change from the `next_escalation_at` index. Only look up a case's pending messages if that case escalated.
- 14.3 Outbox (#74): Give effluent adapters a send interface. Move every due message into the outbox before the send, for all effluent adapters, in the same transaction that removes it from scheduled messages. A send fails when the effluent adapter returns an error. Whether an effluent adapter supports delivery confirmation is declared by that adapter. A best-effort adapter clears the outbox entry when the send succeeds. An adapter with delivery receipts leaves it until the receipt arrives. The adapter reports a delivery receipt back to core, and core then clears the outbox entry. A late receipt after core has given up is ignored. On restart, unconfirmed outbox entries are resent. Until a real effluent adapter exists, prove the send path with a test adapter. The slog effluent adapter stays in #16.
- 14.4 Retries (#75): All effluent adapters define backoff and give-up settings for send failures, and for delivery receipts on confirming adapters. Core waits for up to the give-up time for the adapter, then moves on. That give-up time is one number, owned by the adapter. A give-up writes to `klaxoffCore.deliveryFailed`. If that internal topic has no matching route, write to slog. Check mutes before reattempting outbox entries. Every send attempt, including failures and retries, is written to the output log.
- 14.5 Dead targets (#76): A target that gets the adapter-declared number of consecutive send failures is marked dead, much like a dead adapter, and can be restarted like a dead adapter. Marking a target dead writes to `klaxoffCore.targetUnreachable`. A dead target stays dead across a Klaxoff restart until someone restarts that target. When a target dies, later messages for it are dropped and its scheduled messages are deleted. Only live targets are sent and consolidated. When a dead target is restarted, it waits for the next scheduled repeat.
- 14.6 Concurrent sends (#77): Different targets can be sent concurrently. One target's messages stay in order. A server-level configurable cap limits sending concurrency and defaults to 10. Only running sends count against that cap.

## Open questions

These items are still undecided, or are left for later.

- Full table schemas will be handled later.
- User ack transport, and user resolve architecture, are TBD and covered in #19.
