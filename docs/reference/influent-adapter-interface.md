# Influent kind interface

Influent kinds are compiled into the binary under `internal/kinds/`. Notice intake and keygen remain available through the HTTP kinds and `klaxoff influent <name> keygen`.

## Registration

Kinds register themselves with `kind.Register` from `init()`. Every compiled kind is always available. There is no enabled-kind list.

Optional CLI:

```go
adaptercli.Register(adaptercli.DirectionInfluent, "<name>", "<command>", fn)
```

Invocation: `klaxoff influent <name> <command>`. Commands do not need the database.

## Kind contract

An influent kind declares its name, settings schema, row schema, and actions. A listener kind starts while it has an enabled source row. `http` needs sources. `http-ack` needs sources or ack sources.

Core owns source and ack-source rows. The admin API edits those rows. The kind reads the current snapshot and does not publish its own lists.

Raw HTTP routes stay on the kind's own listener. The admin API does not mount them.

## Submission

A kind submits notices to core. A nil submit error means the durable save committed and the kind may acknowledge the source. `core.IsInvalid(err)` means reject. `core.IsTemporary(err)` means retry later. Other non-nil errors should be treated as temporary.

## User actions

An ack kind formats action links at delivery time and submits user acks and resolves to core. `Kind` is `ack` or `resolve`. An empty formatted string is dropped. Core still sends the alert if formatting fails.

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

`klaxoff.ack` and `klaxoff.userresolve` are not notice submit types. They are written to the input log when a user action succeeds.

## Typed errors

| Error | Meaning |
| --- | --- |
| `*core.InvalidError` | Reject; retrying will not help. `core.IsInvalid` |
| `*core.TemporaryError` | Temporary failure; retry. `core.IsTemporary` |
| `core.ErrInvalidActionToken` | Token missing, unknown, expired, or kind mismatch. `core.IsInvalidActionToken` |
| `core.ErrCaseAlreadyClosed` | Token named a case that is no longer open. `core.IsCaseAlreadyClosed` |

## Core behavior kinds rely on

- Unflagged repeats can only raise severity. A lower or equal unflagged repeat writes only the input log.
- `severitydecrease` lowers a case only when the notify severity is actually lower.
- Missing topic+severity config drops the notify and emits `klaxoffCore.missingTopic`.
- `klaxoff.resolve` closes the open case for that source and subject. No matching case is recorded and ignored.
- One-time versus case is decided by the routing rule, not by the notice.
