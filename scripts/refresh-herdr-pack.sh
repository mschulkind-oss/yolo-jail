#!/usr/bin/env bash
# refresh-herdr-pack.sh harvests herdr's integration files by running herdr's own
# installer into a scratch HOME and writes them plus provenance.json into packs/herdr/.
#
# Usage:
#   scripts/refresh-herdr-pack.sh [path-to-herdr-bin]
#
# If no binary path is given, uses `herdr` from PATH.
# Requires: herdr, go.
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

(cd "$REPO_ROOT" && go run ./tools/deploy refresh-herdr-provenance "$PACK_DIR" "$PROV_PATH" "$HERDR_VERSION")

echo "refreshed packs/herdr from herdr v$HERDR_VERSION"
