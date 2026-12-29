# Effluent adapter interface

Effluent adapters are compiled into the binary and run as in-process goroutines. Package: `github.com/nigel-42/klaxoff/internal/effluent`.

## Registration

```go
func init() {
    effluent.RegisterCompiled("<name>", func() effluent.Adapter { return &adapter{} })
}
```

The adapter runs only when `<name>` is listed in `effluent_plugins`. Launch fails when an enabled name is unknown. Sends aimed at an adapter that is not running are retried, then given up.

Optional CLI: `adaptercli.Register(adaptercli.DirectionEffluent, "<name>", "<command>", fn)`. Invocation: `klaxoff effluent <name> <command>`.

## Lifecycle

```go
type Adapter interface {
    Name() string
    Prepare(ctx context.Context, opts Options) error
    Start(ctx context.Context) error
    Health(ctx context.Context) error
    ValidateConfig(raw json.RawMessage) (json.RawMessage, error)
    Send(ctx context.Context, delivery Delivery) error
    SupportsDeliveryReceipts() bool
    Backoff(attempt int) time.Duration
    GiveUpAfter() time.Duration
    DeadAfterConsecutiveFailures() int
}

type ConfigAPIProvider interface {
    RegisterConfigRoutes(mux *http.ServeMux)
}
```

Shared lifecycle matches influent: `Prepare` errors fail launch; `Start` runs until shutdown; `Health` is polled by the supervisor.

`ConfigAPIProvider` is optional. The admin API mounts those routes under `/effluent/{name}/` with `http.StripPrefix`. After a supervised restart, handlers dispatch to the live adapter from the latest `Prepare`.

`SecretTargetConfig` is optional:

```go
type SecretTargetConfig interface {
    SecretTargetFields() []string
}
```

Adapters that implement it treat those target fields as write-only. Admin API target reads replace each secret with `{"set": true}` or `{"set": false}`. On update, an omitted secret keeps the stored value, and an explicit empty string clears it. Adapters that do not implement the interface are unchanged.

`Send` returns nil only if the entire delivery was sent. Core calls `Send` with the process context. `GiveUpAfter` is the outbox lifetime from `first_attempt_at`.

## `effluent.Options`

```go
type Options struct {
    Config          json.RawMessage
    Setup           json.RawMessage
    LookupEnv       func(string) (string, bool)
    Store           storage.Storage
    TargetPublisher TargetPublisher
    ReceiptSink     ReceiptSink
}
```

| Field | Meaning |
| --- | --- |
| `Config` | Opaque `effluent_config.<name>` |
| `Setup` | Opaque `effluent_setup.<name>` |
| `LookupEnv` | Scoped lookup for `KLAXOFF_EFFLUENT_<UPPER_NAME>_` suffixes |
| `Store` | Persistence handle |
| `TargetPublisher` | Replace this adapter's published targets |
| `ReceiptSink` | Delivery receipts; ignored unless `SupportsDeliveryReceipts()` is true |

```go
type TargetPublisher interface {
    PublishTargets(ctx context.Context, targets []string) error
}

type ReceiptSink interface {
    DeliveryReceipt(ctx context.Context, receipt Receipt) error
}

type Receipt struct {
    OutboxID int64
    Value    string
    Failed   bool
}
```

`PublishTargets` replaces the adapter's target list in one transaction. Removed targets lose pending `scheduled_messages`, `outbox`, and `held_messages`, lose `action_tokens`, and lose death status. Re-added names start alive. Routing rows that name a removed target stay. A failed publish emits `klaxoffCore.targetUpdateFailure` at `warning`.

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

For a non-one-time case message, core attaches `ResolveActions` from each published `ackSource` on the current level, and `AckActions` when that level has `ack_timeout_seconds > 0`. One-time messages get neither. In a digest, only the newest non-resolution item receives action strings. If an ack adapter is down or `FormatAction` fails, core logs a warning and still sends.

## Receipts, retries, shutdown

| Adapter kind | Outbox clear |
| --- | --- |
| `SupportsDeliveryReceipts() == false` | After `Send` returns nil |
| `SupportsDeliveryReceipts() == true` | After a successful `DeliveryReceipt` |

A failed receipt (`Receipt.Failed == true`) counts as a send failure and retries. Core ignores receipts from adapters that do not support them. A receipt for a missing outbox id is a no-op (late receipt after give-up).

Retry delay is `Backoff(attempt_count + 1)`. Give-up is due when `now` is not before `first_attempt_at + GiveUpAfter()`. Give-up emits `klaxoffCore.deliveryFailed` at `warning` and deletes the outbox row.

A send interrupted by shutdown (`ctx` cancelled or `context.Canceled`) leaves the outbox row, does not increment failure counts, and does not write a failed output-log row.

Output-log `result` values: `sent`, `failed`, `dropped`. Digest rows leave `case_id` empty. Target names in the log are `adapter/target`.

## Target death

After `DeadAfterConsecutiveFailures()` consecutive send or failed-receipt failures, core marks the target dead, drops its scheduled, outbox, and held rows, and emits `klaxoffCore.targetUnreachable` at `critical`. A successful send or receipt resets the consecutive count. Dead targets are skipped at schedule time.

`ValidateConfig` owns the adapter schema. Storage saves the blob only after the caller validates it. Built-in `slog` schemas are in [builtin-adapters.md](builtin-adapters.md).
