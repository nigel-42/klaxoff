# Semver versioning

This document records decisions agreed so far for semver versioning (issue #130). Agreed decisions are listed first. Open questions are listed separately. Nothing here should be read as a decision beyond what has been agreed.

The owner uses **influent** for inputs and **effluent** for outputs. Those terms are used below.

## Agreed decisions

### Scope of this step

This step plans Klaxoff version strings, build-time injection, the `klaxoff version` subcommand, `GET /core/version`, GHCR image version labels, and release-please automation.

The matching implementation stays on branch `feat/semver-versioning`. Parent issue: #130.

All core code stays pure Go. Builds use `CGO_ENABLED=0`. No new module dependencies unless unavoidable. Storage schema stays at version 1.

Architecture decisions remain in [docs/design.md](../design.md). Current launch, admin API, and container contracts remain in [docs/reference/](../reference/).

### Release automation

- Semver is managed by release-please.
- release-please keeps a standing release PR. Merging that PR tags `vX.Y.Z` and creates the GitHub release.
- Pre-1.0 bump rules: breaking changes (`!`) bump the minor version, and `feat` / `fix` bump the patch version. Config: `bump-minor-pre-major: true` and `bump-patch-for-minor-pre-major: true`.
- The first release must be `0.1.0`. Use `initial-version` / `release-as` or manifest bootstrap. No tags exist yet.
- Squash titles are conventional commits.
- Branches are `<type>/<kebab-summary>` mirroring the title, with no `!`.

### Version strings

| Build | Version string |
| --- | --- |
| Release / tag | `X.Y.Z` with no `v` prefix |
| GitHub `main` | `<lastRelease>+main.<commitsSinceLastRelease>.<shortSha>` |
| Before any release, `main` | base `0.0.0`, for example `0.0.0+main.12.e71e34e` |
| Local and dev-container | `dev-<UTC yyyymmddThhmmssZ>-<shortSha>` |
| Local dirty tree | the local string plus `-dirty` |
| Local build with no git | `dev-<UTC yyyymmddThhmmssZ>-<randomHex>` |

### Build-time injection

- Package `internal/version` exposes `Version`, `Commit`, and `BuildTime`, set with `-ldflags -X`.
- An unstamped `go build` still reports a dev-ish default.
- One POSIX script, `scripts/version.sh`, computes the version string for local, `main`, and release modes. CI passes mode and tag info.
- Dockerfile `ARG VERSION`, `ARG COMMIT`, and `ARG BUILD_TIME` flow into ldflags.
- The containerized development build and Makefile compute those values on the host and pass them in, because `.dockerignore` excludes `.git`.

### Runtime surfaces

- Startup logs version, commit, and build time through slog.
- `klaxoff version` prints those values and exits, like `healthcheck`.
- Admin API `GET /core/version` returns JSON `{version, commit, build_time}` and is token-protected like other `/core` routes except `GET /core/health`.

### Images and workflows

- The GHCR workflow computes the version: tag pushes get semver; `main` pushes get the `+main` format. Checkout uses `fetch-depth: 0` and tags.
- The workflow passes Docker build args and sets `org.opencontainers.image.version`.
- Existing image tags stay: `main` and `sha-<short>` on `main`, semver tags on `v*` git tags, no `latest` before 1.0.
- Tags created with `GITHUB_TOKEN` do not trigger other workflows. The release workflow therefore builds and pushes the semver images itself when a release is created, reusing the container workflow through `workflow_call`.

## Implementation steps for #130

Each step is one commit.

- 130.1 Planning doc: record the decisions above and these steps in `docs/planning/semverVersioning.md`.
- 130.2 Version package and build-time injection: add `internal/version`, `scripts/version.sh`, Dockerfile build args, Makefile / containerized dev build wiring, and script tests.
- 130.3 Startup log and `klaxoff version`: log version, commit, and build time at startup; add the `version` subcommand.
- 130.4 Admin API `GET /core/version`: return `{version, commit, build_time}`, require the API token when configured, add tests, and update `docs/reference/admin-api.md`.
- 130.5 GHCR workflow versioning: compute the version, pass build args, set the OCI version label, keep the existing tag scheme.
- 130.6 release-please: add config, manifest, and workflow; reuse the image build when a release is created; add `docs/reference/releasing.md` and update container docs if needed.

## Open questions

No open questions remain for semver versioning.
