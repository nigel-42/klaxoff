# Built-in kinds

Klaxoff compiles in these kinds. Every kind is always registered.

| Kind | Direction | Rows | Actions |
| --- | --- | --- | --- |
| `slog` | effluent | targets | Send test, Prune now, Restart |
| `ntfy` | effluent | targets | Send test, Restart |
| `discord` | effluent | targets | Send test, Verify connection, Restart |
| `smtp` | effluent | targets | Send test, Verify connection, Restart |
| `http` | influent | sources | Rotate key, Restart |
| `http-ack` | influent and ack | sources, ack sources | Rotate key, Revoke action links, Restart |

Kind settings and rows are stored by core and edited through `/core/kinds`, `/core/targets`, `/core/sources`, and `/core/ack-sources`.

See [admin-api.md](admin-api.md), [ntfy.md](ntfy.md), [discord.md](discord.md), and [smtp.md](smtp.md).
