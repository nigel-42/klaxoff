# Server CLI and config

Klaxoff is one Go binary. Enabled adapters run as in-process goroutines. This manual covers launch knobs only.

## Invocation

```
klaxoff [flags]
klaxoff healthcheck [flags]
klaxoff version
klaxoff <influent|effluent> <adapter> <command> [command-flags]
```

The adapter CLI form does not load config, open the database, or require the adapter to be enabled. Unknown adapter commands exit `1`.

`klaxoff healthcheck` loads the same config path, environment, and flags as a normal launch, then calls `GET /core/health` on the resolved `api_listen`. It does not open the database and does not require plugin lists. Wildcard listen hosts (`0.0.0.0`, `::`, or an empty host such as `:8082`) are dialed on loopback. HTTP `200` exits `0`. Any other result exits `1` and writes `klaxoff: <error>` to stderr. An explicit empty `api_listen` disables the admin API; the healthcheck then exits `1` with `admin API is disabled (api_listen is empty)`.

`klaxoff version` prints `version`, `commit`, and `build_time` from the stamped binary identity and exits `0`. It does not load config or open the database. Startup logs the same three fields through slog.

Flag parse errors, including `-h` / `--help`, exit `1`. Flag usage output is discarded.

## Config file path

Resolved in this order:

1. `--config <path>`
2. `KLAXOFF_CONFIG` if set and non-empty
3. `./klaxoff.yaml` (`config.DefaultConfigPath`)

A missing config file is not an error. Any other read error fails launch.

## Precedence

`defaults < file < env < flags`

Adapter opaque blobs use the same order: YAML map, then `KLAXOFF_*_CONFIG_*` / `KLAXOFF_*_SETUP_*`, then `--*-config` / `--*-setup`.

`setup_topics` is YAML-only. There is no environment variable or flag for it.

## Kind seeding

The config file may include `kinds`, `targets`, `sources`, and `ack_sources`. Missing rows and kind settings are created on launch and never overwritten. `${ENV_VAR}` expands only inside `secrets` blocks.

## Required settings

After all layers resolve, launch fails unless both lists are non-empty:

- `influent_plugins`
- `effluent_plugins`

Plugin lists have no built-in default. YAML uses a sequence. Environment variables and flags use a comma-separated list; empty items are dropped.

Launch fails when an enabled influent or effluent plugin name is not in the compiled registry. Duplicate names in a list are skipped.

## Core launch keys

| YAML key | Flag | Environment | Type | Default |
| --- | --- | --- | --- | --- |
| *(path only)* | `--config` | `KLAXOFF_CONFIG` | path | `./klaxoff.yaml` |
| `influent_plugins` | `--influent-plugins` | `KLAXOFF_INFLUENT_PLUGINS` | list | none (required) |
| `effluent_plugins` | `--effluent-plugins` | `KLAXOFF_EFFLUENT_PLUGINS` | list | none (required) |
| `database_path` | `--database-path` | `KLAXOFF_DATABASE_PATH` | path | `./klaxoff.db` |
| `log_level` | `--log-level` | `KLAXOFF_LOG_LEVEL` | string | `error` |
| `setup_timezone` | `--setup-timezone` | `KLAXOFF_SETUP_TIMEZONE` | string | `UTC` |
| `setup_message_log_max_days` | `--setup-message-log-max-days` | `KLAXOFF_SETUP_MESSAGE_LOG_MAX_DAYS` | int | `30` |
| `setup_message_log_max_size` | `--setup-message-log-max-size` | `KLAXOFF_SETUP_MESSAGE_LOG_MAX_SIZE` | int64 | `33554432` (`32 << 20`) |
| `setup_message_log_prune_interval_seconds` | `--setup-message-log-prune-interval-seconds` | `KLAXOFF_SETUP_MESSAGE_LOG_PRUNE_INTERVAL_SECONDS` | int | `3600` |
| `supervision_health_poll_interval` | `--supervision-health-poll-interval` | `KLAXOFF_SUPERVISION_HEALTH_POLL_INTERVAL` | duration | `1s` |
| `supervision_health_failure_threshold` | `--supervision-health-failure-threshold` | `KLAXOFF_SUPERVISION_HEALTH_FAILURE_THRESHOLD` | int | `3` |
| `supervision_restart_backoff_initial` | `--supervision-restart-backoff-initial` | `KLAXOFF_SUPERVISION_RESTART_BACKOFF_INITIAL` | duration | `200ms` |
| `supervision_restart_backoff_max` | `--supervision-restart-backoff-max` | `KLAXOFF_SUPERVISION_RESTART_BACKOFF_MAX` | duration | `5s` |
| `supervision_dead_after_failures` | `--supervision-dead-after-failures` | `KLAXOFF_SUPERVISION_DEAD_AFTER_FAILURES` | int | `10` |
| `send_concurrency_cap` | `--send-concurrency-cap` | `KLAXOFF_SEND_CONCURRENCY_CAP` | int | `10` |
| `api_listen` | `--api-listen` | `KLAXOFF_API_LISTEN` | string | `127.0.0.1:8082` |
| `api_token` | `--api-token` | `KLAXOFF_API_TOKEN` | string | empty |
| `setup_topics` | — | — | map | empty |

Duration strings use Go `time.ParseDuration` (`1s`, `200ms`). YAML duration fields accept those strings.

`log_level` values, case-insensitive: `debug`, `info`, `warn`, `warning`, `error`. Empty maps to `error`. Any other value fails launch.

Supervision values, `send_concurrency_cap`, `api_listen`, and `api_token` are launch-only. They are not stored in SQLite. Zero or negative supervision or send-concurrency values fail launch.

`api_listen` unset after all layers resolve binds `127.0.0.1:8082`. An explicit empty value (`api_listen: ""`, `KLAXOFF_API_LISTEN` set to empty, or `--api-listen=`) disables the admin API; the rest of Klaxoff still runs. A bind failure fails launch. Empty `api_token` means no API auth. A non-loopback bind with an empty token is allowed. See [admin-api.md](admin-api.md).

Launch validation (`config.Validate`) also checks the log setup values:

- `setup_message_log_max_days` must be `>= 0` and `<= 106751`
- `setup_message_log_max_size` must be `>= 0`
- `setup_message_log_prune_interval_seconds` must be `>= 1`

`0` is accepted for the day and size limits. `106751` is the largest whole number of days for which `time.Duration(days) * 24h` does not overflow a signed 64-bit duration.

Operational logs use a slog text handler on stderr.

## Adapter opaque config

Core does not parse adapter schemas.

| YAML key | Flag | Environment |
| --- | --- | --- |
| `influent_config.<name>` | `--influent-config <name>=<json\|@file>` | `KLAXOFF_INFLUENT_CONFIG_<UPPER_NAME>` |
| `influent_setup.<name>` | `--influent-setup <name>=<json\|@file>` | `KLAXOFF_INFLUENT_SETUP_<UPPER_NAME>` |
| `effluent_config.<name>` | `--effluent-config <name>=<json\|@file>` | `KLAXOFF_EFFLUENT_CONFIG_<UPPER_NAME>` |
| `effluent_setup.<name>` | `--effluent-setup <name>=<json\|@file>` | `KLAXOFF_EFFLUENT_SETUP_<UPPER_NAME>` |

`<UPPER_NAME>` is `config.EnvName`: uppercase, hyphens become underscores (`http-ack` → `HTTP_ACK`).

YAML values are nested maps converted to JSON bytes. Environment and flag values are JSON, or `@/path` whose file contents must be valid JSON. Flags are repeatable.

`*_config` is launch-only and is never written to SQLite. `*_setup` seeds adapter runtime config; see below.

For each enabled plugin `<name>`, core passes a scoped lookup:

- influent: `KLAXOFF_INFLUENT_<UPPER_NAME>_` + suffix
- effluent: `KLAXOFF_EFFLUENT_<UPPER_NAME>_` + suffix

The adapter asks for a suffix such as `LISTEN`. Core does not name adapter-specific variables. Built-in suffixes are listed in [builtin-adapters.md](builtin-adapters.md).

## Seeding

### `setup_timezone`, `setup_message_log_max_days`, `setup_message_log_max_size`, `setup_message_log_prune_interval_seconds`

`storage.SeedSetupIfEmpty` writes these only when the opened database file was missing or zero-length and none of `timezone`, `message_log_max_days`, `message_log_max_size`, or `message_log_prune_interval_seconds` is already stored. Later launches leave stored settings unchanged. An existing database created before `message_log_prune_interval_seconds` is not empty, so later launches do not seed that missing key; reads then use the default `3600`.

Empty `setup_timezone` is stored as `UTC`.

These setup values are not the ongoing configured state. Stored keys and defaults are in [core-knobs-and-topics.md](core-knobs-and-topics.md).

### `influent_setup.<name>` / `effluent_setup.<name>`

Each built-in adapter seeds its own SQLite blob during `Prepare` only when that adapter has no stored row:

| Adapter | Table | Empty-setup seed |
| --- | --- | --- |
| `http` | `influent_adapter_config` | `{"keys":[]}` |
| `http-ack` | `influent_adapter_config` | `{"keys":[],"ack_sources":{}}` |
| `slog` | `effluent_adapter_config` | `{"targets":{}}` |

If a row already exists, setup is ignored. Adapter-specific setup schemas are in [builtin-adapters.md](builtin-adapters.md).

### `setup_topics`

`storage.SeedTopicsIfMissing` writes each named topic only when that topic is not already stored. A stored topic is left unchanged.

```yaml
setup_topics:
  <topic>:
    routes:
      - severity: warning
        one_time: false
        levels:
          - level: 0
            duration_seconds: 300
            skip_cross_topic: false
            ack_timeout_seconds: 0
            ack_sources: ["http-ack/ops"]
            targets:
              - adapter: slog
                target: stderr
                repeat_seconds: 60
                resolution_notice: true
                consolidation_quantity: 5
                consolidation_period_seconds: 60
                mutes:
                  - days: ["sat", "sun"]
                    start: "22:00"
                    end: "07:00"
                    date: "12-25"
                    from: "2026-12-24T18:00"
                    until: "2026-12-26T08:00"
```

Validation on write:

- topic name required; at least one route
- unique `severity` per topic
- at least level `0`; levels unique and in `0–255`
- `ack_timeout_seconds` cannot be negative
- `ack_sources` entries must be `adapter/name`
- each target needs `adapter` and `target`
- non-one-time targets need `repeat_seconds > 0`
- a route with no `levels` is stored as a single level `0`

Mute `days` match the first three letters of the weekday, case-insensitive. `start` / `end` are `HH:MM`. `date` is `MM-DD`. `from` / `until` accept `2006-01-02T15:04`, `2006-01-02T15:04:05`, or RFC3339, interpreted in the stored timezone.

## Database open

`storage.Open(database_path)` creates parent directories as needed. A fresh database receives schema version `1`. An existing version `1` database is validated, then current indexes are applied with `CREATE INDEX IF NOT EXISTS`, including `input_log_received_at_id` and `output_log_recorded_at_id`. An existing database that is not the current v1 schema fails launch and is not migrated. Empty `database_path` fails.

## Signals and shutdown

The process listens for `SIGINT` (`os.Interrupt`) and `SIGTERM`. On cancel:

1. adapter run contexts are cancelled
2. adapters stop
3. the admin API stops accepting new requests and waits up to 5s for in-flight handlers
4. the due-message loop exits
5. the log-pruner goroutine stops after any in-progress prune pass finishes
6. the process logs `klaxoff shutting down` and exits `0`

A send interrupted by shutdown leaves the outbox row, does not count as a send failure, and does not write a failed output-log row.

## Exit behavior

| Condition | stderr | Exit |
| --- | --- | --- |
| Flag parse, config load/validate, log level, storage open/seed, unknown plugin, adapter `Prepare` | `klaxoff: <error>` | `1` |
| Unknown adapter CLI command | `klaxoff: unknown <direction> adapter command <adapter> <command>` | `1` |
| Adapter CLI command failure | adapter-defined | adapter return code |
| `healthcheck` success (`GET /core/health` returns `200`) | empty | `0` |
| `healthcheck` failure, including a disabled admin API | `klaxoff: <error>` | `1` |
| `version` | empty (`version`, `commit`, and `build_time` go to stdout) | `0` |
| Clean signal shutdown | slog `klaxoff shutting down` | `0` |

Initial adapter `Prepare` failures fail launch. After the run loop starts, a runtime adapter failure restarts that adapter; see [core-knobs-and-topics.md](core-knobs-and-topics.md).
