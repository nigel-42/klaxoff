# Effluent kind interface

Effluent kinds are compiled into the binary under `internal/kinds/`. Core sends through the kind send contract in `internal/effluent`.

## Registration

Kinds register themselves with `kind.Register` from `init()`. Every compiled kind is always available. There is no enabled-kind list. Sends aimed at a missing target are retried, then given up.

## Send contract

```go
type Adapter interface {
    Send(ctx context.Context, delivery Delivery) error
    SupportsDeliveryReceipts() bool
    Backoff(attempt int) time.Duration
    GiveUpAfter() time.Duration
    DeadAfterConsecutiveFailures() int
}
```

`Send` returns nil only if the entire delivery was sent. Core calls `Send` with the process context. `GiveUpAfter` is the outbox lifetime from `first_attempt_at`.

Secret target fields are declared on the kind row schema. Admin API reads replace each secret with `{"set": true}` or `{"set": false}`. On update, an omitted secret keeps the stored value, and an explicit empty string clears it.

Core owns target rows. Deleting a target drops that target's pending scheduled, outbox, and held rows and its action tokens. Routing rows that name a deleted target stay until the route is edited. A referenced target cannot be deleted.

## `Delivery` and digest

```go
type Delivery struct {
    ID               string
    Source           string
    Subject          string
    Topic            string
    Severity         string
    Time             time.Time
    ReceivedAt       time.Time
    Title            string
    Body             string
    OutboxID         int64
    Adapter          string
    Target           string
    CaseID           *int64
    ResolutionNotice bool
    Kind             string
    Digest           []DigestItem
    AckActions       []string
    ResolveActions   []string
}

type DigestItem struct {
    ID               string
    Source           string
    Subject          string
    Topic            string
    Severity         string
    Time             time.Time
    ReceivedAt       time.Time
    Title            string
    Body             string
    ResolutionNotice bool
    Times            []time.Time
    AckActions       []string
    ResolveActions   []string
}
```

`Kind` is `notice`, `resolution_notice`, or `digest`. Shared notice fields use the same names as `core.Notice`. `severitydecrease` is not delivered. Resolution notices keep `title` and clear `body`.

Core summarizes repeats into digest items (`source`, `subject`, `title`, `body` as the group key) and fills `Times`. Digest `Delivery` rows leave top-level notice fields empty except adapter, target, kind, and digest.

For a non-one-time case message, core attaches `ResolveActions` from each ack source on the current level, and `AckActions` when that level has `ack_timeout_seconds > 0`. One-time messages get neither. In a digest, only the newest non-resolution item receives action strings. If an ack kind is down or action formatting fails, core logs a warning and still sends.

## Receipts, retries, shutdown

| Kind behavior | Outbox clear |
| --- | --- |
| `SupportsDeliveryReceipts() == false` | After `Send` returns nil |
| `SupportsDeliveryReceipts() == true` | After a successful delivery receipt |

A failed receipt counts as a send failure and retries. Core ignores receipts from kinds that do not support them. A receipt for a missing outbox id is a no-op.

Retry delay is `Backoff(attempt_count + 1)`. Give-up is due when `now` is not before `first_attempt_at + GiveUpAfter()`. Give-up emits `klaxoffCore.deliveryFailed` at `warning` and deletes the outbox row.

A send interrupted by shutdown (`ctx` cancelled or `context.Canceled`) leaves the outbox row, does not increment failure counts, and does not write a failed output-log row.

Output-log `result` values: `sent`, `failed`, `dropped`. Digest rows leave `case_id` empty. Target names in the log are `kind/target`.

## Target death

After `DeadAfterConsecutiveFailures()` consecutive send or failed-receipt failures, core marks the target dead, drops its scheduled, outbox, and held rows, and emits `klaxoffCore.targetUnreachable` at `critical`. A successful send or receipt resets the consecutive count. Dead targets are skipped at schedule time.

Kind row writes are validated against the kind schema. Built-in kind schemas are in [builtin-adapters.md](builtin-adapters.md).
