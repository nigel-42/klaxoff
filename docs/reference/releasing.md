# Releasing

Klaxoff versions follow SemVer and are cut by release-please. The operator tables for workflows, image tags, and bump rules are in [ci-and-releases.md](ci-and-releases.md). Image tags remain documented in [container.md](container.md).

## Release PR flow

1. Land conventional-commit squash titles on `main`.
2. The `release-please` workflow opens or updates a standing release PR.
3. Merging that PR tags `vX.Y.Z`, creates the GitHub release, and starts the reusable container workflow and GoReleaser.
4. The container workflow builds and pushes `ghcr.io/nigel-42/klaxoff:X.Y.Z` and `:X.Y`. GoReleaser attaches the release archives and `checksums.txt`.

Tags created with `GITHUB_TOKEN` do not trigger the `container` workflow's `push: tags` trigger. The release workflow therefore calls the container workflow itself after a release is created.

The first release is `0.1.0`. No version tags exist before that release. `initial-version` is `0.1.0`.

## Pre-1.0 bump rules

While the version is below `1.0.0`:

| Change | Bump |
| --- | --- |
| Breaking change (`!` or `BREAKING CHANGE`) | minor (`0.1.0` → `0.2.0`) |
| `feat` or `fix` | patch (`0.1.0` → `0.1.1`) |

These rules come from `bump-minor-pre-major: true` and `bump-patch-for-minor-pre-major: true`.

## Title and branch conventions

- Squash titles are conventional commits, for example `feat: add klaxoff version subcommand`.
- Branches are `<type>/<kebab-summary>` mirroring the title, for example `feat/add-klaxoff-version-subcommand`.
- Do not put `!` in the branch name. Put breaking-change markers in the squash title or body.

## Version strings

Release builds report `X.Y.Z` with no `v` prefix. See [container.md](container.md) for `main` and local version formats.
