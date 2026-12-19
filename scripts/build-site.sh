#!/usr/bin/env bash
# Build the published user guide into dist/docs.
# Cloudflare Workers Builds runs THIS path: build command `bash scripts/build-site.sh`,
# deploy command `npx wrangler deploy --config docs-wrangler.toml`. Both commands
# live in Cloudflare's dashboard, not in this repo. Renaming this script without
# changing the dashboard leaves every build red while the old site keeps serving.
set -euo pipefail

cd "$(dirname "$0")/.."
# Vantage is the latest vantage-md release on every build (maintainer, 2026-10-01).

# The static export includes git history. A shallow CI clone would silently
# truncate it to the tip commit, so fetch the rest before building.
if [ -f .git/shallow ]; then
  git fetch --unshallow
fi

rm -rf dist/docs
if command -v uvx >/dev/null 2>&1; then
  uvx --from vantage-md@latest vantage build userguide/ -o dist/docs -n "YOLO Jail User Guide"
else
  # Workers Builds images are not guaranteed to carry uv. Python and pip are
  # sufficient; keep the install outside the published dist/docs directory.
  tmp="$(mktemp -d)"
  trap 'rm -rf "$tmp"' EXIT
  python3 -m venv "$tmp/venv"
  "$tmp/venv/bin/pip" install --upgrade vantage-md
  "$tmp/venv/bin/vantage" build userguide/ -o dist/docs -n "YOLO Jail User Guide"
fi

# The export loads its scripts and its page data by relative path (./assets/, ./api/), which
# resolve only at the site root, while the Worker answers every path with the same index.html. So
# without a base, a page opened by a path such as /guides/macos rendered blank (2026-10-05).
[ -f dist/docs/index.html ] || { echo "dist/docs/index.html missing" >&2; exit 1; }
for page in dist/docs/*.html; do
  if grep -qiE '<base[[:space:]>]' "$page"; then
    grep -qiE '<base[[:space:]]+href=["'\'']/["'\''][[:space:]]*/?>' "$page" || {
      echo "$page already names a non-root <base>" >&2
      exit 1
    }
    continue
  fi
  awk 'BEGIN{done=0} !done && /<[Hh][Ee][Aa][Dd]([[:space:]][^>]*)?>/ { sub(/<[Hh][Ee][Aa][Dd]([[:space:]][^>]*)?>/, "&\n    <base href=\"/\" />"); done=1 } { print } END{ if (!done) exit 2 }' "$page" > "$page.tmp" || {
    rm -f "$page.tmp"
    echo "$page has no <head> to put <base href=\"/\" /> in" >&2
    exit 1
  }
  mv "$page.tmp" "$page"
done
