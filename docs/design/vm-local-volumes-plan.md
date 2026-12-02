---
title: "VM-local volumes — implementation sketch"
date: 2026-10-08
status: draft
stage: SKETCH
next: "After the Mac probe (.github/workflows/ac-volume-probe.yml on container 1.5.0) confirms P3, lost+found, and the per-VM volume count ceiling, complete this against the tree with the implementation-plan skill"
depends-on: [vm-local-volumes.md#OQ-VL1, vm-local-volumes.md#OQ-VL2, vm-local-volumes.md#OQ-VL3, vm-local-volumes.md#OQ-VL4]
tags: [plan, macos, apple-container, podman-machine, per-side, volumes]
---

# VM-local volumes — implementation sketch

**Status:** 2026-12-02 — seed; the four design questions
([OQ-VL1](vm-local-volumes.md#OQ-VL1)–[OQ-VL4](vm-local-volumes.md#OQ-VL4)) are settled as
designer decisions (`VL-D9`–`VL-D12`, reversible by the owner) in
[vm-local-volumes.md](vm-local-volumes.md#decision-ledger), so the design is `DECIDED`, while
this file remains an incomplete seed until the Mac probe confirms P3 and a planner completes it
against the tree. Not a hand-off: do not build from it.
[vm-local-volumes.md](vm-local-volumes.md) is the design and wins on behavior.

Parked notes, re-checked at `8b6d68bd7`:

- **The tool disk's code is the template, and it is specific to `/mise`.** `internal/prune/misevolumes.go`
  hard-codes the `.mise` suffix, its parse regex and the shared-volume special case, and its listing
  drops every volume name it does not parse, so side disks would be invisible to prune and
  `yolo stores` until that listing learns a second suffix. Reusable in shape: the label scheme,
  `runtime.IsJailOfResolved` for setup-qualified and legacy jail-name matching, the tri-state
  listing, never-forced removal, allocated-bytes sizing, and inspect-then-create
  (`toolDiskExists`, `toolDiskFailure` in `internal/cli/run/actooldisk.go`, which hard-code
  `container volume …`). The tool disk's workspace-gone test is weaker than the design's
  VL-D5 (a plain missing path without the parent-exists check), so it is not reused as is.
- **The mount** replaces `venvShadowMountArgs`'s bind (`internal/cli/run/mounts.go`) per path by
  default on both VM backends ([VL-D9](vm-local-volumes.md#VL-D9)); that function today has no
  backend branch and no seal gate. Each new side disk starts empty ([VL-D12](vm-local-volumes.md#VL-D12)),
  with no one-time copy from `venv-shadows/<rel>`.
- **Podman Machine** has no labelled-volume code yet; `podmanBaseMounts` mounts one machine-wide
  `/mise` volume. Side disks there need `podman volume create --label` and a podman listing for prune.
- **`yolo stores`** rows live in `internal/cli/stores/tooldisks.go`.
- **Check before relying on it:** that `container run` accepts a named volume whose destination is
  inside a virtiofs mount (the design's P3), whether a fresh disk's root holds `lost+found`, and
  how many volumes one VM takes (`.github/workflows/ac-volume-probe.yml` on `container` 1.5.0).
- **`~/.cache`** is untouched here ([VL-D10](vm-local-volumes.md#VL-D10): stays a host-managed
  bind; cache isolation is governed independently by [cache-isolation.md](cache-isolation.md)).
- **Also touches:** the PodmanMac and AppleContainer cells in `internal/setupcensus/configkeys.go`,
  the `per_side_paths` text in `internal/cli/config_ref.txt` (it names `venv-shadows`), the
  persistence map (`internal/cli/run/persistencemap.go`, which currently records the `venv-shadows`
  host path and should report the side disk volume name on VM backends per
  [VL-D4](vm-local-volumes.md#VL-D4)), the `--dry-run` argv, and the integration harness's
  `forceRemoveContainer`, which must remove side disks by workspace label.
- **Capture jails:** skip side disks when `captureJail()` is true (`seal.go`), not only under the seal.
