Superseded by [docs/planning/adapterKinds.md](adapterKinds.md). The adapter design in this historical note is no longer the implemented design.

# Core and adapter configuration interface

This document records decisions agreed so far for the core and adapter configuration interface (issue #98). Agreed decisions are listed first. Open questions are listed separately. Nothing here should be read as a decision beyond what has been agreed.

The owner uses **influent** for inputs and **effluent** for outputs. Those terms are used below.

## Agreed decisions

### Scope of this step

Issue #98 is planning a post-launch HTTP configuration and status API for humans and systems. The API reads and writes stored core settings, topic configuration, published sources and targets, adapter runtime config, cases, queues, and logs. It also lets a front end ack or resolve an open case.

This step records the #98 decisions below. It replaces the earlier notes that there is no user-operated runtime editor, that a future GUI or config API project would edit SQLite, and that adapter or target restart has no HTTP admin endpoint.

The matching implementation is also #98. The current schema version is 1. Until Klaxoff 1.0, schema changes stay at version 1. Do not bump the schema version. Adapter `blob_version` stays `1`. See [docs/planning/storage.md](storage.md).

Architecture decisions are also recorded in [docs/design.md](../design.md). Current launch, settings, adapter, and storage contracts remain in [docs/reference/](../reference/) until the implementation updates those manuals.

The config API is not an influent notice input. Influent adapters still own `POST /v1/notices` and user-action routes on their own listen addresses.

### Transport and server (`internal/api`)

The API is plain HTTP + JSON using Go stdlib `net/http`. It adds no new dependencies and keeps `CGO_ENABLED=0`. TLS is left to a reverse proxy, matching the HTTP influent adapters.

Add package `internal/api`. `cmd/klaxoff` `serve` starts that server after adapters are prepared, beside the due-message loop, the log-pruner goroutine, and the adapter supervisor. Graceful shutdown is tied to the server context: on cancel, stop accepting new API requests, wait for in-flight handlers with the same 5s shutdown timeout used by the HTTP adapters, then continue the existing adapter, due-loop, and pruner shutdown.

JSON request bodies are strict. Unknown fields are rejected. The request body size limit is 1 MiB. Successful JSON responses use `Content-Type: application/json`. Error responses use JSON `{"error":"<message>"}`.

| Status | When |
| --- | --- |
| `200` | Successful `GET`, `PATCH`, `PUT`, or action `POST` |
| `201` | `POST` that creates a key or similar resource |
| `204` | Successful `DELETE` |
| `400` | Bad JSON, unknown field, oversize body, or failed validation |
| `401` | Missing or invalid API bearer token when `api_token` is set |
| `404` | Unknown topic, route, case, adapter, key, target, or ack source |
| `409` | Ack or resolve of a case that is already closed |
| `503` | Temporary storage or core failure |

Startup config follows the existing precedence: defaults, then YAML, then environment, then flags.

| Setting | Default | YAML | Environment | Flag |
| --- | --- | --- | --- | --- |
| API listen address | `127.0.0.1:8082` | `api_listen` | `KLAXOFF_API_LISTEN` | `--api-listen` |
| Optional bearer token | empty | `api_token` | `KLAXOFF_API_TOKEN` | `--api-token` |

`api_listen` and `api_token` are launch-only. They are not stored in SQLite. Changing either requires a process restart.

Enable and disable behavior for `api_listen`:

- Unset after all layers resolve: bind `127.0.0.1:8082`.
- Explicit empty string after all layers resolve (`api_listen: ""`, `KLAXOFF_API_LISTEN` set to empty, or `--api-listen=`): do not start the API server. The rest of Klaxoff still runs.
- Any other value: bind that address. A bind failure fails launch.

`api_token` default empty means no API auth. That matches same-host Docker, where the default bind is loopback. When `api_token` is non-empty, every config API route except `GET /core/health` requires `Authorization: Bearer <token>`. Compare the presented token to the configured token in constant time (`crypto/subtle.ConstantTimeCompare` after hashing both values with SHA-256 so unequal lengths still compare in constant time). A missing or invalid token returns `401`.

`GET /core/health` stays unauthenticated even when `api_token` is set, matching adapter `GET /healthz`, so Docker and other orchestrators can probe it without the token. The health body does not include `api_token` or other secrets.

A remote front end binds a non-loopback `api_listen` and should set `api_token`. Binding a non-loopback address with an empty token is allowed and is not a launch failure.

`GET /core/config` is the read-only view of resolved launch-only config. It never returns `api_token`. When a token is set, the response includes `"api_token_configured": true`. When no token is set, `"api_token_configured": false`.

### Adapter route registration and live reload

Core stays completely blind to adapter config schemas. Each adapter owns its own config parsing, defaults, validation, and HTTP shapes.

Add an optional interface, implemented by adapters that expose runtime config routes:

```go
type ConfigAPIProvider interface {
	RegisterConfigRoutes(mux *http.ServeMux)
}
```

The same method name is used on influent and effluent adapters. An adapter that does not implement `ConfigAPIProvider` simply has no `/influent/{name}/` or `/effluent/{name}/` routes.

The central server mounts those routes under `/influent/{name}/` and `/effluent/{name}/` with `http.StripPrefix`. Adapter handlers see paths such as `/config` and `/keys`. After a supervised adapter restart, the mounted handlers dispatch to the live adapter instance produced by the latest `Prepare`.

Runtime adapter config changes do not drop or rebind the adapter's notice listener. On a successful config mutation the adapter:

1. Builds the proposed blob and calls `ValidateConfig`.
2. Writes the blob only when validation passes (`SaveInfluentAdapterConfig` or `SaveEffluentAdapterConfig`). Storage still does not call the plugin. A failed validation writes nothing, leaves the stored blob unchanged, returns the error to the caller, and reports `klaxoffCore.sourceUpdateFailure` or `klaxoffCore.targetUpdateFailure` at warning severity.
3. Reloads in-memory runtime state under the adapter mutex.
4. Immediately calls `PublishSources`, `PublishAckSources`, or `PublishTargets` as applicable.

Notice and action handlers read that mutex-guarded state on each request. They do not capture keys or targets once at `Start`.

A full adapter restart stays available through `POST /core/adapters/{direction}/{name}/restart`. Restart still re-runs `Prepare`, which reloads stored config from SQLite.

`http`, `http-ack`, and `slog` implement live reload. Launch-only adapter settings such as `listen` still require an adapter restart or process restart.

### Core API (`/core/...`)

All core mutations go through core, not by writing SQLite behind core's back. Topic and route writes use `Handler.SaveTopicConfig` or a new route-level core method that saves the topic and then reconciles that topic's open cases, matching the existing rule that open cases pick up a topic config change immediately.

JSON field names use the stored snake_case names already used in YAML and SQLite settings.

#### Settings

`GET /core/settings` returns the stored ongoing settings:

```json
{
  "timezone": "UTC",
  "message_log_max_days": 30,
  "message_log_max_size": 33554432,
  "message_log_prune_interval_seconds": 3600,
  "action_token_max_per_target": 10,
  "action_token_ttl": null
}
```

Count mode returns `action_token_max_per_target` and a null `action_token_ttl`. TTL mode returns `action_token_ttl` as a Go duration string and a null `action_token_max_per_target`.

Existing reads: `GetTimezone`, `GetRetentionSettings`, `GetMessageLogPruneIntervalSeconds`, `GetActionTokenRetention`.

`PATCH /core/settings` accepts a partial object with any of those keys. Omitted keys stay unchanged.

Validation:

- `timezone` must be a non-empty IANA name accepted by `time.LoadLocation`. Invalid names return `400`. This is stricter than mute evaluation, which currently falls back to UTC for a stored invalid name.
- `message_log_max_days` must be `>= 0` and `<= 106751`. `0` is accepted.
- `message_log_max_size` must be `>= 0`. `0` is accepted.
- `message_log_prune_interval_seconds` must be `>= 1`.
- Action token retention is count or TTL, never both. A patch that sets `action_token_max_per_target` switches to count mode and clears TTL. A patch that sets `action_token_ttl` switches to TTL mode and clears the count. Setting both in one request returns `400`. Count `0` stores the default `10`, matching `SaveActionTokenRetention`. TTL must be a positive Go duration.

Existing writes: `SetTimezone`, `SetMessageLogMaxDays`, `SetMessageLogMaxSize`, `SetMessageLogPruneIntervalSeconds`, `SaveActionTokenRetention`. Add a core settings save that applies the patch and validates timezone with `time.LoadLocation` before `SetTimezone`. The prune interval change takes effect on the next pruner cycle without restart, matching the stored-interval rule.

#### Launch config

`GET /core/config` returns the resolved launch-only config: plugin lists, `database_path`, `log_level`, supervision values, `send_concurrency_cap`, `api_listen`, `api_token_configured`, and opaque `influent_config` / `effluent_config`. It does not return `api_token`. It does not return `influent_setup` or `effluent_setup`, which can contain plaintext keys. There is no `PATCH` for launch-only config.

This route uses the resolved `config.Config` held by the server. It needs no new storage method.

#### Topics and routes

`GET /core/topics` returns stored topic names from `ListTopics`. `GET /core/topics?full=true` returns each topic's full config from `GetTopicConfig`.

`GET /core/topics/{topic}` returns one topic from `GetTopicConfig`. Unknown topic returns `404`.

`PUT /core/topics/{topic}` writes the full topic config. The path topic must match the body topic. Validation reuses the existing topic rules: at least one route, unique severities from `info`, `warning`, `error`, `critical`, at least level `0`, levels unique and in `0–255`, `ack_timeout_seconds` not negative, `ack_sources` adapter-qualified, each target naming `adapter` and `target`, and non-one-time targets needing `repeat_seconds > 0`. The write goes through `Handler.SaveTopicConfig`, which adds or replaces the topic and reconciles open cases.

`DELETE /core/topics/{topic}` goes through `Handler.DeleteTopic`. Open cases for that topic close without resolution notices, matching removed topic config.

`GET /core/topics/{topic}/routes/{severity}` returns one routing rule from `GetRoutingRule`.

`PUT /core/topics/{topic}/routes/{severity}` writes one route. The path severity must match the body severity and must be one of the four core severities. Core loads the topic, replaces or inserts that severity, and saves through the same core topic-save path so open cases reconcile live. A missing topic is created with that one route.

`DELETE /core/topics/{topic}/routes/{severity}` removes that severity. Deleting the last remaining route returns `400`; delete the topic instead. Core saves the remaining routes through the same topic-save path. If the removed severity still has open cases, those cases close because that severity config no longer exists, without resolution notices.

Storage already has `GetTopicConfig`, `SaveTopicConfig`, `AddTopic`, `DeleteTopic`, `ListTopics`, `GetRoutingRule`, `AddRoutingRule`, and `DeleteRoutingRule`. Core already has `SaveTopicConfig` and `DeleteTopic`. Add core methods to save or delete one route through `applyTopicConfig`.

Dotted topic names are valid path segments. Clients percent-encode a topic when needed.

#### Targets, sources, and ack sources

`GET /core/targets` returns published targets from `ListTargets`, including adapter, name, cross-topic consolidation, and dead flag.

`PUT /core/targets/{adapter}/{target}/consolidation` updates the stored cross-topic consolidation on an already published target. Body: `consolidation_quantity` and `consolidation_period_seconds`. Both null clears the cross-topic rule. A missing target returns `404`. Existing write: `SaveTarget`. Adapter-owned target details stay in the adapter blob and are edited on the adapter routes.

`POST /core/targets/{adapter}/{target}/restart` calls `Handler.RestartTarget`. The target waits for the next scheduled repeat. A missing or not-dead target still succeeds if the target is published; restarting a live target clears the in-memory failure count.

`GET /core/sources` returns published influent sources. `GET /core/ack-sources` returns published `ackSources`. Existing `ListSources` and `ListAckSources` require an adapter name. Add list-all methods, or list enabled adapters and concatenate.

#### Health, adapters, and cases

`GET /core/health` returns overall health plus log-pruner status:

```json
{
  "status": "ok",
  "log_pruner": {
    "running": true,
    "dead": false,
    "failures": 0,
    "last_run": "2026-12-26T22:00:00Z",
    "last_error": ""
  }
}
```

`status` is `ok` when the process is serving and the log pruner is not dead. `status` is `degraded` when the log pruner is dead. `running` is true while the pruner goroutine is in its supervised loop. `dead` is true after `supervision_dead_after_failures` consecutive pruner failures. `failures` is the current consecutive-failure count. `last_run` is the last completed pass time. `last_error` is the last prune or supervision error, or empty. Add core methods that record and read this status. The pruner currently keeps failures only on the stack of `RunLogPruner`.

`GET /core/adapters` returns supervisor status for each enabled adapter: `direction` (`influent` or `effluent`), `name`, `dead`, `failures`, and `backoff`. Existing supervisor reads are `Dead`, `Failures`, and `Backoff`, keyed today by adapter name only. Add a list method and make lookup direction-aware so `/core/adapters/{direction}/{name}` cannot restart the wrong adapter if names ever overlap.

`POST /core/adapters/{direction}/{name}/restart` calls `Supervisor.Restart`. Unknown direction or name returns `404`. `main.serve` currently discards the supervisor (`_ = supervisor`). Retain the supervisor in `serve` and pass it to the API server.

`GET /core/cases` returns open cases from `ListOpenCases`. `GET /core/cases?topic=` uses `ListOpenCasesForTopic`.

`GET /core/cases/{id}` returns one open case plus `acks` (`ListCaseAcks`), `scheduled` (`ListScheduledMessagesForCase`), and `held` (held rows for that case). Add `GetCase(id)` and `ListHeldMessagesForCase`. A closed or unknown id returns `404`. History of resolved cases stays in the logs.

#### Manual case ack and resolve

A front end can ack or resolve without an action token. Token-authenticated influent actions stay as they are.

`POST /core/cases/{id}/ack` body:

```json
{"adapter":"slog","target":"stderr","actor":"ops"}
```

`adapter` and `target` are required. `actor` is optional. The handler looks up the open case, writes `klaxoff.ack` to the input log, saves the case ack, drops held messages for that target, and silences repeats for that target. Escalation is not paused. Resolution notices are not blocked. A repeated ack is idempotent and updates `acked_at`. Unknown or closed case returns `404` or `409`. Add `Handler.AckCase`. Reuse the existing token-ack effects after case lookup. Do not mint or consume action tokens.

`POST /core/cases/{id}/resolve` body:

```json
{"actor":"ops"}
```

`actor` is optional. The handler writes `klaxoff.userresolve` to the input log and closes the case through the shared `closeCase` path, including resolution notices to opted-in targets on the current level. Unknown or closed case returns `404` or `409`. Add `Handler.ResolveCase`. Token user resolve continues to use `SubmitAction`.

#### Queues and logs

`GET /core/scheduled` returns pending scheduled messages. Optional `?case_id=` uses `ListScheduledMessagesForCase`. Optional `?target=` is `adapter/name` and uses `ListScheduledMessagesForTarget`. With no filter, add `ListScheduledMessages`.

`GET /core/held` returns held messages from `ListHeldMessages`. Optional `?target=` is `adapter/name` and uses `ListHeldMessagesForTarget`.

`GET /core/outbox` returns outbox entries from `ListOutboxEntries`.

`GET /core/logs/input` accepts `?after_id=&limit=&since=&until=`. `GET /core/logs/output` accepts those plus `?case_id=&target=&result=`. `after_id` returns rows with `id` greater than that value, ordered by `id`. `limit` defaults to `100` and must be between `1` and `1000`. `since` and `until` are RFC3339 timestamps on `received_at` or `recorded_at`. Existing `ReadInputLog` and `ReadOutputLog` return the whole log. Add query methods with those filters.

`POST /core/logs/prune` runs one prune pass now: `PruneInputLog`, `PruneOutputLog`, and `PruneExpiredActionTokens`, independently, matching the scheduled pass. The response reports each result. A prune error still returns `200` with the per-step errors, and still emits `klaxoffCore.logPruningFailed` at warning severity.

### Influent adapter APIs

#### `http` (`/influent/http/...`)

| Method | Path | Behavior |
| --- | --- | --- |
| `GET` | `/config` | Resolved launch `listen` plus stored runtime config with keys redacted |
| `GET` | `/keys` | Key metadata only: `id` and `sources` |
| `POST` | `/keys` | Create a key |
| `PATCH` | `/keys/{id}` | Update sources and optionally replace key material |
| `DELETE` | `/keys/{id}` | Remove a key |

Add `id` to each key entry in the `blob_version` 1 HTTP runtime blob. `id` is a non-empty unique string. If a stored or setup entry omits `id`, generate one on load or save so existing configs remain valid. Do not bump `blob_version`.

`GET /config` and `GET /keys` never return plaintext, `salt`, or `hash`.

`POST /keys` requires `sources` with at least one non-empty source. Key material:

- Omit `key`, `salt`, and `hash`: call `GenerateAPIKey`, store the salted hash, and return the plaintext key once in the `201` body together with `id` and `sources`.
- Supply `key`: salt and hash it, store only the hash, and do not echo the plaintext.
- Supply `salt` and `hash`: store that pre-hashed entry after the existing hex and source checks.
- Supply both plaintext and a salted hash: `400`.

`PATCH /keys/{id}` may replace `sources`. It may also replace key material with the same `key` or `salt`/`hash` rules. Reads after the patch still omit secrets.

After a successful key mutation, validate the full blob with `ValidateConfig`, save it, reload keys under the adapter mutex, and call `PublishSources` immediately. Published sources stay the distinct source names from the stored keys.

`ValidateConfig` continues to require hex `salt` and `hash` and at least one source. It also requires a unique non-empty `id` after defaulting omitted ids.

#### `http-ack` (`/influent/http-ack/...`)

`http-ack` exposes every `http` route above, with the same key `id`, redaction, generation, live reload, and `PublishSources` rules.

It also exposes:

| Method | Path | Behavior |
| --- | --- | --- |
| `GET` | `/ack-sources` | Stored `ack_sources` map |
| `PUT` | `/ack-sources/{name}` | Create or replace one ack source |
| `DELETE` | `/ack-sources/{name}` | Remove one ack source |

`PUT` body is `{"base_url":"..."}`. `base_url` is required. After a successful mutation, validate the full blob, save it, reload runtime state under the mutex, call `PublishSources` if keys changed, and call `PublishAckSources` immediately. `FormatAction` already reads runtime state under the mutex.

### Effluent adapter API

#### `slog` (`/effluent/slog/...`)

| Method | Path | Behavior |
| --- | --- | --- |
| `GET` | `/config` | Resolved launch retry settings plus stored targets |
| `GET` | `/targets` | Stored target map |
| `PUT` | `/targets/{name}` | Create or replace one target |
| `DELETE` | `/targets/{name}` | Remove one target |

`PUT` body is the slog target object: `output`, `format`, and optional `limit`. `ValidateConfig` still requires `output` and `format`, accepts `text` or `json`, and fills the 32 KiB file-limit default. After a successful mutation, save the blob, reload targets under the mutex, and call `PublishTargets` immediately. Removing a target lets core's existing `PublishTargets` write drop that target's scheduled messages, outbox entries, held messages, and action tokens, and clear its death status. Launch-only backoff, give-up, and consecutive-failure settings stay read-only on `GET /config`.

### New methods and hooks inventory

Existing methods stay in use where noted above. The implementation adds the following.

`storage.Storage`:

- `GetCase(id int64) (*Case, error)`
- `ListHeldMessagesForCase(caseID int64) ([]HeldMessage, error)`
- `ListScheduledMessages() ([]ScheduledMessage, error)`
- `ListAllSources() ([]Source, error)` or equivalent adapter-qualified list
- `ListAllAckSources() ([]AckSource, error)` or equivalent adapter-qualified list
- `QueryInputLog(query InputLogQuery) ([]InputLogEntry, error)`
- `QueryOutputLog(query OutputLogQuery) ([]OutputLogEntry, error)`

Keep schema version 1. These are read helpers and filtered queries, not new tables.

`core.Handler`:

- `SaveSettings` / settings patch helper with IANA timezone validation
- `SaveTopicRoute` and `DeleteTopicRoute`, both reconciling open cases through `applyTopicConfig`
- `AckCase(ctx, caseID, adapter, target, actor)`
- `ResolveCase(ctx, caseID, actor)`
- `LogPrunerStatus()` and the bookkeeping that records running, dead, failures, last run, and last error
- `PruneLogsNow(ctx)` for `POST /core/logs/prune`

`supervise.Supervisor`:

- Direction-aware lookup for `Restart`, `Dead`, `Failures`, and `Backoff`
- `List()` (or equivalent) returning direction, name, dead, failures, and backoff

`influent` / `effluent`:

- Optional `ConfigAPIProvider` with `RegisterConfigRoutes(mux *http.ServeMux)`
- Live adapter registry so remounted or long-lived handlers reach the instance from the latest `Prepare`
- `http` and `http-ack`: key `id`, redacted reads, mutex-guarded live reload, per-request key lookup
- `http-ack`: live `ack_sources` reload and `PublishAckSources`
- `slog`: mutex-guarded live target reload and `PublishTargets`

`internal/api`:

- Server start and context-tied graceful shutdown
- Bearer-token middleware with constant-time compare
- `/core/...` handlers
- Mounting of `/influent/{name}/` and `/effluent/{name}/`

`internal/config` and `cmd/klaxoff`:

- `api_listen` and `api_token` through defaults, YAML, env, and flags
- Empty `api_listen` disables the server
- Retain the supervisor in `serve` and start `internal/api`

`SetTimezone` may keep requiring a non-empty name. IANA validation belongs on the API/core save path. Storage save validation for log limits and token retention stays as it is.

## Implementation steps for #98

Each step is one commit. Later steps may land as follow-up commits on the same issue.

- 98.1 Launch settings: add `api_listen` (default `127.0.0.1:8082`) and `api_token` (default empty) through defaults, YAML, environment, and flags. Explicit empty `api_listen` disables the API. Cover precedence, disable, and redaction-ready config fields with config tests. Success: resolved config exposes both keys, empty listen is distinguishable from the default, and launch validation still follows existing rules.
- 98.2 Storage reads for the API: add `GetCase`, `ListHeldMessagesForCase`, `ListScheduledMessages`, list-all sources and ack sources, and filtered `QueryInputLog` / `QueryOutputLog`. Keep schema version 1. Success: storage tests cover lookup, filters, limits, and empty results on a fresh version 1 database.
- 98.3 Core settings, routes, cases, and pruner status: add the settings patch helper with `time.LoadLocation` validation, route save/delete through `applyTopicConfig`, `AckCase`, `ResolveCase`, pruner status bookkeeping, and `PruneLogsNow`. Success: core tests show a settings patch, a live open-case reconcile after a route write, a manual ack that silences one target without pausing escalation, a manual resolve through `closeCase`, and pruner status after a pass.
- 98.4 Supervisor status and retained supervisor: make supervisor lookup direction-aware, add a status list, retain the supervisor in `main.serve`, and keep `Supervisor.Restart` working for a dead adapter. Success: supervisor tests list influent and effluent adapters separately and restart by direction and name.
- 98.5 API server, auth, and health: add `internal/api` with stdlib HTTP + JSON, optional bearer auth, unauthenticated `GET /core/health`, bind/disable from `api_listen`, and context-tied graceful shutdown. Success: tests show default bind, disabled empty listen, `401` on a bad token for a non-health route, unauthenticated health, constant-time token compare, and shutdown on context cancel. No new module dependencies.
- 98.6 Core HTTP routes: implement every `/core/...` route in this document, including request validation, JSON errors, and the existing or new methods named above. Success: handler tests cover settings, topics, routes, targets, sources, cases, manual ack/resolve, queues, logs, prune, adapters, and launch-config redaction.
- 98.7 Adapter route registration: add optional `ConfigAPIProvider`, mount `/influent/{name}/` and `/effluent/{name}/` with `http.StripPrefix`, and dispatch to the live adapter after restart. Success: a test adapter's routes appear under the prefixed path, core does not parse adapter JSON, and a restarted adapter still serves its config routes.
- 98.8 `http` and `http-ack` config APIs: add key `id` at `blob_version` 1 with auto-generation for omitted ids, redacted reads, `POST /keys` generation or supplied material, mutex-guarded live reload, `PublishSources`, and `http-ack` ack-source routes with `PublishAckSources`. Existing stored blobs without `id` still load. Success: adapter tests create, patch, and delete keys without leaking secrets, notices authenticate against reloaded keys without rebinding `listen`, and `http-ack` publishes updated ack sources.
- 98.9 `slog` config API: add `GET /config`, `GET /targets`, `PUT /targets/{name}`, and `DELETE /targets/{name}` with `ValidateConfig`, live reload, and `PublishTargets`. Success: a new target can be sent to without restart, and removing a target drops that target's scheduled, outbox, held, and action-token rows.
- 98.10 End-to-end tests: start Klaxoff with the API enabled, change a topic and a slog target through HTTP, submit a notice, ack and resolve the case through `/core/cases/{id}/...`, and confirm health, auth, and disabled-listen behavior. Success: the e2e tests pass with `CGO_ENABLED=0`.
- 98.11 Reference manuals: update `docs/reference/` for `api_listen`, `api_token`, the `/core` routes, adapter config routes, key `id`, live reload, and manual case ack/resolve.

## Open questions

These items are still undecided, or are left for later.

- Configurable "this target vs. all targets" acks are deferred to post-1.0.
