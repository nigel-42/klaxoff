# Reference manuals

These files are the current launch, adapter, and storage contracts. Values below were taken from the Go source. Architecture decisions remain in [docs/design.md](../design.md). Historical planning notes remain in [docs/planning/](../planning/).

A user-operated runtime configuration system for adapters, core, routing, and scheduling does not exist yet. These manuals document only the exposed launch and seeding knobs, stored settings keys, and Go/HTTP interfaces.

| Manual | Contents |
| --- | --- |
| [server-cli-and-config.md](server-cli-and-config.md) | Binary invocation, flags, environment variables, YAML keys, precedence, seeding, signals, exit codes |
| [core-knobs-and-topics.md](core-knobs-and-topics.md) | `settings` keys, fixed enums and limits, `klaxoffCore.*` topics |
| [influent-adapter-interface.md](influent-adapter-interface.md) | Influent Go interface, notices, user actions, typed errors |
| [effluent-adapter-interface.md](effluent-adapter-interface.md) | Effluent Go interface, `Delivery`, receipts, retries, target death |
| [builtin-adapters.md](builtin-adapters.md) | Built-in `http`, `http-ack`, and `slog` adapters |
| [storage-interface.md](storage-interface.md) | `storage.Storage` contract and SQLite schema version 1 |
