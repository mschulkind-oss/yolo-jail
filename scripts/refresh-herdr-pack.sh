#!/usr/bin/env bash
# refresh-herdr-pack.sh harvests herdr's integration files by running herdr's own
# installer into a scratch HOME and writes them plus provenance.json into packs/herdr/.
#
# Usage:
#   scripts/refresh-herdr-pack.sh [path-to-herdr-bin]
#
# If no binary path is given, uses `herdr` from PATH.
# Requires: herdr, python3.
set -euo pipefail

HERDR_BIN="${1:-herdr}"
if ! command -v "$HERDR_BIN" >/dev/null 2>&1; then
  echo "error: herdr binary not found: $HERDR_BIN" >&2
  exit 1
fi

REPO_ROOT="$(cd "$(dirname "$0")/.." && pwd)"
PACK_DIR="$REPO_ROOT/packs/herdr"
PROV_PATH="$PACK_DIR/provenance.json"

SCRATCH="$(mktemp -d)"
trap 'rm -rf "$SCRATCH"' EXIT

# Slice 1 covers pi; extend this list as later slices land.
mkdir -p "$SCRATCH/.pi/agent"

HERDR_VERSION_RAW="$(env -i "$HERDR_BIN" --version)"
HERDR_VERSION="$(printf '%s\n' "$HERDR_VERSION_RAW" | awk '{print $2}')"
if [[ -z "$HERDR_VERSION" ]]; then
  echo "error: could not parse herdr version from: $HERDR_VERSION_RAW" >&2
  exit 1
fi

env -i HOME="$SCRATCH" "$HERDR_BIN" integration install pi >/dev/null

mkdir -p "$PACK_DIR/files/pi"
cp "$SCRATCH/.pi/agent/extensions/herdr-agent-state.ts" "$PACK_DIR/files/pi/herdr-agent-state.ts"
chmod 0644 "$PACK_DIR/files/pi/herdr-agent-state.ts"

python3 - "$PACK_DIR" "$PROV_PATH" "$HERDR_VERSION" <<'PY'
import hashlib, json, os, re, sys

pack_dir, prov_path, version = sys.argv[1], sys.argv[2], sys.argv[3]
marker_key = "HERDR_INTEGRATION_VERSION="

existing = {}
if os.path.exists(prov_path):
    with open(prov_path, "r", encoding="utf-8") as f:
        existing = json.load(f)

old_files = existing.get("files", {})
old_tag = existing.get("tag", "")

entries = [
    ("files/pi/herdr-agent-state.ts", "pi", ".pi/agent/extensions/herdr-agent-state.ts"),
]

files_out = {}
for rel, agent, into in entries:
    full = os.path.join(pack_dir, rel)
    with open(full, "rb") as f:
        data = f.read()
    digest = hashlib.sha256(data).hexdigest()
    m = re.search(rf"{re.escape(marker_key)}(\d+)", data.decode("utf-8"))
    if not m:
        raise SystemExit(f"error: {rel} missing {marker_key}<N>")
    marker = int(m.group(1))

    prev = old_files.get(rel, {})
    pristine_older = dict(prev.get("pristine_older", {}))
    prev_sha = prev.get("sha256", "")
    prev_marker = prev.get("marker", 0)
    if prev_sha and prev_sha != digest and prev_marker and prev_marker < marker:
        label = f"{old_tag or 'older'} (v{prev_marker})"
        pristine_older[prev_sha] = label

    entry = {
        "agent": agent,
        "into": into,
        "sha256": digest,
        "marker": marker,
    }
    if pristine_older:
        entry["pristine_older"] = pristine_older
    files_out[rel] = entry

out = {
    "upstream": "herdr",
    "tag": f"v{version}",
    "version": version,
    "marker_key": marker_key,
    "files": files_out,
}
with open(prov_path, "w", encoding="utf-8") as f:
    json.dump(out, f, indent=2)
    f.write("\n")
PY

echo "refreshed packs/herdr from herdr v$HERDR_VERSION"
