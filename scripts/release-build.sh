#!/usr/bin/env bash
# Cross-compile freebuff-auth and freebuff-switch for every release target and
# write archives + checksums to dist/.
#
#   scripts/release-build.sh v0.1.0
#
# Output:
#   dist/<goos>_<goarch>/freebuff-auth[.exe], freebuff-switch[.exe]   (used by npm/scripts/build-npm.mjs)
#   dist/freebuff-auth_<version>_<goos>_<goarch>.tar.gz | .zip         (GitHub release assets)
#   dist/checksums.txt                                                  (sha256)
set -euo pipefail

if [ "$#" -ne 1 ]; then
	echo "Usage: $0 <version, e.g. v0.1.0>" >&2
	exit 2
fi
VERSION="${1#v}"
if ! printf '%s' "$VERSION" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$'; then
	echo "release-build: '$1' is not a semver version (want vMAJOR.MINOR.PATCH[-pre])" >&2
	exit 2
fi

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"
DIST="$ROOT/dist"
PKG="github.com/mahdyarief/freebuff-auth-go/internal/cli"
COMMIT="$(git rev-parse --short HEAD 2>/dev/null || echo unknown)"
DATE="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
LDFLAGS="-s -w -X ${PKG}.Version=${VERSION} -X ${PKG}.Commit=${COMMIT} -X ${PKG}.Date=${DATE}"

TARGETS="linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64"

if [ -d "$DIST" ]; then
	rm -rf -- "$DIST"
fi
mkdir -p "$DIST"

zip_dir() { # zip_dir <archive.zip> <dir> : archive the dir's contents
	if command -v zip >/dev/null 2>&1; then
		(cd "$2" && zip -q -r "$1" .)
	else
		python - "$1" "$2" <<'PY'
import os, sys, zipfile
out, src = sys.argv[1], sys.argv[2]
with zipfile.ZipFile(out, "w", zipfile.ZIP_DEFLATED) as z:
    for name in sorted(os.listdir(src)):
        z.write(os.path.join(src, name), name)
PY
	fi
}

for target in $TARGETS; do
	goos="${target%/*}"
	goarch="${target#*/}"
	ext=""
	[ "$goos" = "windows" ] && ext=".exe"
	out="$DIST/${goos}_${goarch}"
	mkdir -p "$out"
	for bin in freebuff-auth freebuff-switch; do
		CGO_ENABLED=0 GOOS="$goos" GOARCH="$goarch" \
			go build -trimpath -ldflags "$LDFLAGS" -o "$out/${bin}${ext}" "./cmd/${bin}"
	done

	stage="$DIST/.stage/${goos}_${goarch}"
	mkdir -p "$stage"
	cp "$out"/* LICENSE README.md "$stage/"
	name="freebuff-auth_${VERSION}_${goos}_${goarch}"
	if [ "$goos" = "windows" ]; then
		zip_dir "$DIST/${name}.zip" "$stage"
	else
		chmod 0755 "$stage/freebuff-auth" "$stage/freebuff-switch"
		tar -C "$stage" -czf "$DIST/${name}.tar.gz" .
	fi
	echo "built ${goos}/${goarch}"
done
rm -rf -- "$DIST/.stage"

(
	cd "$DIST"
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum freebuff-auth_* > checksums.txt
	else
		shasum -a 256 freebuff-auth_* > checksums.txt
	fi
)
echo "dist ready: $(ls "$DIST" | grep -c '^freebuff-auth_') archives + checksums.txt (version $VERSION, commit $COMMIT)"
