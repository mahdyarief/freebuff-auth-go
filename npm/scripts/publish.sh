#!/usr/bin/env bash
# Publish the packages built by npm/scripts/build-npm.mjs.
# Platform packages go first so freebuff-auth never points at a missing version.
# Re-runnable: versions already on the registry are skipped.
#
#   npm/scripts/publish.sh 0.1.0            # real publish (CI via trusted publishing,
#                                           # or locally after `npm login`; npm asks for 2FA)
#   DRY_RUN=1 npm/scripts/publish.sh 0.1.0  # npm publish --dry-run
#   PROVENANCE=1 ...                        # add --provenance (GitHub Actions OIDC only)
set -euo pipefail

VERSION="${1:?usage: $0 <version>}"
VERSION="${VERSION#v}"
ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
OUT="$ROOT/npm/out"

# Prereleases (0.1.0-rc.1) go to the "next" dist-tag, never "latest".
TAG="latest"
case "$VERSION" in *-*) TAG="next" ;; esac

FLAGS=(--access public --tag "$TAG")
[ "${PROVENANCE:-}" = "1" ] && FLAGS+=(--provenance)
[ "${DRY_RUN:-}" = "1" ] && FLAGS+=(--dry-run)

PACKAGES=(
	freebuff-auth-linux-x64 freebuff-auth-linux-arm64
	freebuff-auth-darwin-x64 freebuff-auth-darwin-arm64
	freebuff-auth-win32-x64 freebuff-auth-win32-arm64
	freebuff-auth
)

for pkg in "${PACKAGES[@]}"; do
	dir="$OUT/$pkg"
	have="$(node -p "require(process.argv[1]).version" "$dir/package.json")"
	if [ "$have" != "$VERSION" ]; then
		echo "publish: $pkg is $have, expected $VERSION; rebuild with build-npm.mjs" >&2
		exit 1
	fi
	if [ "${DRY_RUN:-}" != "1" ] && npm view "$pkg@$VERSION" version >/dev/null 2>&1; then
		echo "skip: $pkg@$VERSION already published"
		continue
	fi
	echo "publish: $pkg@$VERSION (tag $TAG)"
	(cd "$dir" && npm publish "${FLAGS[@]}")
done
