#!/bin/sh
set -eu
here=$(CDPATH= cd -- "$(dirname "$0")" && pwd)
wrapper="$here/vantage-check.sh"

run_all() {
  set --
  for t in docs userguide README.md CHANGELOG.md; do
    [ -e "$t" ] && set -- "$@" "$t"
  done
  [ "$#" -gt 0 ] || exit 0
  exec sh "$wrapper" "$@"
}

if [ "${1:-}" != "" ] && [ "${2:-}" != "" ]; then
  base="$1"
  head="$2"
  if [ -n "$(git -c core.quotePath=false diff --name-only --diff-filter=ACMR "$base" "$head" -- .vantage.toml)" ]; then
    run_all
  fi
  files=$(git -c core.quotePath=false diff --name-only --diff-filter=ACMR "$base" "$head" -- '*.md' \
    ':!vendor/' ':!.claude/' ':!.yolo/' ':!swarf/' ':!scratch/' ':!node_modules/' ':!dist-go/' ':!result/')
  [ -n "$files" ] || exit 0
  # shellcheck disable=SC2086
  exec sh "$wrapper" $files
fi

run_all
