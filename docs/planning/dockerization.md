# Dockerization

This document records decisions agreed so far for step 12, dockerization (issue #23). Agreed decisions are listed first. Open questions are listed separately. Nothing here should be read as a decision beyond what has been agreed.

The owner uses **influent** for inputs and **effluent** for outputs. Those terms are used below.

Decisions below were locked with Will on 28 December 2026.

## Agreed decisions

### Scope of this step

Step 12 is planning dockerization: packaging the pure Go `klaxoff` binary in a container image, a built-in healthcheck the distroless image can run, a containerized development build, GHCR publishing, and the container reference manual.

The matching implementation is #24. Container image automation is #104.

Docker Compose remains the intended production shape recorded in [docs/design.md](../design.md): one core microservice. This step does not add a Compose file. Operators run the published image with `docker run` or their own Compose file.

Architecture decisions are also recorded in [docs/design.md](../design.md). Current launch, adapter, and admin API contracts remain in [docs/reference/](../reference/). Deployment examples remain in [docs/examples/](../examples/).

All core code stays pure Go. Builds use `CGO_ENABLED=0` and `modernc.org/sqlite`. No new module dependencies unless unavoidable. Storage schema stays at version 1.

### Goals

- Ship a small runtime image that runs as non-root and has no shell.
- Probe that image with a built-in `klaxoff healthcheck` subcommand, because the runtime image has no `wget` or `curl`.
- Build and test on `linux/amd64` and `linux/arm64`.
- Publish private images to `ghcr.io/nigel-42/klaxoff`.
- Let contributors run tests and produce a binary with Docker and no local Go toolchain.
- Keep binary defaults unchanged. Container-only defaults live in the image environment.

### Runtime image

- Runtime base image: `gcr.io/distroless/static-debian12:nonroot`.
- The process runs as the distroless nonroot user.
- The image has no shell, package manager, `wget`, or `curl`.
- Health checks use `klaxoff healthcheck`, not an HTTP client binary.
- SQLite lives on a `/data` volume. The in-container database path is `/data/klaxoff.db`.
- The config file path in the container is `/etc/klaxoff/klaxoff.yaml`.
- The admin API listens on `0.0.0.0:8082` inside the container. That bind is an image environment default (`KLAXOFF_API_LISTEN=0.0.0.0:8082`). The binary default stays `127.0.0.1:8082`.
- Image environment defaults also set `KLAXOFF_CONFIG=/etc/klaxoff/klaxoff.yaml` and `KLAXOFF_DATABASE_PATH=/data/klaxoff.db`.
- Built-in influent listen defaults stay `:8080` (`http`) and `:8081` (`http-ack`). Those addresses already bind all interfaces.
- The image exposes the HTTP influent port `8080`, the HTTP-ack port `8081`, and the admin API port `8082`.
- Example configs leave values that already have defaults unset. Container docs show mounts, published ports, and image pulls. They do not rewrite `docs/examples/klaxoff.yaml` to repeat defaults.

### Healthcheck subcommand

`klaxoff healthcheck` loads the same config path, environment, and flags as the server, then calls `GET /core/health` on the configured `api_listen`.

- Wildcard hosts (`0.0.0.0`, `::`, or an empty host such as `:8082`) are rewritten to loopback before the request.
- A successful HTTP `200` from `/core/health` exits `0`. `GET /core/health` stays unauthenticated.
- Any other result exits non-zero and writes a clear error to stderr.
- An explicit empty `api_listen` disables the admin API. The healthcheck then exits non-zero with a clear error that the API is disabled.
- The healthcheck does not open the database and does not require plugin lists. It only needs the resolved `api_listen`.

### Platforms and publishing

- Platforms: `linux/amd64` and `linux/arm64`.
- Registry: GHCR `ghcr.io/nigel-42/klaxoff`.
- Packages stay private. Pulling requires `docker login ghcr.io` with a personal access token that has `read:packages`.
- Tags:
  - `main` and `sha-<short>` on every push to `main`
  - semver tags `1.2.3` and `1.2` on `v*` git tags
  - no `latest` tag before Klaxoff 1.0
- Pull requests build the image and do not push.

### Containerized development build

The multi-stage Dockerfile has `test` and `build` targets so tests and binaries do not need a local Go install:

```
docker build --target test .
docker build --target build --output type=local,dest=./bin .
```

The `test` target runs `go test ./...` with `CGO_ENABLED=0`. The `build` target writes the `klaxoff` binary. A tiny helper script is optional and is added only if it truly helps.

### Image build

The Dockerfile is multi-stage:

- `test`: compile and run tests
- `build`: produce the static `klaxoff` binary for the target platform
- runtime: copy that binary onto `gcr.io/distroless/static-debian12:nonroot`

The runtime stage sets the container environment defaults, `VOLUME /data`, `EXPOSE` for `8080`, `8081`, and `8082`, and `HEALTHCHECK` using `/klaxoff healthcheck`. `.dockerignore` keeps the build context to the Go module and files the image needs.

### GitHub Actions

`.github/workflows/container.yml` uses Buildx and QEMU, builds `linux/amd64` and `linux/arm64`, logs in to GHCR with `GITHUB_TOKEN` and `packages: write`, applies the tags above, and runs tests through the `test` target first. Pull requests are build-only and do not push.

## Implementation steps for #24 and #104

Each step is one commit and one sub-issue.

- 24.1 `klaxoff healthcheck` subcommand: call `GET /core/health` on the configured `api_listen`, dial loopback for wildcard hosts, exit non-zero on failure, and write a clear error if the API is disabled. Cover the command with tests.
- 24.2 Multi-stage `Dockerfile` and `.dockerignore`: `test`, `build`, and runtime targets; distroless nonroot; `/data` volume; config path; `EXPOSE` the HTTP influent, HTTP-ack, and admin API ports; `HEALTHCHECK` using the subcommand.
- 24.3 Containerized development build: document the Dockerfile `test` and `build` targets so tests and builds need no local Go. Add a tiny script only if it truly helps.
- 104.1 `.github/workflows/container.yml`: Buildx, QEMU, multi-arch, GHCR login with `GITHUB_TOKEN` (`packages: write`), tags as agreed, tests via the `test` target first, build-only (no push) on pull requests.
- 24.4 Container reference manual: add `docs/reference/container.md` (image, tags, env vars, volumes, ports, healthcheck, `docker login`) linked from `docs/reference/README.md`, and add a minimal `docker run` example to `docs/examples/README.md`.

## Open questions

No open questions remain for dockerization. Docker Compose file contents stay with operators until a later step adds a first-party Compose file.
