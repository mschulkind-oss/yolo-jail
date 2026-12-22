---
status: accepted
stage: DECIDED
next: "Promote docs/design/storage-tiers-plan.md to status: accepted, stage: DECIDED with planning-actions: none, depends-on: [storage-tiers.md], and ## Tasks re-mapped against the current tree for BS-D1–BS-D18"
tags: [design, storage, tiers, placement, symlinks]
summary: "Let an owner name several disks as storage tiers and place individual directories of one workspace on them. The host gets ordinary symbolic links, the jail mounts each tier's per-workspace directory at the same absolute path, and a jail-only copy is a bind of its own; the agent and the owner both see one normal tree. Designer decisions BS-D15–BS-D18 (2026-12-02) settle OQ-BS2–OQ-BS5 and are reversible by the owner."
---

# One workspace across several disks, seen as one tree

**Status:** 2026-12-02 (audited at `1974d34e3`). Nothing built. [OQ-BS2](#OQ-BS2)–[OQ-BS5](#OQ-BS5)
are settled 2026-12-02 as designer decisions [BS-D15](#BS-D15)–[BS-D18](#BS-D18) (reversible by the
owner). Revised from the 2026-10-09 design around the owner's 2026-10-09 brief, which answered
[OQ-BS1](#decision-ledger) and replaced the single bulk-scratch proposal of 2026-10-08. MEASURED in
this jail (rootful nested Podman 5.8.7 with crun, btrfs): the mechanism probes in
[Appendix A](#appendix-a-what-was-measured-in-this-jail) and the identity probes in
[Appendix B](#appendix-b-which-identity-a-non-root-launcher-can-read-on-linux). UNMEASURED:
rootless Podman, real separate disks, every macOS backend.

> **In short.** A tier is a host directory on a disk the owner chose, and a workspace part is a
> directory inside the workspace that lives on one. The host sees an ordinary link, and the jail
> mounts that tier's directory at the same absolute path, so the link resolves on both sides with
> nothing for the agent to learn.

**Why it matters.** An owner with an HDD, an SSD and an NVMe drive wants source on the NVMe and a
40 GB `target/` or a model directory on the HDD, in one workspace that they also edit on the host.

**The shape.** User config names the tiers and optional default rules. Per-workspace rules override
defaults per path. The host launch makes the links and mounts. `yolo tiers move` moves data between
tiers, and only when the owner asks.

**Cost.** Every tiered shared path is a symbolic link on the host, which some tools treat
differently from a directory ([§7](#7-risks)). A launch now depends on every disk its workspace
uses.

**Start at [§3](#3-the-mechanism-one-link-two-sides)**: the link plus the mirrored mount. The
rest follows from it.

**Needs your ruling:** None. Every question is settled ([Decision Ledger](#decision-ledger));
[BS-D15](#BS-D15)–[BS-D18](#BS-D18) are designer decisions that the owner may overturn.

**Reads with:** [implementation sketch](storage-tiers-plan.md) (incomplete seed until a planner
completes it against the tree), [shared tool store relocation](../reference/shared-tool-store-relocation.md)
(graduated; [§8.3](#83-alignment-with-shared-tool-store-relocation) notes how
[BS-D16](#BS-D16)/[STR-D2](../reference/shared-tool-store-relocation.md#STR-D2) align and why
[BS-D17](#BS-D17)/[STR-D4](../reference/shared-tool-store-relocation.md#STR-D4) differ),
[durable scratch](../reference/jail-home.md#storage-classes-and-the-durable-dir) (restart survival, which this does not change),
[cache relocation](../reference/cache-relocation.md) (machine caches, which are not workspace parts),
[VM-local volumes](vm-local-volumes.md) (where a VM jail's jail-only copies go).

---

## 1. Goal, terms and boundaries

The owner's brief, 2026-10-09:

> *"I want to be able to support storage tiers. So what that means is I have a computer that has
> an HDD, an SSD, and an NVMe, and I want to be able to easily split different parts of a single
> workspace across these three different tiers in some seamless way."*

Terms, each coined here unless it says otherwise:

- **Tier.** A named, owner-created host directory on a disk the owner chose, for example
  `hdd → /mnt/hdd/yolo`. In ordinary storage usage a *storage tier* is a class of storage with
  its own cost, capacity and speed. Yolo never infers or checks a disk's speed; the name is only
  a label. A tier is not a cache relocation and not a context mount.
- **Workspace tier.** The reserved name `workspace`: wherever the workspace itself lives. A part
  on the workspace tier is an ordinary directory.
- **Part.** A directory inside the workspace, named by its workspace-relative path (`target`,
  `data/models`), that a rule places on a tier. A part is not a file, not a glob, and never
  tracked content.
- **Shared part.** A part with one copy that the host and the jail both use, such as `target`,
  `dist` or `data`.
- **Jail-only part.** A part on the [per-side path](../reference/jail-state-separation-design.md)
  set (`.venv`, `node_modules`, the mise venv path and `per_side_paths`). The jail already has its
  own copy of each, bound over the host's ([`mounts.go`](../../internal/cli/run/mounts.go#L107-L150)).
  The rule places that jail copy.
- **Tier directory.** `<tier root>/yolo-tiers/<workspace id>/`: one workspace's directory on one
  tier, created by yolo. A jail sees only its own.

Principles:

- **P1 — One tree on both sides.** The agent and the owner see the same workspace-relative paths.
  No part needs a different path, command or environment variable to use.
- **P2 — Placement never moves data implicitly.** Only `yolo tiers move`, run by the owner on the
  host, moves bytes. A launch creates empty directories and links, and reports misplaced data.
- **P3 — No silent fallback.** A part whose tier is unavailable never lands on another disk. The
  launch refuses and names the next step.
- **P4 — Narrow grants.** A jail sees this workspace's tier directories, never a tier root and
  never another workspace's directory.
- **P5 — Trusted placement.** Tier roots and rules come from host-side user scope. Nothing the
  jail can write chooses what is mounted.
- **P6 — Placement is not lifetime.** A tiered part survives exactly what it survived before. Yolo
  never reclaims tier contents.

### Non-goals

- Detecting disk speed, file heat or size, and moving files automatically.
- Tiering a single file, a glob such as `**/node_modules`, tracked content, the workspace root,
  `.git`, `.yolo/home` or `.yolo` as a whole ([§4.2](#42-what-may-be-a-part)).
- Machine-wide stores: the Nix store, container images, `~/.cache`, `/mise`. They are not parts of
  a workspace; [cache relocation](../reference/cache-relocation.md) and the
  [tool-store relocation](../reference/shared-tool-store-relocation.md) cover them.
- Quotas, deduplication, backups, a cleanup daemon, or a file watcher.
- Moving the whole workspace. The owner already does that by moving the checkout.
- Rules a committed project file declares ([BS-D11](#decision-ledger)).

## 2. What exists today

Audited against `1974d34e3` (2026-12-02); links are evidence, not an edit plan.

| Existing piece | What it gives a tier design | What it lacks |
| :--- | :--- | :--- |
| Workspace bind at `/workspace` | The jail sees the host tree live | The jail path differs from the host path, so a **relative** link out of the workspace resolves differently on each side |
| Per-side shadows ([`venvShadowMountArgs`](../../internal/cli/run/mounts.go#L107-L150)) | A jail-only copy is already a bind from `<workspace>/.yolo/home/venv-shadows/<rel>`; choosing its source is all a tier needs | A part that is a **link on the host is skipped** with a warning, and the jail then uses the host's copy ([`mounts.go:118`](../../internal/cli/run/mounts.go#L118-L123)) |
| Podman makes mountpoints in the live workspace | Documented and accepted ([`mounts.go`](../../internal/cli/run/mounts.go#L124-L140)) | Nothing |
| `cache_relocations` | Trusted user-scope loading ([`relocations.go`](../../internal/config/relocations.go#L66)) | Machine caches only. Its presence check is that the target's parent exists, and then [`EnsureCacheRelocations`](../../internal/storage/ensure.go#L90) creates the last component, so a target under an unmounted drive's mountpoint lands on the disk beneath it |
| Read-write context mounts | The refusal set ([`rwMountRefusal`](../../internal/config/mounts.go#L428), [here](../reference/context-mounts.md#the-refusal-set)) and the writable-source scope rule ([`WritableSourceScopeBreach`](../../internal/paths/workspacescope.go#L218)) | One source for every workspace, at `/ctx/...`, not inside the workspace tree |
| Per-workspace properties file ([`workspacefile.go`](../../internal/config/workspacefile.go)) | Host-side, yolo-written per-workspace state, named `<folder>-<hash>` | No tier key |
| macOS Seatbelt relocation links ([`ctxlinks.go`](../../internal/macosuser/ctxlinks.go)) | `seatbelt-self` and `seatbelt-yolo-account` already deliver by laying links plus Seatbelt rules, and admit targets under `/Volumes` with a write probe ([CR-D2](../reference/cache-relocation.md#CR-D2)) | Not wired to workspace parts |

Rulings this does not reopen:

- [DS-D9](../reference/jail-home.md#DS-D9): durable scratch stays inside the workspace by default.
  A part under `.yolo/durable/` is opt-in ([§4.2](#42-what-may-be-a-part)).
- [DS-D35](../reference/jail-home.md#DS-D35): durable scratch is temporary agent work; tiering a
  subdirectory of it does not change that.
- [Cache relocation's scope boundary](../reference/cache-relocation.md#threat-model-why-user-scope-is-the-whole-design):
  a writable host-path grant is user scope only. Tier roots follow it.
- [OQ-JH1](../reference/jail-home.md#OQ-JH1) (relocating `.yolo` by a link) stays its own
  question; this design refuses `.yolo` and `.yolo/home` as parts.

## 3. The mechanism: one link, two sides

I recommend a **host-side symbolic link with an absolute target, plus a mirror-path mount** *(coined
here: a bind whose jail destination is the same absolute path as its host source)*. That
combination is the only one of the alternatives in [§6](#6-alternatives) that is transparent on
the host without root.

```mermaid
flowchart LR
  subgraph Host
    W["~/code/proj/target<br/>(link)"] --> T["/mnt/hdd/yolo/yolo-tiers/proj-1a2b…/shared/target"]
  end
  subgraph Jail
    JW["/workspace/target<br/>(the same link)"] --> JT["/mnt/hdd/yolo/yolo-tiers/proj-1a2b…/shared/target<br/>(mirror-path mount)"]
    JN["/workspace/node_modules<br/>(bind, a real directory)"] --- JNS["source: …/proj-1a2b…/jail/node_modules"]
  end
```

### 3.1 Shared parts

1. The part's host path is a link whose target is `<tier dir>/shared/<rel>`. The target keeps the
   part's own relative path and basename. Node resolves a package's dependencies from the
   package's real path, so a different basename breaks resolution (measured,
   [A4](#appendix-a-what-was-measured-in-this-jail)).
2. Each launch binds `<tier dir>/shared` read-write at the same absolute path in the jail. The
   link, which the jail reads through the workspace bind, then resolves to the same bytes
   (measured, [A1](#appendix-a-what-was-measured-in-this-jail)).
3. The link is absolute because the workspace sits at `/workspace` in the jail and somewhere
   else on the host. No relative target resolves on both sides.

The owner, an IDE, and a host shell see an ordinary link to a directory, with nothing yolo-specific
to know.

### 3.2 Jail-only parts

A jail-only part has no host link ([BS-D18](#BS-D18)). Its per-side bind takes
`<tier dir>/jail/<rel>` as its source in place of `.yolo/home/venv-shadows/<rel>`, and keeps
`/workspace/<rel>` as its destination. In the jail it stays a real directory, so the
[§7](#7-risks) link risks do not apply to it. The host's own copy, if host tools create one, stays
on the workspace tier.

Because the two layouts are never combined at one path, crun's refusal to bind onto a symlink
destination ([A2](#appendix-a-what-was-measured-in-this-jail)) is avoided without redirecting the
shadow to a mirror path ([A2b](#appendix-a-what-was-measured-in-this-jail)).

### 3.3 What the jail is given

| Mount | Source | Jail destination | When |
| :--- | :--- | :--- | :--- |
| Shared tier directory | `<root>/yolo-tiers/<id>/shared` | The same absolute path | The workspace has at least one shared part on that tier |
| Jail-only part | `<root>/yolo-tiers/<id>/jail/<rel>` | `/workspace/<rel>` | Per jail-only part on a non-workspace tier |

Mount sources come from the trusted tier roots and the workspace id **only**. A link's target
never selects a mount source, because the jail can rewrite the link. Without this rule, an agent
could point `target` at `~/.ssh` and have the next launch mount it read-write
([BS-D5](#decision-ledger)).

A mirror destination may not lie on or under a path the jail already uses: `/workspace`,
`/home/agent`, `/nix`, `/opt`, `/mise`, `/ctx`, `/tmp`, `/var`, `/run`, `/etc`, `/bin`, `/usr`,
`/lib*`, `/proc`, `/sys` or `/dev`, or any other destination in the same launch's mount table.
A tier root that maps to one of these is refused when it is added, and the refusal says to put
the root somewhere else. Typical roots (`/mnt/...`, `/media/...`, `/data`, `/srv`,
`/home/<user>/...`, `/Volumes/...`) never collide. crun creates a missing mirror path inside a
read-only root filesystem ([A5](#appendix-a-what-was-measured-in-this-jail)), so the image does not
need to bake one.

### 3.4 The workspace id and moved workspaces

The `<id>` is `<folder name>-<12 hex digits>` from the workspace's resolved path, using the scheme
the [per-workspace file](../../internal/config/workspacefile.go) already uses. Host yolo writes
`yolo-tiers/<id>.owner` beside the directory, naming the workspace path. The file is never
mounted, so the jail cannot change it, and inventory can name each directory's workspace.

A moved workspace computes a new id while its links still point at the old directory. The launch
reports such links as belonging to another workspace and does not mount them
([BS-D5](#decision-ledger)). It names `yolo tiers adopt`. That host command renames the old
directory to the new id, rewrites this workspace's managed links and the `.owner` file, and
refuses when the old `.owner` names a workspace that still exists.

## 4. Declaring tiers and parts

### 4.1 Configuration

Tier roots and optional user-scope default rules ([BS-D15](#BS-D15)) are owner-written user config
in `~/.config/yolo-jail/config.toml` (legacy JSONC is read while JSONC remains supported). The keys
are proposed, not shipped:

```toml
# ~/.config/yolo-jail/config.toml (user scope, or a trusted include)
[storage_tiers]
hdd  = "/mnt/hdd/yolo"
nvme = "/mnt/nvme/yolo"

[storage_tier_defaults]
target       = "hdd"
node_modules = "nvme"
```

- **Default:** absent or empty `storage_tiers` means no tiers: no directories, mounts, links or new
  refusals. Absent or empty `storage_tier_defaults` means no default rules apply.
- **Names:** `[a-z][a-z0-9-]{0,31}`; `workspace` is reserved. **Roots:** absolute and existing,
  with a leading `~/` expanded. A root with `:` in it is refused because Podman cannot mount it.
- **Scope:** user config and its trusted includes only. A workspace config, a pack or the in-jail
  snapshot cannot name a root or a default rule ([BS-D11](#decision-ledger)).
- **User-scope default rules ([BS-D15](#BS-D15)):** `storage_tier_defaults` maps literal
  workspace-relative part paths ([§4.2](#42-what-may-be-a-part)) to a tier name declared in
  `storage_tiers` (or `workspace`). Defaults apply to every launched workspace unless overridden
  by a per-workspace rule; every workspace launched with an active default leaves its directory on
  that tier. An unknown tier name or invalid part path in `storage_tier_defaults` is refused during
  config validation (`yolo config check` and launch). A default that names a path with tracked
  files in a given workspace is reported and skipped for that workspace
  ([§4.2](#42-what-may-be-a-part)).
- **Preparing a tier:** `yolo tiers init <name>` on the host checks the root
  ([§5.1](#51-admitting-a-tier)), creates `yolo-tiers/` with its `.yolo-tier` marker, and records
  the mount identity and capabilities in yolo's host state
  (`~/.local/share/yolo-jail/tiers-state.json`). A configured tier that was never initialized is
  reported by `yolo check` and by any launch that uses it. Both name the `init` command.

Per-workspace rules override `storage_tier_defaults` for that workspace. Host yolo writes them to
the per-workspace file under `~/.config/yolo-jail/workspaces/`
([`workspacefile.go`](../../internal/config/workspacefile.go)):

```console
$ yolo tiers set target hdd        # record the rule; print the move command if target/ holds data
$ yolo tiers set data/models hdd
$ yolo tiers set target workspace  # override a default (BS-D15) back to the workspace's own disk
$ yolo tiers unset data/models     # drop the per-workspace rule (any default applies again); data stays where it is
$ yolo tiers status                # every part: effective rule (per-workspace or default), where its data is, and drift
```

If a per-workspace rule overlaps an ancestor or descendant in `storage_tier_defaults` (for example,
default `data` and per-workspace `data/models`), `yolo tiers set` refuses naming the conflicting
default and `yolo tiers set <ancestor> workspace`, and launch reports and skips the conflicting
entry. Run inside a jail, `init`, `set`, `unset`, `move`, `adopt` and `forget` refuse and print the
host command. `status` works in the jail and reports the running jail's grants.

### 4.2 What may be a part

| Path | Allowed | Reason |
| :--- | :--- | :--- |
| `.`, an absolute path, a `..` step, a template | No | Not a workspace sub-path ([`perside.ValidRel`](../../internal/perside/perside.go)) |
| `.git`, anything under it | No | Repository internals, which git reaches by path |
| `.yolo`, `.yolo/home`, anything under `.yolo` except `.yolo/durable/<sub>` | No | Yolo's own state. The launcher replaces links there ([jail-home](../reference/jail-home.md#OQ-JH1)) |
| `.yolo/durable/<sub>` | Yes, as a shared part | Large agent scratch; the former single bulk-scratch case |
| A path with tracked files under it | No | A link replacing tracked content is a type change git would commit |
| A path inside another part, or containing one | No | One placement per byte |
| Anything else | Yes | `target`, `dist`, `build`, `data`, `models`, `.cache`, `.pytest_cache`, per-side paths |

A rule's checks run when it is set and again at each launch. A rule that becomes invalid, for
example because files under it are now tracked, is reported and not applied. The launch goes on.

### 4.3 Which part belongs where

This is guidance for the owner, which `yolo tiers status` repeats. Yolo applies no rule by
default.

| Part | Suggested tier | Why |
| :--- | :--- | :--- |
| Source tree, `.git` | The workspace tier: put the checkout on the NVMe | Many small reads; it cannot be a part |
| `target/`, `build/`, `dist/` | SSD or HDD | Large and rebuildable; an HDD slows incremental builds |
| `node_modules`, `.venv` | SSD | Many small files; an HDD is slow at them |
| `data/`, `models/`, `.yolo/durable/<downloads>` | HDD | Large sequential files |
| `.yolo/home`, `.yolo/durable` itself | The workspace tier | Not parts |
| Nix store, images, `~/.cache`, `/mise` | Machine-wide levers | Not parts ([Non-goals](#non-goals)) |

### 4.4 Git

A `.gitignore` entry with a trailing slash (`target/`, `/node_modules/`) matches directories, and
a link is not a directory, so git lists a linked shared part as untracked and `git add -A`
commits the link (measured, [A3](#appendix-a-what-was-measured-in-this-jail)). Therefore, when
the workspace is a git repository, the apply step keeps a yolo-managed block in the repository's
`info/exclude` (the common directory, shared by worktrees). The block lists each linked part,
anchored and without a slash (`/target`). It is written beneath the workspace with no-follow
operations, the same way as the
[workspace-state writes](../../internal/cli/run/wsstatebeneath.go),
because the jail can write `.git`. Jail-only parts need no entry.

`git clean -fdx` removes a part's link and leaves the tier data in place
([A3](#appendix-a-what-was-measured-in-this-jail)). The next launch puts the link back.

## 5. Lifecycle

### 5.1 Admitting a tier

At `init`, and at every launch and `yolo check` that uses the tier:

1. Resolve the root once and use that path for every later step. A root that is a link to a
   directory is allowed; a dangling one is refused.
2. Refuse a root that is, contains or lies inside a credential-boundary directory, through
   [`WritableSourceScopeBreach`](../../internal/paths/workspacescope.go#L218). Refuse a tier
   directory that overlaps the workspace in either direction. Refuse a mirror collision
   ([§3.3](#33-what-the-jail-is-given)).
3. Prove the disk is the one recorded at `init` ([BS-D16](#BS-D16), matching
   [`STR-D2`](../reference/shared-tool-store-relocation.md#STR-D2)): open the resolved root (triggering any
   systemd `autofs` automount), query its `statx` mount ID, verify `(mount_point, fs_type)` in
   `/proc/self/mountinfo` against the record saved by `init` in
   `~/.local/share/yolo-jail/tiers-state.json` (never in the jail-mounted cache), and verify the
   regular marker file `<root>/yolo-tiers/.yolo-tier` (opened `O_NOFOLLOW`, above every directory
   mounted into a jail) matches the recorded `tier_id`. Never create `yolo-tiers/` outside `init`.
   A missing `yolo-tiers/` or mismatched `(mount_point, fs_type)` / `tier_id` means the wrong or
   absent disk, not a first use.
4. At `init` only, probe and record what the filesystem supports: links, Unix permission bits,
   and the `noexec` mount option (read from mountinfo, with nothing executed). A jail-only part's
   rule onto a tier without links or with `noexec` is refused, because `.venv` and `node_modules`
   need both. A shared part is allowed there, and the briefing says what that tier lacks.

**Pure vs. effectful split and one-writer rules.** Rule merging (`storage_tier_defaults` +
per-workspace overrides), path validation ([§4.2](#42-what-may-be-a-part)), mirror-collision
checks ([§3.3](#33-what-the-jail-is-given)), and mount-plan assembly are pure over resolved paths
and probed state. The effectful shell owns `EvalSymlinks`,
`statx` + `/proc/self/mountinfo` reads, marker checks, lock acquisition, directory/link creation,
and `info/exclude` updates. Sole writers: `yolo tiers init` atomically writes
`~/.local/share/yolo-jail/tiers-state.json` and `<root>/yolo-tiers/.yolo-tier`; `yolo tiers set` /
`unset` / `forget` write per-workspace tier rules; host launch and `yolo tiers move` / `adopt` /
`forget` (serialized by the per-workspace tier lock) mutate managed workspace links and
`yolo-tiers/<id>/`.

### 5.2 Each fresh launch

Under a per-workspace tier lock that serializes concurrent launches and tier commands, for each
rule, and for each managed link with no rule:

| What is at the part's path | Action |
| :--- | :--- |
| Nothing | Create `<tier dir>/shared/<rel>` (or `jail/<rel>`), lay the link (shared parts) and update the git exclude block |
| A managed link into the right tier | Nothing |
| A managed link into another of this workspace's tiers (the rule changed) | Mount both tiers. Report that the data is on `X`, the rule says `Y`, and name `yolo tiers move <rel> Y` |
| A real directory (data written before the rule, or a tool replaced the link) | Leave it. Report the drift and name the move command. The jail uses it where it is |
| A managed link into another workspace's directory | Do not mount it. Report it and name `yolo tiers adopt` ([§3.4](#34-the-workspace-id-and-moved-workspaces)) |
| Any other link | Leave it and do not manage it. Report it once as not managed |
| A managed link with no rule | Keep mounting its tier, since the data lives there. Report it and name `move` or `forget` |
| Jail-only part: no tier copy yet, and a filled `.yolo/home/venv-shadows/<rel>` | Keep binding the existing copy. Report the drift and name `move`. Once the tier copy exists it is the bind source, and a leftover shadow copy is reported |

Creation is idempotent, so a second launch that finds the work done does nothing. No step walks
a part's contents, so an idle HDD is not spun up just to be listed. Attach reruns nothing. It
uses the running jail's mounts and reports when the current rules differ from them.

### 5.3 A tier that is not there

| Condition | Behavior |
| :--- | :--- |
| A tier this workspace uses (a rule or a managed link) fails admission | **Refuse the launch** before creating anything. Name the tier, its root, the recorded vs. observed mount and the parts on it. Next steps: mount the disk and rerun; re-run `yolo tiers init <tier>` if the disk was intentionally replaced or reformatted; or, if the disk is gone for good, run `yolo tiers forget <tier>`, which removes this workspace's links and rules for that tier after asking. Tools then recreate those directories on the workspace tier |
| A tier this workspace does not use is missing | No effect, not even a warning |
| A tier fills up | Writes fail with the filesystem's error. Nothing spills to another disk |
| A disk is removed during a session | Open files fail. Nothing is detected or recovered. Restore the disk and relaunch |
| A tier's root changes in config | New launches use the new root after `init`. Old data stays where it was, and its links now point outside every configured tier, so they are reported as not managed. Moving that data is a manual copy |

Refusing is what [DP-D15](../reference/declaration-parity.md#ruled-divergences)
asks for: *"a fatal error … rather than having it be surprisingly not there"*. A dangling link would
not fill the SSD: writes through one fail and `mkdir -p` reports that the path exists
([A1](#appendix-a-what-was-measured-in-this-jail)). The agent would instead meet missing
directories mid-task. No `YOLO_ALLOW_*` hatch exists: a hatch is for a broken configuration,
and `forget` is the [next step](../reference/happy-path-principle.md) for a disk that is gone.

### 5.4 Moving a part

`yolo tiers move <rel> <tier|workspace>` is the one way bytes move between tiers. It also handles
first-time migration of an existing `target/`. It runs on the host only:

1. Refuse while any container of this workspace is running. When the runtime cannot be asked,
   refuse as well, since "no container" and "could not tell" look the same.
2. Take the per-workspace tier lock, then admit the source and destination tiers.
3. Act only on a part whose current link target lies, once resolved, inside this workspace's
   directory on a configured tier, or on a real directory at the part's path. Never follow a
   link the jail could have rewritten to anywhere else. This is the
   [confined-tree](../reference/agent-briefings.md#ws-p5) discipline: the walk does not follow
   links, and links inside the data are copied as links.
4. Copy into a staging directory on the destination filesystem. When source and destination share
   a filesystem, rename instead of copying. Verify that file count and total bytes match.
5. Swap, which changes only what the path resolves to. For a jail-only part the swap is the
   bind source the next launch picks ([§5.2](#52-each-fresh-launch)). Otherwise: replace the link atomically for a tier
   destination, or unlink and then rename for the workspace tier. Until the swap the path
   resolves to the complete old copy; after it, to the complete new one.
6. Delete the old copy. A copy that cannot be deleted, for example files host root owns on
   rootful Podman, is left and reported with the command to remove it.

An interrupted move leaves a staging directory or an old copy, and never two authoritative
copies. `yolo tiers status` lists any leftovers with the command to delete them. `move` prints the
size it is about to copy and asks before copying more than 1 GiB. `--yes` skips the question.

### 5.5 Inventory, reclamation and reporting

- **Fresh launch:** one disclosure line per tier in use, naming the host directory, the jail path
  and the mount identity that was verified. Every launch also reports drift ([§5.2](#52-each-fresh-launch)).
- **Briefing:** the storage section lists each tiered part and its tier, says that a shared part
  is a link whose real path looks like a host path, and that deleting the link (`rm -rf target`,
  as opposed to `rm -rf target/*`) detaches the part until the next launch.
- **`yolo stores`:** per tier, the root, filesystem, and free and total bytes from `statfs`, plus
  this workspace's directories. Sizes are on demand within the existing time budget
  ([`durable/report.go`](../../internal/durable/report.go)). Other workspaces' directories are
  listed by their `.owner` file, and one whose workspace no longer exists is marked orphaned.
- **Reclamation:** `yolo prune` and every reaper ignore `yolo-tiers/`. Yolo deletes tier contents
  only in step 6 of `move`, and only the old copy. Deleting an orphaned directory is the owner's
  job with `rm`.
- **Backups:** a host backup that does not follow links skips tier data. `status` says so once.

### 5.6 Other launch kinds

| Launch | Behavior |
| :--- | :--- |
| Read-only workspace | Tier mounts stay writable, since they are separate grants. Links cannot be created, so a missing link is reported and not made |
| Nested jail | No tiers. The host's tier config is not in the jail, and a nested workspace gets no tier mounts |
| `yolo host` | Applies rules and links, which are host state, and mounts nothing |
| Attach | No apply step ([§5.2](#52-each-fresh-launch)) |

## 6. Alternatives

| Alternative | Verdict |
| :--- | :--- |
| A bind per part inside the jail, and no host link | The host sees an empty mountpoint directory instead of the data, which fails P1 for every shared part. **Kept only for jail-only parts**, which the host never reads |
| Host bind mounts or `/etc/fstab` entries | Need root on Linux and a third-party filesystem on macOS. **Rejected as yolo's mechanism.** An owner who makes them gets ordinary directories, which yolo treats as the workspace tier |
| A union filesystem across tiers (mergerfs, overlayfs) | Places files by policy rather than by directory, and needs FUSE or root. **Complementary, outside yolo** |
| Relative links | Resolve differently at `/workspace` and at the host path. **Rejected** |
| Links to a fixed jail path such as `/tiers/hdd` | The host cannot have that path without root. **Rejected** |
| Tool-specific redirects (`CARGO_TARGET_DIR`, `npm --prefix`) | Per tool, with no general answer for `node_modules` or `data`. **Complementary**; the briefing may mention them |
| The 2026-10-08 single `/bulk` directory | Became a special case: a rule placing `.yolo/durable/bulk` on `hdd`. **Superseded** ([OQ-BS1](#decision-ledger)) |
| Glob rules (`**/node_modules`) | A glob names directories that do not exist yet, and the link has to exist before the tool writes. With no watcher, nothing makes it in time. **Deferred**: literal paths only ([BS-D4](#decision-ledger)) |
| Moving data automatically at launch | A launch would copy gigabytes unasked, with open handles on the host. **Rejected** (P2) |

## 7. Risks

| Risk | Mitigation or remaining cost |
| :--- | :--- |
| A tool deletes the link by name and recreates the directory on the workspace tier (`rm -rf target` measured; Rust's `remove_dir_all` documents the same behavior) | Each launch reports the drift and names `move`, and the briefing warns. Data written in the meantime sits on the workspace tier |
| Code that finds the project root by walking up from a file's real path finds nothing (measured with Node, [A4](#appendix-a-what-was-measured-in-this-jail)) | Applies to shared parts only; jail-only parts are real directories in the jail. If a tool breaks, set that part back to `workspace` |
| Python's `venv` refuses to create into a linked `.venv` (measured, 3.14.7; `uv venv` writes through the link) | Jail-only `.venv` is a real directory in the jail and has no host link ([BS-D18](#BS-D18)), so neither side hits this |
| The jail rewrites a link to reach host files | Mounts come from trusted roots and the id only. `move` acts only on links into this workspace's tier directories ([BS-D5](#decision-ledger)) |
| A launch now fails when a disk does | That is the purpose (P3), and `forget` handles a disk that is gone for good |
| Files root owns on a rootful Podman tier | Same as every rootful bind ([context-mounts](../reference/context-mounts.md#ownership)); `move` reports what it could not delete |
| A filesystem without links, permission bits or 4 GiB files (exFAT, NTFS, FAT32) | The `init` probe records it, jail-only parts are refused there, and the briefing names the limit |
| A nested jail cannot verify rootless ownership | Real rootless-host verification before landing ([AGENTS.md carve-outs](../../AGENTS.md#testing--workflow)) |

## 8. Delivery, backends and success

### 8.1 Backends

| Setup | Delivery ([BS-D17](#BS-D17)) |
| :--- | :--- |
| Linux `podman-self`, rootless and rootful | Supported in the first delivery: links, mirror mounts, jail-only binds. Rootful tier files carry the same host-root ownership as every rootful bind ([§5.4](#54-moving-a-part), [§7](#7-risks)) |
| `yolo host` | Supported in the first delivery: applies rules and links, mounts nothing ([§5.6](#56-other-launch-kinds)) |
| `seatbelt-self`, `seatbelt-yolo-account` (`internal/macosuser`) | Second delivery. One copy on each side, so every part is a shared link, granted by Seatbelt rules the way [`ctxlinks.go`](../../internal/macosuser/ctxlinks.go) grants relocation targets, with a write probe under the session profile ([CR-D2](../reference/cache-relocation.md#CR-D2)). UNMEASURED |
| `apple-container-self`, macOS Podman Machine | Refused while any tier rule applies, naming the active setup and `yolo tiers status`. Their jail-only copies belong on [VM-local volumes](vm-local-volumes.md), and a shared part would be one more virtiofs share per tier |

Yolo checks no version of Podman, crun or git. When a tool's behavior breaks, the fix goes in at
that point (owner ruling 2026-10-09, [BS-D12](#decision-ledger)).

### 8.2 What done looks like

- With no `storage_tiers`, launches, paths and briefings are unchanged.
- With `target → hdd`, a build in the jail writes to the HDD, and the owner's host shell sees the
  same files at `~/code/proj/target`.
- `node_modules → ssd` puts the jail's copy on the SSD as a real directory in the jail, and
  `npm install` works there.
- With the HDD unplugged and its mountpoint empty, the launch refuses, names the disk, and creates
  nothing on the disk underneath.
- `yolo tiers move target workspace` brings the data back, and an interrupted move leaves the
  complete old copy authoritative.
- Two workspaces on one tier cannot see each other's directories. Rewriting a link in the jail
  changes no mount on the next launch.
- `git status` stays clean with a linked part whose `.gitignore` entry ends in a slash.
- `yolo prune` leaves every tier directory alone.

### 8.3 Alignment with shared tool store relocation

- **Disk-presence verification aligns:** [BS-D16](#BS-D16) and
  [STR-D2](../reference/shared-tool-store-relocation.md#STR-D2) both verify `/proc/self/mountinfo`
  (`statx` mount ID → `(mount_point, fs_type)`) plus a marker file, and `cache_relocations`'
  parent-exists check should adopt the same primitive.
- **First-delivery setup scope differs deliberately:** [BS-D17](#BS-D17) ships both rootless and
  rootful Linux `podman-self` (plus `yolo host`) because rootful workspace binds already produce
  root-owned build artifacts and [§5.4](#54-moving-a-part)/[§7](#7-risks) handle them, whereas
  [STR-D4](../reference/shared-tool-store-relocation.md#STR-D4) restricts the shared `mise_store` to rootless
  Linux `podman-self` until rootful ownership policy for a shared tool store is settled. Both are
  designer decisions that the owner may overturn.

### 8.4 Companion-plan hand-off

Promoting [the companion plan sketch](storage-tiers-plan.md) from `stage: SKETCH` to an
executable build plan requires YAML frontmatter carrying `status: accepted`, `stage: DECIDED`,
`planning-actions: none`, and `depends-on` listing `storage-tiers.md`, plus a `## Tasks` section
whose headings use `### Task <local_id>: <Title>` with:

- `- **After:**` (`none` or comma-separated task IDs),
- `- **Seat:**` (for example `build`),
- `- **Waits on questions:** none` — literally `none` with no trailing prose, because every
  question in this design is settled ([BS-D15](#BS-D15)–[BS-D18](#BS-D18)) and any non-`none`
  text must carry a backticked `` `<doc>#<id>` `` question reference; keep scope boundaries such
  as macOS Seatbelt being a second delivery in task prose or a criterion instead, and
- `- **Criteria:**` followed by 1 to 8 indented bullets labeled `- **c1:** <text>`,
  `- **c2:** <text>`, … (never unlabeled bullets).

Verify the promoted plan passes `tillr-item sync --check-plan docs/design/storage-tiers-plan.md`
with zero findings before committing.

## 9. Open questions

None. Every filed question is settled in the [Decision Ledger](#decision-ledger)
([OQ-BS2](#OQ-BS2)/[BS-D15](#BS-D15) through [OQ-BS5](#OQ-BS5)/[BS-D18](#BS-D18) are designer
decisions from 2026-12-02 that the owner may overturn).

## Decision Ledger

`BS-D` rows are implementation decisions made here: one-answer mechanism choices inside a design the
owner asked for, taken as the maintainer delegated such choices on 2026-10-04 (see
[OQ-PD27](../reference/program-delivery/rulings.md#decision-ledger)). Each can be reversed.

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| OQ-BS1 | *The owner, 2026-10-09:* *"I want to be able to easily split different parts of a single workspace across these three different tiers in some seamless way."* Answers the single-destination question with N named tiers and per-part placement, against the earlier leaning toward one `bulk_storage` key. The single directory becomes one rule | 2026-10-09 | [§1](#1-goal-terms-and-boundaries), [§4](#4-declaring-tiers-and-parts) | — |
| BS-D1 | Shared parts are host links with absolute targets plus a mirror-path mount of the tier directory | 2026-10-09 | [§3.1](#31-shared-parts) | — |
| BS-D2 | Jail-only parts move the per-side bind source and keep `/workspace/<rel>` as the destination | 2026-10-09 | [§3.2](#32-jail-only-parts) | — |
| BS-D3 | A tier directory mirrors the part's relative path and basename | 2026-10-09 | [§3.1](#31-shared-parts) | — |
| BS-D4 | Rules name literal workspace-relative directories; globs are deferred | 2026-10-09 | [§6](#6-alternatives) | — |
| BS-D5 | Mount sources come from trusted roots and the workspace id only, never from a link target; other workspaces' directories are adopted, never mounted | 2026-10-09 | [§3.3](#33-what-the-jail-is-given), [§3.4](#34-the-workspace-id-and-moved-workspaces) | — |
| BS-D6 | A managed `info/exclude` block lists linked parts without a trailing slash; tracked paths cannot be parts | 2026-10-09 | [§4.4](#44-git) | — |
| BS-D7 | A launch never moves data. It reports drift and names `yolo tiers move`, a host-only command that refuses while the workspace's jail runs | 2026-10-09 | [§5.2](#52-each-fresh-launch), [§5.4](#54-moving-a-part) | — |
| BS-D8 | A tier the workspace uses that fails admission refuses the launch; `forget` is the next step for a lost disk, and no hatch exists | 2026-10-09 | [§5.3](#53-a-tier-that-is-not-there) | — |
| BS-D9 | `.`, `.git`, `.yolo` and `.yolo/home` cannot be parts; `.yolo/durable/<sub>` can | 2026-10-09 | [§4.2](#42-what-may-be-a-part) | — |
| BS-D10 | `init` probes links, permission bits and `noexec`; a jail-only part's rule onto a tier lacking any of them is refused | 2026-10-09 | [§5.1](#51-admitting-a-tier) | — |
| BS-D11 | Roots come from user config and rules from the per-workspace file; a committed project file cannot place parts, since tier names are machine-local | 2026-10-09 | [§4.1](#41-configuration) | — |
| BS-D12 | *The owner, 2026-10-09:* no gating on "tested" versions of external tools; fix when one breaks | 2026-10-09 | [§8.1](#81-backends) | — |
| BS-D13 | A nested jail gets no tiers; `yolo host` applies links and mounts nothing | 2026-10-09 | [§5.6](#56-other-launch-kinds) | — |
| BS-D14 | Reapers and `prune` never touch `yolo-tiers/`; `stores` lists tiers and orphaned directories | 2026-10-09 | [§5.5](#55-inventory-reclamation-and-reporting) | — |
| <a id="BS-D15"></a><a id="OQ-BS2"></a>**BS-D15 ([OQ-BS2](#OQ-BS2))** | *Designer decision (2026-12-02, reversible by the owner).* **Option A — user-scope default rules (`storage_tier_defaults` in `~/.config/yolo-jail/config.toml`) apply to every workspace**, with per-workspace rules (including `workspace`) overriding them. Makes new workspaces tiered on first launch without per-repo setup, matching the brief's goal of easy, seamless tiering. Rejected alternative: **B** (per-workspace rules only — requires `yolo tiers set` in every project before anything uses a tier). | 2026-12-02 | [§4.1](#41-configuration) | — |
| <a id="BS-D16"></a><a id="OQ-BS3"></a>**BS-D16 ([OQ-BS3](#OQ-BS3))** | *Designer decision (2026-12-02, reversible by the owner).* **Option A — prove disk presence via `/proc/self/mountinfo` (`statx` mount ID → `(mount_point, fs_type)`) recorded at `yolo tiers init` in `~/.local/share/yolo-jail/tiers-state.json` plus a regular `<root>/yolo-tiers/.yolo-tier` marker (`O_NOFOLLOW`)**, aligning with [`STR-D2`](../reference/shared-tool-store-relocation.md#STR-D2). Works unprivileged across btrfs, ext4, XFS, ZFS, mergerfs, NFS and SMB with no owner-typed UUID. Rejected alternatives: **B** (owner-typed filesystem UUID — unavailable on ZFS, mergerfs and network shares, and fails `FS_IOC_GETFSUUID` on btrfs); **C** (root-exists only — silently fills the underlying disk when a mount is absent). | 2026-12-02 | [§5.1](#51-admitting-a-tier), [§8.3](#83-alignment-with-shared-tool-store-relocation) | — |
| <a id="BS-D17"></a><a id="OQ-BS4"></a>**BS-D17 ([OQ-BS4](#OQ-BS4))** | *Designer decision (2026-12-02, reversible by the owner).* **Option A — first delivery supports Linux `podman-self` (both rootless and rootful) plus `yolo host`** (links only, no mounts); `seatbelt-self` and `seatbelt-yolo-account` follow in a second delivery; `apple-container-self` and macOS Podman Machine refuse while any tier rule applies. Deliberately broader than [`STR-D4`](../reference/shared-tool-store-relocation.md#STR-D4) (rootless-only for shared `mise_store`) because rootful workspace binds already produce root-owned build artifacts and [§5.4](#54-moving-a-part)/[§7](#7-risks) handle them. Rejected alternatives: **A′** (rootless Linux Podman only — unnecessarily blocks rootful Linux setups where the mechanism is already measured); **B** (all backends at once — blocks Linux delivery on unmeasured macOS work). | 2026-12-02 | [§8.1](#81-backends), [§8.3](#83-alignment-with-shared-tool-store-relocation) | — |
| <a id="BS-D18"></a><a id="OQ-BS5"></a>**BS-D18 ([OQ-BS5](#OQ-BS5))** | *Designer decision (2026-12-02, reversible by the owner).* **Option A — a rule on a jail-only part (`node_modules`, `.venv`, `per_side_paths`) moves only the jail's per-side bind source**, keeping `/workspace/<rel>` a real directory inside the jail and leaving any host-side copy on the workspace tier. Avoids symlink hazards (including Python `venv` refusing linked `.venv`) inside the jail. Rejected alternative: **B** (move both copies via host link + mirror-path shadow — exposes both sides to symlink breakage). | 2026-12-02 | [§3.2](#32-jail-only-parts), [§7](#7-risks) | — |

## Appendix A: what was measured in this jail

2026-10-09, in this jail: Podman 5.8.7 with crun, rootful (`--userns=host`, as every nested
Podman here is), on btrfs. The tiers were directories on that one filesystem, which tests the
mechanism and says nothing about speed. The container used `--read-only` and a directory root
filesystem binding `/nix/store` and `/bin`.

| # | Probe | Result |
| :--- | :--- | :--- |
| A1 | Workspace bound at `/workspace` holding `target → /tmp/st/tierA/yolo-tiers/ws1/target`; tier directory bound at its own path | A write to `/workspace/target/out.bin` landed in the tier directory on the host, and `readlink -f` gave the host path. With the tier left unmounted, `ls` gave *No such file or directory*, `mkdir -p` gave *File exists*, and a write failed. Nothing was created elsewhere |
| A2 | Per-side bind at `/workspace/node_modules` where the host path is a link | crun refused the container: *openat2 `workspace/node_modules`: No such file or directory* |
| A2b | The same bind aimed at the link's resolved mirror path | Worked: the jail saw and wrote its own copy, and the host copy was unchanged |
| A3 | Git with linked `target` and `node_modules` | `.gitignore` with `target/` and `/node_modules/` listed both as untracked (`??`). Without the slash both were ignored (`!!`). `git clean -fdx` removed the links and kept the tier file |
| A4 | Node 24.19.0: `node_modules` linked to a tier directory, with package `a` requiring sibling `b` | Resolution failed when the tier directory was named `nm2`, and worked once it was named `node_modules`. Walking up from `a`'s `__dirname` to the project's `package.json` found nothing. `--preserve-symlinks` found it |
| A5 | Bind destination `/mnt/hdd/yolo-tiers/ws1` absent from the read-only root filesystem | crun created the path and the mount worked |
| A6 | Deleting a linked part | `rm -rf target/` emptied the tier and kept the link. `rm -rf target` removed the link and kept the tier data. `shutil.rmtree` refused the link |
| A7 | Python 3.14.7 `python -m venv .venv` with `.venv` linked | *Unable to create directory*. `uv venv .venv` (0.12.19) created the environment through the link |

Not measured: rootless Podman ownership, a real second disk, cargo (not installed here), and every
macOS backend.

## Appendix B: which identity a non-root launcher can read on Linux

Carried from the 2026-10-08 revision. Measured on the maintainer's host (btrfs on LUKS, Linux 7.2).

| Source | What it gives | Measured |
| :--- | :--- | :--- |
| `FS_IOC_GETFSUUID` ioctl on an open directory | The filesystem UUID, with no privilege, where the filesystem publishes one | **Fails on btrfs** (`ENOTTY`); succeeded on tmpfs. ext4 and XFS publish one; not measured |
| `stat` device number | A number only | On btrfs it names the subvolume (`0:59`), not the filesystem mountinfo lists (`0:28`) |
| `/proc/self/mountinfo` | Mount point, filesystem type, source and options for every mount | Readable, and statx's mount id matches its first field |
| `/dev/disk/by-uuid` | UUID-to-device links kept by udev | Not visible in a jail; normally world-readable |
| `/sys/fs/btrfs/<uuid>/` | One directory per mounted btrfs, named by its UUID | Readable |

A UUID takes several steps to find and does not exist for ZFS datasets, mergerfs pools, NFS or
SMB, which are common ways to run a large HDD pool. The mountinfo step alone finds which mount
contains a root, and that is what [BS-D16](#BS-D16) records. A systemd automount
shows as `autofs` until first access, so the check opens the root first.
