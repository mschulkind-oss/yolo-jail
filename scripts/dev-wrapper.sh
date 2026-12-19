#!/bin/sh
# Run a matched build from the checkout this resolved wrapper belongs to.
set -eu

self="$0"
while [ -L "$self" ]; do
    dir="$(CDPATH= cd -P -- "$(dirname -- "$self")" && pwd)"
    target="$(readlink "$self")"
    case "$target" in
        /*) self="$target" ;;
        *)  self="$dir/$target" ;;
    esac
done

scripts_dir="$(CDPATH= cd -P -- "$(dirname -- "$self")" && pwd)" || {
    echo "dev-wrapper: cannot resolve this wrapper's symlink chain; relink it to a live checkout's scripts/dev-wrapper.sh" >&2
    exit 1
}
repo="$(dirname -- "$scripts_dir")"
cwd="$PWD"
cd "$repo"
exec go run ./tools/deploy bundle dev --repo "$repo" --home "$HOME" --cwd "$cwd" --argv0 "$0" -- "$@"
