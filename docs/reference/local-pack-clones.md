---
title: "Every launch checks the latest, and a pack's own clone can be the copy that runs"
status: accepted
stage: CURRENT
verified: 2026-12-03
verified_commit: d6e0b8df6
covers:
  - internal/packsrc/refresh.go
  - internal/packsrc/localcopy.go
  - internal/packsrc/workingtree.go
  - internal/packsrc/patchcheck.go
  - internal/packsrc/patchbranchcopy.go
  - internal/packsrc/skillpayload.go
  - internal/packsrc/npm.go
  - internal/config/readablepackslocalkey.go
  - internal/config/packresolve.go
  - internal/config/localclones.go
  - internal/cli/run/packrefresh.go
  - internal/cli/patchedadvance.go
  - internal/cli/pack.go
  - internal/cli/check/packlocal.go
  - internal/skillimports/resolver.go
  - internal/gitbroker/importfetch.go
tags: [packs, git, refresh, patched-forks, local-clones]
summary: "How every fresh launch probes branch-following git packs, patched-fork upstreams, and workspace skill imports in parallel under a 5-second deadline, fetching only what moved, and how a git pack's optional local key runs the user's own clone committed branch tip by default (or working tree with dirty = true) when it is at least as new as origin."
---

# Every launch checks the latest, and a pack's own clone can be the copy that runs

**Status:** Verified 2026-12-03 against `d6e0b8df6`. The macOS witnesses are **unverified**: see
[Unverified on macOS](#unverified-on-macos).

Every fresh launch probes each branch-following git pack and each patched fork's upstream with one
`git ls-remote` in parallel under a 5-second deadline, and fetches only what moved. There is no
hourly refresh throttle: Principle P4 of [patched forks](patched-forks.md#1-principles) ("a
steady-state launch runs no git") and the "at most hourly" clause of
The same launch check lets a git pack's optional `local` key run the user's own clone — its
committed branch tip (`refs/heads/<ref>`) by default, or its dirty working tree when `dirty = true`
is set — on a machine that has one, and origin's copy on a machine that does not.

**Branch-following pack** — a git pack whose `ref` is a branch name, so its ref rule fetches it
when it moves ([`OQ-PF1`](pack-system.md#oq-pf1)); not a tag, a full commit, or an omitted `ref`.
**Mirror** — yolo's own bare clone of a remote, one per repository, in the pack store; never the
user's clone. **Probe** — one `git ls-remote` of the refs a check follows, compared with the same
refs in the mirror; moved means a name differs or is new, with no objects downloaded and nothing
written. **Held copy** — the commit a mirror already has for the ref (or, for a `local` pack, the
clone's working tree), which runs when a check cannot finish. **Clone** — a git repository the user
keeps on this machine, named by `local` or by `local_clones`, never written by yolo
([PF-D102](patched-forks.md#PF-D102)). **Working-tree copy** — the bytes of a clone's checked-out
files as they are on disk now: committed, edited, and untracked-but-not-ignored, with no `.git`.

**Reads with:** [`patched-forks.md`](patched-forks.md) (the local-checkout and local-clone-map
rules this reuses, and the throttle it retires), [`pack-system.md`](pack-system.md) (the git pack
store, ref rule, and lockfile), [`bounded-pack-and-snapshot-gc/pack-and-skill-stores.md`](bounded-pack-and-snapshot-gc/pack-and-skill-stores.md#pack-commit-trees-packstrees)
(bounded keep-N and age GC of regenerable `packs/trees/` checkouts; `packs/mirrors/` and user
clones are untouched), [`happy-path-principle.md`](happy-path-principle.md) (every stop
names the next step), [`report-tiers.md`](report-tiers.md) (why `local` provenance lines are
always printed).

| Part | Lives in |
| :--- | :--- |
| Parallel pack-check phase, probe, `PackCheckDeadline`, `LaunchFetchTimeout` | `internal/packsrc/refresh.go` |
| Pure copy rule (`decideLocalCopy`), clone inspection (`InspectLocalClone`), launch records | `internal/packsrc/localcopy.go` |
| Working-tree file set and staging | `internal/packsrc/workingtree.go` |
| Patched-fork every-launch probe (git and npm) | `internal/packsrc/patchcheck.go`, `internal/packsrc/npm.go` |
| Shared copy/divergence/stale-tip rules (`pickCopy`, `aheadBehind`) | `internal/packsrc/patchbranchcopy.go` |
| Pack skill payload probe | `internal/packsrc/skillpayload.go` |
| `local` key validation and `PackEntry.Local` | `internal/config/readablepackslocalkey.go`, `internal/config/packs.go` |
| Launch record reader in `ResolvePack`, local-clone registration | `internal/config/packresolve.go`, `internal/config/localclones.go` |
| Launch-side pack refresh, disclosure lines, fork-build check slot | `internal/cli/run/packrefresh.go`, `internal/cli/patchedadvance.go` |
| `pack status`, `pack update`, `yolo check` clone findings | `internal/cli/pack.go`, `internal/cli/check/packlocal.go` |
| Workspace `skill_imports` probe (`UnchangedIf`) | `internal/skillimports/resolver.go`, `internal/gitbroker/importfetch.go` |

---

## Non-goals

- **No offline guarantee is lost, and none is added.** A failed or timed-out check runs the copy
  already held and never refuses a launch ([Deadline, failure, and what runs](#deadline-failure-and-what-runs)).
- **Pins do not float.** A full commit, a tag, and a pack with no `ref` (pinned to a commit in the
  lockfile) never move except by `yolo pack update`; the ref rule is unchanged
  ([`OQ-PF1`](pack-system.md#oq-pf1)).
- **Not a second pack kind or "development mode".** `local` is one optional key on an entry that is
  otherwise a normal git pack.
- **Out of scope here:** the in-jail agent launchers' update cadence
  ([`launcher-update-per-jail-start.md`](launcher-update-per-jail-start.md)) and the
  background retry delays, which are failure backoff rather than freshness throttles
  ([Sibling refreshes and what does not change](#sibling-refreshes-and-what-does-not-change)).

## The launch check

### What runs at every fresh launch

The trigger is a **fresh launch**: a launch that boots a new jail, `yolo host`, `yolo host apply`,
and an explicit `yolo pack update`. An attach never checks and never re-stages; a `--dry-run` and
anything inside a jail never check (`internal/cli/run/packrefresh.go`).

For every branch-following pack and every patched fork's upstream, in parallel:

1. **Probe** the followed refs with `git ls-remote -- <url> <ref>` (a branch pack: its branch; a
   patched fork: its branch, plus `refs/tags/*` when it follows tags).
2. **Unmoved:** nothing more. The held copy answers and no fetch, checkout, or lockfile write
   happens.
3. **Moved:** the mirror's existing fetch (`fetchStep` in always mode, which runs fsck on receipt
   and puts moved tags back), then the existing materialize or check.

A tag re-pointed upstream is not "moved" for a patched fork, which never follows a re-pointed tag
([PF-D4](patched-forks.md#PF-D4)); only a new name or a changed branch tip is. An explicit act
(`yolo pack update`, `yolo pack install`) skips the probe and fetches directly.

### Parallelism and the deadline

- **Grouped by mirror, concurrent across mirrors.** Packs on one repository share one mirror lock
  and one probe (`refreshGrouped`); different repositories run concurrently with no concurrency cap.
- **One overall deadline per phase: 5 seconds** (`packsrc.PackCheckDeadline`; tests inject the
  context). It covers the lock wait, the probe, and the fetch of a moved branch, applied through
  the store's context, which `flockPathContext` honors.
- **Two phases, so at most two deadlines.** The pack refresh runs before packs are resolved; the
  patched forks' upstream checks run later, in the fork-build slot, because forks are known only
  once packs are loaded (`internal/cli/patchedadvance.go`). A fork's replay and build keep their
  own budgets ([applying the series](patched-forks.md#5-applying-the-series),
  [the build and the launch](patched-forks.md#7-the-build-and-the-launch)); only the probe and the
  fetch are under this deadline.
- **A pack with no held copy is exempt.** Nothing can stand in for it, so its first fetch keeps
  `packsrc.LaunchFetchTimeout` (60 seconds), and a failure there is a resolution error.

### Deadline, failure, and what runs

A check that times out, cannot reach the remote, or finds the mirror locked past the deadline
**runs the held copy and never refuses the launch**. It warns once per pack, naming the next step:

```text
Warning: pack tillr: could not check origin main (ls-remote timed out after 5s) — running the held 4cd0bc6b. Nothing to do until the network is back; `yolo pack update` checks on demand.
```

A killed fetch leaves the mirror valid (git updates refs atomically), and the next launch probes
again.

### Which lines a launch prints

A pack that moved prints the `Updated pack` line. An unmoved pack prints nothing. A failed check
prints the warning above. A `local` pack always prints its provenance line
([Lines and next steps](#lines-and-next-steps)), because its bytes may be uncommitted work, which
is a disclosure ([`OQ-RO3`](report-tiers.md#why-its-this-way)).

## Patched-fork upstream checks

The patched fork's upstream check follows the same rule: **every fresh launch probes, and only a
moved upstream fetches.**

| Piece | Behavior |
| :--- | :--- |
| Throttle | None. A fresh launch always runs the probe; `Settled` (a tag or commit that never moves) still skips it |
| The stamp (`CheckedAt`) | **Last attempt only**, written before the probe for display and for a check killed mid-way; it throttles nothing |
| Retry after a failed fetch | Ordinary path: every launch retries; `RetryFailedFetch` is removed ([PF-D88](patched-forks.md#PF-D88)'s concern is subsumed) |
| A patch branch in a checkout | Resolved on the ordinary path; no in-throttle refresh |
| Replay and build | Only on a new candidate; an unmoved upstream with unchanged inputs reuses the recorded verdict |
| `git version` and a recorded conflict | Read every launch ([PF-D41](patched-forks.md#PF-D41) retired); a recorded conflict still holds for the same inputs and candidate |
| npm patched source | Checked at every fresh launch by one registry metadata read under `PackCheckDeadline`; a settled exact version is never read again |

The record's `Read` inputs (an edit to what the check reads still invalidates the answer), the rule
that inputs are written only with the answer found ([PF-D28](patched-forks.md#PF-D28)), the record
lock, and the `FreshAfter` rule all stay. Two launches at once serialize on the record lock; the
second probes again or reuses a qualifying fresh check.

**Offline cost.** DNS or route failure returns immediately. A black-holed network pays the 5-second
deadline at each phase in place of one fetch timeout an hour.

## The `local` key and the copy rule

### The key

```toml
packs = [
  { git = "https://github.com/owner/tillr", ref = "main", local = "~/src/tillr" },
  { git = "https://github.com/owner/wip", ref = "main", local = "~/src/wip", dirty = true },
]
```

`local` says only "my clone of this repository may be at this path". By default (`dirty` omitted or
`false`), only the clone's committed branch tip (`refs/heads/<ref>`) is staged, ignoring
uncommitted edits and untracked files. Setting `dirty = true` opts in to staging the clone's
working tree as it sits on disk. It tags nothing for refresh: every branch pack is checked at every
launch ([The launch check](#the-launch-check)).

| Rule | Behavior |
| :--- | :--- |
| Scope | `packs` is read from user config only, so `local` and `dirty` are user scope by construction; a workspace cannot name a host path. Both are TOML-only and not valid in a `pack_sources` entry or a `{ pack = … }` entry |
| Value (`local`) | A string, `~` expanded with `paths.Home()` as `local_clones` does, absolute afterwards. Not absolute, not a string, or empty: refused, naming the entry and `yolo config set` |
| Value (`dirty`) | Optional boolean, defaulting to `false`. Non-boolean or set without `local` on the same entry: refused, naming the entry and `yolo config set`/`unset` |
| Needs | A `{ git = … }` entry with an explicit `ref`. No `ref`, a full commit, or `refs/tags/…`: refused ("`local` follows a branch: write `ref = \"main\"`") |
| A short name that is a tag upstream | Config cannot know without the network, so the launch says the clone is not used for a tag ([Lines and next steps](#lines-and-next-steps)) and the pack stays frozen |
| `bare`, `namespace` | Unchanged; they name the pack, not its source |
| `subdir` | The pack root is `<clone>/<subdir>`; the working-tree file set is limited to it and the no-symlink-in-path rule applies |
| `skills` | Refused: a skills import binds to a recorded commit pin, and a working tree has none. The refusal names dropping `skills` or using a `file://` source |

A `local` whose directory is missing is **not an error**: one config shared by two machines is the
use case, so an absent clone falls back to origin and says so. This differs from `local_clones`,
where a missing entry is fatal ([PF-D100](patched-forks.md#PF-D100)), because `local_clones` exists
only to register clones whereas `local` is conditional by design. A *malformed* value is fatal at
the same verbs as `local_clones`.

### When a clone is usable

The check reuses the patch-branch gates ([PF-D101](patched-forks.md#PF-D101),
[PF-D104](patched-forks.md#PF-D104)) through `chooseCloneFrom` over a one-element list. The clone
answers only when all four hold; otherwise **origin's copy runs and the line names the failed
condition and the fix**:

1. The path is a git clone (`git rev-parse --show-toplevel`).
2. One of its remotes names the pack's repository by identity (`git@github.com:o/r.git`, `ssh://`,
   `https://` are one repository). The address that remote fetches from (first `url`, after
   `insteadOf`) must too.
3. The clone holds the branch as that remote's tracking ref, `refs/remotes/<remote>/<ref>`.
4. **HEAD is on `refs/heads/<ref>`.** A working tree on another branch is not the pack's branch:
   the line says `clone is on branch X, not main — git -C <clone> switch main`.

### The copy rule

`decideLocalCopy` combines `pickCopy`'s relation between the clone's branch and origin's tip with
whether the working tree is **dirty** (any tracked change or untracked-not-ignored file, from
`git status` run with `GIT_OPTIONAL_LOCKS=0` and `core.fsmonitor=false`, so it writes nothing and
runs no repository hook) and whether `dirty = true` is set on the pack entry.

| Clone's branch vs origin's tip | Working tree / `dirty` | Runs | Line says |
| :--- | :--- | :--- | :--- |
| Equal | clean or dirty (`dirty = false`) | **committed branch tip** (`refs/heads/<ref>`) | `committed branch tip <ref>, equal to origin` (and notes uncommitted files `ignored (dirty = false; set dirty = true to include)`) |
| Equal | clean or dirty (`dirty = true`) | working tree | `working tree, dirty = true, equal to origin` (and notes uncommitted files `included (dirty = true)`) |
| Ahead | clean or dirty (`dirty = false`) | **committed branch tip** | `committed branch tip <ref>, N unpushed` (and notes uncommitted files `ignored (dirty = false; set dirty = true to include)`) |
| Ahead | clean or dirty (`dirty = true`) | working tree | `working tree, dirty = true, N unpushed` (and notes uncommitted files `included (dirty = true)`) |
| Behind | clean, or dirty with `dirty = false` | **origin's tip** (yolo's mirror) | `clone is N behind origin and clean` (or `<N> uncommitted file(s) ignored (dirty = false; set dirty = true to include)`) and `git -C <clone> pull` |
| Behind | dirty with `dirty = true` | working tree, warned | `working tree, dirty = true` (plus `<N> uncommitted file(s) included (dirty = true)`) and `behind origin by N and has uncommitted changes — git -C <clone> pull` |
| Diverged, the clone's tip was never origin's | any | clone (`committed branch tip` or `working tree, dirty = true`), warned | both counts and both directions ([LPC-D18](#LPC-D18)), plus `<N> uncommitted file(s) ignored (dirty = false; set dirty = true to include)` or `included (dirty = true)` when dirty: PF-D99's `push --force-with-lease` if you rebased, `git -C <clone> reset --hard <remote>/<ref>` if origin is the newer side |
| Diverged with **no shared history** (no merge base; [LPC-D18](#LPC-D18)) | any | clone (`committed branch tip` or `working tree, dirty = true`), warned | `shares no history with origin`, origin's history was replaced, a push would overwrite it; a fresh clone (`mv <clone> <clone>.old`, `git clone`) or `git -C <clone> fetch` then `reset --hard <remote>/<ref>` (`git pull` refuses unrelated histories); never the force-push |
| Diverged, the clone's tip **was once origin's** (origin was rewritten; [LPC-D17](#LPC-D17)) | clean, or dirty with `dirty = false` | **origin's tip**, warned | `clone is stale: its tip was once origin's tip and origin was rewritten` (plus `; <N> uncommitted file(s) ignored (dirty = false; set dirty = true to include)` when dirty), and `git -C <clone> reset --hard <remote>/<ref>` |
| Diverged, the clone's tip **was once origin's** ([LPC-D17](#LPC-D17)) | dirty with `dirty = true` | working tree, warned | `working tree, dirty = true`, `origin was rewritten`, `<N> uncommitted file(s) included (dirty = true)`, and `git -C <clone> stash`, `reset --hard <remote>/<ref>`, `stash pop` to move the changes onto origin; never the force-push |
| Fetch failed or timed out | any | clone (`committed branch tip` or `working tree, dirty = true`), warned | `not verified`, the age of the last fetch, and `yolo pack update` |
| Origin deleted the branch | any | clone (`committed branch tip` or `working tree, dirty = true`), warned | `not on origin`, PF-D99's push that restores it |
| Clone absent | n/a | origin's tip | `no local clone at <path>` |

By default (`dirty = false`), uncommitted edits never override origin or leak into builds: a behind
or rewritten-diverged clone runs origin even when dirty. With `dirty = true`, a dirty clone behind
origin or on a rewritten-diverged tip keeps its working tree because uncommitted edits are explicit
work in progress ([LPC-D19](#LPC-D19)).

**Origin's tip is always fetched from the address the pack names**, never from the clone's remote
spelling, so the origin copy is the bytes a machine with no clone gets, from one shared mirror. The
clone's remote only has to name the same repository.

### What is staged

- **Default (`dirty = false`):** only the committed git tree at `refs/heads/<ref>` (`git ls-tree`
  and `git cat-file --batch`, read-only with `GIT_OPTIONAL_LOCKS=0` and `core.fsmonitor=false`).
  Uncommitted edits and untracked files on disk are ignored.
- **Opt-in (`dirty = true`):** the working-tree file set is what git would add: tracked files plus
  untracked files that are not ignored, from `git ls-files`, with `.git` never included. A tracked
  file deleted on disk is absent. Ignored files (`.env`, `node_modules`, build output) never reach a
  jail; a new file the user created does.
- **Submodules** (gitlinks) are not staged, matching the origin copy (`--recurse-submodules=no`).
- **Content rules are the fetched pack's, not a `file://` pack's.** A `file://` pack follows
  symlinks; a `local` clone does not, so a link that leaves the pack refuses it, naming the file.
  The same pack stages the same way whether the clone or origin supplies it.
- **A missing or non-directory git root** (missing component, symlink, or file) in the staged copy
  is refused naming the copy (the clone's working tree or origin's commit) and the update
  ([LPC-D18](#LPC-D18)).
- **Trust is the fetched pack's.** The pack is not marked `Local`, so `MayRunHostHalf` stays false.
  A clone existing never grants a pack host execution; a user who wants that uses a `file://`
  source.
- **Digest and launchers.** The staged tree is a copy made for this launch, and the pack-tree
  digest hashes that copy with `.git` skipped, so an unchanged tree keeps the same digest and
  rebuilds nothing, while an edit changes the digest and triggers a rebuild.
- **Read once at staging.** The tree is read after the check; a concurrent edit between check and
  staging is picked up on the next launch.

### Where the decision lives

- **Per-pack launch record.** The launch-time check writes `checks/local-<slug>.json` under
  `paths.PacksDir()`, atomically (`SaveLocalCopyRecord`), holding the chosen copy, its commit, the
  relation, the freshness, and the line's inputs.
- **Single reader.** `config.ResolvePack` reads that record (`LoadLocalCopyRecord`), so every notch
  and verb agrees without passing a map ([PF-D102](patched-forks.md#PF-D102)). `PackEntry.Local`
  carries the expanded path with `json:"-"` so host paths never serialize into `YOLO_PACKS`.
- **Lockfile pins origin only.** The lockfile records a commit only when origin's copy is
  delivered; a working-tree copy leaves the pin where it was, and `yolo pack status` reads the
  launch record instead.
- **Local clone map registration.** A `local` path registers its clone in the local clone map for
  patch branches (`internal/config/localclones.go`), as any pack path does
  ([PF-D100](patched-forks.md#PF-D100)). `local_clones` is unchanged.
- **Staging fallback.** A working-tree copy that cannot be staged (the clone vanished, a refused
  link) falls back to origin's held copy with a warning; with none held, it refuses, naming the
  clone and the fix.
- **Declaration-mode snapshot lifetime ([LPC-D21](#LPC-D21), designer decision).** In STAGE mode
  (`ResolvePackSpec.Dest != ""`), `config.ResolvePack` copies the temporary `yolo-pack-workingtree-*`
  snapshot (including `loopholes/` and all committed files) into `Dest` before removing the temp
  dir. In plain DECLARATION mode (`Dest == ""`, `WorkingTreeDir == nil`), `config.ResolvePack`
  likewise removes its per-call `yolo-pack-workingtree-*` directory before returning so repeated
  declaration calls never leak snapshots into `packload.ProcessPackDir` or leave temporary
  directories behind (`ResolvePackForProcess` explicitly passes `packload.ProcessPackDir`, and
  scoped broker readers pass caller-owned temp dirs via `WorkingTreeDir`). To keep downstream
  declaration readers (`pack.LoopholeModules()`, `packload.ReadableLoopholeModules`,
  `config.SelectedPackLoopholeResolver`, `config.ReadableDeclarationsForPacks`,
  `config.SelectedAllowPackFacts`, `yolo config check`, and pre-stage `yolo -- pi`
  validation/broker authority) working identically to a pack-store checkout without reintroducing
  `ProcessPackDir` leaks, declaration-mode `config.ResolvePack` must detach the pack's readable
  declaration metadata (loophole module manifests, filtered/unfiltered pack metadata, sign-in
  bundles, and call-broker `{program:...}` identities) into memory before removing the temporary
  snapshot directory (build pending; designer decision, may be overturned by the owner).

## Lines and next steps

Each line ends with a step that works. One per `local` pack prints on every fresh launch:

```text
tillr  local ~/src/tillr (committed branch tip main, equal to origin; 41 files)
tillr  local ~/src/tillr (committed branch tip main, equal to origin, 2 uncommitted files (1 untracked) ignored (dirty = false; set dirty = true to include); 41 files)
tillr  local ~/src/tillr (working tree, dirty = true, 1 unpushed commit, 2 uncommitted files included (dirty = true); 41 files)
tillr  origin main 4cd0bc6b (no local clone at ~/src/tillr — git clone https://github.com/owner/tillr ~/src/tillr)
tillr  origin main 4cd0bc6b (clone is 3 behind origin and clean — git -C ~/src/tillr pull)
Warning: tillr  local ~/src/tillr (working tree, dirty = true, 2 uncommitted files included (dirty = true); 41 files) is behind origin by 3 and has uncommitted changes — git -C ~/src/tillr pull
Warning: tillr  local ~/src/tillr (committed branch tip main, not verified: fetch timed out, last fetched 3 hours ago; 41 files) — yolo pack update when online
Warning: tillr  origin main 4cd0bc6b (clone ~/src/tillr not used: its remote origin names github.com/o/other — fix the remote or the pack's git url)
```

**The file-count rule:** every working-tree line ends its parenthetical with `; N files`, the
pack's staged file set, whatever else it says; an origin line carries no count, because the clone's
files are not what runs. Uncommitted files appear as `N uncommitted file(s)`, with `(M untracked)`
after it when any are new, followed by `ignored (dirty = false; set dirty = true to include)` or
`included (dirty = true)`. Paths are written with `~` for the home directory (`packsrc.TildePath`),
in prose and in the commands the line names.

| Cause | Next step named |
| :--- | :--- |
| `local` not absolute, a tag or commit `ref`, `skills` with `local` | The `yolo config set` that fixes the entry |
| Directory exists, not a clone | `git clone <url> <path>`, or remove `local` |
| No remote names the repository | Fix the remote, or the `git` url |
| No tracking ref for the branch | `git -C <clone> fetch <remote>` (PF-D104's wording) |
| HEAD on another branch | `git -C <clone> switch <ref>` |
| Ref is a tag upstream | Name the branch the pack follows |

## The verbs

- **`yolo pack update`:** probes nothing and fetches origin for every pack; for a `local` pack
  prints the same line. It never pulls into, or writes to, the clone.
- **`yolo pack status`:** reads the launch record and the check record with no git. For each branch
  pack it reports the commit, the copy, the relation, and how long ago the last launch checked,
  noting that the next launch decides again.
- **`yolo check` and `yolo config check`:** read-only and network-free. They report every
  [usability condition](#when-a-clone-is-usable) computable from the clone alone (path, remote
  identity, tracking ref, HEAD) as a finding with its next step, running no probe and writing no
  record. Neither runs in a jail, where the paths are the host's.
- **Attach:** reads the running jail's tree and never re-stages; edits after boot show on the next
  launch.
- **Dry run, in-jail, nested jail:** no check.

## Sibling refreshes and what does not change

- **Workspace `skill_imports` follows the same rule** (`internal/skillimports/resolver.go`):
  `refreshDue` is true for every branch import at every fresh launch, under the same 5-second
  deadline (`packsrc.PackCheckDeadline`). Its transport is the git broker, so the launch check sets
  `ImportFetchRequest.UnchangedIf` to the recorded commit: after the same `DecideImportAccess`
  check as a fetch, `FetchImport` makes one ref listing and, when the selected ref still names that
  commit, returns `Unchanged` without a scratch repository or object fetch; a moved ref fetches as
  before. Failure or timeout serves the usable record with its warning ("the last usable commit is
  staged"), and a launch never queues behind another's refresh (`TryWithLock`). A pinned `rev` and
  a tag never refresh.
- **A pack's skill payload** (`internal/packsrc/skillpayload.go`) follows the same rule because it
  shares `fetchStep`. It probes against its recorded commit rather than the mirror's branch, so a
  fetch whose blob completion failed still retries. A complete but invalid candidate is refetched
  at every fresh launch while the remote tip differs from the record, while the record keeps
  serving the last good payload.
- **Background retry delays keep `BranchRefreshInterval`** (`internal/cli/backgroundadvance.go`,
  `internal/cli/preparationforks.go`): they are backoff after a failure, not freshness throttles.
- **`local_clones` and the clone map** are unchanged except that a `local` path registers a clone.
- **Per-ref success stamps** remain as the display of "last fetched"; no decision reads them.

## Backends

All of this runs host-side before `stagePacks`, so podman, macos-user, and Apple Container share
the same code path, and nested-jail tests verify the Linux path end to end.

## Unverified on macOS

These macOS claims have not been observed on a Mac and wait on the owner's Mac (tracked in
[the roadmap](../plans/roadmap.md#additional-source-packets-and-external-witnesses) and
[`R123`](../plans/milestone-reset-audit-2026-12-19.md#r123)):

- A `~` path and a `/var` to `/private/var` symlink compare equal in the identity match on darwin.
- In the `seatbelt-yolo-account` setup, the launching account can read the owner's clone path.

## Current values

Verified at `d6e0b8df6`.

| Value | Setting | Defined in |
| :--- | :--- | :--- |
| Launch pack-check phase deadline | 5 s | `packsrc.PackCheckDeadline` (`internal/packsrc/refresh.go`) |
| First-fetch (no held copy) timeout | 60 s | `packsrc.LaunchFetchTimeout` (`internal/packsrc/refresh.go`) |
| Failure-backoff retry interval | 3600 s | `packsrc.BranchRefreshInterval` (`internal/packsrc/refresh.go`) |
| Per-pack launch record path | `<PacksDir>/checks/local-<slug>.json` | `packsrc.SaveLocalCopyRecord` (`internal/packsrc/localcopy.go`) |
| Workspace `skill_imports` launch check | `ImportFetchRequest.UnchangedIf` under `PackCheckDeadline` | `internal/skillimports/resolver.go`, `internal/gitbroker/importfetch.go` |

## Why it's this way

Rulings and decisions from the design. The ids are cited from Go comments and sibling references.

| ID | Ruling / Decision | Date |
| :--- | :--- | :--- |
| <a id="LPC-D1"></a>LPC-D1 | **Owner ruling:** drop the hourly throttle for packs. *"I'm thinking we skip the hour. We drop the hourly throttle entirely. There doesn't seem to be a good reason for it."* *"We want the updates when the updates come out as long as the check is not expensive."* Principle P4 of [patched forks](patched-forks.md#1-principles) and the "at most hourly" ruling of [`OQ-PF1`](pack-system.md#oq-pf1) are retired. | 2026-11-23 |
| <a id="LPC-D2"></a>LPC-D2 | A fresh launch probes (`git ls-remote`) every branch pack and fetches only a moved branch; an explicit act fetches without probing. The patched-fork check probes tags too, so a new release tag on an unmoved branch fetches. | 2026-11-23 |
| <a id="LPC-D3"></a>LPC-D3 | Concurrent across mirrors, one 5 s deadline per phase covering lock wait, probe, and fetch; a pack with no held copy keeps the 60 s first fetch. | 2026-11-23 |
| <a id="LPC-D4"></a>LPC-D4 | Timeout or failure runs the held copy, never refuses, printing one warning per pack naming the next step. | 2026-11-23 |
| <a id="LPC-D5"></a>LPC-D5 | An unmoved pack prints nothing, a moved one prints the `Updated pack` line, and a `local` pack always prints its provenance line. | 2026-11-23 |
| <a id="LPC-D6"></a>LPC-D6 | The patched-fork upstream check (and npm patched source) is probed at every fresh launch; the stamp becomes last-attempt only; `RetryFailedFetch` and the in-throttle patch-branch refresh fold into the ordinary path; replay and build run only on a new candidate; [PF-D5](patched-forks.md#PF-D5)'s throttle, [PF-D41](patched-forks.md#PF-D41), and [PF-D88](patched-forks.md#PF-D88)'s retry are retired. | 2026-11-23 |
| <a id="LPC-D7"></a>LPC-D7 | `local` is a TOML-only key of a `{ git = … }` entry with an explicit branch `ref`; user scope by construction; absolute after `~`; refused with `pack =`, tag or commit `ref`, and `skills`. | 2026-11-23 |
| <a id="LPC-D8"></a>LPC-D8 | A missing or unusable clone falls back to origin and never refuses; only a malformed value is fatal. This differs from `local_clones` because `local` is conditional by design. | 2026-11-23 |
| <a id="LPC-D9"></a>LPC-D9 | The clone must match by repository identity ([PF-D101](patched-forks.md#PF-D101), [PF-D104](patched-forks.md#PF-D104)) through `chooseCloneFrom` over a one-element list, and HEAD must be on the pack's branch. | 2026-11-23 |
| <a id="LPC-D10"></a>LPC-D10 | The copy rule is `pickCopy`'s plus a dirty exception: a dirty clone behind origin runs its working tree and warns. | 2026-11-23 |
| <a id="LPC-D11"></a>LPC-D11 | Origin's tip is always fetched from the address the pack names. | 2026-11-23 |
| <a id="LPC-D12"></a>LPC-D12 | The working tree is `git ls-files` tracked plus untracked-not-ignored, no `.git`, no submodules, read once at staging. | 2026-11-23 |
| <a id="LPC-D13"></a>LPC-D13 | Fetched-pack content and trust rules apply to every copy: links that leave the pack refuse, the pack is not `Local`, no host half. | 2026-11-23 |
| <a id="LPC-D14"></a>LPC-D14 | A per-pack launch record is the one place the copy decision lives; `config.ResolvePack` reads it; the lockfile pins only origin's copy. | 2026-11-23 |
| <a id="LPC-D15"></a>LPC-D15 | A `local` path registers its clone in the local clone map. | 2026-11-23 |
| <a id="LPC-D16"></a>LPC-D16 | Owner's "drop the hourly throttle entirely" reaches workspace `skill_imports` and a pack's skill payload, both checked at every fresh launch under the same probe and deadline; the background retry delays are failure backoff and stay; the in-jail launchers are owned by [`launcher-update-per-jail-start.md`](launcher-update-per-jail-start.md). | 2026-11-23 |
| <a id="LPC-D17"></a>LPC-D17 | **Owner ruling** (*"yes, that all sounds right"*): a diverged clone whose tip was once origin's tip holds nothing unpushed (origin was rewritten elsewhere): clean runs origin's tip, dirty keeps the working tree (uncommitted edits are the user's); the advice is the reset onto origin, never a blind force-push. "Once origin's tip" is [PF-D99](patched-forks.md#PF-D99)'s one check (the clone's reflog of its tracking ref, or yolo's own record of fetched tips). | 2026-11-27 |
| <a id="LPC-D18"></a>LPC-D18 | **Owner ruling** (*"yes, fix the yolo bugs"*, then *"not sure we have to support the 'no shared history' situation, but we at least need a better error"*): a clone whose branch shares NO history with origin's tip (`git merge-base` finds none: origin's history was replaced) is **reported, not resolved**: the copy choice is unchanged (clone, warned) and the line says the clone shares no history with origin, that a push would overwrite origin, and the fix (a fresh clone, or `fetch` then `reset --hard <remote>/<ref>`; `git pull` refuses unrelated histories), never the force-push. A genuine divergence's line names both directions (force-with-lease push if you rebased, `reset --hard` if origin is newer). A git root the staged copy lacks is refused naming the copy (the clone's working tree or committed branch tip, or origin's commit), whether the component is missing or a symlink or file, and the update. Also [PF-D99](patched-forks.md#PF-D99)'s 2026-12-01 amendment. | 2026-12-01 |
| <a id="LPC-D19"></a>LPC-D19 | **Owner ruling** (supersedes [LPC-D10](#LPC-D10), [LPC-D12](#LPC-D12), and [LPC-D17](#LPC-D17) for the default mode): stop picking up dirty working-tree changes from local pack clones by default. When `dirty` is omitted or `false`, stage only the committed tree at `refs/heads/<ref>` (`git ls-tree` and `git cat-file --batch`, read-only), ignore uncommitted edits and untracked files, do not let uncommitted changes override origin on behind or rewritten-diverged clones, and state in the provenance line that the committed branch tip is running (and that any uncommitted edits are `ignored (dirty = false; set dirty = true to include)` per [LPC-D20](#LPC-D20)). Dirty working-tree staging and the dirty exceptions of LPC-D10/LPC-D12/LPC-D17 remain active only with explicit `dirty = true` on the entry, disclosed in the launch provenance line. | 2026-12-07 |
| <a id="LPC-D20"></a>LPC-D20 | Replace the former hypothetical phrasing on local-pack uncommitted-files provenance lines with explicit current-state phrasing: `<N> uncommitted file(s)[ (<M> untracked)] ignored (dirty = false; set dirty = true to include)` when `dirty = false`, and `<N> uncommitted file(s)[ (<M> untracked)] included (dirty = true)` when `dirty = true`, across `describe(...)`, `modeDesc` (diverged), `relBehind`, and `relRewritten`. | 2026-12-09 |
| <a id="LPC-D21"></a>LPC-D21 | **Designer decision (may be overturned by the owner; build pending):** Plain DECLARATION-mode `config.ResolvePack` (`Dest == ""`, `WorkingTreeDir == nil`) keeps its per-call `yolo-pack-workingtree-*` cleanup invariant (`packload.ProcessTreeLocation() == ""` and zero `yolo-pack-workingtree-*` leftovers; never re-routing snapshots into `packload.ProcessPackDir`), and before removing that temporary directory it detaches readable declaration metadata (loophole module directories and manifests, filtered/unfiltered pack metadata, sign-in bundles, and call-broker `{program:...}` identities) into memory on `*packload.Pack` so `pack.LoopholeModules()`, `packload.ReadableLoopholeModules`, `config.SelectedPackLoopholeResolver`, `config.ReadableDeclarationsForPacks`, `config.SelectedAllowPackFacts`, `yolo config check`, and pre-stage `yolo -- pi` validation/broker authority resolve local-clone loopholes identically to a pack-store checkout. Rejected alternative: routing declaration-mode committed-tip snapshots back into `packload.ProcessPackDir`, which violates `TestResolvePackDeclarationModeDoesNotLeakIntoProcessPackDir` and reintroduces process-tree snapshot leaks. | 2026-12-17 |
