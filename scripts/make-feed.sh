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
# Flags are order-independent. --release pushes the current branch, tags the
# version from viva.toml and creates/uploads a GitHub release (needs gh).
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

# Stale archives break the feed: viva feed refuses a directory that holds an
# archive of another version, so an installer left over from the last release
# would abort the run. Clear the archives and the previous feed; viva package
# builds its own copy of the program into a scratch directory.
find build -maxdepth 1 -type f \( -name '*.zip' -o -name '*.exe' -o -name '*.tar.gz' \
  -o -name '*.nsis' -o -name 'latest.json' -o -name 'latest.json.sig' \) -delete 2>/dev/null || true

# Package.
echo "== package ($FORMATS) =="
go tool viva package --target windows --format "$FORMATS"

# Feed.
echo "== feed =="
go tool viva feed -dir build -base-url "$BASE_URL" -key "$KEY_FILE"

echo
echo "== done =="
ls -la build/latest.json build/latest.json.sig 2>/dev/null || true
echo "public key (must match feedPublicKey in internal/uiapp/update.go):"
python3 - "$KEY_FILE" <<'PYEOF'
import base64, binascii, re, sys

def decode(text, size):
    for run in (base64.b64decode, lambda t: base64.b64decode(t + "=" * (-len(t) % 4)),
                binascii.unhexlify):
        try:
            raw = run(text)
        except Exception:
            continue
        if len(raw) == size:
            return raw
    return None

# update.key holds the 64-byte Ed25519 key (seed then public half); the app
# verifies the feed with the second half. viva update-keygen has no flag that
# prints it, so derive it here — the private half never leaves this process.
private = decode(open(sys.argv[1], encoding="utf-8").read().strip(), 64)
if private is None:
    raise SystemExit("make-feed: %s is not a 64-byte viva update key" % sys.argv[1])
public = private[32:64]
print(base64.b64encode(public).decode())

match = re.search(r'^const feedPublicKey = "([^"]*)"',
                  open("internal/uiapp/update.go", encoding="utf-8").read(), re.M)
compiled = decode(match.group(1), 32) if match else None
if compiled != public:
    print("make-feed: WARNING — this key is not the one internal/uiapp/update.go "
          "trusts; installed clients will ignore the feed", file=sys.stderr)
PYEOF

if [[ "$PAGES" == "1" ]]; then
  echo "== pages =="
  PUB_ARGS=()
  [[ "$README" == "1" ]] && PUB_ARGS+=(--readme)
  XCLIP_FEED_BASE_URL="$BASE_URL" ./scripts/publish-pages.sh "${PUB_ARGS[@]}"
fi

# --release: tag the viva.toml version and create/upload a GitHub release.
if [[ "$RELEASE" == "1" ]]; then
  echo "== release =="
  ./scripts/make-release.sh
fi