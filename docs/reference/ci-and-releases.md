# CI and releases

Operator reference for GitHub Actions, image tags, version strings, and cutting a release. Launch and image contracts stay in [container.md](container.md). The shorter release-please notes stay in [releasing.md](releasing.md).

## Workflows

| Workflow | File | Triggers | Produces |
| --- | --- | --- | --- |
| `container` | `.github/workflows/container.yml` | Pull request; push to `main`; push of a `v*` tag; `workflow_call` from `release-please` | Test job: `docker build --target test .` (`CGO_ENABLED=0 go test ./...`). Image job: multi-arch `linux/amd64` and `linux/arm64` build. Push only when the event is not a pull request |
| `release-please` | `.github/workflows/release-please.yml` | Push to `main` | Opens or updates the standing release PR. When that PR is merged and a release is created, calls `container` with the new `vX.Y.Z` tag |

There is no separate test-only workflow. Tests on pull requests and `main` run as the `test` job of `container`.

### `container` by trigger

| Trigger | Tests | Image push | Image tags | Baked version |
| --- | --- | --- | --- | --- |
| Pull request | yes | no | local build only (`pr` metadata tag, not pushed) | local `dev-...` string |
| Push to `main` | yes | yes | `main`, `sha-<short>` | `<lastRelease>+main.<commitsSinceLastRelease>.<shortSha>` |
| Push of `v*` tag | yes | yes | `X.Y.Z`, `X.Y` | `X.Y.Z` |
| `workflow_call` after a release | yes | yes | `X.Y.Z`, `X.Y` | `X.Y.Z` |

No `latest` tag is published before 1.0. Tags created with `GITHUB_TOKEN` do not start the `container` workflow's `push: tags` trigger, so `release-please` calls `container` itself after creating the release.

## Image tags and baked versions

| Build type | Image tags | Baked version string |
| --- | --- | --- |
| Local / `make image` / `make build` | local tag only | `dev-<UTC yyyymmddThhmmssZ>-<shortSha>`, plus `-dirty` if the tree has uncommitted changes; `dev-<UTC yyyymmddThhmmssZ>-<randomHex>` when git is missing |
| Pull request CI | not pushed | local `dev-...` string |
| Push to `main` | `ghcr.io/nigel-42/klaxoff:main`, `:sha-<short>` | `0.0.0+main.<n>.<shortSha>` before the first release; otherwise `<lastRelease>+main.<n>.<shortSha>` |
| Release / `v*` tag | `ghcr.io/nigel-42/klaxoff:X.Y.Z`, `:X.Y` | `X.Y.Z` with no `v` prefix |

The same version string is stored in `org.opencontainers.image.version`. `klaxoff version` and `GET /core/version` report it with commit and build time.

## Version bumps

Squash titles on `main` are conventional commits. release-please reads those titles.

### Pre-1.0 (`0.y.z`)

| Change | Example title | Next version from `0.1.0` |
| --- | --- | --- |
| Breaking (`!` or `BREAKING CHANGE`) | `feat!: change notice schema` | `0.2.0` |
| Feature | `feat: add version subcommand` | `0.1.1` |
| Fix | `fix: healthcheck wildcard bind` | `0.1.1` |
| Non-bumping | `docs: ...`, `ci: ...`, `chore: ...`, `test: ...`, `refactor: ...` | stays `0.1.0` unless a bumping commit is also present |

### Post-1.0 (`x.y.z` with `x >= 1`)

| Change | Example title | Next version from `1.2.3` |
| --- | --- | --- |
| Breaking (`!` or `BREAKING CHANGE`) | `feat!: drop legacy flag` | `2.0.0` |
| Feature | `feat: add digest route` | `1.3.0` |
| Fix | `fix: prune interval` | `1.2.4` |
| Non-bumping | `docs: ...`, `ci: ...`, `chore: ...`, `test: ...`, `refactor: ...` | stays `1.2.3` unless a bumping commit is also present |

The first release is `0.1.0`.

## Cut a release

1. Land conventional-commit squash titles on `main`.
2. Wait for `release-please` to open or update the standing release PR.
3. Review the proposed version and changelog, then merge that PR.
4. Merging tags `vX.Y.Z` and creates the GitHub release.
5. `release-please` then calls `container`, which tests, builds, and pushes `:X.Y.Z` and `:X.Y`.

### Force a specific version

Put a `Release-As` footer on a commit that lands on `main`:

```
chore: release 0.2.0

Release-As: 0.2.0
```

release-please then proposes that version on the standing release PR.

### Check the released image version

```
docker pull ghcr.io/nigel-42/klaxoff:X.Y.Z
docker run --rm ghcr.io/nigel-42/klaxoff:X.Y.Z version
```

A running container with the admin API enabled also answers `GET /core/version`. Both should report `X.Y.Z`.

## Title and branch conventions

| Item | Rule | Example |
| --- | --- | --- |
| Squash title | Conventional commit | `feat: add klaxoff version subcommand` |
| Branch | `<type>/<kebab-summary>` mirroring the title | `feat/add-klaxoff-version-subcommand` |
| Breaking marker | Title or body only; never in the branch name | `feat!: change notice schema` on branch `feat/change-notice-schema` |
