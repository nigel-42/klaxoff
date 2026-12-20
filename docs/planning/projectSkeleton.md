# Project skeleton

This document records decisions agreed so far for step 1, the project skeleton. Agreed decisions are listed first. Open questions are listed separately. Nothing here should be read as a decision beyond what has been agreed.

The owner uses **influent** for inputs and **effluent** for outputs. Those terms are used below.

## Agreed decisions

### Scope of this step

Step 1 is the project skeleton: Go module layout and the config file.

Dockerization (container image and Docker Compose) is not part of this step. It is step 12.

### Module and file structure

- Module path: `github.com/nigel-42/klaxoff`
- `cmd/klaxoff/main.go` is the entry point. `cmd/` holds programs. `klaxoff/` names the one program built. A later second program would get its own folder under `cmd/`.
- `main` stays thin: it reads config, wires packages together, and handles startup and shutdown.
- `internal/` holds the real code, in packages for config, core, storage, influent, and effluent. The `internal/` rule stops other modules from importing them. Packages inside Klaxoff can still import them.
- Also at the root: `docs/` (`design.md` and planning notes), `go.mod` and `go.sum`, `README.md`, and later an example config file. The Dockerfile and Compose file come in step 12.

### Config file

- Format: YAML.
- The config file holds only core settings: enabled influent and effluent plugins, ports, server time zone, database path, and log level.
- Core config keys agreed so far: `influent_plugins` (enabled influent adapters, a list), `effluent_plugins` (enabled effluent channels, a list), `timezone` (server time zone), `database_path` (SQLite file path), and `log_level`.
- YAML keys use underscores, for example `log_level`.
- Detailed target, channel, schedule, and escalation configuration lives in SQLite, not in this file.
- Log retention settings are stored in SQLite, not in the core config file. They are included now. Default prune thresholds are about 30 days and about 1 MB.

### Finding the config file

In order: the `--config` flag, then the `KLAXOFF_CONFIG` environment variable, then the default path `./klaxoff.yaml`.

### Overrides

Config resolution order is: built-in default values, then the config file, then environment variables, then runtime flags. Later layers override earlier ones. Defaults are defined only for some config fields.

Environment variable names use the `KLAXOFF_` prefix plus the config key in uppercase, for example `log_level` is `KLAXOFF_LOG_LEVEL`.

Most or all YAML keys have a matching runtime flag. Flag names use the key with hyphens, for example `--log-level`.

### Startup and shutdown

`main` loads and validates config, sets up logging, and later wires up storage and the enabled plugins.

A missing config file is not by itself a reason to exit. After resolving defaults, then file, then environment variables, then flags, Klaxoff checks that the required settings are present. If they are not, it writes an error and exits.

SIGINT and SIGTERM are handled the same way, with one clean shutdown.

### Logging

- Operational logging uses the standard library `log/slog`.
- slog uses the text format. This can be changed later.
- Some records are stored in the database: incoming messages, delivery results, and user acks and resolves. These are pruned periodically, as described in [docs/design.md](../design.md).
- Other backend logs, such as startup, config problems, plugin errors, and debug output, go to slog and stay in the container logs.

## Open questions

These items are needed for the skeleton and are still undecided.

- Which YAML library to use.
- The Go version for the module.
- The HTTP port config key. The design says ports are core config, but the key was not confirmed.
- Which fields are required versus defaulted, besides defaults existing for some fields and the retention prune defaults of about 30 days and about 1 MB.
- The exact retention key names.
