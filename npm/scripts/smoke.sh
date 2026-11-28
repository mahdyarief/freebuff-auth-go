#!/usr/bin/env bash
# Install the packed npm packages for THIS machine into a throwaway global
# prefix and run the installed shims. Must run inside scripts/sandbox.sh.
#
#   scripts/sandbox.sh npm/scripts/smoke.sh 0.1.0
set -euo pipefail

VERSION="${1:?usage: $0 <version>}"
VERSION="${VERSION#v}"
if [ -z "${FREEBUFF_AUTH_SANDBOX:-}" ]; then
	echo "npm smoke: run via scripts/sandbox.sh" >&2
	exit 70
fi

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
OUT="$ROOT/npm/out"
KEY="$(node -p 'process.platform + "-" + process.arch')"
PLAT="freebuff-auth-$KEY"
TGZ="$FREEBUFF_AUTH_SANDBOX/tgz"
PREFIX="$FREEBUFF_AUTH_SANDBOX/npm-global"
mkdir -p "$TGZ"

for pkg in "$PLAT" freebuff-auth; do
	(cd "$OUT/$pkg" && npm pack --silent --pack-destination "$TGZ" >/dev/null)
done

npm install -g --prefix "$PREFIX" --no-audit --no-fund --loglevel=error "$TGZ/$PLAT-$VERSION.tgz" >/dev/null
# --ignore-scripts proves the package needs no install hook.
npm install -g --prefix "$PREFIX" --no-audit --no-fund --ignore-scripts --loglevel=error "$TGZ/freebuff-auth-$VERSION.tgz" >/dev/null

if [ -x "$PREFIX/bin/freebuff-auth" ]; then BIN="$PREFIX/bin"; else BIN="$PREFIX"; fi
fa="$BIN/freebuff-auth"
fs="$BIN/freebuff-switch"
if [ -f "$fa.cmd" ]; then fa="$fa.cmd"; fs="$fs.cmd"; fi

fail=0
expect() { # expect <name> <want-exit> <cmd...>
	local name="$1" want="$2"; shift 2
	set +e; "$@" >/dev/null 2>&1; local got=$?; set -e
	if [ "$got" = "$want" ]; then echo "PASS: $name"; else echo "FAIL: $name (exit $got, want $want)"; fail=1; fi
}

got="$("$fa" --version)"
if [ "$got" = "freebuff-auth $VERSION" ]; then echo "PASS: version ($got)"; else echo "FAIL: version '$got'"; fail=1; fi
expect "freebuff-switch version" 0 "$fs" version
expect "list --no-credits"       0 "$fa" list --no-credits
expect "current exit code"       3 "$fa" current
expect "unknown command"         2 "$fa" no-such-command
expect "sandbox guard"          70 env FREEBUFF_AUTH_HOME=/definitely/outside "$fa" list --no-credits
exit $fail
