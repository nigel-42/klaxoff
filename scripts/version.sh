#!/bin/sh
# Compute Klaxoff version identity for local, main, and release builds.
# Usage:
#   scripts/version.sh              # print VERSION
#   scripts/version.sh version
#   scripts/version.sh commit
#   scripts/version.sh build-time
#   scripts/version.sh ldflags
#
# Environment:
#   VERSION_MODE   local (default), main, or release
#   VERSION_TAG    release tag, with or without a leading v
#   VERSION, COMMIT, BUILD_TIME  optional overrides

set -eu

field=${1:-version}

utc_now() {
	date -u +%Y%m%dT%H%M%SZ
}

rfc3339_now() {
	date -u +%Y-%m-%dT%H:%M:%SZ
}

have_git() {
	command -v git >/dev/null 2>&1 && git rev-parse --is-inside-work-tree >/dev/null 2>&1
}

short_sha() {
	git rev-parse --short HEAD
}

full_sha() {
	git rev-parse HEAD
}

is_dirty() {
	# Untracked files and uncommitted edits both count as dirty.
	test -n "$(git status --porcelain)"
}

random_hex() {
	od -An -N4 -tx1 /dev/urandom | tr -d ' \n'
}

strip_v() {
	printf '%s\n' "${1#v}"
}

last_release_tag() {
	git describe --tags --abbrev=0 --match 'v[0-9]*' 2>/dev/null || true
}

compute_commit() {
	if [ -n "${COMMIT:-}" ]; then
		printf '%s\n' "$COMMIT"
		return
	fi
	if have_git; then
		full_sha
		return
	fi
	printf 'unknown\n'
}

compute_build_time() {
	if [ -n "${BUILD_TIME:-}" ]; then
		printf '%s\n' "$BUILD_TIME"
		return
	fi
	rfc3339_now
}

compute_local_version() {
	stamp=$(utc_now)
	if have_git; then
		id=$(short_sha)
		dirty=""
		if is_dirty; then
			dirty="-dirty"
		fi
		printf 'dev-%s-%s%s\n' "$stamp" "$id" "$dirty"
		return
	fi
	printf 'dev-%s-%s\n' "$stamp" "$(random_hex)"
}

compute_main_version() {
	if ! have_git; then
		printf 'main version requires git\n' >&2
		exit 1
	fi
	tag=$(last_release_tag)
	if [ -n "$tag" ]; then
		base=$(strip_v "$tag")
		count=$(git rev-list --count "${tag}..HEAD")
	else
		base="0.0.0"
		count=$(git rev-list --count HEAD)
	fi
	printf '%s+main.%s.%s\n' "$base" "$count" "$(short_sha)"
}

compute_release_version() {
	tag=${VERSION_TAG:-}
	if [ -z "$tag" ] && have_git; then
		tag=$(git describe --tags --exact-match --match 'v[0-9]*' 2>/dev/null || true)
	fi
	if [ -z "$tag" ]; then
		printf 'release version requires VERSION_TAG or an exact v* tag\n' >&2
		exit 1
	fi
	strip_v "$tag"
}

compute_version() {
	if [ -n "${VERSION:-}" ]; then
		printf '%s\n' "$VERSION"
		return
	fi
	mode=${VERSION_MODE:-local}
	case $mode in
	local) compute_local_version ;;
	main) compute_main_version ;;
	release) compute_release_version ;;
	*)
		printf 'unknown VERSION_MODE %s\n' "$mode" >&2
		exit 1
		;;
	esac
}

case $field in
version) compute_version ;;
commit) compute_commit ;;
build-time) compute_build_time ;;
ldflags)
	printf -- '-X github.com/nigel-42/klaxoff/internal/version.Version=%s -X github.com/nigel-42/klaxoff/internal/version.Commit=%s -X github.com/nigel-42/klaxoff/internal/version.BuildTime=%s\n' \
		"$(compute_version)" "$(compute_commit)" "$(compute_build_time)"
	;;
*)
	printf 'usage: scripts/version.sh [version|commit|build-time|ldflags]\n' >&2
	exit 1
	;;
esac
