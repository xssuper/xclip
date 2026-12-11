#!/usr/bin/env bash
# make-release.sh — tag the viva.toml version and create a GitHub release with
# the built archives. Idempotent: an existing tag/release is updated, not
# duplicated. Needs gh (authenticated) and a git identity.
#
# Usage: scripts/make-release.sh
set -euo pipefail

cd "$(dirname "$0")/.."

VERSION="$(python3 -c "import tomllib;print(tomllib.load(open('viva.toml','rb'))['app']['version'])" 2>/dev/null \
  || grep -m1 '^version' viva.toml | sed 's/.*"\(.*\)".*/\1/')"
TAG="v$VERSION"
echo "release: $TAG"

GIT_ID=(-c user.name=shrs -c user.email=shrs@local)

# The release artifacts: every archive in build/ (zip/nsis/exe).
mapfile -t ASSETS < <(ls build/*.zip build/*.exe build/*.nsis 2>/dev/null || true)
if [[ ${#ASSETS[@]} -eq 0 ]]; then
  echo "make-release: no archives in build/ — run make-feed.sh first" >&2
  exit 1
fi

# Tag (local + remote), reusing an existing tag when present.
if git rev-parse -q --verify "refs/tags/$TAG" >/dev/null; then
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