---
status: draft
stage: SKETCH
planning-actions: none
next: "Re-read the tree, keep planning-actions: none and depends-on: [storage-tiers.md], promote to status: accepted and stage: DECIDED, and author ## Tasks against BS-D1–BS-D18"
depends-on:
  - storage-tiers.md
tags: [storage, tiers, implementation-sketch]
---

# Storage tiers implementation sketch — not a build hand-off

**Status:** 2026-12-02. Design is now `DECIDED` ([`BS-D15`](storage-tiers.md#BS-D15)–[`BS-D18`](storage-tiers.md#BS-D18),
designer decisions reversible by the owner); this seed is still incomplete and not a build hand-off.
Re-checked against `1974d34e3`.

**Design:** [One workspace across several disks, seen as one tree](storage-tiers.md). The design
wins on behavior and the tree wins on fact. This sketch is advice and will be the first part to go
stale. Do not implement from it.

## Reuse and traps worth retaining

| Evidence in today's tree | Why the builder should inspect it |
| :--- | :--- |
| [Per-side shadows](../../internal/cli/run/mounts.go#L107-L150) (`venvShadowMountArgs`) | A jail-only part changes only the bind source this function picks. It skips a linked path today ([`mounts.go:118`](../../internal/cli/run/mounts.go#L118-L123)), and that skip has to stay for any link the tier step did not make. Its backing directories are made with `ensureBindSourceDir` beneath the workspace state; a tier directory needs the same no-follow creation beneath the tier root |
| [Per-side set](../../internal/perside/perside.go) (`ShadowCandidates`, `ValidRel`) | The one authority on which parts are jail-only. Reuse `ValidRel` for rule paths and add the [§4.2](storage-tiers.md#42-what-may-be-a-part) refusals around it |
| [Workspace-state operations beneath a root](../../internal/cli/run/wsstatebeneath.go) | The pattern for writing `.git/info/exclude` and laying links in a tree the jail can write |
| [Writable-source guard](../../internal/paths/workspacescope.go#L218) (`WritableSourceScopeBreach`), [rw-mount refusal](../../internal/config/mounts.go#L428) (`rwMountRefusal`) | Resolved-path containment, and the either-direction workspace overlap clause |
| [Cache relocation loader](../../internal/config/relocations.go#L66) (`LoadCacheRelocations`) | Direct trusted user-scope reads; the merged config and in-jail snapshot are not equivalent. Reuse the loading shape, not its parent-exists availability policy ([`ensure.go`](../../internal/storage/ensure.go#L90)) |
| [Per-workspace file](../../internal/config/workspacefile.go) | Where `yolo tiers set` writes rules, and the `<folder>-<hash>` naming the workspace id reuses |
| [Durable reporting](../../internal/durable/report.go) (`Measure`, `WalkBudget`) | The on-demand size walk for `yolo stores`. Never run it on the launch path, where it would spin up an idle HDD |
| [macOS Seatbelt links](../../internal/macosuser/ctxlinks.go) | The second delivery's precedent (`seatbelt-self`, `seatbelt-yolo-account`): links plus Seatbelt rules, and the `/Volumes` admission with a write probe |
| The launch lock (`holdLaunchLock`) | The per-workspace tier lock must serialize launches and `yolo tiers` commands without being held across the container run |

## Settled decisions that shape the plan

- [BS-D15 (`OQ-BS2`)](storage-tiers.md#BS-D15): user-scope default rules live in
  `storage_tier_defaults` in `~/.config/yolo-jail/config.toml`; the apply step merges
  `storage_tier_defaults` with per-workspace overrides (per-workspace wins, including `workspace`).
- [BS-D16 (`OQ-BS3`)](storage-tiers.md#BS-D16): `yolo tiers init` finds the containing mount by
  `statx` mount ID against `/proc/self/mountinfo`'s first field, writes `<root>/yolo-tiers/.yolo-tier`,
  and records `{canonical_root, mount_point, fs_type, tier_id, capabilities}` atomically in
  `~/.local/share/yolo-jail/tiers-state.json` (never in the jail-mounted cache); align the
  mountinfo helper with [`STR-D2`](../reference/shared-tool-store-relocation.md#STR-D2).
- [BS-D17 (`OQ-BS4`)](storage-tiers.md#BS-D17): first delivery ships Linux `podman-self` (both
  rootless and rootful) plus `yolo host` (links only); `seatbelt-self` and `seatbelt-yolo-account`
  are a second delivery; `apple-container-self` and macOS Podman Machine refuse while any tier rule
  applies.
- [BS-D18 (`OQ-BS5`)](storage-tiers.md#BS-D18): jail-only parts move only the jail's per-side bind
  source and never get a host link, so the mirror-path shadow ([A2b](storage-tiers.md#appendix-a-what-was-measured-in-this-jail))
  is not needed.

## Complete before hand-off

When promoting this sketch to `status: accepted` and `stage: DECIDED`, keep
`planning-actions: none` and `depends-on: [storage-tiers.md]` in the frontmatter, and write
`## Tasks` using `### Task <local_id>: <Title>` headings with:

- `- **After:**` (`none` or prior task IDs),
- `- **Seat:**` (for example `build`),
- `- **Waits on questions:** none` — literally `none` with no explanatory text (every question in
  [storage-tiers.md](storage-tiers.md) is settled; any non-`none` value must name a backticked
  `` `<doc>#<id>` `` question reference, so put notes such as macOS Seatbelt being a second
  delivery in task prose or a criterion, never on the `Waits on questions` line), and
- `- **Criteria:**` with 1 to 8 indented bullets labeled `- **c1:** <text>`, `- **c2:** <text>`,
  … (unlabeled bullets fail `plan-task-invalid`).

Run `tillr-item sync --check-plan docs/design/storage-tiers-plan.md` after promoting to `DECIDED`
and confirm zero findings before committing.

Re-read the mount assembly order, the attach path, `yolo stores`, the reapers and the briefing's
storage section after the rulings. Supply a bounded file map, and tests that exercise the production
caller and not just a standalone resolver. Cover these cases: an unmounted disk at its mountpoint,
a rewritten link that must not change a mount, a moved workspace, an interrupted move, the
trailing-slash `.gitignore` case, and real rootless ownership. A nested jail cannot verify the
last one.

Advice: use fixture-sized trees for the move tests. Documents to reconcile when it ships: the
storage reference, the jail-home mount table, the briefing authority, the supported-settings
matrix, the config reference and the user storage guide.
