#!/usr/bin/env bash
# publish-pages.sh — publish build/ (the signed feed + archives) to the
# gh-pages branch, which GitHub serves as the project's Pages site.
#
# The feed's asset URLs are absolute (viva feed -base-url), so the base URL in
# make-feed.sh must match where this branch is served:
#   https://<user>.github.io/<repo>/
#
# Usage: scripts/publish-pages.sh [--readme]
set -euo pipefail

cd "$(dirname "$0")/.."

README=0
for arg in "$@"; do
  case "$arg" in
    --readme) README=1 ;;
    *) echo "publish-pages: unknown flag $arg" >&2; exit 1 ;;
  esac
done

REPO_ROOT="$(git rev-parse --show-toplevel)"
PAGES_DIR="$REPO_ROOT/.pages-build"
BRANCH="gh-pages"

rm -rf "$PAGES_DIR"
mkdir -p "$PAGES_DIR"

# The feed names the version this publish is for; only its archives belong on
# the site, and a build/ holding none of them means the feed and the archives
# are out of step (viva feed would have refused to sign such a directory).
VERSION="$(python3 -c 'import json;print(json.load(open("build/latest.json",encoding="utf-8"))["latest"]["version"])' 2>/dev/null)" || {
  echo "publish-pages: build/latest.json is missing or unreadable — run make-feed.sh first" >&2
  exit 1
}

ARCHIVES=()
shopt -s nullglob
for f in build/*.zip build/*setup.exe build/*.tar.gz; do
  # viva names an archive <program>-<version>-<os>-<arch>[-setup].<ext>
  if [[ "$(basename "$f")" == *"-${VERSION}-"* ]]; then
    ARCHIVES+=("$f")
  fi
done
shopt -u nullglob
if [[ ${#ARCHIVES[@]} -eq 0 ]]; then
  echo "publish-pages: no archive in build/ is version $VERSION" >&2
  exit 1
fi

# Copy the feed, this version's archives and the icon (never the raw exe).
cp build/latest.json build/latest.json.sig "$PAGES_DIR/"
cp "${ARCHIVES[@]}" "$PAGES_DIR/"
cp assets/icon.png assets/icon-256.png "$PAGES_DIR/" 2>/dev/null || true

# What the build does not produce but the site needs: whatever the published
# branch already carries (a custom domain, robots.txt) is kept, and .nojekyll
# is always written so Pages serves the branch as it is.
for keep in CNAME robots.txt; do
  git show "refs/remotes/origin/$BRANCH:$keep" > "$PAGES_DIR/$keep" 2>/dev/null || rm -f "$PAGES_DIR/$keep"
done
: > "$PAGES_DIR/.nojekyll"

# Publish via a temporary worktree on gh-pages (orphan, no history churn).
git worktree prune 2>/dev/null || true
git worktree remove "$PAGES_DIR/wt" --force 2>/dev/null || true
# A true orphan: gh-pages holds build outputs only, no parent from master.
# An unborn worktree branch has no commits, so --orphan leaves it parentless.
git branch -D "$BRANCH" >/dev/null 2>&1 || true
git worktree add --detach "$PAGES_DIR/wt" >/dev/null
# An unborn branch: no commits, so the first commit here is parentless.
git -C "$PAGES_DIR/wt" symbolic-ref "HEAD" "refs/heads/$BRANCH"

# Replace the worktree's content with the fresh build output.
find "$PAGES_DIR/wt" -mindepth 1 -maxdepth 1 ! -name .git -exec rm -rf {} +
for f in "$PAGES_DIR"/* "$PAGES_DIR"/.nojekyll; do
  if [[ -f "$f" ]]; then
    cp "$f" "$PAGES_DIR/wt/"
  fi
done

# web/index.html and README.md are templates; python injects the version and
# the zip link(s) from the build output, so a version bump needs no edit here.
python3 - "$PAGES_DIR" <<'PYEOF'
import glob, json, os, sys
pages = sys.argv[1]
with open(os.path.join(pages, "latest.json"), encoding="utf-8") as f:
    version = json.load(f)["latest"]["version"]
zips = sorted(os.path.basename(p) for p in glob.glob(os.path.join(pages, "*.zip")))
installers = sorted(os.path.basename(p) for p in glob.glob(os.path.join(pages, "*setup.exe")))
# The download links must point where the feed's asset URLs point (make-feed.sh
# passes the same base it gave viva feed).
base = (os.environ.get("XCLIP_FEED_BASE_URL") or "https://xssuper.github.io/xclip").rstrip("/") + "/"
# The hero CTA and the download list: the installer first when present, else the
# portable zip; both are listed when both exist.
primary = installers[0] if installers else (zips[0] if zips else "latest.json")
items = []
if installers:
    items.append('      <a href="%s"><span>Windows 安装版（NSIS）</span><span class="meta">%s · v%s</span></a>'
                 % (installers[0], installers[0], version))
for z in zips:
    items.append('      <a href="%s"><span>Windows 便携版（zip）</span><span class="meta">%s · v%s</span></a>'
                 % (z, z, version))
download_items = "\n".join(items) if items else '      <a href="latest.json"><span>下载</span><span class="meta">v%s</span></a>' % version
with open("web/index.html", encoding="utf-8") as f:
    html = f.read()
html = html.replace("@@VERSION@@", version)
html = html.replace("@@DOWNLOAD_HREF@@", primary)
html = html.replace("@@DOWNLOAD_ITEMS@@", download_items)
with open(os.path.join(pages, "wt", "index.html"), "w", encoding="utf-8") as f:
    f.write(html)

# The README carries the same version/zip markers; render it into the worktree
# too. With --readme the shell also copies the render over the repo's README.md
# (the template lives in README.tpl.md once that flag is used).
# The marker template wins when present; the rendered README.md has no markers.
readme_src = "README.tpl.md"
if not os.path.exists(readme_src):
    readme_src = "README.md"
if os.path.exists(readme_src):
    with open(readme_src, encoding="utf-8") as f:
        readme = f.read()
    readme = readme.replace("@@VERSION@@", version)

    def fill_or_drop(text, name_marker, url_marker, name):
        # A build without one of the two archives (--zip skips the installer)
        # must not leave a row that links to nothing.
        if name:
            return text.replace(name_marker, name).replace(url_marker, base + name)
        return "\n".join(line for line in text.split("\n")
                         if name_marker not in line and url_marker not in line)

    readme = fill_or_drop(readme, "@@INSTALLER_NAME@@", "@@INSTALLER_URL@@",
                          installers[0] if installers else "")
    readme = fill_or_drop(readme, "@@ZIP_NAME@@", "@@ZIP_URL@@",
                          zips[0] if zips else "")
    with open(os.path.join(pages, "wt", "README.md"), "w", encoding="utf-8") as f:
        f.write(readme)
    with open(os.path.join(pages, "readme.rendered.md"), "w", encoding="utf-8") as f:
        f.write(readme)
PYEOF
cd "$PAGES_DIR/wt"
git add -A
if ! git diff --cached --quiet; then
  git -c user.name=shrs -c user.email=shrs@local commit -m "pages: feed + archives ($(date -u +%Y-%m-%dT%H:%MZ))"
  # The branch is a build output, never rebased by hand: force-with-lease keeps
  # a concurrent publish from being clobbered silently.
  git push --force-with-lease origin "$BRANCH"
  echo "published gh-pages: $(ls *.json *.sig *.zip 2>/dev/null | tr '\n' ' ')"
else
  echo "gh-pages unchanged"
fi

cd "$REPO_ROOT"

# --readme: the rendered README replaces the repo copy (the template moves to
# README.tpl.md so the next run still has markers to fill).
if [[ "$README" == "1" ]]; then
  if [[ -f "$PAGES_DIR/readme.rendered.md" ]]; then
    if [[ ! -f README.tpl.md ]]; then
      git mv README.md README.tpl.md 2>/dev/null || mv README.md README.tpl.md
    fi
    cp "$PAGES_DIR/readme.rendered.md" README.md
    if ! git diff --quiet -- README.md README.tpl.md 2>/dev/null || [[ -n "$(git status --porcelain -- README.md README.tpl.md)" ]]; then
      git add README.md README.tpl.md
      git -c user.name=shrs -c user.email=shrs@local commit -m "readme: render version/zip from the build" || true
    fi
  fi
fi

git worktree remove "$PAGES_DIR/wt" --force 2>/dev/null || true
rm -rf "$PAGES_DIR"