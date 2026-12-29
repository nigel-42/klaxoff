# ntfy effluent adapter

Compiled name: `ntfy`. The adapter publishes JSON to an ntfy server root. Hosted `https://ntfy.sh` and self-hosted servers are supported equally.

Launch keys follow [server-cli-and-config.md](server-cli-and-config.md). Target writes go through `/effluent/ntfy/`.

## Launch config (`effluent_config.ntfy`)

| Key | Type | Default |
| --- | --- | --- |
| `backoff` | duration string | `1s` |
| `backoff_max` | duration string | `30s` |
| `give_up_after` | duration string | `1m` |
| `dead_after_consecutive_failures` | int | `10` |

Environment suffixes: `BACKOFF`, `BACKOFF_MAX`, `GIVE_UP_AFTER`, `DEAD_AFTER_CONSECUTIVE_FAILURES`.

## Runtime target fields

| Field | Rule |
| --- | --- |
| `server_url` | Optional. Default `https://ntfy.sh`. Must be `http` or `https` |
| `topic` | Required. `[-_A-Za-z0-9]{1,64}` |
| `access_token` | Optional bearer token. Write-only on admin API reads |
| `actor` | Name posted with Ack and Resolve actions |
| `click_url` | Optional ntfy Click URL |

Admin API reads return `access_token` as `{"set": true}` or `{"set": false}`. An update that omits `access_token` keeps the stored value. An explicit empty string clears it.

Empty setup seeds `{"targets":{}}`.

## Priority and tags

| Severity | Priority | Tag |
| --- | --- | --- |
| `info` | 2 | `information_source` |
| `warning` | 3 | `warning` |
| `error` | 4 | `red_circle` |
| `critical` | 5 | `rotating_light` |

There is no per-target priority override.

## Format

- Title is the alert title.
- Body is the message, then a footer such as `servers.nas · source ops · level 1`.
- A digest is titled `N alerts on <topic>` with one line per alert. The body is truncated before ntfy's 4096-byte limit with `…and N more`. Digests are not split and are not sent as attachments.
- A resolution notice is titled `Resolved: <title>`, tag `white_check_mark`, priority 2, and no actions.

## Actions

When core minted action links, the adapter adds ntfy `http` actions `Ack` and `Resolve`. Each action POSTs to the action URL with `Content-Type: application/x-www-form-urlencoded`, body `actor=<actor>`, and `clear=true`. With no links, the message is sent without actions.

Acks silence only the acked target. Escalation continues.

## Hosted and self-hosted

Point `server_url` at `https://ntfy.sh` or the self-hosted base URL. Optional `access_token` is sent as `Authorization: Bearer`.

Self-hosted servers that should deliver instantly to the iOS ntfy app need:

```
upstream-base-url: https://ntfy.sh
```

The phone must be able to reach both the ntfy server and the `http-ack` `base_url`. Action buttons POST to that `base_url`. A loopback `base_url` works only on the same host.
