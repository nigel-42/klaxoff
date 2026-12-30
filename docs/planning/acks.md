Superseded by [docs/planning/adapterKinds.md](adapterKinds.md). The adapter design in this historical note is no longer the implemented design.

# Acknowledgements

This document records decisions agreed so far for step 10, acknowledgements (issue #19). Agreed decisions are listed first. Open questions are listed separately. Nothing here should be read as a decision beyond what has been agreed.

The owner uses **influent** for inputs and **effluent** for outputs. Those terms are used below.

## Agreed decisions

### Scope of this step

Step 10 is planning acknowledgements: ack lifecycle, escalation-level ack timeouts, user acks and user resolves, action tokens, the optional influent user-action interface, escalation-level `ackSources`, and the `http-ack` influent adapter.

This step records the #19 decisions below. It replaces the earlier decisions that ack transport and user resolve architecture were TBD, that an ack could name specific effluent targets or all effluent targets, that the ack timeout was configured on each target of each level, that an ack for a target that already had a live ack was ignored, and that escalating after an ack waited for the next scheduled repeat even when the new level's timeout was shorter or `0`.

The matching implementation is #20. The current schema version is 1. Until Klaxoff 1.0, schema changes stay at version 1. Do not bump the schema version. See [docs/planning/storage.md](storage.md).

Influent adapter contracts are collected in [docs/reference/influent-adapter-interface.md](../reference/influent-adapter-interface.md). Effluent adapter contracts are collected in [docs/reference/effluent-adapter-interface.md](../reference/effluent-adapter-interface.md). Architecture decisions are also recorded in [docs/design.md](../design.md).

### Ack lifecycle, escalation timeouts, and severity changes

Acks silence repeats to the acked target only. They never pause escalation. The escalation clock keeps running while an ack is live, because escalation position is based on elapsed time since the case opened.

Held messages for an acked target are dropped. An ack does not block resolution notices. A mute still blocks a resolution notice.

Each escalation level defines an `ack_timeout` (duration; `0` disables acks on that level). Store it as whole seconds, consistent with the other durations. This replaces the earlier decision that the ack timeout is configured on each target of each level, and the earlier decision that there is no shared level ack timeout.

An ack recorded at `acked_at` silences repeats for `(case_id, adapter, target)` while `now - acked_at < level.ack_timeout`. Once `now - acked_at >= level.ack_timeout`, repeats resume on that level. Escalating to a higher level with a shorter or `0` timeout immediately notifies again. This replaces the earlier decision that when an ack expires, Klaxoff always waits for the next scheduled repeat and does not notify immediately.

Severity increases clear existing acks on the case. Same severity and `severitydecrease` keep existing acks.

In v1, an ack token acks only the target that received it. Configurable "this target vs. all targets" acks are deferred to post-1.0. This replaces the earlier decision that an ack can name specific effluent targets or all effluent targets for that case.

An ack covers only the case that was acked. A topic can have many open cases. A case is still identified by source + subject. An ack does not close a case. System status needs clearing from the source.

Live acks stay in `case_acks`, one row per case and target, with the ack-received time. Ack tokens remain valid until case close, and a repeated ack is idempotent and updates `acked_at`. This replaces the earlier decision that an ack for a target that already has a live ack is ignored.

When a mute ends, Klaxoff still waits for the next scheduled repeat.

### Optional `UserActionAdapter` interface

`influent.Adapter` remains the source-only interface: `Name`, `Prepare`, `Start`, `Health`, and `ValidateConfig`.

An optional `influent.UserActionAdapter` interface declares user-action support:

```go
FormatAction(ctx context.Context, req ActionFormatRequest) (string, error)
```

`influent.Options` provides `ActionSink` and `AckSourcePublisher`. `ActionSink` submits `UserAction{Kind: "ack" | "resolve", Token: string, Actor: string}`. `AckSourcePublisher` is:

```go
PublishAckSources(ctx context.Context, ackSources []string) error
```

Core binds the adapter's own name when constructing `Options`. `ack_sources` is stored in its own table, separate from notice `sources`. The schema stays at version 1. Core owns the single transactional write replacing that adapter's published `ackSources`. If `PublishAckSources` fails, core emits `klaxoffCore.ackSourceUpdateFailure` at warning severity and returns the error.

An influent adapter can be source-only, user-action-only, or dual (publishing both `sources` and `ackSources`).

User ack and user resolve stay separate from required influent adapter message types. The current names are `klaxoff.ack` and `klaxoff.userresolve`. They are not `klaxoff.notify` or `klaxoff.resolve` notices.

### Escalation-level `ackSources`, `FormatAction`, and digests

`ackSources` are associated at the escalation level. All targets on that level receive the strings from all `ackSources` configured on that level. Level routes still refer to effluent targets by a stable adapter-qualified name, like `smtp/will`. An `ackSource` is adapter-qualified the same way, so two influent adapters can both publish an `ackSource` with the same name.

For any non-one-time message, core attaches a resolve string from each configured `ackSource`, and an ack string from each configured `ackSource` when the current escalation level has `ack_timeout > 0`. One-time messages do not receive ack or resolve strings.

In a digest, only the newest eligible item receives ack and resolve strings. Older items in the digest do not.

If a level references an `ackSource` whose adapter is not currently running, or `FormatAction` fails at delivery time, core logs a warning and still sends the alert without that adapter's action string, so alerting is never blocked by a down ack adapter.

`effluent.Delivery` carries the formatted ack and resolve action strings, for example `AckActions []string` and `ResolveActions []string` on `Delivery` and on a digest item. The slog effluent adapter logs them when present.

### User resolve (`klaxoff.userresolve`) and action handling

Both source `klaxoff.resolve` and user resolve (`klaxoff.userresolve`) funnel into the same internal `closeCase` path: closing the case, dropping pending scheduled, outbox, and held messages, and sending resolution notices to opted-in targets on the current level.

Source resolve is authenticated by the source's credentials and identifies the case by `(source, subject)`. User resolve is authenticated by the action token, identifies the case from the token, and records `klaxoff.userresolve` plus optional `actor` in the input log.

A user may resolve a critical case that has since dropped to warning, and a later report opens a new case. Closing a case because its topic or severity config no longer exists still does not send resolution notices. Normal case closes, including user resolve, still send resolution notices when that target opted in.

Submitting an ack or resolve for an invalid or expired token, or for an already-closed case, returns distinct typed errors (`ErrInvalidActionToken`, `ErrCaseAlreadyClosed`, or matching naming convention) so the adapter can report the exact reason to the user.

### Action token lifecycle and mutually exclusive retention

Core mints opaque random tokens at delivery time, right before calling `FormatAction` and `Send`, never while queued or held, so muted, dropped, and older-digest items never mint tokens.

Tokens are stored hashed (salted SHA-256, matching HTTP API key hashing) in `action_tokens` keyed by `token_hash` with `(case_id, adapter, target, action_kind, created_at)`.

All tokens for `case_id` are deleted in the same transaction when the case closes, via source resolve, user resolve, one-time close, or removed topic or severity config. All tokens for `(adapter, target)` are deleted in the same transaction when a target is removed via `PublishTargets`.

Ack tokens remain valid until case close. A repeated click is idempotent and updates `acked_at`.

Token retention in `settings` supports mutually exclusive modes: either count or TTL, never both.

- Count mode (default): `action_token_max_per_target` (default `10`) per `(case_id, adapter, target, action_kind)`. On insert, core trims oldest tokens beyond the cap in the same write.
- TTL mode: `action_token_ttl` (duration). Tokens older than the TTL are rejected on lookup and pruned on insert, and during log pruning in #21/#22.

### `http-ack` dual influent adapter

`http-ack` is a separate influent adapter. It implements `UserActionAdapter` and publishes both `sources` and `ackSources`. The existing `http` adapter remains source-only, so both interfaces are exercised.

The default listen address is `:8081`. TLS is left to a reverse proxy for v1, matching `http`. Each `ackSource` has a `base_url` config so `FormatAction` builds full action URLs.

`http-ack` keeps `POST /v1/notices` and `GET /healthz` like `http`.

User-action routes:

- `GET /v1/ack/{token}` and `GET /v1/resolve/{token}` render a small HTML confirmation page that submits `POST /v1/ack/{token}` or `POST /v1/resolve/{token}`. The confirmation page prevents link-preview bots from mutating state on `GET`.
- `POST /v1/ack/{token}` and `POST /v1/resolve/{token}` can also be called directly.

Users authenticate acks and resolves with tokens. Sources on `http-ack` still authenticate notices with an API key, matching `http`.

### Storage from #19

The current schema version is 1. Until Klaxoff 1.0, schema changes stay at version 1.

- `escalation_levels` stores the level `ack_timeout`. `level_targets` no longer stores a per-target ack timeout.
- Escalation levels store the `ackSources` associated with that level.
- `ack_sources` stores published influent `ackSources`, separate from notice `sources`.
- `case_acks` holds live acks, one row per case and target, with `acked_at`. An ack covers only the target that received the token.
- `action_tokens` stores hashed action tokens keyed by `token_hash`, with `case_id`, `adapter`, `target`, `action_kind`, and `created_at`.
- Token retention lives in `settings` as mutually exclusive `action_token_max_per_target` or `action_token_ttl`.

## Implementation steps for #20

Each step is one commit and one sub-issue.

- 20.1 Storage: move `ack_timeout` onto `escalation_levels` and stop storing a per-target ack timeout on `level_targets`. Store each level's `ackSources`. Add `ack_sources` separate from `sources`, and `action_tokens` keyed by `token_hash`. Add mutually exclusive token-retention settings. Keep `case_acks`. Run a full test of the storage package before counting this step done, covering fresh databases. The schema stays version 1 until Klaxoff 1.0.
- 20.2 User-action interfaces: add optional `influent.UserActionAdapter` with `FormatAction`, add `ActionSink` and `AckSourcePublisher` to `influent.Options`, bind the adapter name in core, and emit `klaxoffCore.ackSourceUpdateFailure` at warning severity when `PublishAckSources` fails. Leave `influent.Adapter` as the source-only lifecycle interface.
- 20.3 Ack lifecycle: silence repeats only for the acked `(case_id, adapter, target)` while `now - acked_at < level.ack_timeout`. Drop held messages for an acked target. Do not block resolution notices. Resume repeats on the same level after the timeout. Immediately notify when escalating to a higher level with a shorter or `0` timeout. Clear acks on a severity increase. Keep acks on the same severity and on `severitydecrease`. Treat a repeated ack as idempotent and update `acked_at`.
- 20.4 Tokens, `FormatAction`, and delivery: mint tokens at delivery time only. Hash them with salted SHA-256. Attach resolve strings from each configured `ackSource` on non-one-time messages, and ack strings when `ack_timeout > 0`. Put `AckActions` and `ResolveActions` on `Delivery` and digest items, with only the newest eligible digest item receiving them. If an `ackSource` adapter is down or `FormatAction` fails, log a warning and send the alert without that string. Delete tokens on case close and on `PublishTargets` removal. Enforce count or TTL retention.
- 20.5 User resolve and action errors: funnel source `klaxoff.resolve` and user `klaxoff.userresolve` into the same `closeCase` path. Authenticate user actions by token. Record `klaxoff.userresolve` and optional `actor` in the input log. Return distinct typed errors for an invalid or expired token and for an already-closed case.
- 20.6 `http-ack` adapter and slog action strings: add the dual `http-ack` influent adapter with default listen `:8081`, per-`ackSource` `base_url`, `POST /v1/notices`, `GET /healthz`, confirmation `GET` pages, and direct `POST` action routes. Keep `http` source-only. Log `AckActions` and `ResolveActions` from the slog effluent adapter when present. Cover the path with end-to-end tests.

## Open questions

These items are still undecided, or are left for later.

- Configurable "this target vs. all targets" acks are deferred to post-1.0.
- Full table schemas will be handled later.
