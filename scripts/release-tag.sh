#!/usr/bin/env bash
# Cut a release: check everything, then create and push the tag.
# Pushing the tag starts .github/workflows/release.yml, which builds, creates the
# GitHub Release and publishes to npm (trusted publishing, no token).
#
#   scripts/release-tag.sh v0.1.1          # asks before pushing
#   YES=1 scripts/release-tag.sh v0.1.1    # no prompt
#   SKIP_CHECK=1 ...                       # skip `make release-check` (not recommended)
set -euo pipefail

TAG="${1:?usage: $0 vMAJOR.MINOR.PATCH[-pre]}"
case "$TAG" in v*) ;; *) TAG="v$TAG" ;; esac
REMOTE="${REMOTE:-origin}"
BRANCH="${BRANCH:-main}"

die() { echo "release: $*" >&2; exit 1; }

printf '%s' "${TAG#v}" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$' \
	|| die "$TAG is not vMAJOR.MINOR.PATCH[-pre]"

cd "$(git rev-parse --show-toplevel)"

current="$(git branch --show-current)"
[ "$current" = "$BRANCH" ] || die "on branch '$current'; releases are cut from '$BRANCH'"

# Untracked scratch files are fine; uncommitted changes to tracked files are not.
[ -z "$(git status --porcelain --untracked-files=no)" ] \
	|| die "uncommitted changes; commit or stash them first"

git fetch --quiet --tags "$REMOTE" "$BRANCH"
[ "$(git rev-parse HEAD)" = "$(git rev-parse "$REMOTE/$BRANCH")" ] \
	|| die "$BRANCH is not the same as $REMOTE/$BRANCH; push or pull first"

git rev-parse -q --verify "refs/tags/$TAG" >/dev/null && die "tag $TAG already exists"
git ls-remote --exit-code --tags "$REMOTE" "refs/tags/$TAG" >/dev/null 2>&1 \
	&& die "tag $TAG already exists on $REMOTE"

if [ "${SKIP_CHECK:-}" != "1" ]; then
	echo "=== release-check $TAG (builds, tests, npm dry-run; nothing is published) ==="
	"${MAKE:-make}" --no-print-directory release-check VERSION="$TAG"
fi

channel="latest"
case "$TAG" in *-*) channel="next (prerelease)" ;; esac
echo
echo "Ready: $TAG at $(git rev-parse --short HEAD) -> npm dist-tag $channel"
if [ "${YES:-}" != "1" ]; then
	printf 'Create and push tag %s? This publishes to npm. [y/N] ' "$TAG"
	read -r answer
	case "$answer" in y | Y | yes) ;; *) echo "Cancelled; nothing was tagged."; exit 0 ;; esac
fi

git tag -a "$TAG" -m "$TAG"
git push "$REMOTE" "$TAG"

repo="$(git remote get-url "$REMOTE" | sed -E 's#(git@github.com:|https://github.com/)##; s#\.git$##')"
echo
echo "Pushed $TAG. Follow the release at https://github.com/$repo/actions"
