# Reference manuals

These files are the current launch, adapter, and storage contracts. Values below were taken from the Go source. Architecture decisions remain in [docs/design.md](../design.md). Historical planning notes remain in [docs/planning/](../planning/).

These manuals document launch knobs, stored settings, Go/HTTP interfaces, and the post-launch admin API.

| Manual | Contents |
| --- | --- |
| [server-cli-and-config.md](server-cli-and-config.md) | Binary invocation, flags, environment variables, YAML keys, precedence, seeding, signals, exit codes |
| [core-knobs-and-topics.md](core-knobs-and-topics.md) | `settings` keys, fixed enums and limits, `klaxoffCore.*` topics |
| [admin-api.md](admin-api.md) | Post-launch HTTP configuration and status API |
| [container.md](container.md) | Runtime image, tags, environment, volumes, ports, healthcheck, and GHCR login |
| [releasing.md](releasing.md) | release-please flow, pre-1.0 bump rules, and title/branch conventions |
| [ci-and-releases.md](ci-and-releases.md) | Workflows, triggers, image tags, version strings, bump rules, and how to cut a release |
| [influent-adapter-interface.md](influent-adapter-interface.md) | Influent kind contract, notices, user actions, typed errors |
| [effluent-adapter-interface.md](effluent-adapter-interface.md) | Effluent kind send contract, `Delivery`, receipts, retries, target death |
| [builtin-adapters.md](builtin-adapters.md) | Built-in `http`, `http-ack`, `slog`, and `ntfy` kinds |
| [ntfy.md](ntfy.md) | Built-in `ntfy` effluent kind |
| [discord.md](discord.md) | Built-in `discord` effluent kind |
| [smtp.md](smtp.md) | Built-in `smtp` effluent kind |
| [storage-interface.md](storage-interface.md) | `storage.Storage` contract and SQLite schema version 1 |
