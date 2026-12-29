# Klaxoff: alerts and notifications

Klaxoff is a core routing service for alerts and notifications.

Architecture decisions agreed so far are recorded in [docs/design.md](docs/design.md). Launch, adapter, and storage contracts are recorded in [docs/reference/README.md](docs/reference/README.md). The container image is documented in [docs/reference/container.md](docs/reference/container.md).

## Build and test without a local Go toolchain

Docker can run the tests and produce the `klaxoff` binary:

```
docker build --target test .
docker build --target build --output type=local,dest=./bin .
```

The `test` target runs `CGO_ENABLED=0 go test ./...`. The `build` target writes `./bin/klaxoff`. A local Go 1.27 install can still run `CGO_ENABLED=0 go build ./...` and `go test ./...` directly.
