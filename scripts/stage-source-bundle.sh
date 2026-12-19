#!/usr/bin/env bash
# Stage the "two files and a binary" bundle that ships beside an installed
# `yolo` so a checkout-less install (Homebrew formula, release archive) can build
# the jail image without a Go toolchain or the source tree.
#
# `yolo -- <cmd>` runs `nix build .#ociImage` against a flake. An installed
# binary has no checkout, so reporoot.Resolve (internal/reporoot) finds a bundle
# at <exe>/../share/yolo-jail or <exe>/share/yolo-jail and builds THAT flake.
# This script produces that bundle.
#
# THE BUNDLE IS PREBUILT, NOT SOURCE. It contains exactly:
#   flake.nix
#   flake.lock
#   bin/linux-amd64/  — one file per name in SHIPPED_BINARIES below
#   bin/linux-arm64/  — the same names, cross-compiled
#   bin/darwin-amd64/ — the darwin HOST yolo (DARWIN_HOST_BINARIES below) plus the
#                       macos-user GUEST set, GUEST_BINARIES below
#   bin/darwin-arm64/ — the same names, cross-compiled
#
# THE DARWIN HOST yolo IS THE ONE THE LAUNCHER IS. It is in the bundle so every
# host helper a Mac launch starts can be exec'd from the bundle's own copy, the
# same build as the launcher, rather than from a path that an install can replace
# (docs/reference/pinned-host-helpers.md, PH-D2). matched-bundle.py takes the
# installed launcher out of it. The rest of the darwin dirs are NOT A HOST INSTALL. They are what a macos-user launch
# stages into the sandbox's root-owned prefix (/var/yolo-jail/bin), the guest's
# counterpart of a container's /opt/yolo-jail/bin: an in-jail binary a declared
# `jail_daemon.cmd` names runs there as declared (docs/reference/declaration-parity.md
# OQ-DP8, ruled 2026-09-28). They live under share/yolo-jail/bin, never beside
# the host `yolo`, so the host ship set stays {yolo} and nothing puts them on a
# host PATH. YOLO_BUNDLE_GUEST_OSES narrows them away (`just install` on Linux
# passes it empty; a Linux host never launches macos-user).
#
# When the flake evaluates from this bundle (a `path:` flake), it hits its own
# prebuilt short-circuit — `builtins.pathExists ./bin/linux-<arch>` in
# flake.nix:goBinaries — and copies the prebuilt binaries in instead of
# compiling. goSrc (go.mod/vendor/cmd/internal/…) is never forced, so it need
# not ship. This is why the bundle is "two files and a binary" and not the
# ~11 MB tracked tree the old git-archive bundle shipped. See
# docs/reference/image-staging-vs-baking.md ("Which channels ship a flake").
#
# goprobe is EXCLUDED — it is a dev-only deployment tripwire that must never
# reach a runtime PATH. The shippable set is SHIPPED_BINARIES below, the same
# names flake.nix:shippedBinaries lists. The image itself bakes NO yolo binary
# any more (since the mounted-prefix change): a launch bind-mounts
# <prefix>/bin at /opt/yolo-jail/bin and the image holds only the /bin/<name>
# symlinks pointing into that mount (flake.nix:jailPrefixLinks) — driven by the
# very same list, which is why one list still serves both sides.
#
# Cross-compiling needs a Go toolchain (build-go.sh). The SHIPPED bundle is
# arch-agnostic on purpose: one bundle serves amd64 and arm64 hosts, and the
# flake picks the matching bin/linux-<arch> at eval time — so the release path
# (goreleaser, the brew formula) builds BOTH arches (the default).
#
# A LOCAL `just install`, though, only ever runs on the one host, so building
# the foreign arch is pure waste — a cold cross-compile of the entire module
# graph, which on an amd64 host recompiles the world for arm64 (and vice versa).
# Pass YOLO_BUNDLE_ARCHES to narrow it; `just install` sets the native arch, so
# the build reuses the warm cache from the `go install` that just ran.
#
# NEVER HAND THIS THE LIVE BUNDLE PATH. It `rm -rf`s DEST (see the safety guard
# below), and a launch bind-mounts <bundle>/bin/linux-<arch> into the jail as its
# yolo binaries. A bind mount pins an INODE, not a path, so emptying that
# directory deletes pid1 out from under every RUNNING jail — permanently, since a
# live container's mounts cannot be repaired. `just install` therefore stages into
# a fresh generation (`yolo internal bundle-dir --stage`) and swaps the stable
# path afterwards; see internal/flakebundle. A release/Homebrew bundle has no such
# constraint: nothing is mounting it.
#
# Usage: scripts/stage-source-bundle.sh <dest-dir>
#   e.g. scripts/stage-source-bundle.sh bundle/share/yolo-jail
#   YOLO_BUNDLE_ARCHES=amd64 scripts/stage-source-bundle.sh <dest-dir>
set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$REPO_ROOT"

DEST="${1:-}"
if [ -z "$DEST" ]; then
  echo "usage: $0 <dest-dir>" >&2
  exit 2
fi

# flake.nix / flake.lock must exist, or the bundle is useless.
for f in flake.nix flake.lock; do
  if [ ! -f "$REPO_ROOT/$f" ]; then
    echo "stage-source-bundle: $f missing; aborting" >&2
    exit 1
  fi
done

# SAFETY GUARD (learned the hard way). This script `rm -rf`s DEST to stage a
# fresh bundle. A caller that computes DEST wrong can therefore aim `rm -rf` at
# something precious — a first cut derived DEST from $GOBIN and hit
# ~/.local/share/yolo-jail (yolo's entire state dir). So REFUSE to clobber a
# non-empty directory unless it already looks like a bundle we produced
# (a flake.nix at its root). An empty or absent DEST is fine; a populated dir
# that is NOT a bundle aborts loudly rather than deleting the user's data.
if [ -e "$DEST" ]; then
  if [ ! -d "$DEST" ]; then
    echo "stage-source-bundle: refusing — DEST exists and is not a directory: $DEST" >&2
    exit 1
  fi
  if [ -n "$(ls -A "$DEST" 2>/dev/null)" ] && [ ! -f "$DEST/flake.nix" ]; then
    echo "stage-source-bundle: refusing to rm -rf a non-empty dir that is not a bundle:" >&2
    echo "  $DEST" >&2
    echo "  (a bundle has flake.nix at its root; this dir does not — aborting to" >&2
    echo "   avoid deleting something that is not ours). Pass an empty/new dir." >&2
    exit 1
  fi
fi

# The names the mounted prefix ships and the image symlinks into it
# (flake.nix:shippedBinaries). goprobe is intentionally absent.
#
# THIS LIST MUST TRACK flake.nix's. It is not a convenience copy: a bundle
# staged here IS the source flake.nix's prebuilt short-circuit input, and that
# loop does `[ -e "$src" ] || continue` — so a binary missing HERE is silently
# skipped THERE and vanishes from any image built from a shipped bundle, while
# an image built from a source checkout still has it. The two lists are pinned
# together by internal/entrypoint/shippedclients_test.go.
SHIPPED_BINARIES=(yolo yolo-entrypoint yolo-jaild yolo-ps yolo-cglimit yolo-journalctl yolo-serial yolo-log yolo-telemetry yolo-sandbox)

# The macos-user GUEST's darwin in-jail binaries (flake.nix:guestBinaries, and
# macosuser.GuestBinaries in Go). Only what a guest actually runs: yolo-jaild,
# the supervisor and every in-jail daemon, and the clients of the three loopholes
# that run on a Mac, yolo-serial, yolo-ps and yolo-log. Pinned to the other two spellings
# by internal/macosuser/guestbundle_test.go.
GUEST_BINARIES=(yolo-jaild yolo-serial yolo-ps yolo-log)

# The darwin HOST binaries: what a Mac's launcher itself runs, held beside the
# guest set in every darwin dir. Kept apart from GUEST_BINARIES, which is pinned
# to flake.nix and macosuser.GuestBinaries and names only what the guest runs.
DARWIN_HOST_BINARIES=(yolo)

# The guest OSes to stage (space-separated; default darwin). Empty stages none.
GUEST_OSES=(darwin)
if [ -n "${YOLO_BUNDLE_GUEST_OSES+set}" ]; then
  # shellcheck disable=SC2206
  GUEST_OSES=(${YOLO_BUNDLE_GUEST_OSES})
fi

# Arches to build. Default is BOTH (the arch-agnostic shipped bundle); a local
# install narrows this to the native arch via YOLO_BUNDLE_ARCHES to avoid a cold
# cross-compile. Space-separated list.
if [ -n "${YOLO_BUNDLE_ARCHES:-}" ]; then
  # shellcheck disable=SC2206
  ARCHES=(${YOLO_BUNDLE_ARCHES})
else
  ARCHES=(amd64 arm64)
fi

# The version + commit stamp, computed ONCE and exported, so every build-go.sh run
# below stamps the same strings (build-go.sh documents the defaults and why an
# unavailable git stamps empty) and the bundle's stamp file names exactly what its
# binaries carry. A caller's VERSION/COMMIT wins, as in build-go.sh: the Homebrew
# formula passes VERSION because its source tarball has no .git.
VERSION="${VERSION:-$(git describe --tags --dirty --always --long --abbrev=12 2>/dev/null || true)}"
COMMIT="${COMMIT:-$(git rev-parse --short=12 HEAD 2>/dev/null || true)}"
export VERSION COMMIT

rm -rf "$DEST"
mkdir -p "$DEST"

cp "$REPO_ROOT/flake.nix" "$DEST/flake.nix"
cp "$REPO_ROOT/flake.lock" "$DEST/flake.lock"

# yolo-build-stamp.json: the bundle is a `path:` flake with no git metadata, so
# this file is how its flake knows the version and commit (flake.nix: buildStamp).
json_string() {
  local s="${1//\\/\\\\}"
  printf '"%s"' "${s//\"/\\\"}"
}
printf '{"version":%s,"commit":%s' "$(json_string "$VERSION")" "$(json_string "$COMMIT")" \
  > "$DEST/yolo-build-stamp.json"
if [ -n "${SNAPSHOT_IDENTITY:-}" ]; then
  printf ',"snapshotIdentity":%s' "$(json_string "$SNAPSHOT_IDENTITY")" \
    >> "$DEST/yolo-build-stamp.json"
fi
if [ -n "${BUILD_KIND:-}" ]; then
  printf ',"buildKind":%s' "$(json_string "$BUILD_KIND")" \
    >> "$DEST/yolo-build-stamp.json"
fi
printf '}\n' >> "$DEST/yolo-build-stamp.json"

# Cross-compile each Linux arch into dist-go/linux-<arch>/, then copy just the
# ship set into the bundle. build-go.sh builds every cmd/ (goprobe included);
# we copy only SHIPPED_BINARIES, dropping goprobe.
for arch in "${ARCHES[@]}"; do
  echo "stage-source-bundle: cross-compiling linux/${arch}"
  CGO_ENABLED=0 GOOS=linux GOARCH="$arch" "$REPO_ROOT/scripts/build-go.sh"

  src_dir="$REPO_ROOT/dist-go/linux-${arch}"
  dst_dir="$DEST/bin/linux-${arch}"
  mkdir -p "$dst_dir"
  for name in "${SHIPPED_BINARIES[@]}"; do
    if [ ! -f "$src_dir/$name" ]; then
      echo "stage-source-bundle: build-go.sh did not produce $src_dir/$name" >&2
      exit 1
    fi
    cp "$src_dir/$name" "$dst_dir/$name"
    chmod +x "$dst_dir/$name"
  done
done

# The darwin dirs, one per OS x arch, holding DARWIN_HOST_BINARIES and
# GUEST_BINARIES and nothing else. build-go.sh is narrowed to those (BUILD_GO_CMDS),
# so a darwin build compiles them rather than every cmd/.
DARWIN_BINARIES=("${DARWIN_HOST_BINARIES[@]}" "${GUEST_BINARIES[@]}")
for gos in "${GUEST_OSES[@]}"; do
  for arch in "${ARCHES[@]}"; do
    echo "stage-source-bundle: cross-compiling the ${gos}/${arch} darwin set (${DARWIN_BINARIES[*]})"
    BUILD_GO_CMDS="${DARWIN_BINARIES[*]}" CGO_ENABLED=0 GOOS="$gos" GOARCH="$arch" \
      "$REPO_ROOT/scripts/build-go.sh"
    src_dir="$REPO_ROOT/dist-go/${gos}-${arch}"
    dst_dir="$DEST/bin/${gos}-${arch}"
    mkdir -p "$dst_dir"
    for name in "${DARWIN_BINARIES[@]}"; do
      if [ ! -f "$src_dir/$name" ]; then
        echo "stage-source-bundle: build-go.sh did not produce $src_dir/$name" >&2
        exit 1
      fi
      cp "$src_dir/$name" "$dst_dir/$name"
      chmod +x "$dst_dir/$name"
    done
  done
done

# Sanity: every required member is present, and goprobe leaked into neither arch.
missing=0
for p in flake.nix flake.lock; do
  [ -e "$DEST/$p" ] || { echo "stage-source-bundle: missing $p" >&2; missing=1; }
done
for arch in "${ARCHES[@]}"; do
  for name in "${SHIPPED_BINARIES[@]}"; do
    [ -e "$DEST/bin/linux-${arch}/$name" ] || {
      echo "stage-source-bundle: missing bin/linux-${arch}/$name" >&2; missing=1; }
  done
  if [ -e "$DEST/bin/linux-${arch}/goprobe" ]; then
    echo "stage-source-bundle: goprobe leaked into bin/linux-${arch} — ship set is ${SHIPPED_BINARIES[*]}" >&2
    missing=1
  fi
done
for gos in "${GUEST_OSES[@]}"; do
  for arch in "${ARCHES[@]}"; do
    for name in "${DARWIN_BINARIES[@]}"; do
      [ -e "$DEST/bin/${gos}-${arch}/$name" ] || {
        echo "stage-source-bundle: missing bin/${gos}-${arch}/$name" >&2; missing=1; }
    done
    # Exactly the darwin set: a dev tripwire (goprobe) or any other host binary
    # here would be a copy of something nothing on a Mac takes from the bundle.
    for f in "$DEST/bin/${gos}-${arch}"/*; do
      base="$(basename "$f")"
      case " ${DARWIN_BINARIES[*]} " in
        *" $base "*) ;;
        *) echo "stage-source-bundle: $base is not in DARWIN_BINARIES but is in bin/${gos}-${arch}" >&2; missing=1 ;;
      esac
    done
  done
done
[ "$missing" -eq 0 ] || exit 1

echo "stage-source-bundle: staged $(du -sh "$DEST" | cut -f1) prebuilt bundle at $DEST"
