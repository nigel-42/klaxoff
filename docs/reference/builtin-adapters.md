# Built-in adapters

Compiled names: influent `http`, `http-ack`; effluent `slog`. HTTP adapters serve plain HTTP.

Scoped environment suffixes use `config.EnvName`. For `http-ack`, the influent prefix is `KLAXOFF_INFLUENT_HTTP_ACK_`.

## `http`

Source-only influent adapter. Does not implement `UserActionAdapter`.

### Launch config (`influent_config.http`)

| Key | Type | Default |
| --- | --- | --- |
| `listen` | string | `:8080` |

Override: `KLAXOFF_INFLUENT_HTTP_LISTEN`. A non-empty env value wins over config.

### Runtime blob (`influent_adapter_config`, `blob_version` 1)

```json
{"keys":[{"id":"<id>","salt":"<hex>","hash":"<hex>","sources":["<source>"]}]}
```

`ValidateConfig` requires a unique non-empty `id`, hex `salt` and `hash`, and at least one non-empty `source` per key. An omitted `id` is generated on load or save. Empty input normalizes to `{"keys":[]}`. `blob_version` stays `1`.

### Setup (`influent_setup.http`)

Used only when no stored row exists. Each key is either plaintext or a pre-hashed entry, never both:

```json
{"keys":[
  {"id":"<id>","key":"<plaintext>","sources":["src-a"]},
  {"salt":"<hex>","hash":"<hex>","sources":["src-b"]}
]}
```

Plaintext keys are salted and hashed before write. SQLite stores hashes only. Empty setup seeds `{"keys":[]}`.

Published `sources` are the distinct source names from the stored keys.

### HTTP

| Method | Path | Auth | Success |
| --- | --- | --- | --- |
| `GET` | `/healthz` | none | `200` `{"status":"ok"}` |
| `POST` | `/v1/notices` | `Authorization: Bearer <key>` | `202` `{"status":"accepted"}` after `Submit` returns nil |

Notice body: strict JSON, unknown fields rejected, max `1 MiB`. Required fields match `core.Notice`. `title` and `body` may appear at the top level or under `data`. Top-level values fill empty `data` fields. `severitydecrease` is the only accepted decrease flag name. `time` is JSON `time.Time` (RFC3339).

| Status | Body | Condition |
| --- | --- | --- |
| `400` | `invalid notice` | Bad JSON, unknown field, oversize body, or invalid notice |
| `401` | `unauthorized` | Missing/invalid bearer token |
| `403` | `forbidden` | Key does not allow `source` |
| `503` | `temporary failure` | Temporary `Submit` error, other `Submit` error, or panic |

On invalid JSON, a token that matches no key still returns `401`.

Notice handlers read mutex-guarded keys on each request.

### Config API (`/influent/http/...`)

| Method | Path | Behavior |
| --- | --- | --- |
| `GET` | `/config` | Launch `listen` plus stored keys with secrets redacted |
| `GET` | `/keys` | Key metadata: `id` and `sources` |
| `POST` | `/keys` | Create a key. Omitting key material generates a key and returns the plaintext once |
| `PATCH` | `/keys/{id}` | Update sources and optionally replace key material |
| `DELETE` | `/keys/{id}` | Remove a key |

Reads never return plaintext, `salt`, or `hash`. After a successful mutation the adapter validates, saves, reloads keys under the mutex, and calls `PublishSources`.

### CLI

```
klaxoff influent http keygen --source <source> [--source <source> ...]
```

Prints:

```
key: <hex>
entry: {"id":"...","salt":"...","hash":"...","sources":["..."]}
```

Key material: 32 random bytes, hex-encoded. Salt: 16 random bytes, hex-encoded. Hash: hex SHA-256 of `salt || plaintext`. At least one `--source` is required.

On `ctx` cancel the server shuts down with a 5s timeout.

## `http-ack`

Dual influent adapter. Implements `UserActionAdapter`. Publishes `sources` from keys and `ackSources` from `ack_sources` map keys.

### Launch config (`influent_config.http-ack`)

| Key | Type | Default |
| --- | --- | --- |
| `listen` | string | `:8081` |

Override: `KLAXOFF_INFLUENT_HTTP_ACK_LISTEN`.

### Runtime blob (`blob_version` 1)

```json
{
  "keys": [{"id":"<id>","salt":"<hex>","hash":"<hex>","sources":["<source>"]}],
  "ack_sources": {"ops": {"base_url": "https://ack.example"}}
}
```

Each `ack_sources` name must be non-empty and each entry needs `base_url`. Trailing `/` is stripped. Empty input normalizes to empty keys and ack sources.

### Setup

Same key forms as `http`, plus `ack_sources`. Empty setup seeds empty keys and ack sources.

### `FormatAction`

Returns `<base_url>/v1/<kind>/<token>` for `kind` `ack` or `resolve`. Unknown ack source, empty `base_url`, invalid kind, or empty token returns an error.

### HTTP

Keeps `GET /healthz` and `POST /v1/notices` with the same notice contract as `http`.

| Method | Path | Success |
| --- | --- | --- |
| `GET` | `/v1/ack/{token}` | `200` HTML confirmation form posting to `/v1/ack/{token}` |
| `GET` | `/v1/resolve/{token}` | `200` HTML confirmation form posting to `/v1/resolve/{token}` |
| `POST` | `/v1/ack/{token}` | `200` `{"status":"ok"}` |
| `POST` | `/v1/resolve/{token}` | `200` `{"status":"ok"}` |

`GET` with an empty token returns `400` `invalid action token`. `GET` does not submit the action.

`POST` reads `actor` from form value `actor`, then query `actor`.

| Status | Body | Condition |
| --- | --- | --- |
| `404` | `invalid action token` | `core.ErrInvalidActionToken` |
| `409` | `case already closed` | `core.ErrCaseAlreadyClosed` |
| `400` | `invalid action` | `core.IsInvalid` |
| `503` | `temporary failure` | missing `ActionSink` or other error |

### CLI

```
klaxoff influent http-ack keygen --source <source> [--source <source> ...]
```

Same output and key format as `http` keygen.

### Config API (`/influent/http-ack/...`)

`http-ack` exposes every `http` config route, plus:

| Method | Path | Behavior |
| --- | --- | --- |
| `GET` | `/ack-sources` | Stored `ack_sources` map |
| `PUT` | `/ack-sources/{name}` | Create or replace one ack source. Body: `{"base_url":"..."}` |
| `DELETE` | `/ack-sources/{name}` | Remove one ack source |

After a successful mutation the adapter reloads runtime state under the mutex and calls `PublishSources` and/or `PublishAckSources`.

## `slog`

Effluent adapter. No delivery receipts. No adapter CLI.

### Launch config (`effluent_config.slog`)

| Key | Type | Default |
| --- | --- | --- |
| `backoff` | duration string | `1s` |
| `backoff_max` | duration string | `30s` |
| `give_up_after` | duration string | `1m` |
| `dead_after_consecutive_failures` | int | `10` |

Environment overrides, after config:

| Suffix | Key |
| --- | --- |
| `BACKOFF` | `backoff` |
| `BACKOFF_MAX` | `backoff_max` |
| `GIVE_UP_AFTER` | `give_up_after` |
| `DEAD_AFTER_CONSECUTIVE_FAILURES` | `dead_after_consecutive_failures` |

All four resolved values must be positive.

`Backoff(attempt)` starts at `backoff` and doubles until `backoff_max`. Attempt `< 1` is treated as `1`.

### Runtime blob (`effluent_adapter_config`, `blob_version` 1)

```json
{
  "targets": {
    "stderr": {"output": "stderr", "format": "text"},
    "file": {"output": "/var/log/klaxoff.log", "format": "json", "limit": 32768}
  }
}
```

| Field | Rule |
| --- | --- |
| target name | required, non-empty |
| `output` | required; `stdout`, `stderr`, or a file path |
| `format` | required; `text` or `json` |
| `limit` | file targets only; default `32768` (`32 << 10`); must be positive if set |

`stdout` and `stderr` are not pruned. File targets append, then drop oldest complete records until the file is within `limit`. If the newest record alone exceeds `limit`, that record is kept. Records are newline-terminated.

Empty setup seeds `{"targets":{}}`. Published target names are the map keys.

### Output format

Text notice:

```
notice id=<id> source=<source> subject=<subject> topic=<topic> severity=<severity> title=<title> body=<body>
```

Resolution notices start with `resolution` instead of `notice`. Empty fields are omitted. Text timestamps are not written on a single notice. Action strings append ` ack=<value>` and ` resolve=<value>`.

JSON notice fields: `id`, `source`, `subject`, `topic`, `severity`, `title`, `body`, `resolution_notice`, optional `time` and `received_at` as UTC RFC3339Nano, optional `ack_actions` and `resolve_actions`.

Text digest items are joined with a blank line (`\n\n`). Text digest items append ` times=` plus comma-separated UTC RFC3339Nano values from `Times`. JSON digest:

```json
{"kind":"digest","adapter":"slog","target":"<name>","messages":[...]}
```

Unknown `delivery.Target` fails `Send`.

### Config API (`/effluent/slog/...`)

| Method | Path | Behavior |
| --- | --- | --- |
| `GET` | `/config` | Resolved launch retry settings plus stored targets |
| `GET` | `/targets` | Stored target map |
| `PUT` | `/targets/{name}` | Create or replace one target |
| `DELETE` | `/targets/{name}` | Remove one target |

Launch-only backoff, give-up, and consecutive-failure settings are read-only on `GET /config`. After a successful mutation the adapter saves the blob, reloads targets under the mutex, and calls `PublishTargets`. Removing a target drops that target's scheduled, outbox, held, and action-token rows.
