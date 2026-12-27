---
title: "VM-local volumes — implementation sketch"
date: 2026-10-08
status: draft
stage: SKETCH
next: "Complete this implementation seed against the current tree with the implementation-plan skill (the 2026-12-22 Mac probe on Apple Container 1.8.0 confirmed P3, lost+found in fresh volume roots, and 20 named volumes attached on one VM with VZErrorDomain Code=1 at 24; counts 21-23 untested)"
depends-on: [vm-local-volumes.md#OQ-VL1, vm-local-volumes.md#OQ-VL2, vm-local-volumes.md#OQ-VL3, vm-local-volumes.md#OQ-VL4]
tags: [plan, macos, apple-container, podman-machine, per-side, volumes]
---

# VM-local volumes — implementation sketch

**Status:** 2026-12-22 — seed, now unblocked by the Mac probe; the four design questions
([OQ-VL1](vm-local-volumes.md#OQ-VL1)–[OQ-VL4](vm-local-volumes.md#OQ-VL4)) and the post-probe
fresh-volume `lost+found` cleanup ([VL-D13](vm-local-volumes.md#VL-D13)) and `VZErrorDomain`
`Code=1`/`Code=2` retry scope ([VL-D8](vm-local-volumes.md#VL-D8)) are settled as designer
decisions (reversible by the owner) in [vm-local-volumes.md](vm-local-volumes.md#decision-ledger),
so the design is `DECIDED`. The Mac probe ran on Apple Container `1.8.0` on 2026-12-22
([`docs/lab-reports/2026-12-21-mac-ac-volume-probe.md`](../lab-reports/2026-12-21-mac-ac-volume-probe.md),
run `50986068079`) and confirmed P3; this file remains an incomplete seed until a planner completes
it against the tree. Not a hand-off: do not build from it.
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
- **Measured Mac probe findings (2026-12-22, Apple Container `1.8.0`, run `50986068079`,
  [`2026-12-21-mac-ac-volume-probe.md`](../lab-reports/2026-12-21-mac-ac-volume-probe.md)):**
  - **P3 verified:** `container run` mounts a named volume inside a `virtiofs` workspace mount in
    both yolo's order and the reverse order (`nest_rc=0`, `nest_rev_rc=0`; `/workspace` on
    `virtiofs`, `/workspace/.venv` on `/dev/vdc` `ext4`; Mac cannot see files written to the nested
    volume). No mount-order reopen.
  - **`lost+found` present:** a fresh ext4 volume's root contains `lost+found`
    (`nest_init_ls=lost+found`). Wire [VL-D13](vm-local-volumes.md#VL-D13) into fresh-container
    in-jail boot (`internal/entrypoint`, before `~/.yolo-venv-precreate.sh`) so an empty
    `lost+found` directory is removed when it is a mounted side disk's sole root entry.
  - **Per-VM volume count and refusal codes:** one VM attached **20** named volumes
    (`volumes_one_vm_max_tried_ok=20`) and failed at 24 (the next count tested; counts 21–23 were
    not tested, so no exact ceiling was measured) with
    `VZErrorDomain Code=1 "The virtual machine failed to start."`, while one volume in two running
    containers failed with `VZErrorDomain Code=2 "The storage device attachment is invalid."`. Wire
    [VL-D8](vm-local-volumes.md#VL-D8) to trigger the single host-folder-bind fallback retry on
    both `Code=2` and `Code=1` when side disks were attached.
- **`~/.cache`** is untouched here ([VL-D10](vm-local-volumes.md#VL-D10): stays a host-managed
  bind; cache isolation is governed independently by [cache-isolation.md](cache-isolation.md)).
- **Also touches:** the PodmanMac and AppleContainer cells in `internal/setupcensus/configkeys.go`,
  the `per_side_paths` text in `internal/cli/config_ref.txt` (it names `venv-shadows`), the
  persistence map (`internal/cli/run/persistencemap.go`, which currently records the `venv-shadows`
  host path and should report the side disk volume name on VM backends per
  [VL-D4](vm-local-volumes.md#VL-D4)), the `--dry-run` argv, and the integration harness's
  `forceRemoveContainer`, which must remove side disks by workspace label.
- **Capture jails:** skip side disks when `captureJail()` is true (`seal.go`), not only under the seal.
