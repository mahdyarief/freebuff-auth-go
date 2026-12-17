#!/usr/bin/env bash
# Run a command with every freebuff-auth / Freebuff path pointed at a throwaway
# directory, so it cannot read or write the real ~/.config, keychain or API.
set -euo pipefail

if [ "$#" -eq 0 ]; then
	echo "Usage: $0 <command...>" >&2
	exit 1
fi
if [ "$1" = "-h" ] || [ "$1" = "--help" ]; then
	echo "Usage: $0 <command...>"
	echo "Runs <command> with HOME, FREEBUFF_AUTH_HOME, FREEBUFF_CONFIG_DIR and FREEBUFF_BIN inside a temp sandbox."
	exit 0
fi

# Darwin's default temporary path can exceed the Unix socket length limit.
if [ "$(uname -s)" = Darwin ]; then
    SANDBOX="$(mktemp -d /tmp/freebuff-auth-sandbox.XXXXXX)"
else
    SANDBOX="$(mktemp -d -t freebuff-auth-sandbox.XXXXXX)"
fi
case "$SANDBOX" in
	*freebuff-auth-sandbox.*) ;;
	*) echo "sandbox: unexpected temp dir '$SANDBOX'" >&2; exit 70 ;;
esac
# Native Windows binaries need a Windows path; keep every value in the same form
# so the sandbox prefix check compares like with like.
if command -v cygpath >/dev/null 2>&1; then SANDBOX="$(cygpath -m "$SANDBOX")"; fi

cleanup() {
	case "$SANDBOX" in
		*freebuff-auth-sandbox.*)
			# Go and npm write read-only cache files; make them deletable first.
			chmod -R u+w -- "$SANDBOX" 2>/dev/null || true
			rm -rf -- "$SANDBOX" 2>/dev/null || true
			;;
	esac
}
trap cleanup EXIT

# Keep Go's build and module caches where they are: they hold no Freebuff data,
# and their read-only files would otherwise land in (and be re-downloaded into)
# every sandbox.
if command -v go >/dev/null 2>&1; then
	GOMODCACHE="$(go env GOMODCACHE)"
	GOCACHE="$(go env GOCACHE)"
	GOPATH="$(go env GOPATH)"
	export GOMODCACHE GOCACHE GOPATH
fi

mkdir -p "$SANDBOX/home" "$SANDBOX/auth" "$SANDBOX/config" "$SANDBOX/bin" "$SANDBOX/tmp"

export FREEBUFF_AUTH_SANDBOX="$SANDBOX"
# Temp dirs live inside the sandbox too, so t.TempDir() and fake binaries built
# by tests pass the guard's "under the sandbox" check.
export TMPDIR="$SANDBOX/tmp" TMP="$SANDBOX/tmp" TEMP="$SANDBOX/tmp"
export HOME="$SANDBOX/home"
export USERPROFILE="$SANDBOX/home"
export XDG_CONFIG_HOME="$SANDBOX/home/.config"
export FREEBUFF_AUTH_HOME="$SANDBOX/auth"
export FREEBUFF_CONFIG_DIR="$SANDBOX/config"
export FREEBUFF_BIN="$SANDBOX/bin/freebuff-not-installed"
export FREEBUFF_AUTH_STORAGE=file
export FREEBUFF_AUTH_API_URL="http://127.0.0.1:9"
unset NEXT_PUBLIC_CODEBUFF_APP_URL

# No exec: the EXIT trap must run to delete the sandbox.
"$@"
