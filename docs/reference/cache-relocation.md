---
title: "Cache relocation — let a cache subdir live on other storage"
status: accepted
stage: CURRENT
verified: 2026-12-08
verified_commit: 5d7ae3bc7
covers:
  - internal/cli/run/assemble.go
  - internal/cli/run/assemble_parts.go
  - internal/cli/run/hostcasalias.go
  - internal/cli/run/macosuserrelocations.go
  - internal/cli/run/run.go
  - internal/config/relocations.go
  - internal/config/validate.go
  - internal/entrypoint/darwinhomelayout.go
  - internal/macosuser/ctxlinks.go
  - internal/macosuser/runplan.go
  - internal/macosuser/seatbelt.go
  - internal/prune/cachepurge.go
  - internal/prune/prunecmd.go
  - internal/prune/report.go
  - internal/prune/storeoutputs.go
  - internal/storage/ensure.go
tags: [storage, cache, reference]
summary: "As-built reference for user-scope `cache_relocations`: nested read-write bind mounts on Podman, link + Seatbelt rules with two launch-time probes on `seatbelt-self`/`seatbelt-yolo-account`, Apple Container warn-and-skip, the user-scope host-side-only threat model, prune/purge/host-CAS accounting, recorded measurements, and the complete Decision Ledger (CR-D1..CR-D10)."
---

# Cache relocation — let a cache subdir live on other storage

**Status:** Verified 2026-12-08 against `5d7ae3bc7`. Graduated from `docs/plans/cache-relocation.md`.
**BUILT:** user-scope `cache_relocations` loader and validator (`internal/config/relocations.go`,
`internal/config/validate.go`), Podman nested read-write bind mounts (`internal/cli/run/assemble_parts.go`,
`internal/storage/ensure.go`), `macos-user` link + Seatbelt delivery with two launch-time probes
([CR-D1](#CR-D1)–[CR-D8](#CR-D8)), Apple Container warn-and-skip, `yolo prune` / `yolo stores` /
`PurgeCacheByAgeFrom` accounting (`internal/prune/`), and host-CAS precedence
(`internal/cli/run/hostcasalias.go`). All three design questions ([OQ-CR1](#OQ-CR1)–[OQ-CR3](#OQ-CR3))
are settled as designer decisions ([CR-D9](#CR-D9)–[CR-D10](#CR-D10), reversible by the owner),
declining/icing `yolo cache relocate`.
**MEASURED:** Podman integration (`TestACacheRelocationReceivesTheJailsWrites` in
`integration/cacherelocation_test.go`, measured 2026-10-01 at `d4e435a3`); host cross-filesystem
HuggingFace-cache move verified on the maintainer's host (2026-07-22); `macos-user` delivery on a
developer Mac (macOS 26.5, arm64, 2026-10-18) with ownership-off APFS and exFAT images under
`/Volumes`.
**UNMEASURED:** `macos-user` ownership-on APFS (`diskutil enableOwnership` needs root `sudo`),
scheduled `macos-user.yml` CI confirmation, and a real USB drive or network share target.

**Reads with:**
- [`storage-and-config.md`](storage-and-config.md) — storage paths, state separation, and user-scope
  config boundaries.
- [`disk-footprint.md`](disk-footprint.md#host-cas-aliasing) — host-CAS aliasing (which yields to
  `cache_relocations`) and `yolo stores` / `yolo prune` reclamation.
- [`context-mounts.md`](context-mounts.md#delivery-on-macos-user) — the macos-user link + Seatbelt
  machinery that `cache_relocations` reuses and narrows for `/Volumes` ([CR-D2](#CR-D2)).
- [`macos-user-home-tiers.md`](macos-user-home-tiers.md#ht-d16) — sandbox home tiers and
  `InstallDarwinCacheRelocations` ([HT-D16](macos-user-home-tiers.md#ht-d16)).
- [`backend-parity.md`](backend-parity.md) — per-setup delivery census.
- [`../../userguide/guides/storage.md`](../../userguide/guides/storage.md#relocating-a-cache-subdir-to-other-storage)
  — user guide and manual `rsync` migration steps.

---

## Configuration and validation

`~/.local/share/yolo-jail/cache` (`paths.GlobalCache()`) lives on `$HOME`'s filesystem, where large
write-once, read-sequential caches (such as `cache/huggingface`) can fill a small root NVMe even
when cold bulk storage is available. `cache_relocations` is a **user-scope-only** map from a cache
subdirectory name to an absolute host path:

```toml
# ~/.config/yolo-jail/config.toml — user scope ONLY (legacy config.jsonc still read)
[cache_relocations]
huggingface = "/data/relocated/yolo-jail/cache/huggingface"
```

- **Loader (`internal/config/relocations.go`).** `LoadCacheRelocations(warn Warn) ([]CacheRelocation, error)`
  reads *only* the host user config (never the merged config and never the jail-writable
  `config-assembled.json`), validates each entry, and returns entries sorted by `Subdir` so argv
  and disclosures are deterministic. Inside a jail it returns nothing (see
  [Threat model](#threat-model-why-user-scope-is-the-whole-design)).
- **Validation (`internal/config/validate.go`, `validateCacheRelocations`).** Shared by the loader
  and `yolo config check` / `yolo check`:
  - **Key:** a single non-empty path segment with no `/`, not `.` or `..`. The in-jail destination
    is always `~/.cache/<key>`, so keys cannot target `/etc`, `/opt/yolo-jail`, or `/workspace`.
  - **Value:** absolute after `~` expansion; no duplicate targets.
  - **Parent directory:** on the host, the target's parent directory must already exist (a missing
    parent is a fatal error, preventing typos from silently creating directories on the root
    filesystem). The final path segment is created if absent. Inside a jail, the filesystem probe
    is skipped while shape, scope, and duplicate checks still run.
  - **Scope:** if `cache_relocations` appears in workspace config, validation refuses it and names
    the user config as the fix.
- **Provisioning (`internal/storage/ensure.go`).** Podman calls `EnsureCacheRelocations` to create
  both the target's final segment and the `GlobalCache()/<subdir>` mountpoint (`0o755`), so Podman
  never invents a root-owned stub. `macos-user` calls `EnsureCacheRelocationTargets` instead, which
  creates only the target's final segment and makes no machine-cache mountpoint.

---

## Delivery per backend

### Podman: nested read-write bind mounts

`podmanBaseMounts` (`internal/cli/run/assemble_parts.go`) emits a read-write bind mount for each
relocated subdir adjacent to the base `.cache` bind:

```
-v /home/user/.local/share/yolo-jail/cache:/home/agent/.cache
-v /data/relocated/yolo-jail/cache/huggingface:/home/agent/.cache/huggingface
```

In-jail, `~/.cache/<subdir>` is an ordinary writable directory; `HF_HOME` and every other tool's
cache path stay unchanged.

**Why two simpler alternatives do not work:**
- **Symlinking `cache/<subdir>` on the host dangles in-jail.** Podman resolves the source of
  `GlobalCache():/home/agent/.cache`, not symlinks inside it, so a host symlink to `/data/...`
  points at a path that does not exist in the container's mount namespace. (The older `yolo prune`
  hint about symlinking `cache/images` only works for `cache/images` because that directory is read
  exclusively host-side; `prunecmd.go` now points users at `cache_relocations`.)
- **`mounts` is read-only and project-scoped.** Caches such as `huggingface_hub` write lock files
  and `.no_exist` markers even on a pure cache hit, and relaxing workspace-scoped `mounts` to `:rw`
  would violate the trust boundary.

**Proven Podman behavior (podman 5.8.4, 2026-07-21):**

| Question | Observed result |
| :--- | :--- |
| Nested rw mount under `--read-only`? | **Works.** Host file readable in-jail; in-jail write landed in host target. |
| Is `-v` argv order load-bearing? | **No.** Reversing the two `-v` flags behaves identically (Podman sorts mounts by destination depth). |
| Who creates the mountpoint if absent? | **Podman**, on the host inside the parent bind source (`root`-owned `drwxr-xr-t`). `EnsureCacheRelocations` creates it instead with known ownership and permissions. |
| Missing target directory? | **Hard failure** (`Error: statfs ...: no such file or directory`); the container never starts. |

### macos-user: a link plus Seatbelt rules

`macos-user` (`seatbelt-self` and `seatbelt-yolo-account`) has no container and no bind mounts.
Since 2026-10-05 it delivers `cache_relocations` through the context-mount machinery's three gates
([`context-mounts.md`](context-mounts.md#delivery-on-macos-user)), governed by
[CR-D1](#CR-D1)–[CR-D8](#CR-D8):

1. **Same user-scope read.** `internal/cli/run/macosuserrelocations.go` calls
   `config.LoadCacheRelocations` directly before the approval prompt and never reads the key from
   the merged config.
2. **Host-side resolution and siting (`macosuser.SiteCacheRelocations`).** Targets may not contain
   `/Users`, be spelled through a firmlink or the Data volume, sit in the sandbox home or a real
   home, overlap yolo's state directory, the workspace, or a context mount's source ([CR-D5](#CR-D5)),
   or be `/Volumes` itself. A target need not sit under the shared root, and a folder on another
   volume under `/Volumes` is admitted ([CR-D2](#CR-D2)). Any refusal ends the launch naming each
   entry and why.
3. **Target creation and ACL grant.** `storage.EnsureCacheRelocationTargets` creates a missing
   final path component as you and grants the shared root's two inheriting ACL entries
   (`macosuser.WorkspaceACLAces`' `dir` and `file_inherit`) via `chmod +a`; an existing target is
   never modified ([CR-D3](#CR-D3)). Each created target is disclosed the moment it exists, before
   the approval prompt ([CR-D8](#CR-D8)). A failing `chmod +a` (for example on an exFAT volume) is
   warned about rather than refused, leaving the probes to decide ([CR-D7](#CR-D7)). A dry run makes
   and grants nothing.
4. **Two fatal launch-time probes ([CR-D4](#CR-D4)).** Before the nix build,
   `macosuser.CacheRelocationPreflight` verifies read, search, and write as the sandbox account.
   Once the session Seatbelt profile is installed, `macosuser.CacheRelocationWriteProbe` creates and
   removes one probe file under that profile. Either failure refuses the launch before the agent,
   naming `yolo yolo-account share <target>` (formerly `yolo macos-fix-permissions`), another
   folder, and `yolo --setup podman-self` — except for a target whose `chmod +a` failed, where it
   names a folder on an APFS or Mac OS Extended volume instead ([CR-D7](#CR-D7)).
5. **Seatbelt rules (`internal/macosuser/seatbelt.go`).** The generated profile adds a write allow
   beside the read-write context sources and a read allow after the `/Volumes` and `/Users` read
   denies (with literal traversal entries along the path; markers
   `#seatbelt-test-id:cache-relocation-write-allow#` and
   `#seatbelt-test-id:cache-relocation-read-allow#`). `PlanInvariants` refuses a plan missing
   either rule, either probe, or the link.
6. **Bootstrap link installation (`internal/entrypoint/darwinhomelayout.go`).**
   `InstallDarwinCacheRelocations` (driven by `YOLO_DARWIN_CACHE_RELOCATIONS`) lays
   `~/.cache/<subdir> -> <target>` beneath an `os.Root` on `~/.cache`, refuses a real file or
   directory already there with the manual copy/removal command (no migration,
   [OQ-HT2](macos-user-home-tiers.md#oq-ht2)), records laid links in
   `~/.cache/.yolo-cache-relocations.json`, and removes a recorded link when a subdir is no longer
   relocated ([HT-D16](macos-user-home-tiers.md#ht-d16)). A launch with no relocations ignores
   `~/.cache` completely.
7. **Per-launch disclosure ([CR-D6](#CR-D6)).** Every launch and dry run prints one line per
   relocation from the run pipeline's record, naming the link, its target, and the **`~/.cache`-only
   caveat**: macOS tools that store caches under `~/Library/Caches` (such as Go's `os.UserCacheDir`,
   and typically pip/playwright) keep them in the sandbox home; `huggingface_hub` uses
   `~/.cache/huggingface` on macOS too.

> [!NOTE]
> **Why a user-created host symlink does not work on `macos-user`.** Measured 2026-09-13 (macOS
> 26.5, arm64; [`declaration-parity.md`](declaration-parity.md#macos-user-native-mechanisms)):
> Seatbelt evaluates the resolved **target**, not the symlink, so a symlink a user creates by hand
> under `~/.cache` is still denied (`Operation not permitted`) at both MAC and DAC. `cache_relocations`
> works because yolo's generated Seatbelt profile explicitly opens each relocated target.

### Apple Container: warn and skip

`appleContainerBaseMounts` (`internal/cli/run/assemble_parts.go`) uses a single writable
`/home/agent` mount (a device-limit workaround). `cache_relocations` entries are skipped there with
one warning sourced from the setup census ([BP-D19](backend-parity.md#BP-D19)).

---

## Threat model: why user-scope is the whole design

The cache directory is bind-mounted **read-write into the jail** (`~/.cache` inside the container
*is* the host's `GlobalCache()`):

> **Anything derived from the cache directory's contents is agent-controlled.**

That rules out scanning `GlobalCache()` for host-side symlinks and mounting their targets: an
in-jail agent could plant `~/.cache/evil -> /etc`, and the next host-launched jail would mount host
`/etc` read-write at `~/.cache/evil`.

The same boundary determines which config file may supply `cache_relocations`:

| Source | Jail-writable? | Verdict |
| :--- | :--- | :--- |
| Workspace `yolo-jail.toml` / `.local.toml` (and legacy `.jsonc`) | **Yes** — `/workspace` is bind-mounted rw | Rejected as a validation error |
| `<workspace>/.yolo/config-assembled.json` | **Yes** — same mount; read in-jail (`LoadConfig`) | Never consulted for this key |
| Host `~/.config/yolo-jail/config.toml` (and legacy `config.jsonc`) | **No** — mounted into the jail **read-only** (`userConfigMountArgs`) | **The only source** |

`cache_relocations` is therefore read directly from the user config at launch time and never from
the merged config; the workspace-scope validation error is defense-in-depth, not the security
boundary.

**Host-side-only behavior inside a jail:** because `userConfigMountArgs` bind-mounts the host's
user config into the jail read-only, the key is visible inside nested jails, where the host target
paths do not exist. `LoadCacheRelocations` therefore returns nothing when `inJail()` is true, and
`validateCacheRelocations` skips only the target-parent existence check in-jail while keeping
shape, scope, and duplicate checks active everywhere.

---

## Host tools and host-CAS interaction

Relocation is **container/sandbox-side only**: host `GlobalCache()/<subdir>` stays an empty
mountpoint stub on Podman (and absent on `macos-user`). Host tools read the relocation map so they
stay honest:

- **`yolo prune` accounting (`internal/prune/report.go`, `prunecmd.go`).** `DiskReport.CacheBreakdown`
  walks `GlobalCache()` directly; `DiskReport.CacheRelocated` (`[]RelocatedCache`) stats the real
  relocation targets, prints them in their own labelled section with backing filesystem info, and
  excludes them from the primary `GlobalStorage` total (those bytes live on another device).
- **`yolo prune` heavy purge (`internal/prune/cachepurge.go`).** `PurgeCacheByAge` /
  `PurgeCacheByAgeFrom` resolves each subdir through the relocation map before walking, so purging
  heavy subdirs such as `huggingface` cleans the relocated target rather than silently no-oping on
  the empty stub.
- **`yolo stores` (`internal/prune/storeoutputs.go`).** Reports relocated cache targets while
  respecting the user-scope threat boundary.
- **Host-CAS aliasing (`internal/cli/run/hostcasalias.go`).** `planHostCASAlias` receives the
  relocation map and **never aliases a segment the user relocated**, so an explicit user
  `cache_relocations` entry always wins over an automatic host-CAS alias
  ([`disk-footprint.md`](disk-footprint.md#host-cas-aliasing)).
- **Manual migration only (`yolo cache relocate` declined/iced).** Under [CR-D9](#CR-D9), yolo does
  not ship a bespoke `yolo cache relocate` command; users migrate an existing cache by stopping
  jails, moving bytes with `rsync -aH --remove-source-files`, and setting
  `yolo config set cache_relocations.<subdir> '"/absolute/path"' --user` (documented in
  [`userguide/guides/storage.md`](../../userguide/guides/storage.md#relocating-a-cache-subdir-to-other-storage)).
  Because Podman bind mounts are `rprivate`, any jail left running across a relocation keeps its
  old empty mount until restarted.

---

## Verification and measurements

- **Unit tests (Linux):**
  - `internal/config/validate_test.go` — key validation (`../etc`, `a/b`, `.`, `""`), relative
    target, duplicate targets, missing parent, and workspace-scope refusal.
  - `internal/cli/run/assemble_test.go` — Podman `-v` emission, sorted order, no-relocation
    golden, and Apple Container warn-and-skip.
  - `internal/storage/relocationtargets_test.go` — target-only provisioning and missing-parent
    refusal.
  - `internal/prune/` — `CacheRelocated` reporting, primary-total exclusion, and heavy purge
    walking relocated targets.
  - `internal/macosuser/relocations_test.go`, `internal/cli/run/macosuserrelocations_test.go`,
    `internal/entrypoint/darwinhomelayout_test.go` — siting rules, Seatbelt rule placement and
    `PlanInvariants`, dry-run and launch disclosures, target creation/grant/refusals, `chmod +a`
    warning fallthrough, and `RunDarwinBootstrap` link layout.
- **Podman integration (`integration/cacherelocation_test.go`):**
  `TestACacheRelocationReceivesTheJailsWrites` isolates `HOME`, relocates a per-process subdir to a
  host-seeded temp target, verifies in-jail reads see host bytes and in-jail writes land in the
  target (not `GlobalCache()/<subdir>`). **Measured 2026-10-01 at `d4e435a3`** (passed in 1.1 s in
  a nested jail; revert-checked).
- **Manual host acceptance (2026-07-22):** real cross-filesystem HuggingFace-cache relocation on
  the maintainer's host confirmed root-filesystem `df` dropped and in-jail downloads landed on HDD.
- **`macos-user` Mac measurements (`integration/macosuserrelocations_test.go`,
  `integration/macosuserseatbelt_test.go`, `integration/macosuserparity_test.go`):**
  - **Measured 2026-10-18 on a developer Mac** (macOS 26.5, arm64;
    [`macos-user-suite-on-a-developer-mac.md`](macos-user-suite-on-a-developer-mac.md#developer-mac-measurements)):
    `TestMacosUserCacheRelocationOnAVolumeMeasurement` and
    `TestMacosUserSeatbeltRelocationOnAVolumeMeasurement` passed with both an ownership-**off**
    APFS disk image and an exFAT image attached under `/Volumes`, confirming delivery holds on both
    and Seatbelt grants are per-target rather than per-volume.
  - **Unmeasured:** ownership-**on** APFS image (`diskutil enableOwnership` requires root `sudo`),
    scheduled `macos-user.yml` CI confirmation, and a real USB drive / network share target (which
    may trigger macOS removable/network-volume TCC prompts).

---

## Decision ledger

Rows `CR-D1`–`CR-D8` are *implementation decisions, taken under the maintainer's 2026-10-04
delegation ("make them and build it … adjust later"); reversible.* They are the macos-user
delivery's (2026-10-05). Rows `CR-D9`–`CR-D10` are *designer decisions from 2026-12-03
(reversible by the owner)* settling [OQ-CR1](#OQ-CR1)–[OQ-CR3](#OQ-CR3); none is an owner ruling.

| ID | Decision | Why |
| :--- | :--- | :--- |
| <a id="CR-D1"></a>**CR-D1** | On macos-user a user-scope `cache_relocations` entry is delivered as a link at the sandbox account home's `~/.cache/<subdir>` to the resolved target, with Seatbelt read and write allows on the target, reusing the context-mount machinery's siting, DAC preflight and profile shape, rather than warned about. The link is in the sandbox home, not a name in `$YOLO_CONTEXT_DIR` | `~/.cache/<subdir>` is the path every tool already uses, and the key fixes it. [`declaration-parity.md`](declaration-parity.md)'s DP-D3 ruled the *user's* symlink workaround out, which stays true; it carried no maintainer ruling against delivery and predates [OQ-DP4](declaration-parity.md#decision-ledger)'s "however we can make it work" and [OQ-CX5](context-mounts.md#oq-cx5)'s link-plus-Seatbelt delivery, so its correction is recorded there |
| <a id="CR-D2"></a>**CR-D2** | A target on another volume under `/Volumes` is admitted, narrowing [CX-D5](context-mounts.md#CX-D5) for this key alone; `/Volumes` itself, and anything containing it, is refused | A relocation exists to put a cache on another disk, so refusing every volume until measured would refuse the feature's purpose. [DP-D15](declaration-parity.md#ruled-divergences)'s *"a fatal error … rather than having it be surprisingly not there"* is met by the launch-time write probe ([CR-D4](#CR-D4)), which refuses a volume the sandbox account cannot write before the agent starts. The CI job records what an owned and an unowned APFS volume do |
| <a id="CR-D3"></a>**CR-D3** | The target need not be under the shared root. When the host CLI makes a missing target, it adds the shared root's two inheriting entries (`macosuser.WorkspaceACLAces`' `dir` and `file_inherit`) with `chmod +a`, as you; a target that already existed is never changed | A cache is the sandbox's own bytes, so the shared root's rule for a read-write context source (what the sandbox makes there stays changeable by you) is met by the same entries, on the folder itself. Changing the access of a folder you already had, which may hold your files, is a mutation nobody asked for; the preflight refuses it instead and names `yolo yolo-account share <target>` (formerly `yolo macos-fix-permissions`), which applies the entries to the whole tree |
| <a id="CR-D4"></a>**CR-D4** | Two probes, each FATAL on any failure: the DAC preflight (read, search, write as `_yolojail`) before the nix build, and one create-and-remove of `<target>/.yolo-relocation-probe-<session>` under the session's installed profile, before anything is staged. The refusal names `yolo yolo-account share` (formerly `yolo macos-fix-permissions`), another folder and `yolo --setup podman-self`, except for a target whose grant failed ([CR-D7](#CR-D7)) | The preflight cannot see the profile or the volume; the write can. Unlike the service witness, an exec-layer failure is not let through: a relocated cache that cannot be written fails at the agent's first download otherwise, which is the outcome DP-D15 ruled out |
| <a id="CR-D5"></a>**CR-D5** | The siting refuses a target overlapping a context mount's source too, as well as one overlapping the workspace | A read-only source's write deny comes after the relocation's write allow and wins, so part of the cache would be silently read-only; one path carries one mode here, as for context mounts |
| <a id="CR-D6"></a>**CR-D6** | The disclosure is one line per relocation, every launch and dry run, from the run pipeline's record, never from the merged config; it replaces the "NOT implemented" warning, and states the `~/.cache`-only caveat | The sandbox writes your disk there, which a launch says ([`report-tiers.md` OQ-RO3](report-tiers.md#why-its-this-way)); reading the record means a workspace-scope entry, which the agent could write, is never disclosed as delivered |
| <a id="CR-D7"></a>**CR-D7** | A `chmod +a` that fails on a target yolo just made is a WARNING naming the folder and the error, not a refusal; the launch goes on to the [CR-D4](#CR-D4) probes, which decide. When one of them then refuses, the message names a folder on an APFS or Mac OS Extended volume for that target rather than `yolo yolo-account share` (found in review, 2026-10-05) | The usual cause is a volume that takes no access entries, an exFAT or FAT drive, where `yolo yolo-account share` runs the same `chmod +a` and fails the same way, so naming it was a wrong fix. Such a volume usually ignores ownership, so the sandbox can write the folder anyway: the next launch, finding the folder made and granting nothing, would be let through by the same probes, so refusing the first was unnecessary. Measured on a developer Mac on 2026-10-18 with an exFAT image (passed). A `pathconf(_PC_EXTENDED_SECURITY_NP)` check before granting was the alternative, and adds a darwin-only call for the same outcome |
| <a id="CR-D8"></a>**CR-D8** | The run arm names each target it makes, and whether it opened it to the sandbox account, the moment it exists: before the approval prompt, the preconditions, the account-home hold and the nix build. The backend's per-launch line ([CR-D6](#CR-D6)) is kept. When a later entry's target cannot be made, every target made before it is still granted and named first (found in review, 2026-10-05) | The backend's line comes only after the nix build, and any stop between (a declined approval, an unmet precondition, another workspace holding the account home, a failed preflight or build) left a new folder, opened to another account, on your disk unsaid. Making the target later, after every one of those stops, would move the host act into the backend, which [`HostContext`](../../internal/macosuser/runplan.go) keeps out of it |
| <a id="CR-D9"></a><a id="OQ-CR1"></a><a id="OQ-CR2"></a>**CR-D9 ([OQ-CR1](#OQ-CR1), [OQ-CR2](#OQ-CR2))** | *Designer decision (2026-12-03, reversible by the owner).* Keep `cache_relocations` as the shipped user-scope, container/sandbox-side mechanism (`~/.config/yolo-jail/config.toml` → nested rw bind on Podman, link + Seatbelt rules on `seatbelt-self`/`seatbelt-yolo-account`), with **no host-side reflection** (no host symlink, no yolo-managed host mount unit; `yolo prune` and `yolo stores` report relocated targets, matching [`cache-isolation.md` §7](../design/cache-isolation.md#7-migration-and-sharing-exceptions)), and **decline item 11 (`yolo cache relocate`)** from this plan's scope (remains iced in [`roadmap.md`](../plans/roadmap.md#boundaries) unless demanded; the documented manual `rsync` move + `yolo config set cache_relocations.<subdir> '"/absolute/path"' --user` suffices) | Every alternative level fails a standing constraint: (a) *following host-side symlinks in `GlobalCache()`* fails the read-write cache threat model (an in-jail agent controls `GlobalCache()` and could plant `~/.cache/evil -> /etc`) and fails on macOS Seatbelt (measured 2026-09-13: Seatbelt evaluates the target, so a user-laid symlink opens nothing); (b) *yolo-managed host bind-mount units* adds privileged host mount lifecycle across reboots/uninstalls and does not exist on macOS; (c) *per-tool env vars (`HF_HOME`, `UV_CACHE_DIR`, `GOCACHE`, `PIP_CACHE_DIR`)* breaks the generic, tool-agnostic core and loses the single `~/.cache` story; (d) *building `yolo cache relocate` now* locks a bespoke CLI migration command around a rare one-time operation nobody has requested since the 2026-07-22 host acceptance |
| <a id="CR-D10"></a><a id="OQ-CR3"></a>**CR-D10 ([OQ-CR3](#OQ-CR3))** | *Designer decision (2026-12-03, reversible by the owner).* Keep `cache_relocations` user-scope only and a bare `subdir -> path` map; do **not** add a per-workspace override or a `mode` field for read-only NFS sharing | Workspace config is agent-writable, so admitting `cache_relocations` there contradicts the threat model; shared read-only NFS caches are an unrequested, separate feature (with lock-file contention such as `huggingface_hub`'s). Extending values from string to string-or-table later at user scope stays backwards-compatible if ever needed |
