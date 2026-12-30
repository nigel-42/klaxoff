Superseded by [docs/planning/adapterKinds.md](adapterKinds.md). The adapter design in this historical note is no longer the implemented design.

# Project skeleton

This document records decisions agreed so far for step 1, the project skeleton. Agreed decisions are listed first. Open questions are listed separately. Nothing here should be read as a decision beyond what has been agreed.

The owner uses **influent** for inputs and **effluent** for outputs. Those terms are used below.

## Agreed decisions

### Scope of this step

Step 1 is the project skeleton: Go module layout and the config file.

Dockerization (container image and Docker Compose) is not part of this step. It is #23.

### Module and file structure

- Module path: `github.com/nigel-42/klaxoff`
- Go version: 1.27.
- `cmd/klaxoff/main.go` is the entry point. `cmd/` holds programs. `klaxoff/` names the one program built. A later second program would get its own folder under `cmd/`.
- `main` stays thin: it reads config, wires packages together, and handles startup and shutdown.
- `internal/` holds the real code, in packages for config, core, storage, influent, and effluent. The `internal/` rule stops other modules from importing them. Packages inside Klaxoff can still import them.
- Also at the root: `docs/` (`design.md` and planning notes), `go.mod` and `go.sum`, `README.md`, and later an example config file. The Dockerfile and Compose file come in #23.

### Config file

- Format: YAML.
- YAML library: `go.yaml.in/yaml/v4`.
- The config file holds core settings, plus opaque per-adapter `influent_config`, `influent_setup`, `effluent_config`, and `effluent_setup` maps. Core does not parse adapter schemas.

Core config fields used at this time:

- `influent_plugins`: enabled influent adapters, a list
- `effluent_plugins`: enabled effluent adapters, a list
- `setup_timezone`: database setup time zone, used only to seed an empty database
- `setup_message_log_max_days`: database setup log retention days, used only to seed an empty database
- `setup_message_log_max_size`: database setup log retention size, used only to seed an empty database
- `setup_topics`: launch-config topic configuration, used only to seed a topic that is not already stored
- `database_path`: SQLite file path
- `log_level`: operational log level
- `supervision_health_poll_interval`: adapter health poll interval
- `supervision_health_failure_threshold`: consecutive healthcheck failures before a restart
- `supervision_restart_backoff_initial`: initial adapter restart backoff
- `supervision_restart_backoff_max`: maximum adapter restart backoff
- `supervision_dead_after_failures`: consecutive adapter failures before the adapter is declared dead
- `send_concurrency_cap`: maximum concurrent effluent sends
- Config file path: the path of the config file to load. This is not a field inside the config file.

| Human name | Required | Default | Config file field | Environment variable | Launch flag |
| --- | --- | --- | --- | --- | --- |
| Influent plugins | yes | none | influent_plugins | KLAXOFF_INFLUENT_PLUGINS | --influent-plugins |
| Effluent plugins | yes | none | effluent_plugins | KLAXOFF_EFFLUENT_PLUGINS | --effluent-plugins |
| Setup time zone | no | UTC | setup_timezone | KLAXOFF_SETUP_TIMEZONE | --setup-timezone |
| Setup log max days | no | 30 | setup_message_log_max_days | KLAXOFF_SETUP_MESSAGE_LOG_MAX_DAYS | --setup-message-log-max-days |
| Setup log max size | no | 32 MiB | setup_message_log_max_size | KLAXOFF_SETUP_MESSAGE_LOG_MAX_SIZE | --setup-message-log-max-size |
| Setup topics | no | none | setup_topics | none | none |
| Database path | yes | ./klaxoff.db | database_path | KLAXOFF_DATABASE_PATH | --database-path |
| Log level | yes | error | log_level | KLAXOFF_LOG_LEVEL | --log-level |
| Health poll interval | no | 1s | supervision_health_poll_interval | KLAXOFF_SUPERVISION_HEALTH_POLL_INTERVAL | --supervision-health-poll-interval |
| Health failure threshold | no | 3 | supervision_health_failure_threshold | KLAXOFF_SUPERVISION_HEALTH_FAILURE_THRESHOLD | --supervision-health-failure-threshold |
| Initial restart backoff | no | 200ms | supervision_restart_backoff_initial | KLAXOFF_SUPERVISION_RESTART_BACKOFF_INITIAL | --supervision-restart-backoff-initial |
| Max restart backoff | no | 5s | supervision_restart_backoff_max | KLAXOFF_SUPERVISION_RESTART_BACKOFF_MAX | --supervision-restart-backoff-max |
| Dead after failures | no | 10 | supervision_dead_after_failures | KLAXOFF_SUPERVISION_DEAD_AFTER_FAILURES | --supervision-dead-after-failures |
| Send concurrency cap | no | 10 | send_concurrency_cap | KLAXOFF_SEND_CONCURRENCY_CAP | --send-concurrency-cap |
| Config file path | no | ./klaxoff.yaml | none | KLAXOFF_CONFIG | --config |

Defaults for `influent_plugins` and `effluent_plugins` may be added later, once there are basic proof-of-concept influent and effluent modules.

- The HTTP `listen` address is an influent plugin setting, not a core Klaxoff config setting. It is not a core config key. Influent plugin config handling is decided in #7: core stays blind to adapter schemas, `influent_config.<name>` is static launch-only config, and `influent_setup.<name>` seeds an empty SQLite row on first launch. YAML adapter maps are converted to JSON bytes. Environment and flag values accept JSON or `@/path`. See [docs/planning/httpInfluent.md](httpInfluent.md).
- Effluent plugin config reuses that influent pattern. `effluent_config.<name>` is static launch-only config. `effluent_setup.<name>` seeds `effluent_adapter_config` only when that adapter has no stored row. Target definitions live in the stored SQLite blob. See [docs/planning/slogEffluent.md](slogEffluent.md).
- Supervision settings are core launch-only settings and are not stored in SQLite. Duration values use Go duration strings such as `1s` and `200ms`. Zero or negative values fail launch. See [docs/planning/httpInfluent.md](httpInfluent.md).
- The send concurrency cap `send_concurrency_cap` is a core launch-only setting and is not stored in SQLite. The default is 10. Zero or negative values fail launch. See [docs/planning/outboundQueueing.md](outboundQueueing.md).
- YAML keys use underscores, for example `log_level`.
- Detailed target, schedule, and escalation configuration lives in SQLite, not as ongoing core config. Launch config `setup_topics.<topic>.routes` seeds only a topic that is not already stored. Topic configuration is stored in relational tables, not JSON.
- The ongoing time zone and log retention settings are stored in SQLite, not as ongoing core config. The retention setting names are `message_log_max_days` and `message_log_max_size`. Default prune thresholds are 30 days and 32 MiB per log.
- Launch inputs `setup_timezone`, `setup_message_log_max_days`, and `setup_message_log_max_size` seed those SQLite settings only when the database is empty. They are not the ongoing configured state.

### Finding the config file

In order: the `--config` flag, then the `KLAXOFF_CONFIG` environment variable, then the default path `./klaxoff.yaml`.

### Overrides

Config resolution order is: built-in default values, then the config file, then environment variables, then runtime flags. Later layers override earlier ones. Defaults are defined only for some config fields.

Environment variable names use the `KLAXOFF_` prefix plus the config key in uppercase, for example `log_level` is `KLAXOFF_LOG_LEVEL`.

Most or all YAML keys have a matching runtime flag. Flag names use the key with hyphens, for example `--log-level`.

### Startup and shutdown

`main` loads and validates config, sets up logging, and later wires up storage and the enabled plugins. Adapter CLI commands are dispatched first as `klaxoff <influent|effluent> <adapter> <command>` and do not open the database.

A missing config file is not by itself a reason to exit. After resolving defaults, then file, then environment variables, then flags, Klaxoff checks that the required settings are present. If they are not, it writes an error and exits.

SIGINT and SIGTERM are handled the same way, with one clean shutdown.

### Logging

- Operational logging uses the standard library `log/slog`.
- slog uses the text format. This can be changed later.
- Some records are stored in the database: incoming messages, delivery results, and user acks and resolves. These are pruned periodically, as described in [docs/design.md](../design.md).
- Other backend logs, such as startup, config problems, plugin errors, and debug output, go to slog and stay in the container logs.

## Open questions

No open questions remain for the project skeleton.
