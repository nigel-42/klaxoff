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
- Detailed target, channel, schedule, and escalation configuration lives in SQLite, not in this file.

### Finding the config file

In order: the `--config` flag, then the `KLAXOFF_CONFIG` environment variable, then the default path `./klaxoff.yaml`.

### Overrides

Settings are loaded from the config file, then overridden by environment variables, then overridden by runtime flags. Flags win.

Other environment variables use the `KLAXOFF_` prefix, for example `KLAXOFF_LOG_LEVEL`.

### Startup and shutdown

`main` loads and validates config, sets up logging, and later wires up storage and the enabled plugins. It shuts down cleanly on SIGTERM.

### Logging

- Operational logging uses the standard library `log/slog`.
- Some records are stored in the database: incoming messages, delivery results, and user acks and resolves. These are pruned periodically, as described in [docs/design.md](../design.md).
- Other backend logs, such as startup, config problems, plugin errors, and debug output, go to slog and stay in the container logs.

## Open questions

These items are needed for the skeleton and are still undecided.

- Which YAML library to use.
- Default values for config settings.
- Runtime flag names beyond `--config`.
- The YAML keys and structure for the core settings.
- How environment variable names map to config settings, beyond the `KLAXOFF_` prefix and the `KLAXOFF_LOG_LEVEL` example.
- Whether Klaxoff starts when the config file is missing.
- The Go version for the module.
- slog output format.
- Whether SIGINT is handled the same way as SIGTERM.
