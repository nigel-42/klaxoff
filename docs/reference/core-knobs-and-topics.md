# Core knobs and topics

Launch supervision and send-concurrency knobs are in [server-cli-and-config.md](server-cli-and-config.md). This manual covers stored core settings, fixed limits, and internal topics.

Launch seeds timezone, log retention, and the log prune interval on an empty database. After launch, `GET`/`PATCH /core/settings` reads and writes these stored values through core. Action-token retention is read from `settings` with the defaults below when unset.

## `settings` table

| Key | Type | Default when unset | Notes |
| --- | --- | --- | --- |
| `timezone` | IANA name | `UTC` | Empty stored value also reads as `UTC`. Invalid names fall back to UTC at mute evaluation. `PATCH /core/settings` rejects names that `time.LoadLocation` does not accept. |
| `message_log_max_days` | int | `30` | Age limit used by `PruneInputLog` / `PruneOutputLog`. Save rejects values `< 0` or `> 106751`. `0` wipes that log on every prune pass. |
| `message_log_max_size` | int64 bytes | `33554432` (`32 << 20`) | Per-log size limit. Save rejects values `< 0`. `0` wipes that log on every prune pass. |
| `message_log_prune_interval_seconds` | int | `3600` | Seconds between prune passes. Must be `>= 1`. Re-read each cycle so a stored change takes effect without restart. |
| `action_token_max_per_target` | int | `10` | Count mode. Mutually exclusive with `action_token_ttl`. |
| `action_token_ttl` | Go duration or whole seconds | unset | TTL mode. Must be positive. |

Count mode is the default. `GetActionTokenRetention` fails if both token keys are set. `SaveActionTokenRetention` writes one mode and deletes the other. Count `0` on save stores the default `10`. Lookup rejects a TTL token when `now` is not before `created_at + ttl`.

Storage save validation applies to `SaveRetentionSettings`, `SetMessageLogMaxDays`, `SetMessageLogMaxSize`, and `SetMessageLogPruneIntervalSeconds`. Accept `0` for the day and size limits.

A dedicated supervised log-pruner goroutine (`Handler.RunLogPruner`) runs beside the due-message loop. It does not run on the due-message loop. Each pass runs immediately on startup, then repeats on the stored interval:

1. `PruneInputLog`
2. `PruneOutputLog`
3. `PruneExpiredActionTokens`

Those three calls are independent: a failure in one does not skip the others. Age pruning deletes rows older than `now - message_log_max_days * 24h` (`received_at` for the input log, `recorded_at` for the output log). Size pruning then deletes oldest rows first, with `id` as the tie-breaker, measuring size as the sum of `length(CAST(col AS BLOB))` across all columns. When `message_log_max_size > 0`, the single newest row is kept even if it alone exceeds the limit. When `message_log_max_days == 0` or `message_log_max_size == 0`, that log is wiped on every pass. Log writes stay enabled. Each log prune uses its own transaction. Pruning does not run `VACUUM`.

The pruner goroutine is supervised with panic recovery, restart, and backoff using `supervision_restart_backoff_initial`, `supervision_restart_backoff_max`, and `supervision_dead_after_failures`. A completed pass resets the consecutive-failure count and backoff. On context cancellation the goroutine waits for any in-progress pass to finish.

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

`supervise.Supervisor.Restart(name)` clears the failure counter, backoff, and dead state, and starts the adapter again when the name is unique. `RestartAdapter(direction, name)` is direction-aware. `Status()` lists direction, name, dead, failures, and backoff. The admin API exposes those reads at `GET /core/adapters` and restart at `POST /core/adapters/{direction}/{name}/restart`.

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
| `klaxoffCore.logPruningFailed` | `warning` prune error or supervised restart; `critical` retries exhausted | Log prune pass failed, pruner panicked or restarted, or pruner stopped after `supervision_dead_after_failures` | `logPruning` |

Adapter recovery writes `klaxoff.resolve` for the same source and subject. Failure to submit an internal notice is logged; supervision continues.

slog fallback: unrouted internal topics are logged and dropped. They do not open cases.
