Superseded by [docs/planning/adapterKinds.md](adapterKinds.md). The adapter design in this historical note is no longer the implemented design.

# ntfy effluent adapter

This document records decisions agreed so far for the ntfy effluent adapter (issue #142). Agreed decisions are listed first. Open questions are listed separately. Nothing here should be read as a decision beyond what has been agreed.

The owner uses **influent** for inputs and **effluent** for outputs. Those terms are used below.

## Agreed decisions

### Scope of this step

This step plans an `ntfy` effluent adapter that publishes Klaxoff deliveries to hosted ntfy.sh and self-hosted ntfy servers, plus an optional secret-target-field contract for the admin API.

The matching implementation stays on branch `feat/ntfy-effluent-adapter`. Parent issue: #142.

All core code stays pure Go. Builds use `CGO_ENABLED=0` and standard library HTTP. Adapter complexity stays in adapter code. Core stays blind to adapter config schemas. Storage schema stays at version 1. This work is additive: existing API response shapes and existing adapter behavior stay unchanged. The release will be `0.1.1`.

Architecture decisions remain in [docs/design.md](../design.md). Effluent contracts remain in [docs/reference/effluent-adapter-interface.md](../reference/effluent-adapter-interface.md). The slog adapter remains the pattern for registration, launch retry settings, target storage, and config API routes.

### Servers

Hosted `https://ntfy.sh` and self-hosted ntfy servers are supported equally. A target names its own `server_url`.

### Target fields

| Field | Rule |
| --- | --- |
| `server_url` | Optional. Default `https://ntfy.sh`. Must parse as an HTTP or HTTPS URL |
| `topic` | Required. Must match ntfy topic rules |
| `access_token` | Optional bearer token. Write-only through the admin API |
| `actor` | Name sent when acking or resolving from this target |
| `click_url` | Optional. Sent as the ntfy `Click` value |

Retry, backoff, and give-up settings live at the adapter level, matching slog and the core delivery contract.

### Secret target fields

An optional adapter interface declares secret target fields. Admin API target responses from adapters that implement it show each secret field as set or not set. On update, an omitted secret field keeps the stored value, and an explicit empty value clears it. Adapters that do not implement the interface, including `slog`, `http`, and `http-ack`, stay unchanged. Redacting those is a later breaking change.

Chosen response shape for a secret field:

```json
"access_token": {"set": true}
```

`set` is `true` when a non-empty secret is stored.

### Priority and format

Severity maps to ntfy priority with no override: `info` 2, `warning` 3, `error` 4, `critical` 5.

- Title is the alert title.
- Tags are the severity emoji: `information_source`, `warning`, `red_circle`, `rotating_light`.
- Body is plain text: the message, then a footer like `servers.nas · source ops · level 1`.
- Consolidated messages are titled `N alerts on <topic>` with one line per alert, truncated before ntfy's 4096-byte limit with `…and N more`. They are never split and never sent as an attachment.
- Resolution notices are titled `Resolved: <title>` with tag `white_check_mark`, priority 2, and no actions.
- Consolidated buttons follow the existing action-string rules: the newest digest item gets the action strings.

### Actions

When action links exist, the adapter adds ntfy `http` actions `Ack` and `Resolve` that POST to the action URL with form body `actor=<actor>` and `clear=true`. With no links, the adapter sends without actions and logs at debug.

Acks only silence the acked target. Escalation continues. That is core behavior and is not changed here.

### Publish and errors

The adapter publishes JSON to the ntfy server root, with an optional `Authorization: Bearer` token. HTTP and network failures return a `Send` error. Core retries any `Send` error until give-up. The adapter classifies 429, 5xx, and transport failures as retryable, and other 4xx responses as permanent in the error text. Shutdown cancellation is returned as-is so core can leave the outbox row.

## Implementation steps for #142

Each step is one commit.

- 142.1 Planning doc: record the decisions above and these steps in `docs/planning/ntfyEffluent.md`.
- 142.2 Secret target fields: add the optional interface, set/not-set response shape, omitted-keeps / empty-clears update rule, docs, and tests. Existing adapters stay unchanged.
- 142.3 ntfy adapter and delivery: register `ntfy`, launch retry settings, target validation, JSON publish, optional bearer token, HTTP error mapping, and httptest coverage.
- 142.4 Rendering: titles, tags, priorities, footers, consolidation, truncation, and resolution notices, with table tests including multibyte truncation.
- 142.5 Actions: Ack/Resolve `http` actions and the buttonless fallback, with tests.
- 142.6 Docs: `docs/reference/ntfy.md` and a two-person critical escalation example under `docs/examples/`.

## Open questions

No open questions remain for the ntfy effluent adapter.
