#!/usr/bin/env bash
# Run vantage-check, at its latest release, on a pipe of its own. `just lint-ci` calls this, never
# `uvx vantage-check` directly.
#
# vantage-check leaves its stdout and stderr in non-blocking mode (O_NONBLOCK) when it
# exits. That flag belongs to the open pipe, not to the process, so every other process
# writing to the same pipe gets it too. `just check-ci` runs lint-ci and test-fast in
# parallel on one shared output pipe, so once vantage-check had run, `go test`'s next large
# write could be cut short with EAGAIN. That is the write printing a failing package's
# output, so CI's log lost the `--- FAIL` lines and showed only a bare `FAIL`.
#
# Here vantage-check writes into a fresh pipe that only `cat` reads, so the flag lands on
# that pipe, and the gate's shared output stays blocking. pipefail keeps vantage-check's
# own exit status.
set -euo pipefail

uv_cache_writable() {
    d="$1"
    if [ -e "$d" ]; then
        [ -d "$d" ] && [ -w "$d" ]
    else
        mkdir -p "$d" 2>/dev/null && [ -w "$d" ]
    fi
}

# Sandboxed lanes can inherit UV_CACHE_DIR (or XDG_CACHE_HOME / HOME) on a read-only mount
# (e.g. /workspace/.tillr/items/.caches/uv). Fall back to the user's writable cache first so
# warm wheels are reused, or a private temp dir cleaned up on exit.
default_uv_cache="${XDG_CACHE_HOME:-${HOME:-}/.cache}/uv"
if [ -z "${UV_CACHE_DIR:-}" ] || ! uv_cache_writable "$UV_CACHE_DIR"; then
    if [ -n "${XDG_CACHE_HOME:-${HOME:-}}" ] && uv_cache_writable "$default_uv_cache"; then
        unset UV_CACHE_DIR
    elif [ -n "${HOME:-}" ] && uv_cache_writable "$HOME/.cache/uv"; then
        export UV_CACHE_DIR="$HOME/.cache/uv"
    else
        tmp_uv_cache="$(mktemp -d)"
        trap 'rm -rf "$tmp_uv_cache"' EXIT
        export UV_CACHE_DIR="$tmp_uv_cache"
    fi
fi

# UNPINNED, by the owner's ruling (2026-11-10, CAC-D16): @latest makes uvx check for a new
# release on every run, so the gate always runs vantage-check's current rules.
uvx vantage-check@latest "$@" </dev/null 2>&1 | cat
