---
title: "Implementation plan: one workspace across storage tiers"
date: 2026-12-22
status: accepted
stage: DECIDED
planning-actions: none
next: "Build task s1 (trusted config, validation, and tier identity), then s2 (host-side rule application and move/adoption core)"
depends-on:
  - storage-tiers.md
tags: [plan, storage, tiers, placement, symlinks]
summary: "Executable build hand-off for the settled BS-D1–BS-D18 storage-tier design: trusted config and tier admission, no-follow host-side state and lifecycle operations, Podman/yolo-host delivery, CLI/check/reporting integration, and staged backend/docs follow-through."
vantage:
  status-chip: true
---

# Implementation plan: one workspace across storage tiers

**Written against:** `932f9963a`, 2026-12-22. Source locations and companion-task wording were
re-audited at that commit so the accepted plan remains the build hand-off for the current tree.
**Design:** [One workspace across several disks, seen as one tree](storage-tiers.md), settled through
[BS-D18](storage-tiers.md#BS-D18). The design wins on behavior; the current tree wins on source
facts. This plan makes no new design decisions and leaves no owner question open.

## Implementation state

Storage tiers are unbuilt. The reusable pieces are the per-workspace file, per-side shadow mount
set, user-scope config loading, launch assembly, no-follow workspace-state operations,
`WritableSourceScopeBreach`, the mount-identity probe in `internal/storage`, and the existing
`yolo stores`, prune, check, and briefing renderers. No task below is satisfied by adding only a
standalone resolver: its production caller and its fail-closed behavior must be pinned too.

## File map

| Seam | Current evidence and intended change |
| :--- | :--- |
| `internal/config/` (`workspacefile.go`, `relocations.go`, `validate.go`, `config_ref.txt` coverage) | Extend user-scope storage-tier/default loading and the JSONC per-workspace file with `storage_tiers` rules. Keep roots/defaults out of workspace and jail-supplied config; preserve the workspace path proof and atomic private-file writer. |
| `internal/storage/` (`misestore.go`, `misestore_linux.go`) | Reuse or extract the checked Linux `statx` mount-ID plus `/proc/self/mountinfo` primitive for tier enrollment and re-verification; keep `tiers-state.json` host-only and atomic. |
| `internal/paths/` (`workspacescope.go`, `worktreegit.go`, `statefile.go`) | Supply or verify workspace/tier overlap, credential-boundary, mirror-collision, and no-follow path primitives. |
| `internal/perside/perside.go` | Remain the authority for whether a part is jail-only. Add no parallel default list. |
| New `internal/storagetiers/` | Own pure rule merging/validation and host-owned plan construction, plus confined filesystem operations for admission, links, tier directories, `.owner`, moves, adoption and leftovers. It must be importable by launch, CLI, check, stores and prune without an import cycle. |
| `internal/cli/run/mounts.go`, `assemble.go`, `run.go` | Build and emit shared mirror-path mounts and replace the source used by `venvShadowMountArgs` for jail-only tiered parts. A fresh launch applies/admits under the workspace launch lock; attach reads and reports only, never re-stages links. |
| `internal/cli/run/wsstatebeneath.go`, `storagehelpers.go`, `worktreegit.go` | Reuse the checked-directory discipline for writes beneath guest-writable workspace and tier trees, including the managed `info/exclude` block. |
| `internal/cli/cli.go`, native-command registration, new `internal/cli/tiers*.go` | Add `yolo tiers init|set|unset|status|move|adopt|forget`, help/schema entries, host-only refusals in a jail, and actionable next-step messages. |
| `internal/cli/check/` and `internal/cli/run/` preflight | Report uninitialized, replaced, unavailable or invalid configured tiers before any tier directory or managed link is created. |
| `internal/jailcontent/briefingtopics.go` | Extend the storage topic with effective tier parts, shared-link meaning, jail-only real directories, detachment by `rm -rf <part>`, and backend/capability caveats from the applied plan. |
| `internal/cli/stores/` and `internal/prune/` | Add read-only tier/root/filesystem/leftover/orphan inventory. Reapers continue to ignore `yolo-tiers/`; deletion belongs only to the move cleanup and the explicitly documented owner command. |
| `internal/macosuser/` and backend dispatch in `internal/cli/run/` | First delivery: `yolo host` and Linux `podman-self` only. Refuse `apple-container-self` and macOS Podman Machine when rules apply; keep Seatbelt support as a separately gated second delivery. |
| `docs/reference/`, `internal/cli/config_ref.txt`, `userguide/` | At implementation completion, document config, CLI, storage inventory, launch behavior, supported backends, and the no-automatic-move contract using the same shipped vocabulary. |

## Reuse and traps

- **One effective plan.** Merge defaults with per-workspace overrides once. Launch mounts, links,
  briefing and `status` consume that same answer; they do not reinterpret config independently.
- **Do not trust links.** Tier roots and workspace IDs choose mount and mutation sources. A link a
  jail can rewrite is evidence only after confined resolution proves it belongs to this workspace's
  configured tier directory ([BS-D5](storage-tiers.md#decision-ledger)).
- **No missing-disk fallback.** Admission opens the canonical root before probing it, compares the
  mount identity with enrollment, and checks the no-follow regular marker. A mountpoint whose
  device was replaced or unmounted is a refusal, never an empty new tier.
- **Pure planning before effects.** Rule merge, part validation, overlap/collision checks and mount
  plan assembly are pure. `EvalSymlinks`, mount probing, marker checks, locks, directory/link
  creation and `info/exclude` writes belong to the host effectful shell.
- **Jail-only means bind source only.** `node_modules`, `.venv` and `per_side_paths` stay real
  directories in the jail and receive no host symlink ([BS-D18](storage-tiers.md#BS-D18)).
- **Keep launch and attach different.** Fresh launch may reconcile missing managed links; attach
  must use the running jail's mounts and only report drift. Adding an apply call to attach must
  make a production-caller test fail.
- **Preserve `.gitignore` semantics.** Managed git exclusions list anchored shared parts without a
  trailing slash, from the worktree common directory. Pin a real `target/` case, not only a string
  formatter.
- **Move has one authority copy.** Stage on the destination filesystem, verify count/bytes, and do
  the visibility swap last. Interrupted fixtures must leave the old copy authoritative and the
  leftover discoverable. The move command refuses unless all live-workspace queries succeed and
  report no running jail.
- **No reaper owns tier bytes.** `yolo prune` may inventory `yolo-tiers/` only for reporting. It
  must not delete roots, owners, old copies or orphaned workspace directories.
- **Rootless remains a host proof.** Linux CI can test planning and caller wiring, but real rootless
  ownership requires a non-nested rootless Podman host. The nested `--userns=host` result cannot
  stand in for it.

## Tasks

### Task s1: Trusted config, part model, and tier enrollment

- **After:** none
- **Seat:** build
- **Waits on questions:** none
- **Scope:** `internal/config/`, `internal/cli/config_ref.txt`, `internal/storage/`, `internal/paths/`, `internal/perside/`, new `internal/storagetiers/`, and their tests
- **Verify:** targeted `go test -short` for the changed packages, including `internal/cli` config-reference coverage; run `just format` on the completed code
- **Criteria:**
  - **c1:** Parse and validate `storage_tiers` roots and `storage_tier_defaults` from trusted user scope only; reject them from workspace/pack/jail snapshots and reject unknown tier names, invalid names/paths, overlaps, and per-workspace/default ancestor conflicts. Document each accepted key in `internal/cli/config_ref.txt`.
  - **c2:** Extend the per-workspace JSONC writer/reader with ordered `storage_tier_rules` entries (including `workspace` overrides), retaining existing loophole entries, provenance, mismatch checks, private atomic writes, and the existing workspace identity.
  - **c3:** Implement the pure effective-rule and mount-plan model for shared versus jail-only parts, using `perside.ShadowCandidates`/`ValidRel` as the per-side authority and enforcing the exclusions in [§4.2](storage-tiers.md#42-what-may-be-a-part) (BS-D1–BS-D4, BS-D9, BS-D11, BS-D15, BS-D18).
  - **c4:** Implement `init` admission state: canonical-root/scope checks, Linux `statx` mount ID and `/proc/self/mountinfo` resolution, capability probes, `<root>/yolo-tiers/.yolo-tier`, and atomic host-only `tiers-state.json` (BS-D10, BS-D16). Tests must cover an underlying disk at an unmounted mountpoint, replacement/reformat drift, marker symlink refusal, noexec/link capability, and unreadable mountinfo.

### Task s2: Confined host state, application, move, and adoption core

- **After:** s1
- **Seat:** build
- **Waits on questions:** none
- **Scope:** `internal/storagetiers/`, `internal/cli/run/wsstatebeneath.go`, `internal/cli/run/worktreegit.go`, `internal/paths/`, and fixture-sized tests
- **Verify:** targeted `go test -short ./internal/storagetiers ./internal/paths ./internal/cli/run`
- **Criteria:**
  - **c1:** Under a per-workspace lock, create workspace/tier directories, owner records, shared absolute links and the managed common-dir `info/exclude` block with no-follow/beneath-root operations. Drive the caller that builds the apply outcome, not just a link helper (BS-D3, BS-D5, BS-D6).
  - **c2:** Classify every [§5.2](storage-tiers.md#52-each-fresh-launch) case: absent path, right-tier managed link, changed tier, real directory, foreign-workspace managed link, unrelated link, no-rule managed link, and jail-only shadow drift. Never accept a rewritten link as a mount source.
  - **c3:** Implement `move` as confined staging plus count/byte verification, same-filesystem rename, final visibility swap, old-copy cleanup, 1 GiB confirmation/`--yes`, and durable leftover records. Fixture tests cover interrupted copy/swap, a link planted by a jail, a moved workspace, and a copy into `workspace` (BS-D7).
  - **c4:** Implement adoption and forget semantics over the `.owner` identity: `adopt` refuses a recorded workspace that still exists. A successful moved-workspace case must rename the old `<id>` directory to the new id, update `.owner`, rewrite this workspace's managed links to the renamed directory, and leave their data reachable. `forget` removes only this workspace's tier rules/links after the owner confirms, while leaving tier bytes to the documented owner deletion path.
  - **c5:** Pin a real Git repository with `target/` and `/node_modules/` ignore entries: after applying a shared link, `git status --porcelain` stays clean and the managed exclusion uses `/target`/`/node_modules` without a trailing slash.

### Task s3: `yolo tiers` CLI and fresh-launch delivery

- **After:** s2
- **Seat:** build
- **Waits on questions:** none
- **Scope:** `internal/cli/tiers*.go`, CLI registration/help/schema tests, `internal/cli/run/run.go`, `mounts.go`, `assemble.go`, `assemble_parts.go`, attach code, and backend dispatch
- **Verify:** `go test -short ./internal/cli ./internal/cli/run ./internal/storagetiers`; targeted Podman mount-assembly and attach-caller tests; `just done` after the commit
- **Criteria:**
  - **c1:** Ship host commands `init`, `set`, `unset`, `status`, `move`, `adopt`, and `forget` with help, schemas, input validation, confirmation where required, and actionable next-step verbs. Every mutating command refuses in a jail; `status` reports in-jail grants (BS-D7, BS-D15).
  - **c2:** Before an admitted fresh launch creates anything, validate every tier selected by an effective rule and every tier retained only by a managed link with no current rule. Through the launch caller, pin both outcomes: an available retained tier stays mounted, while an unavailable or changed retained tier refuses the launch. Then apply the host links/Git state and assemble shared `<root>/yolo-tiers/<id>/shared` as mirror-path RW binds and tiered jail-only part sources as `/workspace/<rel>` binds. Keep mount destinations collision-free (BS-D1–BS-D3, BS-D8, BS-D16).
  - **c3:** Preserve existing per-side behavior when no tier rule applies. For a tiered jail-only part, select its tier backing instead of `venv-shadows` without producing a host link; a production mount test must fail if the selection is removed (BS-D18).
  - **c4:** Serialize fresh-launch application and `move`, `adopt`, and `forget` writes to managed workspace links/directories under the per-workspace lock. Treat `set`/`unset` rule-file writes with their own atomic writer, and keep `init` under the host enrollment writer; do not lock host tier enrollment as if it were a workspace path mutation. `move` must refuse while a runtime is live or unknown; runtime-query refusal is tested through the command caller, not only a liveness helper.
  - **c5:** `attachExisting` must not apply links or create tier directories. It reads the running mounts and refreshes the briefing/status with only the running grants plus current-config drift. A caller-level attach test must fail if an apply call is added to attach.
  - **c6:** Enforce BS-D17 at dispatch: Linux `podman-self`, rootless or rootful, and `yolo host` work; `apple-container-self` and macOS Podman Machine refuse while any effective tier rule applies; no tier behavior runs in a nested jail.

### Task s4: Check, briefing, stores, prune, and failure UX

- **After:** s3
- **Seat:** build
- **Waits on questions:** none
- **Scope:** `internal/cli/check/`, `internal/jailcontent/briefingtopics.go`, `internal/cli/stores/`, `internal/prune/`, `internal/cli/commands.go`, and caller/wiring tests
- **Verify:** `go test -short ./internal/cli/check ./internal/jailcontent ./internal/cli/stores ./internal/prune ./internal/cli`; targeted render/golden tests
- **Criteria:**
  - **c1:** `yolo check` reports each used tier's admission state, effective parts and drift, points to `yolo tiers init` for uninitialized tiers, and does no destructive work. A launch disclosure names each in-use tier's canonical host directory, jail path and verified mount identity (BS-D8, BS-D16).
  - **c2:** The applied briefing storage topic lists tiered parts and distinguishes shared links from jail-only real directories. It explains host-looking real paths, link detachment, unavailable-tier behavior and capability limits; its caller test fails if tier data is not carried into briefing composition.
  - **c3:** `yolo stores` inventories each admitted tier root, filesystem, free/total bytes, this workspace's directories, owner names, leftovers and orphan candidates. It remains read-only and never follows an untrusted managed link.
  - **c4:** Existing `yolo prune` and every tier/workspace reaper continue to ignore `yolo-tiers/`; pin this at the reaper caller so a future broad workspace/home sweep cannot silently reclaim tier bytes (BS-D14).
  - **c5:** Missing, replaced, full, or removed disks and a failed/unknown runtime query name the exact next CLI verb and create nothing under the mountpoint beneath a missing disk.

### Task s5: Mac second-delivery boundary, user documentation, and completion verification

- **After:** s4
- **Seat:** build
- **Waits on questions:** none
- **Scope:** `docs/reference/`, `userguide/`, `internal/cli/config_ref.txt`, supported-settings/briefing authority docs, `internal/macosuser/` only for an explicitly scoped second-delivery follow-up
- **Verify:** `just done`; landing additionally runs `just check-ci`. For ownership claims, run on a real rootless Podman host and report `podman info --format '{{.Host.Security.Rootless}}'`. Run platform cross-build/tests only for files this task changes.
- **Criteria:**
  - **c1:** Publish the user-facing tier config, `yolo tiers` command/lifecycle, `yolo stores` accounting, Git-link/trailing-slash behavior, backup caveat, and supported-backend table. Reconcile the storage reference, jail-home mount table, supported settings, briefing authority, config reference, and user storage guide without duplicating BS decisions.
  - **c2:** Preserve the first-delivery refusals for `apple-container-self`, macOS Podman Machine and all nested-jail cases until the separate Seatbelt implementation delivers per-tier grants and its write probe (BS-D13, BS-D17). A Seatbelt implementation is a later task or change, not an implicit closure of this one.
  - **c3:** Verify the [§8.2](storage-tiers.md#82-what-done-looks-like) cases through production callers. The real rootless ownership check is mandatory before claiming it; the Linux nested environment must be labeled rootful and may not certify rootless behavior.
  - **c4:** With no `storage_tiers`, launch argv, managed paths and briefing remain byte-for-byte or semantically unchanged apart from code paths explicitly covered by existing tests.
  - **c5:** `just check-ci` is the landing backstop. Any unrelated pre-existing failure is reported as a trunk obstacle; it does not broaden this plan's edit fence.
