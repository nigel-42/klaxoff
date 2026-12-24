# Deployment examples

Minimal launch setup for the `http-ack` influent adapter and the `slog` effluent adapter. Both files enable those plugins and seed one source (`example`), one ack source (`ops`), and one target (`stderr`). Settings that already have defaults are omitted.

Seeded `influent_setup` and `effluent_setup` values apply only when that adapter has no stored SQLite row. That is the case on an empty database. Later launches leave the stored adapter config unchanged.

Replace `example-api-key` before using this outside a local trial. Launch keys, environment names, and adapter schemas are in [server-cli-and-config.md](../reference/server-cli-and-config.md) and [builtin-adapters.md](../reference/builtin-adapters.md).

## Config file

```
klaxoff --config docs/examples/klaxoff.yaml
```

A file named `./klaxoff.yaml` is also loaded when `--config` and `KLAXOFF_CONFIG` are unset.

## Environment file

`klaxoff.env` is `KEY=VALUE` lines for `docker --env-file`, systemd `EnvironmentFile`, or a shell.

```
docker run --env-file docs/examples/klaxoff.env ...
```

```
# systemd unit
EnvironmentFile=/etc/klaxoff/klaxoff.env
```

```
while IFS= read -r line || [ -n "$line" ]; do
  case $line in ''|\#*) continue ;; esac
  export "$line"
done < docs/examples/klaxoff.env
klaxoff
```

That loop keeps the JSON quotes. Plain `source` drops them, and `klaxoff` then rejects the setup values as invalid JSON.
