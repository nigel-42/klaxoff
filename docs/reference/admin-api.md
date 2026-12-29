# Admin API

The post-launch configuration and status API is plain HTTP + JSON in `internal/api`. It uses Go stdlib `net/http`. TLS is left to a reverse proxy. Influent adapters still own `POST /v1/notices` and user-action routes on their own listen addresses.

Launch keys: [server-cli-and-config.md](server-cli-and-config.md). Adapter config routes: [builtin-adapters.md](builtin-adapters.md).

## Bind and auth

| Setting | Default | Disable |
| --- | --- | --- |
| `api_listen` | `127.0.0.1:8082` | explicit empty string |
| `api_token` | empty (no auth) | n/a |

When `api_token` is non-empty, every route except `GET /core/health` requires `Authorization: Bearer <token>`. That includes `GET /core/version`. Tokens are compared in constant time after SHA-256. Missing or invalid tokens return `401` `{"error":"unauthorized"}`.

JSON request bodies are strict: unknown fields are rejected, max `1 MiB`. Successful JSON responses use `Content-Type: application/json`. Errors use `{"error":"<message>"}`.

| Status | When |
| --- | --- |
| `200` | Successful `GET`, `PATCH`, `PUT`, or action `POST` |
| `201` | `POST` that creates a key |
| `204` | Successful `DELETE` |
| `400` | Bad JSON, unknown field, oversize body, or failed validation |
| `401` | Missing or invalid API bearer token when `api_token` is set |
| `404` | Unknown topic, route, case, adapter, key, target, or ack source |
| `409` | Ack or resolve of a case that is already closed |
| `503` | Temporary storage or core failure |

On process shutdown the API stops accepting new requests and waits up to 5s for in-flight handlers.

## `/core` routes

| Method | Path | Behavior |
| --- | --- | --- |
| `GET` | `/core/health` | Unauthenticated. `status` is `ok` or `degraded` plus `log_pruner` |
| `GET` | `/core/version` | Build identity: `version`, `commit`, `build_time`. Token-protected when `api_token` is set |
| `GET` | `/core/settings` | Stored timezone, log limits, prune interval, action-token retention |
| `PATCH` | `/core/settings` | Partial settings update. Timezone must be a valid IANA name |
| `GET` | `/core/config` | Resolved launch-only config. Never returns `api_token`; includes `api_token_configured` |
| `GET` | `/core/topics` | Stored topic names. `?full=true` returns full configs |
| `GET` `PUT` `DELETE` | `/core/topics/{topic}` | Read, replace, or delete one topic. Writes go through core |
| `GET` `PUT` `DELETE` | `/core/topics/{topic}/routes/{severity}` | Read, write, or delete one route. Deleting the last route returns `400` |
| `GET` | `/core/targets` | Published targets |
| `PUT` | `/core/targets/{adapter}/{target}/consolidation` | Update cross-topic consolidation |
| `POST` | `/core/targets/{adapter}/{target}/restart` | `Handler.RestartTarget` |
| `GET` | `/core/sources` | Published influent sources |
| `GET` | `/core/ack-sources` | Published ack sources |
| `GET` | `/core/adapters` | Supervisor status: direction, name, dead, failures, backoff |
| `POST` | `/core/adapters/{direction}/{name}/restart` | Direction-aware `Supervisor.RestartAdapter` |
| `GET` | `/core/cases` | Open cases. Optional `?topic=` |
| `GET` | `/core/cases/{id}` | One open case plus `acks`, `scheduled`, and `held` |
| `POST` | `/core/cases/{id}/ack` | Manual ack. Body: `adapter`, `target`, optional `actor` |
| `POST` | `/core/cases/{id}/resolve` | Manual resolve. Optional body `actor` |
| `GET` | `/core/scheduled` | Pending scheduled messages. Optional `?case_id=` or `?target=adapter/name` |
| `GET` | `/core/held` | Held messages. Optional `?target=adapter/name` |
| `GET` | `/core/outbox` | Outbox entries |
| `GET` | `/core/logs/input` | `?after_id=&limit=&since=&until=` |
| `GET` | `/core/logs/output` | Those plus `?case_id=&target=&result=` |
| `POST` | `/core/logs/prune` | One prune pass now |

`limit` defaults to `100` and must be between `1` and `1000`. `since` and `until` are RFC3339.

Manual ack writes `klaxoff.ack`, silences that target, drops that target's held messages, and leaves escalation running. Manual resolve writes `klaxoff.userresolve` and closes the case through `closeCase`.

## Adapter mounts

Adapters that implement `ConfigAPIProvider` are mounted at `/influent/{name}/` and `/effluent/{name}/` with `http.StripPrefix`. After a supervised restart, handlers dispatch to the live adapter from the latest `Prepare`. Core does not parse adapter JSON.

Effluent adapters that implement `SecretTargetConfig` redact write-only target fields on read. Each secret field is returned as `{"set": true}` or `{"set": false}`. A target update that omits the secret keeps the stored value. An explicit empty string clears it. `slog` does not implement this interface, so its target reads still return the stored target object unchanged.
