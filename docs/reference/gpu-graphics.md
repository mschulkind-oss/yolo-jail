---
title: "Container graphics driver tree — exposing Nix driver outputs at /run/opengl-driver"
status: accepted
stage: CURRENT
verified: 2026-12-03
verified_commit: d6e0b8df6
covers:
  - flake.nix
  - internal/cli/run/assemble.go
  - internal/entrypoint/bootsteps.go
  - internal/entrypoint/graphics.go
  - internal/cli/check/graphics.go
  - integration/gpugraphics_test.go
tags: [gpu, graphics, mesa, nix, containers]
summary: "How Linux container boots expose selected Nix graphics-driver outputs at /run/opengl-driver (and optional /run/opengl-driver-32), record boot provenance, and report selection versus exposure in yolo check."
---

# Container graphics driver tree — exposing Nix driver outputs at /run/opengl-driver

**Status:** Verified 2026-12-03 against `d6e0b8df6`. Unit, fixture, and nested-jail integration tests
cover the provisioning and diagnostic contract; real Linux GPU hardware remains **unverified**: see
[Unverified on a real GPU host](#unverified-on-a-real-gpu-host).

Device passthrough and graphics-library exposure are separate requirements. A container can have
`/dev/dri` visible while EGL/GBM loaders fail because they look for libraries and data at the
compiled-in NixOS paths `/run/opengl-driver` and `/run/opengl-driver-32`. When GPU support is
enabled, Nix image and store-profile builds emit a manifest of selected graphics-driver outputs,
container boot exposes missing trees under `/run` and writes boot provenance, and `yolo check`
distinguishes selected driver metadata from what `/run` actually exposes.

**Reads with:** [`../research/gpu-graphics.md`](../research/gpu-graphics.md) (problem evidence,
Mesa 26.2.5 and DRM ioctl limits), [`rocm-passthrough.md`](rocm-passthrough.md) (device-node,
group, and memlock contracts), [`image-staging-vs-baking.md`](image-staging-vs-baking.md) (baked
images versus store-delivered package profiles),
[`../../userguide/guides/devices-and-gpus.md#mesa-graphics-libraries`](../../userguide/guides/devices-and-gpus.md#mesa-graphics-libraries)
(user-facing package selection and pinning).

| Part | Lives in |
| :--- | :--- |
| Build-time driver candidate selection and manifest generation | `flake.nix` (`graphicsDriverCandidates`, `mkGraphicsDriverManifest`) |
| Launch handoff (`YOLO_GPU_ENABLED=1\|0`) | `internal/cli/run/assemble.go` |
| Container boot step ordering and flags | `internal/entrypoint/bootsteps.go` (`configure_graphics_drivers`) |
| Tree staging, preservation, rollback, and runtime provenance | `internal/entrypoint/graphics.go` (`GenerateGraphicsDrivers`) |
| Host and in-jail diagnostics | `internal/cli/check/graphics.go` (`sectionGPUGraphics`) |
| Unit, behavioral, contract, and integration coverage | `internal/entrypoint/graphics_test.go`, `internal/entrypoint/graphics_behavior_test.go`, `internal/cli/run/graphics_contract_test.go`, `internal/cli/check/graphics_test.go`, `integration/gpugraphics_test.go` |

---

## Build-time metadata (`graphics-drivers.json`)

The Nix producer (`mkGraphicsDriverManifest` in `flake.nix`) records selected graphics-driver
entries in a JSON manifest of the shape:

```json
{"drivers":[{"name":"mesa","version":"...","arch":"64","lib":"/nix/store/.../lib","share":"/nix/store/.../share"}]}
```

- **Recognized packages and outputs.** `graphicsDriverCandidates` recognizes `mesa` and
  `pkgsi686Linux.mesa` from the user's selected package list, inspecting their advertised `out` and
  `drivers` outputs (when requested) rather than assuming a `drivers` output exists. `arch` is
  `"32"` when the derivation's host platform is `i686-linux` and `"64"` otherwise.
- **Output validation at build time.** For each candidate, the Nix builder checks for
  `lib/libgallium*.so` and `share/glvnd/egl_vendor.d/*.json` across the candidate's outputs and
  records the actual resolved `lib` and `share` directory paths (which may live in different store
  roots). If either marker is absent, the Nix build fails with an actionable error instead of
  emitting an unverified path.
- **Ordering.** Entries follow the selected package order; the first selected entry for each
  architecture (`64` or `32`) is the one boot exposes.
- **Two homes.** The baked container image installs `/etc/yolo-jail/graphics-drivers.json`.
  Store-delivered user package profiles install `share/yolo-jail/graphics-drivers.json` beside each
  profile.
- **No new config key.** Package selection and pinning use the existing `packages` / `install.nix`
  mechanism (`nixpkgs` pin or source override). Driver versions and output layouts are re-evaluated
  against the locked nixpkgs rather than hardcoded.
- **NVIDIA is not claimed.** The nested NVIDIA package's graphics `lib`/`share` layout is
  unverified; no NVIDIA manifest entry is emitted or promised until its outputs are validated
  ([research](../research/gpu-graphics.md#fast-moving--verify-before-building)).

## Launch handoff and container boot

- **The boot signal follows the request.** `internal/cli/run/assemble.go` always passes
  `YOLO_GPU_ENABLED=1` or `YOLO_GPU_ENABLED=0` from the configured `gpu.enabled`, never from
  host-confirmed device availability. Emitting `0` explicitly overrides any inherited environment
  variable. Apple Container's Linux guest therefore receives `YOLO_GPU_ENABLED=1` when requested
  even though no GPU device is passed through.
- **Boot step placement.** `configure_graphics_drivers` in `internal/entrypoint/bootsteps.go` runs
  `GenerateGraphicsDrivers` after `generate_store_packages` (so store-delivered profiles exist) and
  before `export_image_ld_lib`, `generate_ld_cache`, and application bootstrap. It carries:
  - `notDarwin` — `macos-user` / Seatbelt setups share the step table and run no container GPU
    exposure.
  - `notSessionPass` — attached sessions never rerun it, preserving the running jail's driver tree
    and provenance.

When `GenerateGraphicsDrivers` runs:

1. **Gate on request.** If `YOLO_GPU_ENABLED != "1"`, return immediately as a no-op (no directories
   created, no provenance written).
2. **Select the manifest source without mixing.**
   - When `YOLO_STORE_PROFILES` is non-empty, read `share/yolo-jail/graphics-drivers.json` from
     those user profiles only. Never fall back to `/etc/yolo-jail/graphics-drivers.json`; if no
     declared profile carries the manifest, fail boot with a rebuild-profile next step.
   - When `YOLO_STORE_PROFILES` is empty and `YOLO_STORE_FHS_PROFILES` is non-empty, treat it as no
     user graphics-driver intent and return as a no-op (FHS profiles carry image extras such as
     Chromium, not user graphics selections).
   - Otherwise read `/etc/yolo-jail/graphics-drivers.json` from the baked image.
3. **Validate before mutating.** Reject unknown JSON fields, trailing data, a missing `drivers`
   array, empty name/version, `arch` outside `"64"`/`"32"`, any `preserved` field in build
   metadata, or `lib`/`share` paths that are not absolute materialized directories. Pick the first
   entry per architecture; if none remain, return as a no-op.
4. **Preserve preexisting roots untouched.** For each selected architecture (`/run/opengl-driver`
   for `64`, `/run/opengl-driver-32` for `32`), inspect the destination root with `Lstat` (without
   following symlinks). If the root already exists — even if incomplete or dangling — leave it
   byte-for-byte untouched and mark that entry `preserved: true`. The 32-bit tree is created only
   when a 32-bit entry is supplied; it is never inferred or required when absent.
5. **Stage and publish atomically per attempt.** For each absent root, stage `lib` and `share`
   symlinks in a temporary directory under `/run`, create the root, and rename both links into
   place. On any operational failure, roll back only links and empty roots created by this attempt,
   leave every preexisting tree untouched, and fail boot with an actionable next step.
6. **Record runtime provenance last.** Only after every selected tree succeeds, write
   `/run/yolo/graphics-drivers.json` atomically with each selected driver's identity, output paths,
   and `preserved: true|false`. Provenance records what was selected and whether boot created or
   preserved the root; `preserved: true` does not assert that the preexisting tree points to the
   selected outputs.

## Diagnostics (`yolo check`)

`sectionGPUGraphics` in `internal/cli/check/graphics.go` runs on Linux when `gpu.enabled` is true.
It decodes the manifest JSON itself and depends on no entrypoint API.

- **On the host.** Lists the declared Linux package names (or warns when none are declared) and
  directs the user to run `yolo check` inside the jail. It never describes host `/run` as the
  guest tree.
- **Inside the jail, with `/run/yolo/graphics-drivers.json` present.**
  - For `preserved: false`, verifies that both `lib` and `share` under `/run/opengl-driver` (and
    `/run/opengl-driver-32` when present in metadata) exist as directories and resolve to the
    selected store output paths. Reports OK when verified, or warns with the mismatch and a
    restart next step.
  - For `preserved: true`, warns that a preexisting user-supplied tree was preserved without
    attributing it to the selected driver, and checks whether its `lib` and `share` leaves are
    available.
- **Inside the jail, with runtime provenance absent.** Reads active metadata — `YOLO_STORE_PROFILES`
  when store delivery is active (never falling back to baked), otherwise baked
  `/etc/yolo-jail/graphics-drivers.json` — and reports the selected package without claiming `/run`
  was exposed, checking whether the expected paths are available.
- **Errors and no-driver cases.** Malformed or unreadable metadata is reported with a rebuild or
  restart next step rather than guessed. When no driver is selected, `yolo check` warns with
  selection and pinning guidance.

## Boundaries

- **Linux container boot only.** Nothing is provisioned on the host, in `macos-user` / Seatbelt
  setups, or at image build time. Apple Container's Linux guest runs the same container boot step
  when `gpu.enabled` is true, but Apple Container has no GPU device passthrough: exposing the
  driver tree there does not imply hardware access.
- **No security or device-policy change.** This provisioner does not alter device selection,
  privileges, seccomp, memlock, or GPU security policy.

## Unverified on a real GPU host

Unit tests (`internal/entrypoint/graphics_test.go`, `internal/entrypoint/graphics_behavior_test.go`,
`internal/cli/run/graphics_contract_test.go`, `internal/cli/check/graphics_test.go`) and the
nested-jail integration tests (`integration/gpugraphics_test.go`) verify manifest generation,
64-bit and optional 32-bit exposure, split `lib`/`share` roots, preexisting-tree preservation,
rollback on failure, no-op behavior when disabled or unselected, and `yolo check` reporting.

What fixture and nested-jail runs cannot settle and a real Linux GPU host still owes:

- **Hardware verification of the generated tree** with a real GPU device passed through, including
  testing Mesa 26.2.5 (observed in [`../research/gpu-graphics.md`](../research/gpu-graphics.md))
  with `/run/opengl-driver` present.
- **The reported DRM `EACCES` (`amdgpu_cs_ctx_create2`, `-13`)** remains a separate, unproven
  hardware issue requiring `strace -f -e trace=ioctl` evidence on a GPU host before considering any
  remedy.

## Why it's this way

- **Build-time manifest over store scanning.** Scanning `/nix/store`, reverse-matching sonames, or
  importing the host's `/run/opengl-driver` cannot identify which package the user selected or
  guarantee matching `lib` and `share` outputs. Emitting `graphics-drivers.json` from Nix keeps
  selection explicit and fails at build time if a candidate lacks verified outputs.
- **Request-driven `YOLO_GPU_ENABLED`.** Decoupling driver-tree exposure from host GPU probing
  keeps the container boot contract deterministic and lets `yolo check` and tests inspect the
  exposed tree independently of host device availability.
- **Strict store-profile isolation.** When `YOLO_STORE_PROFILES` is active, falling back to the
  baked image's `/etc/yolo-jail/graphics-drivers.json` would silently pair a store-delivered
  package set with a stale baked driver.
- **Preserving preexisting roots.** A user or base image may already supply `/run/opengl-driver`.
  Checking the root with `Lstat` and leaving it untouched avoids mutating user-supplied state, while
  recording `preserved: true` prevents `yolo check` from misattributing that tree to the selected
  Nix package.
