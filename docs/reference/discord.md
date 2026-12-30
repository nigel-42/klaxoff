# Discord effluent kind

Compiled name: `discord`. The kind posts one embed to a Discord webhook.

Launch seeding follows [server-cli-and-config.md](server-cli-and-config.md). Target writes go through `/core/targets`.

## Kind settings

| Key | Type | Default |
| --- | --- | --- |
| `backoff` | duration seconds | `1` |
| `backoff_max` | duration seconds | `30` |
| `give_up_after` | duration seconds | `60` |
| `dead_after_consecutive_failures` | int | `10` |

## Target fields

| Field | Rule |
| --- | --- |
| `webhook_url` | Required. Stored as a write-only secret because the URL contains the token |
| `username` | Optional webhook display name override |
| `avatar_url` | Optional avatar image URL |
| `mention` | Optional Discord user or role id |
| `mention_type` | `user` or `role`. Required when `mention` is set. `user` renders `<@id>`; `role` renders `<@&id>` |
| `mention_min_severity` | `info`, `warning`, `error`, or `critical`. Default `critical` |
| `actor` | Name recorded on acks and resolves made through this target |

Admin API reads return `webhook_url` as `{"set": true}` or `{"set": false}`. An update that omits `webhook_url` keeps the stored value. An explicit empty string clears it. Errors and logs do not include the webhook URL.

## Delivery and rate limits

The kind POSTs JSON to the webhook. Network errors, HTTP 429, and HTTP 5xx are retried with the kind backoff until give-up. On HTTP 429 the kind waits at least as long as Discord's `Retry-After` header or `retry_after` response field before the send returns for retry. Other 4xx responses fail the send.

## Rendering

- One embed per message, colored by severity: info blue, warning yellow, error orange, critical red.
- Title is the alert title. Description is the plain body.
- Footer is topic, source, and level, like `servers.nas · source ops · level 1`.
- A consolidated message is titled `N alerts on <topic>` with one line per alert. The description stays within Discord's embed description limit and ends with `…and N more` when truncated.
- A resolution notice is titled `Resolved: <title>` in green, with no mention and no links.

## Mentions

`allowed_mentions` names only the configured user or role, and only when the message severity is at or above `mention_min_severity`. Otherwise no mentions are allowed. Alert content cannot mention `@everyone`, `@here`, or anyone else.

## Actions

- Send test posts a fixed test message to the target.
- Verify connection `GET`s the webhook and does not post a message.

## Ack and Resolve links

When the level has an http-ack ack source, the embed includes markdown Ack and Resolve links to the http-ack confirmation pages, with the target `actor` on the link. `GET` only shows the confirmation page. The action happens on `POST`. The http-ack `base_url` must be reachable by the people receiving the messages. A loopback `base_url` works only on the same host.
