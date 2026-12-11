#!/usr/bin/env bash
# make-feed.sh — package the app and sign its update feed.
#
# Usage:
#   scripts/make-feed.sh                 # package + feed with $VIVA_UPDATE_KEY
#   scripts/make-feed.sh --zip           # zip only (no NSIS)
#   scripts/make-feed.sh --zip --pages   # + publish feed/archives/site to gh-pages
#   scripts/make-feed.sh --zip --pages --readme   # + render the repo README
#   scripts/make-feed.sh --zip --pages --readme --release   # + tag & GitHub release
#
# Flags are order-independent. --release tags the version from viva.toml and
# creates/uploads a GitHub release (needs gh + a pushed tag).
#
# Reads [app] name/id/version from viva.toml. Writes build/latest.json and
# build/latest.json.sig. The public half of the key goes into
# internal/uiapp/update.go's feedPublicKey (printed at the end).
set -euo pipefail

cd "$(dirname "$0")/.."
export PATH="/d/Hermeswork/go/bin:$PATH"

# NSIS (for the --format nsis installer). viva finds makensis on PATH or via
# NSIS_HOME; point it at a local install when the system has none.
if [[ -z "${NSIS_HOME:-}" ]]; then
  for cand in "/d/Program Files (x86)/NSIS" "/c/Program Files (x86)/NSIS" "/c/Program Files/NSIS"; do
    [[ -x "$cand/makensis.exe" ]] && export NSIS_HOME="$cand" && break
  done
fi
[[ -n "${NSIS_HOME:-}" ]] && export PATH="$NSIS_HOME:$PATH"

BASE_URL="${XCLIP_FEED_BASE_URL:-https://xssuper.github.io/xclip}"
KEY_FILE="${VIVA_UPDATE_KEY:-update.key}"
FORMATS="nsis,zip"

ZIP=0; PAGES=0; README=0; RELEASE=0
for arg in "$@"; do
  case "$arg" in
    --zip) ZIP=1; FORMATS="zip" ;;
    --pages) PAGES=1 ;;
    --readme) README=1 ;;
    --release) RELEASE=1 ;;
    *) echo "make-feed: unknown flag $arg" >&2; exit 1 ;;
  esac
done

if [[ ! -f "$KEY_FILE" ]]; then
  echo "make-feed: no key at $KEY_FILE — run 'go tool viva update-keygen' first" >&2
  exit 1
fi

# Package.
echo "== package ($FORMATS) =="
go tool viva package --target windows --format "$FORMATS"

# Feed.
echo "== feed =="
go tool viva feed -dir build -base-url "$BASE_URL" -key "$KEY_FILE"

echo
echo "== done =="
ls -la build/latest.json build/latest.json.sig 2>/dev/null || true
echo "public key (put into feedPublicKey):"
go tool viva update-keygen -show-public 2>/dev/null || \
  grep -o 'public.*' <<<"$(go tool viva update-keygen 2>&1 | tail -3)" || true

if [[ "$PAGES" == "1" ]]; then
  echo "== pages =="
  PUB_ARGS=()
  [[ "$README" == "1" ]] && PUB_ARGS+=(--readme)
  ./scripts/publish-pages.sh "${PUB_ARGS[@]}"
fi

# --release: tag the viva.toml version and create/upload a GitHub release.
if [[ "$RELEASE" == "1" ]]; then
  echo "== release =="
  ./scripts/make-release.sh
fi