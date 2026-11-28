#!/usr/bin/env bash
set -euo pipefail

if [ "${1:-}" = "-h" ] || [ "${1:-}" = "--help" ]; then
	echo "Usage: $0 [--] <command...>"
	echo "Jalankan perintah dalam sandbox untuk mencegah akses ke data asli."
	exit 0
fi

SANDBOX="$(mktemp -d)"
trap 'rm -rf "$SANDBOX"' EXIT

export FREEBUFF_AUTH_SANDBOX="$SANDBOX"
export FREEBUFF_AUTH_HOME="$SANDBOX"
export FREEBUFF_CONFIG_DIR="$SANDBOX"
export FREEBUFF_BIN="$SANDBOX"

exec "$@"
