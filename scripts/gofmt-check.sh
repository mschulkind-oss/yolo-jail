#!/bin/sh
set -eu

base="${1:-}"
head="${2:-}"

if [ -n "$base" ] && [ -n "$head" ]; then
  diff_out=$(git diff --name-only --diff-filter=ACMR "$base" "$head" -- cmd/ internal/ integration/)
  files=$(printf '%s\n' "$diff_out" | grep '\.go$' || true)
  if [ -z "$files" ]; then
    exit 0
  fi
  out=$(printf '%s\n' "$files" | tr '\n' '\0' | xargs -0 gofmt -l)
else
  out=$(gofmt -l cmd internal integration)
fi

if [ -n "$out" ]; then
  printf 'unformatted Go files:\n%s\n' "$out" >&2
  exit 1
fi
