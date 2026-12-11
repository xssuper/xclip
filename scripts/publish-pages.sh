#!/usr/bin/env bash
# publish-pages.sh — publish build/ (the signed feed + archives) to the
# gh-pages branch, which GitHub serves as the project's Pages site.
#
# The feed's asset URLs are absolute (viva feed -base-url), so the base URL in
# make-feed.sh must match where this branch is served:
#   https://<user>.github.io/<repo>/
#
# Usage: scripts/publish-pages.sh
set -euo pipefail

cd "$(dirname "$0")/.."

REPO_ROOT="$(git rev-parse --show-toplevel)"
PAGES_DIR="$REPO_ROOT/.pages-build"

rm -rf "$PAGES_DIR"
mkdir -p "$PAGES_DIR"

# Copy the feed and the archives (not the exe or stray files).
cp build/latest.json build/latest.json.sig "$PAGES_DIR/"
cp build/*.zip "$PAGES_DIR/" 2>/dev/null || true
cp build/*.exe "$PAGES_DIR/" 2>/dev/null || true

# Publish via a temporary worktree on gh-pages (orphan, no history churn).
GIT_DIR="$(cd "$(git rev-parse --git-dir)" && pwd -P)"
BRANCH="gh-pages"

if git show-ref --verify --quiet "refs/heads/$BRANCH"; then
  git worktree add "$PAGES_DIR/wt" "$BRANCH" 2>/dev/null || \
    git worktree add -B "$BRANCH" "$PAGES_DIR/wt"
else
  git worktree add -B "$BRANCH" "$PAGES_DIR/wt"
fi

# Replace the worktree's content with the fresh build output.
find "$PAGES_DIR/wt" -mindepth 1 -maxdepth 1 ! -name .git -exec rm -rf {} +
cp "$PAGES_DIR"/latest.json "$PAGES_DIR"/latest.json.sig "$PAGES_DIR/wt/"
for f in "$PAGES_DIR"/*.zip "$PAGES_DIR"/*.exe; do
  [[ -e "$f" ]] && cp "$f" "$PAGES_DIR/wt/"
done

# An index page: the site root is a human landing, the feed lives beside it.
# The zip links are generated from the archives actually published, so a version
# bump needs no edit here.
VERSION="$(python3 -c "import json;print(json.load(open('build/latest.json'))['latest']['version'])" 2>/dev/null || echo dev)"
ZIP_ITEMS=""
for f in "$PAGES_DIR/wt/"*.zip; do
  [[ -e "$f" ]] || continue
  ZIP_ITEMS="$ZIP_ITEMS  <li><a href="$(basename "$f")">Windows 便携版 zip</a>（<code>$(basename "$f")</code>）</li>
"
done

cat > "$PAGES_DIR/wt/index.html" <<HTML
<!doctype html>
<html lang="zh">
<head>
<meta charset="utf-8">
<title>XClip</title>
<style>
  body { font-family: system-ui, sans-serif; max-width: 40rem; margin: 4rem auto; padding: 0 1rem; color: #1a1a1a; }
  a { color: #0969da; }
  code { background: #f3f4f6; padding: .1rem .3rem; border-radius: 4px; }
</style>
</head>
<body>
<h1>XClip</h1>
<p>剪贴板管理器（Go × Viva）· v$VERSION</p>
<ul>
  <li><a href="latest.json">更新 feed</a>（<code>latest.json</code> + <code>latest.json.sig</code>）</li>
$(printf '%b' "$ZIP_ITEMS")  <li><a href="https://github.com/xssuper/xclip">源码仓库</a></li>
</ul>
</body>
</html>
HTML

cd "$PAGES_DIR/wt"
git add -A
if ! git diff --cached --quiet; then
  git -c user.name=shrs -c user.email=shrs@local commit -m "pages: feed + archives ($(date -u +%Y-%m-%dT%H:%MZ))"
  git push origin "$BRANCH"
  echo "published gh-pages: $(ls *.json *.sig *.zip 2>/dev/null | tr '\n' ' ')"
else
  echo "gh-pages unchanged"
fi

cd "$REPO_ROOT"
git worktree remove "$PAGES_DIR/wt" --force 2>/dev/null || true
rm -rf "$PAGES_DIR"