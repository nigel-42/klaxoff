# Influent adapter interface

Influent adapters are compiled into the binary and run as in-process goroutines. Package: `github.com/nigel-42/klaxoff/internal/influent`.

## Registration

```go
func init() {
    influent.RegisterCompiled("<name>", func() influent.Adapter { return &adapter{} })
}
```

`RegisterCompiled` adds the factory to the production registry. The adapter runs only when `<name>` is listed in `influent_plugins`.

Optional CLI:

```go
adaptercli.Register(adaptercli.DirectionInfluent, "<name>", "<command>", fn)
```

Invocation: `klaxoff influent <name> <command>`. Commands work when the adapter is disabled and do not need the database.

## Lifecycle

```go
type Adapter interface {
    Name() string
    Prepare(ctx context.Context, opts Options) error
    Start(ctx context.Context) error
    Health(ctx context.Context) error
    ValidateConfig(raw json.RawMessage) (json.RawMessage, error)
}

type ConfigAPIProvider interface {
    RegisterConfigRoutes(mux *http.ServeMux)
}
```

| Method | Contract |
| --- | --- |
| `Name` | Stable plugin name |
| `Prepare` | Runs before the run loop. Startup, config, and bind errors fail launch. |
| `Start` | Runs until `ctx` is cancelled |
| `Health` | Non-nil error counts as a healthcheck failure |
| `ValidateConfig` | Validate raw JSON, apply defaults, return normalized JSON or an error |

An adapter may be source-only, user-action-only, or dual.

`ConfigAPIProvider` is optional. The admin API mounts those routes under `/influent/{name}/` with `http.StripPrefix`. Handlers see paths such as `/config`. After a supervised restart, mounted handlers dispatch to the live adapter from the latest `Prepare`. Runtime config changes reload in place and do not rebind the notice listener.

## `influent.Options`

```go
type Options struct {
    Config             json.RawMessage
    Setup              json.RawMessage
    LookupEnv          func(string) (string, bool)
    Store              storage.Storage
    Sink               Sink
    SourcePublisher    SourcePublisher
    ActionSink         ActionSink
    AckSourcePublisher AckSourcePublisher
}
```

| Field | Meaning |
| --- | --- |
| `Config` | Opaque `influent_config.<name>` launch blob |
| `Setup` | Opaque `influent_setup.<name>` seed blob |
| `LookupEnv` | Scoped lookup for `KLAXOFF_INFLUENT_<UPPER_NAME>_` suffixes |
| `Store` | Persistence handle |
| `Sink` | Notice submission |
| `SourcePublisher` | Replace this adapter's published `sources` |
| `ActionSink` | User ack/resolve submission; may be nil outside the production handler |
| `AckSourcePublisher` | Replace this adapter's published `ack_sources` |

Core binds the adapter name on the publishers.

## Submission and publishing

```go
type Sink interface {
    Submit(ctx context.Context, notice core.Notice) error
}

type SourcePublisher interface {
    PublishSources(ctx context.Context, sources []string) error
}

type AckSourcePublisher interface {
    PublishAckSources(ctx context.Context, ackSources []string) error
}

type ActionSink interface {
    SubmitAction(ctx context.Context, action UserAction) error
}
```

A nil `Submit` error means the durable save committed and the adapter may acknowledge the source. `core.IsInvalid(err)` means reject. `core.IsTemporary(err)` means retry later. Other non-nil errors should be treated as temporary.

`PublishSources` and `PublishAckSources` replace that adapter's list in one transaction. Empty names are rejected. Duplicates are skipped. A failed publish emits `klaxoffCore.sourceUpdateFailure` or `klaxoffCore.ackSourceUpdateFailure` at `warning` and returns the error. Adapters may publish during `Prepare` or later while running.

## Optional user actions

```go
type UserActionAdapter interface {
    FormatAction(ctx context.Context, req ActionFormatRequest) (string, error)
}

type ActionFormatRequest struct {
    Kind      string
    Token     string
    AckSource string
    CaseID    int64
    Adapter   string
    Target    string
}

type UserAction struct {
    Kind  string
    Token string
    Actor string
}
```

`Kind` is `ack` or `resolve` (`influent.ActionKindAck`, `influent.ActionKindResolve`). `FormatAction` runs at delivery time. An empty formatted string is dropped. Core still sends the alert if formatting fails.

`UserAction` is a type alias of `core.UserAction`. `ActionFormatRequest` and `UserActionAdapter` are aliases of the core types.

## Notice

```go
type Notice struct {
    ID               string     `json:"id"`
    Source           string     `json:"source"`
    Type             string     `json:"type"`
    Subject          string     `json:"subject"`
    Time             time.Time  `json:"time"`
    Topic            string     `json:"topic,omitempty"`
    Severity         string     `json:"severity,omitempty"`
    SeverityDecrease bool       `json:"severitydecrease,omitempty"`
    Data             NoticeData `json:"data,omitempty"`
    ReceivedAt       time.Time  `json:"received_at,omitempty"`
}

type NoticeData struct {
    Title string `json:"title,omitempty"`
    Body  string `json:"body,omitempty"`
}
```

Required on every notice: `id`, `source`, `type`, `subject`, `time`. `type` must be `klaxoff.notify` or `klaxoff.resolve`. A notify also requires `topic` and `severity` in `{info, warning, error, critical}`.

Optional: `severitydecrease` (default false; input-only, not delivered), `data.title`, `data.body`. `received_at` is set by core when zero. There is no extra-fields map.

`subject` is the source-chosen correlation key. Matching uses `source` + `subject`.

`klaxoff.ack` and `klaxoff.userresolve` are not `Submit` types. They are written to the input log when `SubmitAction` succeeds.

## Typed errors

| Error | Meaning |
| --- | --- |
| `*core.InvalidError` | Reject; retrying will not help. `core.IsInvalid` |
| `*core.TemporaryError` | Temporary failure; retry. `core.IsTemporary` |
| `core.ErrInvalidActionToken` | Token missing, unknown, expired, or kind mismatch. `core.IsInvalidActionToken` |
| `core.ErrCaseAlreadyClosed` | Token named a case that is no longer open. `core.IsCaseAlreadyClosed` |

`SubmitAction` also returns `InvalidError` when `Kind` is not `ack` or `resolve`.

## Core behavior adapters rely on

- Unflagged repeats can only raise severity. A lower or equal unflagged repeat writes only the input log.
- `severitydecrease` lowers a case only when the notify severity is actually lower.
- Missing topic+severity config drops the notify and emits `klaxoffCore.missingTopic`.
- `klaxoff.resolve` closes the open case for that source and subject. No matching case is recorded and ignored.
- One-time versus case is decided by the routing rule, not by the notice.
