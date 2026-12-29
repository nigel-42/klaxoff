# Deployment examples

Minimal launch setup for the `http-ack` influent adapter and the `slog` effluent adapter. Both files enable those plugins and seed one source (`example`), one ack source (`ops`), one target (`stderr`), and one topic (`example`) with a single `critical` route, level `0`, and that `slog`/`stderr` target repeating every `1800` seconds. Settings that already have defaults are omitted.

Seeded `influent_setup` and `effluent_setup` values apply only when that adapter has no stored SQLite row. That is the case on an empty database. `setup_topics` seeds a topic only when that topic is not already stored. Later launches leave stored adapter config and stored topics unchanged.

`setup_topics` is YAML-only. There is no `KLAXOFF_SETUP_TOPICS` environment variable or flag. `klaxoff.env` sets `KLAXOFF_CONFIG` to `docs/examples/klaxoff.yaml` so an environment-file launch still seeds the example topic. That path is relative to the process working directory.

Replace `example-api-key` before using this outside a local trial. Launch keys, environment names, and adapter schemas are in [server-cli-and-config.md](../reference/server-cli-and-config.md) and [builtin-adapters.md](../reference/builtin-adapters.md). Topic seed shape is in the `setup_topics` section of the server CLI manual. The post-launch HTTP config API is in [admin-api.md](../reference/admin-api.md).

`api_listen` defaults to `127.0.0.1:8082` and `api_token` defaults to empty, so these files omit both. Set `api_listen` / `KLAXOFF_API_LISTEN` to bind another address, or to an empty value to disable the API. Set `api_token` / `KLAXOFF_API_TOKEN` when a remote front end needs bearer auth. Setup keys may omit `id`; Klaxoff generates one on load.

The published image sets `KLAXOFF_CONFIG=/etc/klaxoff/klaxoff.yaml`, `KLAXOFF_DATABASE_PATH=/data/klaxoff.db`, and `KLAXOFF_API_LISTEN=0.0.0.0:8082`. Those image defaults are documented in [container.md](../reference/container.md). The example YAML still omits settings that already have defaults.

## Config file

```
klaxoff --config docs/examples/klaxoff.yaml
```

A file named `./klaxoff.yaml` is also loaded when `--config` and `KLAXOFF_CONFIG` are unset.

## Container

Packages on `ghcr.io/nigel-42/klaxoff` stay private. Log in with a personal access token that has `read:packages`, then run the example config:

```
echo "$GHCR_PAT" | docker login ghcr.io -u <github-username> --password-stdin
docker run --rm \
  -p 8081:8081 -p 8082:8082 \
  -v klaxoff-data:/data \
  -v "$PWD/docs/examples/klaxoff.yaml:/etc/klaxoff/klaxoff.yaml:ro" \
  ghcr.io/nigel-42/klaxoff:main
```

The example enables `http-ack` on `:8081`. Publish `8080` as well when the `http` influent adapter is enabled. Image tags, volumes, and the healthcheck are in [container.md](../reference/container.md).

## Environment file

`klaxoff.env` is `KEY=VALUE` lines for `docker --env-file`, systemd `EnvironmentFile`, or a shell. Keep `docs/examples/klaxoff.yaml` readable at the `KLAXOFF_CONFIG` path, or change that path to the mounted YAML file.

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

## Test notice

Send a critical notice to the seeded `example` topic through `http-ack` on `:8081`:

```bash
curl -i -X POST http://127.0.0.1:8081/v1/notices \
  -H 'Authorization: Bearer example-api-key' \
  -H 'Content-Type: application/json' \
  -d '{
    "id": "test-1",
    "source": "example",
    "type": "klaxoff.notify",
    "subject": "test-alert",
    "time": "'"$(date -u +%Y-%m-%dT%H:%M:%SZ)"'",
    "topic": "example",
    "severity": "critical",
    "data": {
      "title": "Test critical alert",
      "body": "Testing the example topic."
    }
  }'
```

A successful request returns `202` (`{"status":"accepted"}`) and logs the notice to `stderr` via `slog`.

## Config API

With the example launch, the admin API listens on `127.0.0.1:8082` and needs no token:

```bash
curl -sS http://127.0.0.1:8082/core/health
curl -sS http://127.0.0.1:8082/core/topics
curl -sS http://127.0.0.1:8082/core/cases
curl -sS http://127.0.0.1:8082/influent/http-ack/config
curl -sS http://127.0.0.1:8082/effluent/slog/targets
```

`GET /core/health` stays unauthenticated even when `api_token` is set. Other routes then need `Authorization: Bearer <token>`. Adapter config reads never return key plaintext, salt, or hash.

## ntfy two-person escalation

`docs/examples/ntfy.yaml` enables `http-ack` and `ntfy`. Level 0 of the `example` critical route notifies `will`. Level 1 adds `sam`. `server_url` is omitted so each target uses the default `https://ntfy.sh`. Replace the topic names and `example-api-key` before any shared use. Adapter fields are in [ntfy.md](../reference/ntfy.md).

```
klaxoff --config docs/examples/ntfy.yaml
```

Each person acks only their own target. If Will acks the level 0 notice, repeats to `will` stop, and level 1 still fires and notifies `sam`.
