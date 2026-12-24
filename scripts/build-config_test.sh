#!/bin/sh
# Checks build settings that are written in more than one file, so they cannot
# drift apart unnoticed. Runs no compiler and no container.

set -eu

script_dir=$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd -P)
cd "$script_dir/.."

failures=0

check() {
	if [ "$2" = "$3" ]; then
		printf 'ok   %s\n' "$1"
	else
		printf 'FAIL %s\n  want: %s\n  got:  %s\n' "$1" "$2" "$3" >&2
		failures=$((failures + 1))
	fi
}

# Bare `make` must build the binary and nothing else. Make merges two rules for
# one target without a warning when only one of them has a recipe. The inherited
# MAKE* variables are dropped so that an outer `make` cannot change the output.
dry_run() {
	env -u MAKEFLAGS -u MFLAGS -u MAKELEVEL -u MAKEFILES make --no-print-directory -n "$@" 2>&1
}

bare=$(dry_run) || {
	printf 'FAIL make -n\n%s\n' "$bare" >&2
	exit 1
}
check 'bare make does not call Dagger' '0' \
	"$(printf '%s\n' "$bare" | grep -c '^dagger ' || true)"
check 'bare make builds the binary' '1' \
	"$(printf '%s\n' "$bare" | grep -c '^go build .*\./cmd/bosun$' || true)"
check 'make dagger-all runs the full Dagger pipeline' '1' \
	"$(dry_run dagger-all | grep -c '^dagger call all ' || true)"

# The Go images set GOTOOLCHAIN=local, so an image older than the go directive
# cannot build the module.
go_mod=$(sed -n 's/^go \([0-9]*\.[0-9]*\).*/\1/p' go.mod)
dagger_go=$(sed -n 's/^const goVersion = "\(.*\)"$/\1/p' dagger/main.go)
check 'go.mod states a Go version' 'yes' "${go_mod:+yes}"
check 'Dagger uses the Go version in go.mod' "$go_mod" "$dagger_go"

ci_lint=$(sed -n '/uses: golangci\/golangci-lint-action@/,/version:/s/^ *version: *//p' .github/workflows/ci.yml)
dagger_lint=$(sed -n 's/.*"golangci\/golangci-lint:\(.*\)-alpine".*/\1/p' dagger/main.go)
check 'ci.yml states a golangci-lint version' 'yes' "${ci_lint:+yes}"
check 'Dagger uses the golangci-lint version in ci.yml' "$ci_lint" "$dagger_lint"

# The bundle is the same for every architecture, so the Node stage runs on the
# build machine's own platform instead of once per target under emulation.
# shellcheck disable=SC2016 # $BUILDPLATFORM is literal Dockerfile text.
check 'the WebUI builder stage runs on the build platform' '1' \
	"$(grep -c '^FROM --platform=$BUILDPLATFORM .* AS builder$' webui/Dockerfile || true)"

if [ "$failures" -ne 0 ]; then
	printf '%d build configuration check(s) failed\n' "$failures" >&2
	exit 1
fi
