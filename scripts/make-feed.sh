#!/usr/bin/env bash
# make-feed.sh — package the app and sign its update feed.
#
# Usage:
#   scripts/make-feed.sh            # package + feed with $VIVA_UPDATE_KEY
#   scripts/make-feed.sh --zip      # zip only (no NSIS)
#
# Reads [app] name/id/version from viva.toml. Writes build/latest.json and
# build/latest.json.sig. The public half of the key goes into
# internal/uiapp/update.go's feedPublicKey (printed at the end).
set -euo pipefail

cd "$(dirname "$0")/.."
export PATH="/d/Hermeswork/go/bin:$PATH"

BASE_URL="${XCLIP_FEED_BASE_URL:-https://xssuper.github.io/xclip}"
KEY_FILE="${VIVA_UPDATE_KEY:-update.key}"
FORMATS="nsis,zip"

if [[ "${1:-}" == "--zip" ]]; then
  FORMATS="zip"
fi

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

# --pages: publish build/ (feed + archives) to the gh-pages branch.
# --readme: also render the repo README from its markers (pass --readme after
# --pages, or to publish-pages.sh directly).
PUB_ARGS=()
[[ "${1:-}" == "--readme" || "${2:-}" == "--readme" ]] && PUB_ARGS+=(--readme)
if [[ "${1:-}" == "--pages" || "${2:-}" == "--pages" ]]; then
  echo "== pages =="
  ./scripts/publish-pages.sh "${PUB_ARGS[@]}"
fi