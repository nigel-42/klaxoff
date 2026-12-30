# SMTP effluent kind

Compiled name: `smtp`. The kind sends multipart/alternative email through one SMTP server. It is aimed at sending services such as Mailgun, Postmark, and Amazon SES.

Launch seeding follows [server-cli-and-config.md](server-cli-and-config.md). Kind settings are edited at `/core/kinds/smtp/settings`. Target writes go through `/core/targets`.

## Kind settings

| Key | Type | Default |
| --- | --- | --- |
| `host` | string | required |
| `port` | int | `587` |
| `security` | `starttls`, `tls`, or `none` | `starttls` |
| `username` | string | empty |
| `password` | secret | empty |
| `from_address` | email | required |
| `from_name` | string | empty |

`starttls` connects in the clear and upgrades the connection. It fails if the server does not offer STARTTLS. `tls` uses implicit TLS, normally on port 465. `none` sends without TLS and is only for local test servers.

Admin API reads return `password` as `{"set": true}` or `{"set": false}`. An update that omits `password` keeps the stored value. An explicit empty string clears it. Errors do not include the password.

TLS certificates are verified.

## Target fields

| Field | Rule |
| --- | --- |
| `to` | Required list of recipient email addresses |
| `actor` | Name recorded on acks and resolves made through this target |

## Rendering

Each email has a plain-text part and a simple HTML part. Alert content is escaped in the HTML. Line breaks are rejected in addresses and stripped from the subject.

- A single alert subject is `[CRITICAL] <title>`, with the uppercase severity.
- A consolidated message subject is `N alerts on <topic>`. The body lists one line per alert and ends with `…and N more` after 40 lines.
- A resolution notice subject is `Resolved: <title>` and carries no action links.
- Both parts include a footer like `servers.nas · source ops · level 1`.

## Actions

- Verify connection is a kind action. It connects, negotiates TLS as configured, authenticates, and quits without sending mail.
- Send test sends a fixed test email to the target recipients.

Delivery uses the same retry, backoff, and give-up behavior as ntfy.

## Ack and Resolve links

When the level has an http-ack ack source, both parts include Ack and Resolve links to the http-ack confirmation pages, with the target `actor` on the link. `GET` only shows the confirmation page. The action happens on `POST`, so mail link scanners cannot acknowledge or resolve an alert. The http-ack `base_url` must be reachable by email recipients.

## Sending services

Use the host, port, username, and password from the provider. Mailgun, Postmark, and Amazon SES accept STARTTLS on 587 or implicit TLS on 465. The from address must be allowed by that service.
