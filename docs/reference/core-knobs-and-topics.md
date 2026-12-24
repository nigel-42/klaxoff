# Core knobs and topics

Launch supervision and send-concurrency knobs are in [server-cli-and-config.md](server-cli-and-config.md). This manual covers stored core settings, fixed limits, and internal topics.

There is no user-operated runtime editor for these values yet. Launch seeds timezone and log retention on an empty database. Action-token retention is read from `settings` with the defaults below when unset.

## `settings` table

| Key | Type | Default when unset | Notes |
| --- | --- | --- | --- |
| `timezone` | IANA name | `UTC` | Empty stored value also reads as `UTC`. Invalid names fall back to UTC at mute evaluation. |
| `message_log_max_days` | int | `30` | Age limit used by `PruneInputLog` / `PruneOutputLog` |
| `message_log_max_size` | int64 bytes | `33554432` (`32 << 20`) | Per-log size limit |
| `action_token_max_per_target` | int | `10` | Count mode. Mutually exclusive with `action_token_ttl`. |
| `action_token_ttl` | Go duration or whole seconds | unset | TTL mode. Must be positive. |

Count mode is the default. `GetActionTokenRetention` fails if both token keys are set. `SaveActionTokenRetention` writes one mode and deletes the other. Count `0` on save stores the default `10`. Lookup rejects a TTL token when `now` is not before `created_at + ttl`.

`PruneInputLog`, `PruneOutputLog`, and `PruneExpiredActionTokens` exist on `storage.Storage`. The due-message loop does not call them.

## Fixed enums and limits

| Item | Values / limit |
| --- | --- |
| Severities, lowest to highest | `info`, `warning`, `error`, `critical` |
| Influent notice types | `klaxoff.notify`, `klaxoff.resolve` |
| User-action log types | `klaxoff.ack`, `klaxoff.userresolve` |
| User-action kinds | `ack`, `resolve` |
| Escalation levels | `0–255`; every route must include level `0` |
| Delivery kinds | `notice`, `resolution_notice`, `digest` |
| Action token kinds | `ack`, `resolve` |
| Schema version | `1` (`storage.CurrentSchemaVersion`) |
| Default send concurrency | `10` |
| Due-loop idle wait when nothing is queued | `1h` |
| Due-loop recheck when a due row remains | `50ms` |
| Missing-adapter retry delay | `1s` |
| HTTP notice body limit | `1 MiB` |

A notify whose severity is outside the fixed set is invalid. Incoming notices carry no one-time flag.

## Supervision

Launch keys and defaults: [server-cli-and-config.md](server-cli-and-config.md).

A failed run is a `Start` return or panic, a healthcheck-driven restart, or a failed `Prepare` on restart. After `supervision_dead_after_failures` consecutive failed runs the adapter is declared dead and is not restarted. The rest of the process keeps running.

A successful `Health` resets the consecutive-failure count and resets backoff to `supervision_restart_backoff_initial`. Restart backoff doubles up to `supervision_restart_backoff_max`.

`supervise.Supervisor.Restart(name)` clears the failure counter, backoff, and dead state, and starts the adapter again.

## Retry, give-up, and target death

Core asks the effluent adapter:

| Method | Role |
| --- | --- |
| `Backoff(attempt int) time.Duration` | Delay before the next outbox attempt. Non-positive values fall back to `1s`. |
| `GiveUpAfter() time.Duration` | Outbox lifetime from `first_attempt_at`. Non-positive disables time-based give-up. |
| `DeadAfterConsecutiveFailures() int` | Consecutive send or failed-receipt count that marks the target dead. Non-positive disables death accounting. |

Give-up deletes the outbox row and emits `klaxoffCore.deliveryFailed`. Death drops that target's scheduled, outbox, and held rows and emits `klaxoffCore.targetUnreachable`. `RestartTarget` clears death; the target waits for the next scheduled repeat.

Built-in `slog` retry defaults are in [builtin-adapters.md](builtin-adapters.md).

## Internal topics

Internal notices use source `klaxoffCore`. If a topic equal to `klaxoffCore` or prefixed `klaxoffCore.` has no matching route, core logs `internal topic has no matching route` and does not emit `klaxoffCore.missingTopic`.

| Topic | Severity | Trigger | Subject |
| --- | --- | --- | --- |
| `klaxoffCore.missingTopic` | `warning` | Notify topic+severity has no routing rule | `<topic>/<severity>` |
| `klaxoffCore.missingTarget` | `warning` | Level names a target the adapter has not published | `<adapter>/<target>` |
| `klaxoffCore.deliveryFailed` | `warning` | Outbox give-up | `<adapter>/<target>` |
| `klaxoffCore.targetUnreachable` | `critical` | Target marked dead | `<adapter>/<target>` |
| `klaxoffCore.sourceUpdateFailure` | `warning` | `PublishSources` failed | `<adapter>/<name>` |
| `klaxoffCore.targetUpdateFailure` | `warning` | `PublishTargets` failed | `<adapter>/<name>` |
| `klaxoffCore.ackSourceUpdateFailure` | `warning` | `PublishAckSources` failed | `<adapter>/<name>` |
| `klaxoffCore.influent.<adapterName>` | `warning` failure; `critical` dead | Influent adapter failed or declared dead | `influent/<adapterName>` |
| `klaxoffCore.effluent.<adapterName>` | `warning` failure; `critical` dead | Effluent adapter failed or declared dead | `effluent/<adapterName>` |

Adapter recovery writes `klaxoff.resolve` for the same source and subject. Failure to submit an internal notice is logged; supervision continues.

slog fallback: unrouted internal topics are logged and dropped. They do not open cases.
