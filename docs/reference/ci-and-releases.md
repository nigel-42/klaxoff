# CI and releases

Operator reference for GitHub Actions, image tags, version strings, and cutting a release. Launch and image contracts stay in [container.md](container.md). The shorter release-please notes stay in [releasing.md](releasing.md).

## Workflows

| Workflow | File | Triggers | Produces |
| --- | --- | --- | --- |
| `container` | `.github/workflows/container.yml` | Pull request; push to `main`; push of a `v*` tag; `workflow_call` from `release-please` | Test job: `docker build --target test .` (`CGO_ENABLED=0 go test ./...`) once on the runner. Image job: native cross-compile for `linux/amd64`, `linux/arm64`, `linux/arm/v7`, `linux/ppc64le`, `linux/s390x`, and `linux/riscv64`, with the buildx GitHub Actions cache. Push only when the event is not a pull request |
| `release-please` | `.github/workflows/release-please.yml` | Push to `main` | Opens or updates the standing release PR. When that PR is merged and a release is created, calls `container` with the new `vX.Y.Z` tag and runs GoReleaser to attach binaries to that release |
| `ghcr-cleanup` | `.github/workflows/ghcr-cleanup.yml` | Weekly schedule; `workflow_dispatch` | Deletes untagged GHCR versions and `sha-` tags older than 30 days. Keeps `main`, `latest`, and semver tags |
| `codeql` | `.github/workflows/codeql.yml` | Push to `main`; pull request; weekly | CodeQL analysis for Go, uploaded to code scanning |
| `scorecard` | `.github/workflows/scorecard.yml` | Push to `main`; weekly | OpenSSF Scorecard with published results and SARIF upload |
| `govulncheck` | `.github/workflows/govulncheck.yml` | Push; pull request; weekly | `govulncheck ./...` |

There is no separate test-only workflow. Tests on pull requests and `main` run as the `test` job of `container`.

### `container` by trigger

| Trigger | Tests | Image push | Image tags | Baked version |
| --- | --- | --- | --- | --- |
| Pull request | yes | no | local build only (`pr` metadata tag, not pushed) | local `dev-...` string |
| Push to `main` | yes | yes | `main`, `latest`, `sha-<short>` | `<lastRelease>+main.<commitsSinceLastRelease>.<shortSha>` |
| Push of `v*` tag | yes | yes | `X.Y.Z`, `X.Y` | `X.Y.Z` |
| `workflow_call` after a release | yes | yes | `X.Y.Z`, `X.Y` | `X.Y.Z` |

`latest` tracks the newest `main` build. Pull requests, `v*` tags, and release builds do not move `latest`. Tags created with `GITHUB_TOKEN` do not start the `container` workflow's `push: tags` trigger, so `release-please` calls `container` itself after creating the release.

Image builds do not use QEMU. The Dockerfile compiles on the runner platform with `GOOS`, `GOARCH`, and `GOARM`, and `CGO_ENABLED=0`.

Published platforms are `linux/amd64`, `linux/arm64`, `linux/arm/v7`, `linux/ppc64le`, `linux/s390x`, and `linux/riscv64`. `linux/386` and `linux/arm/v6` are omitted because `gcr.io/distroless/static-debian13` does not publish those platforms.

## Release binaries

When release-please creates a release, GoReleaser uploads archives and `checksums.txt` to that existing release. Builds use `CGO_ENABLED=0`. Release binaries report `X.Y.Z`.

| Archive | Target |
| --- | --- |
| `klaxoff_X.Y.Z_darwin_amd64.tar.gz` | darwin/amd64 |
| `klaxoff_X.Y.Z_darwin_arm64.tar.gz` | darwin/arm64 |
| `klaxoff_X.Y.Z_linux_amd64.tar.gz` | linux/amd64 |
| `klaxoff_X.Y.Z_linux_arm64.tar.gz` | linux/arm64 |
| `klaxoff_X.Y.Z_windows_amd64.zip` | windows/amd64 |
| `klaxoff_X.Y.Z_windows_arm64.zip` | windows/arm64 |
| `klaxoff_X.Y.Z_android_arm64.tar.gz` | android/arm64 |

The android/arm64 binary is a real `GOOS=android` build. It links with `CGO_ENABLED=0` and does not need the NDK.

## GHCR cleanup

`ghcr-cleanup` runs every Monday and can be started manually. The scheduled run deletes. A manual run deletes unless `dry-run` is true.

It deletes untagged versions and `sha-` tags older than 30 days. It keeps `main`, `latest`, `X.Y.Z`, and `X.Y`. The cleanup action is multi-arch aware and does not delete platform manifests that a kept tag still references.

To rerun cleanup, open the `ghcr-cleanup` workflow and choose Run workflow. Leave `dry-run` off to delete, or turn it on to log the deletions only.

To rerun an image build, re-run the `container` workflow for that commit, or push to `main` again. To rebuild release images and binaries, re-run the `release-please` workflow jobs for the release commit.

## Security scanning

CodeQL scans Go on pushes to `main`, on pull requests, and weekly. Scorecard runs on pushes to `main` and weekly, publishes results, and uploads SARIF to code scanning. `govulncheck ./...` runs on pushes, pull requests, and weekly. Dependabot opens weekly update pull requests for Go modules, GitHub Actions, and the Dockerfile.

These workflows use least-privilege `permissions`. CodeQL and Scorecard can write security events. Scorecard also requests an OIDC token so it can publish results. The other scan jobs only read repository contents.

To rerun a scan, open the workflow and choose Re-run jobs, or push to `main`.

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
