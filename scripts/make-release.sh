#!/usr/bin/env bash
# make-release.sh — tag the viva.toml version and create a GitHub release with
# the built archives. Idempotent: an existing release is updated, not
# duplicated. Needs gh (authenticated) and a git identity.
#
# Usage: scripts/make-release.sh [--force-tag]
#
# --force-tag moves a tag that already exists (locally or on origin) to HEAD;
# without it an existing tag is left alone and the run stops.
set -euo pipefail

cd "$(dirname "$0")/.."

FORCE_TAG=0
for arg in "$@"; do
  case "$arg" in
    --force-tag) FORCE_TAG=1 ;;
    *) echo "make-release: unknown flag $arg" >&2; exit 1 ;;
  esac
done

VERSION="$(python3 -c "import tomllib;print(tomllib.load(open('viva.toml','rb'))['app']['version'])" 2>/dev/null \
  || grep -m1 '^version' viva.toml | sed 's/.*"\(.*\)".*/\1/')"
TAG="v$VERSION"
echo "release: $TAG"

GIT_ID=(-c user.name=shrs -c user.email=shrs@local)

# The tag must name exactly what is built: an uncommitted change would be in
# neither the tag nor the archive.
if ! git diff --quiet || ! git diff --cached --quiet; then
  echo "make-release: the working tree has uncommitted changes — commit them first" >&2
  exit 1
fi

# The release artifacts: the archives and the installer (never the raw exe).
mapfile -t ASSETS < <(ls build/*.zip build/*setup.exe build/*.nsis 2>/dev/null || true)
if [[ ${#ASSETS[@]} -eq 0 ]]; then
  echo "make-release: no archives in build/ — run make-feed.sh first" >&2
  exit 1
fi

# Push the branch before the tag, so the tag never points at a commit origin
# does not have (the --readme render commits on top of the release commit).
git push origin HEAD >/dev/null

# Tag (local + remote), refusing to move one that already exists.
TAG_EXISTS=0
if git rev-parse -q --verify "refs/tags/$TAG" >/dev/null; then
  TAG_EXISTS=1
fi
if [[ -n "$(git ls-remote --tags origin "refs/tags/$TAG" 2>/dev/null || true)" ]]; then
  TAG_EXISTS=1
fi
if [[ "$TAG_EXISTS" == "1" ]]; then
  if [[ "$FORCE_TAG" != "1" ]]; then
    echo "make-release: tag $TAG already exists — bump the version in viva.toml, or pass --force-tag to move it" >&2
    exit 1
  fi
  echo "tag $TAG exists; moving it to HEAD"
  git "${GIT_ID[@]}" tag -fa "$TAG" -m "XClip $TAG"
  git push -f origin "$TAG" >/dev/null
else
  git "${GIT_ID[@]}" tag -a "$TAG" -m "XClip $TAG"
  git push origin "$TAG" >/dev/null
fi

NOTES="$(cat <<EOF
剪贴板管理器（Go × Viva）。

- Windows 便携版：解压即用
- 自动更新走签名 feed：https://xssuper.github.io/xclip/latest.json
- 官网：https://xssuper.github.io/xclip/
EOF
)"

# Release: create when missing, otherwise upload the (re)built assets.
if gh release view "$TAG" >/dev/null 2>&1; then
  echo "release $TAG exists; uploading assets"
  gh release upload "$TAG" "${ASSETS[@]}" --clobber >/dev/null
else
  gh release create "$TAG" "${ASSETS[@]}" --title "XClip $TAG" --notes "$NOTES" >/dev/null
fi

echo "released: $(gh release view "$TAG" --json url -q .url)"