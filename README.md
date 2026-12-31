# Klaxoff: alerts and notifications

[![container](https://github.com/nigel-42/klaxoff/actions/workflows/container.yml/badge.svg?branch=main)](https://github.com/nigel-42/klaxoff/actions/workflows/container.yml) [![release-please](https://github.com/nigel-42/klaxoff/actions/workflows/release-please.yml/badge.svg?branch=main)](https://github.com/nigel-42/klaxoff/actions/workflows/release-please.yml) [![release](https://img.shields.io/github/v/release/nigel-42/klaxoff)](https://github.com/nigel-42/klaxoff/releases) [![license](https://img.shields.io/github/license/nigel-42/klaxoff)](LICENSE) [![Go](https://img.shields.io/github/go-mod/go-version/nigel-42/klaxoff)](https://go.dev/) [![Go Report Card](https://goreportcard.com/badge/github.com/nigel-42/klaxoff)](https://goreportcard.com/report/github.com/nigel-42/klaxoff) [![pkg.go.dev](https://pkg.go.dev/badge/github.com/nigel-42/klaxoff.svg)](https://pkg.go.dev/github.com/nigel-42/klaxoff) [![codeql](https://github.com/nigel-42/klaxoff/actions/workflows/codeql.yml/badge.svg?branch=main)](https://github.com/nigel-42/klaxoff/actions/workflows/codeql.yml) [![scorecard](https://api.scorecard.dev/projects/github.com/nigel-42/klaxoff/badge)](https://scorecard.dev/viewer/?uri=github.com/nigel-42/klaxoff) [![govulncheck](https://github.com/nigel-42/klaxoff/actions/workflows/govulncheck.yml/badge.svg?branch=main)](https://github.com/nigel-42/klaxoff/actions/workflows/govulncheck.yml)

Klaxoff is a core routing service for alerts and notifications.

Architecture decisions agreed so far are recorded in [docs/design.md](docs/design.md). Launch, kind, and storage contracts are recorded in [docs/reference/README.md](docs/reference/README.md). A launch example is in [docs/examples/README.md](docs/examples/README.md). The container image is documented in [docs/reference/container.md](docs/reference/container.md). CI, image tags, and releases are documented in [docs/reference/ci-and-releases.md](docs/reference/ci-and-releases.md).

## Build and test without a local Go toolchain

Docker can run the tests and produce the `klaxoff` binary:

```
docker build --target test .
make build
```

`make build` computes the local version on the host with `scripts/version.sh` and passes `VERSION`, `COMMIT`, and `BUILD_TIME` into the image build, then writes `./bin/klaxoff`. The `test` target runs `CGO_ENABLED=0 go test ./...`. A local Go 1.27.5 install can still run `make local-build`, `CGO_ENABLED=0 go build ./...`, and `go test ./...` directly. An unstamped `go build` reports a `dev` version.

## License

MIT. See [LICENSE](LICENSE).

