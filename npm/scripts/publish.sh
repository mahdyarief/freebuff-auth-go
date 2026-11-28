#!/usr/bin/env bash
# Publish the tarball built by npm/scripts/build-npm.mjs (one package for every
# platform). Re-runnable: a version already on the registry is skipped.
#
#   npm/scripts/publish.sh 0.1.0             # real publish (CI via trusted publishing,
#                                            # or locally after `npm login`; npm asks for 2FA)
#   DRY_RUN=1 npm/scripts/publish.sh 0.1.0   # npm publish --dry-run
#   PROVENANCE=1 ...                         # add --provenance (GitHub Actions OIDC only)
#   OTP=123456 npm/scripts/publish.sh 0.1.0  # pass a 2FA code (non-interactive shells)
set -euo pipefail

VERSION="${1:?usage: $0 <version>}"
VERSION="${VERSION#v}"
ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
NAME="freebuff-auth"
TGZ="$ROOT/npm/out/$NAME-$VERSION.tgz"

[ -f "$TGZ" ] || { echo "publish: $TGZ not found; run npm/scripts/build-npm.mjs --version $VERSION" >&2; exit 1; }

# Prereleases (0.1.0-rc.1) go to the "next" dist-tag, never "latest".
TAG="latest"
case "$VERSION" in *-*) TAG="next" ;; esac

FLAGS=(--access public --tag "$TAG")
[ "${PROVENANCE:-}" = "1" ] && FLAGS+=(--provenance)
[ "${DRY_RUN:-}" = "1" ] && FLAGS+=(--dry-run)
[ -n "${OTP:-}" ] && FLAGS+=(--otp "$OTP")

if [ "${DRY_RUN:-}" != "1" ] && npm view "$NAME@$VERSION" version >/dev/null 2>&1; then
	echo "skip: $NAME@$VERSION already published"
	exit 0
fi

echo "publish: $NAME@$VERSION (tag $TAG, $(du -h "$TGZ" | cut -f1))"
npm publish "$TGZ" "${FLAGS[@]}"
