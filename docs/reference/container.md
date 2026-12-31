# Container image

Klaxoff publishes a multi-arch runtime image. Launch knobs remain in [server-cli-and-config.md](server-cli-and-config.md). A minimal `docker run` is in [docs/examples/README.md](../examples/README.md).

## Image

| Item | Value |
| --- | --- |
| Registry | `ghcr.io/nigel-42/klaxoff` |
| Base | `gcr.io/distroless/static-debian13:nonroot` |
| User | distroless nonroot (`65532`) |
| Platforms | `linux/amd64`, `linux/arm64`, `linux/arm/v7`, `linux/ppc64le`, `linux/s390x`, `linux/riscv64` |
| Entrypoint | `/klaxoff` |

The runtime image has no shell, `wget`, or `curl`. Health checks use `klaxoff healthcheck`.

Packages stay private. Pulling requires a GHCR login.

## Tags

| Event | Tags |
| --- | --- |
| Push to `main` | `main`, `latest`, `sha-<short>` |
| Git tag `v1.2.3` or a release-please release | `1.2.3`, `1.2` |

`latest` tracks the newest `main` build. Pull requests build the image and do not push. `linux/386` and `linux/arm/v6` are not published because the distroless base image does not provide them.

The binary inside the image reports a version string:

| Build | Version |
| --- | --- |
| `v*` tag / release | `X.Y.Z` with no `v` prefix |
| Push to `main` | `<lastRelease>+main.<commitsSinceLastRelease>.<shortSha>` (`0.0.0` before the first release) |
| Local / `make image` | `dev-<UTC yyyymmddThhmmssZ>-<shortSha>`, plus `-dirty` when the tree has uncommitted changes |

The image label `org.opencontainers.image.version` uses that same string. `klaxoff version` and `GET /core/version` report it with the commit and build time. Workflow triggers and release publishing are described in [ci-and-releases.md](ci-and-releases.md) and [releasing.md](releasing.md).

## `docker login`

Create a GitHub personal access token with `read:packages`, then:

```
echo "$GHCR_PAT" | docker login ghcr.io -u <github-username> --password-stdin
docker pull ghcr.io/nigel-42/klaxoff:main
```

## Image environment

These values are image defaults. They do not change the binary defaults used outside the container.

| Variable | Image default | Binary default |
| --- | --- | --- |
| `KLAXOFF_CONFIG` | `/etc/klaxoff/klaxoff.yaml` | `./klaxoff.yaml` |
| `KLAXOFF_DATABASE_PATH` | `/data/klaxoff.db` | `./klaxoff.db` |
| `KLAXOFF_API_LISTEN` | `0.0.0.0:8082` | `127.0.0.1:8082` |

Other `KLAXOFF_*` variables keep the meanings in [server-cli-and-config.md](server-cli-and-config.md). Example configs omit settings that already have defaults.

A missing config file is not an error. Mount a YAML file at `/etc/klaxoff/klaxoff.yaml`. Kind rows and settings are seeded from `kinds`, `targets`, `sources`, and `ack_sources`. Environment variables cover core settings only.

## Volumes

| Path | Purpose |
| --- | --- |
| `/data` | SQLite database volume. The image default database file is `/data/klaxoff.db`. |
| `/etc/klaxoff/klaxoff.yaml` | Config file mount. Not a volume; bind-mount the host YAML read-only. |

## Ports

| Port | Listener | Default bind |
| --- | --- | --- |
| `8080` | `http` influent | `:8080` |
| `8081` | `http-ack` influent | `:8081` |
| `8082` | admin API | image `0.0.0.0:8082` |

Publish the ports the running kinds and the admin API actually use.

## Healthcheck

The image `HEALTHCHECK` runs `/klaxoff healthcheck`. That command loads the same config path, environment, and flags as launch, then calls `GET /core/health` on the resolved `api_listen`. Wildcard hosts are dialed on loopback. The probe exits `0` on HTTP `200`. A disabled admin API (`api_listen` empty) fails the probe.

`GET /core/health` stays unauthenticated, including when `api_token` is set.
