# Examples

`klaxoff.yaml` is one launch config. Secrets stay in `klaxoff.env` and are expanded only inside `secrets` blocks.

```sh
set -a
. ./docs/examples/klaxoff.env
set +a
klaxoff --config ./docs/examples/klaxoff.yaml
```

The ntfy example expects a local ntfy server on `127.0.0.1:8080`. See `ntfy.yaml` for the ntfy server config.
