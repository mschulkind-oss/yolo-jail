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

mkdir -p \
  "$SCRATCH/.pi/agent" \
  "$SCRATCH/.oh-omp/agent" \
  "$SCRATCH/.claude" \
  "$SCRATCH/.codex" \
  "$SCRATCH/.copilot" \
  "$SCRATCH/.config/opencode" \
  "$SCRATCH/.gemini/config"

HERDR_VERSION_RAW="$(env -i "$HERDR_BIN" --version)"
HERDR_VERSION="$(printf '%s\n' "$HERDR_VERSION_RAW" | awk '{print $2}')"
if [[ -z "$HERDR_VERSION" ]]; then
  echo "error: could not parse herdr version from: $HERDR_VERSION_RAW" >&2
  exit 1
fi

for agent in pi claude codex copilot opencode antigravity-cli; do
  env -i HOME="$SCRATCH" "$HERDR_BIN" integration install "$agent" >/dev/null
done
# omp reads ~/.oh-omp/agent in yolo, which herdr targets when PI_CONFIG_DIR=$HOME/.oh-omp.
env -i HOME="$SCRATCH" PI_CONFIG_DIR="$SCRATCH/.oh-omp" "$HERDR_BIN" integration install omp >/dev/null

mkdir -p \
  "$PACK_DIR/files/pi" \
  "$PACK_DIR/files/omp" \
  "$PACK_DIR/files/claude" \
  "$PACK_DIR/files/codex" \
  "$PACK_DIR/files/copilot" \
  "$PACK_DIR/files/opencode/plugins" \
  "$PACK_DIR/files/opencode/herdr-opencode" \
  "$PACK_DIR/files/agy"

cp "$SCRATCH/.pi/agent/extensions/herdr-agent-state.ts" "$PACK_DIR/files/pi/herdr-agent-state.ts"
chmod 0644 "$PACK_DIR/files/pi/herdr-agent-state.ts"

cp "$SCRATCH/.oh-omp/agent/extensions/herdr-omp-agent-state.ts" "$PACK_DIR/files/omp/herdr-omp-agent-state.ts"
chmod 0644 "$PACK_DIR/files/omp/herdr-omp-agent-state.ts"

cp "$SCRATCH/.claude/hooks/herdr-agent-state.sh" "$PACK_DIR/files/claude/herdr-agent-state.sh"
chmod 0755 "$PACK_DIR/files/claude/herdr-agent-state.sh"

cp "$SCRATCH/.codex/herdr-agent-state.sh" "$PACK_DIR/files/codex/herdr-agent-state.sh"
chmod 0755 "$PACK_DIR/files/codex/herdr-agent-state.sh"

cp "$SCRATCH/.copilot/hooks/herdr-agent-state.sh" "$PACK_DIR/files/copilot/herdr-agent-state.sh"
chmod 0755 "$PACK_DIR/files/copilot/herdr-agent-state.sh"

cp "$SCRATCH/.config/opencode/plugins/herdr-agent-state.js" "$PACK_DIR/files/opencode/plugins/herdr-agent-state.js"
chmod 0644 "$PACK_DIR/files/opencode/plugins/herdr-agent-state.js"

cp "$SCRATCH/.config/opencode/herdr-tui-session.js" "$PACK_DIR/files/opencode/herdr-tui-session.js"
chmod 0644 "$PACK_DIR/files/opencode/herdr-tui-session.js"

cp "$SCRATCH/.config/opencode/herdr-opencode/tui.js" "$PACK_DIR/files/opencode/herdr-opencode/tui.js"
chmod 0644 "$PACK_DIR/files/opencode/herdr-opencode/tui.js"

cp "$SCRATCH/.gemini/config/hooks/herdr-agent-state.sh" "$PACK_DIR/files/agy/herdr-agent-state.sh"
chmod 0755 "$PACK_DIR/files/agy/herdr-agent-state.sh"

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
    ("files/omp/herdr-omp-agent-state.ts", "omp", ".oh-omp/agent/extensions/herdr-omp-agent-state.ts"),
    ("files/claude/herdr-agent-state.sh", "claude", ".claude/hooks/herdr-agent-state.sh"),
    ("files/codex/herdr-agent-state.sh", "codex", ".codex/herdr-agent-state.sh"),
    ("files/copilot/herdr-agent-state.sh", "copilot", ".copilot/hooks/herdr-agent-state.sh"),
    ("files/opencode/plugins/herdr-agent-state.js", "opencode", ".config/opencode/plugins/herdr-agent-state.js"),
    ("files/opencode/herdr-tui-session.js", "opencode", ".config/opencode/herdr-tui-session.js"),
    ("files/opencode/herdr-opencode/tui.js", "opencode", ".config/opencode/herdr-opencode/tui.js"),
    ("files/agy/herdr-agent-state.sh", "antigravity-cli", ".gemini/config/hooks/herdr-agent-state.sh"),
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
