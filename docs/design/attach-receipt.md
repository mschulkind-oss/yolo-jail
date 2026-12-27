---
title: "An unchanged attach should reuse the last attach's answers"
date: 2026-12-25
status: accepted
stage: DECIDED
next: "Decide or build task r7 (store loaded packs; r5 measured load_booted median 6.1 ms on matching attaches)"
tags: [design, performance, attach, packs, config, v0.25]
summary: "A fail-closed record, kept beside a running jail's pack tree, that lets an attach with exactly the same inputs reuse the last attach's validated config and loaded packs instead of working them out again."
---

# An unchanged attach should reuse the last attach's answers

**Status:** 2026-12-27. Tasks `r1`–`r4`, `r6`, and `r8`–`r10` are landed on `main`, and task `r5` measured matching attaches at `c0335f7a0`: median **270.6 ms** to `child.spawned` (nested Podman, `< 500 ms` met; `attach.fast_pack_path` median `10.0 ms`, `attach.fast_pack_path.load_booted` median `6.1 ms`). Only `r7` (storing loaded packs in the receipt to remove the remaining `6.1 ms` `load_booted` cost) remains unbuilt.

> **In short.** When the inputs of an attach have not changed since the last attach to the same running jail, record its config verdict and loaded packs once, with an exact stamp of those inputs, and reuse them only on an exact match. One kind of input stays unstamped, because today's config cache already ignores it ([§4.3](#43-host-facts-are-left-out)).

**Why it matters.** The request behind this design measured two spans on warm attaches: `launch.probe.config` at 361–370 ms and `attach.fast_pack_path` at 555–632 ms. Both repeat work whose inputs did not move.

**The shape.** One receipt file per running jail, one stamp, one writer, and two readers (the config check and the pack check).

**Cost.** A second cache to keep honest. Any new input to config validation or pack selection must also join the stamp.

**Start at [§4](#4-the-stamp)**, the stamp. The safety of the design rests on it.

**Needs your ruling:** None.

**Reads with:** [`attach-receipt-plan.md`](attach-receipt-plan.md) (the build plan), [`warm-and-attach-launch-speed.md`](warm-and-attach-launch-speed.md) (the wider speed work; its item `A2` also asks for a stored digest of the running jail's contract, which this design does not build), and [`host-launch-coalescing.md`](host-launch-coalescing.md) (`HLC-D3`, the config cache this relies on).

---

## 1. Words used here

- **Attach:** joining a jail that is already running, instead of starting one.
- **Pack tree:** the staged copy of every pack one launch selected. Each launch makes a new tree and nothing edits it afterward ([`packtree.go`](../../internal/cli/run/packtree.go)).
- **Live record:** the `.live` file naming the pack tree the running jail booted from.
- **Booted packs:** the packs in that tree. **Configured packs:** the packs today's config selects. They differ when the config changed after the jail started.
- **Attach receipt** *(coined here)*: a host-side file saying that a full attach check of exactly these inputs, against exactly this pack tree, succeeded, together with what it produced. It is not an approval, not a grant, and not proof that the jail is running.
- **Stamp** *(coined here)*: the list of input identities stored in a receipt. It is not a timestamp.
- **Full path** *(coined here)*: what an attach does today, with no receipt.
- **Verdict** *(coined here)*: the config check's stored outcome: valid, every required capability met, and the notices it printed. It does not contain the config.
- **Config cache:** today's store of clean validation results. Its key is a hash of the config and packs ([`configCacheKey`](../../internal/cli/run/packfastpath.go)), and a hit skips full validation.
- **Repo-relative source:** a file or directory a pack reads from elsewhere in its repository, written `from = "//..."` ([design](pack-repo-relative-sources.md)).
- **Launch record** of a `local` clone: the file saying whether the last launch ran the clone's copy of a pack or the one fetched from its origin ([copy rule](../reference/local-pack-clones.md#the-copy-rule)).
- **Host fact** *(coined here)*: something the config check asks the machine that no config file, lock file or pack holds, such as whether a mounted directory exists.

## 2. What an unchanged attach repeats today

**The config check** ([`loadAndValidateConfig`](../../internal/cli/run/preflight.go)) loads the config and prints its warnings. Then:

- It starts `UnmetCapabilities` whether or not the config cache hits.
- It builds the cache key, which loads the effective pack entries and fingerprints each local clone and local tree ([`configCacheKey`](../../internal/cli/run/packfastpath.go)).
- On a cache hit it skips schema validation, then still runs the pack-switch check and loads the user and workspace configs again to report emptied lists.

`UnmetCapabilities` consults packs only when the config itself leaves a required name unmet ([`capabilities.go`](../../internal/config/capabilities.go)), so its cost depends on the config. The request also names the validation warmup in [`validationmemo.go`](../../internal/config/validationmemo.go) as cache-hit work. In the code read, full validation starts that warmup, and a cache hit skips full validation. The plan's first task measures which part costs what.

**The pack check** ([`tryFastWarmAttachPacks`](../../internal/cli/run/packtree.go)) loads the booted packs from the live tree, resolves every configured pack read-only, and compares the two sets. Resolving a fetched pack asks git for its commit, trying up to three spellings of the ref in turn ([`resolveCommit`](../../internal/packsrc/store.go)).

## 3. What the receipt holds and where it lives

| Part | Contents |
| :--- | :--- |
| Header | Format version and a SHA-256 checksum of the rest |
| Stamp | Every identity in [§4.1](#41-the-rows) |
| Verdict | The notices the config check printed, in order, and the config cache's key |
| Pack results | What the stamp needs from each entry of the effective pack list, each pack's repo-relative source paths, booted packs, each configured pack's name and loophole names, the difference between the two sets, and the workspace-pack outcomes |

- **Location:** beside the running jail's pack tree, never inside it, because the jail mounts the tree. The tree's digest record already lives there.
- **File:** mode 0600. A reader refuses a symlink, a non-regular file, a file another user owns, and a file over 8 MiB.
- **Lifetime:** it goes when the tree goes, through `discardPackTree`. A restarted jail has a new tree and so no receipt.
- **Secrets:** environment values and config contents are stored only as hashes. Notices are stored as printed, as the config cache already does.
- **Existing jails:** a jail running when this ships has no receipt, so its next attach takes the full path and writes one. A jail on the old shared pack tree never gets one.

**Configured packs are not stored.** Once the two sets have been compared, the attach uses the configured packs for one thing only: the pack loophole record. That record reads each pack's name and the names of the loopholes it ships, and nothing from the pack's directory ([`loopholeretire.go`](../../internal/cli/run/loopholeretire.go)).

**A booted pack must survive storage exactly.** At write time the writer decodes what it is about to store and compares it with the packs in memory, unexported fields included (`reflect.DeepEqual`). Any difference means no receipt.

- **Manifest and contribution encoding (`internal/packdecl`):** plain JSON of [`Manifest`](../../internal/packdecl/packdecl.go) drops `json:"-"` fields across `Manifest`, `Contribution`, and nested types, cannot access `AutonomyPosture`'s unexported `configLocations` and `configReplaces` slices (`contributes.go`), and fails on `OptionDefault` (which defines `UnmarshalJSON` without `MarshalJSON`). A dedicated lossless wire codec in `internal/packdecl` encodes `Manifest` and `Contribution` with all of that state intact, without changing their authoring JSON schema.
- **Unexported `Pack` state (`internal/packload`):**
  - `origDecl` (`*packdecl.Manifest`) is encoded with the same lossless manifest codec as `Decl`.
  - `sourcedSkills` (`map[int]SourcedSkill`) is encoded in full (including each row's `By` contribution via the lossless contribution codec), because booted packs with sourced or scoped skills carry hydrated rows.
  - `projectionSource` (`fs.FS`) is stored only when `nil`, or when `p.Root != ""` and `projectionSource` equals `os.DirFS(p.Root)` (the disk-backed view `ProjectSkills` attaches for local and embedded scoped-skills packs), reopened on decode with `os.DirFS(root)`. Any other non-nil `fs.FS` — including an `embed.FS`-backed `filteredSourceFS` from `ReadSelectedPackFS`, an `os.Root.FS()` from `os.OpenRoot`, or a synthetic `fs.FS` — is refused at encode time (no receipt).
  - `embeddedMetadata` (`*embeddedMetadataBinding`) is stored only when `nil`, or when it is the path-backed view from `ReadSelectedPackPath` (used on warm attach for legacy-filtered local and fetched whole packs): `selectedRoot != ""`, `fsys` equals `os.DirFS(selectedRoot)`, `selectedFS` is `*selectedPathFS`, and `loadedDecl == p.Decl`. Its scalar/slice fields and `*selectedPathFS` (`root`, `files`, `dirs`) are stored and reopened with `os.DirFS(selectedRoot)` and `loadedDecl = decoded.Decl`. Any other non-nil `embeddedMetadata` — including `ReadSelectedPackFS`'s `embed.FS` + `filteredSourceFS` binding — is refused at encode time.
- **Refusing `embed.FS` costs no shipped pack its receipt.** `packload.Embedded()` writes every shipped pack to disk and loads it with `LoadDir`, which leaves `projectionSource` and `embeddedMetadata` nil. The receipt stores packs from one place only, `loadPackTree`, which does not call `ReadSelectedPackFS`. Other code does, including `config.InspectPack`, edit validation, and the config check's own reading of pack declarations, but none of those packs are stored in a receipt.
- **What the refusals do cost.** A jail whose booted tree loads as a pack the codec refuses never gets a receipt and always takes the full path. The skipped write records the reason `unstampable`. A configured pack read through `os.OpenRoot`, as a fetched pack selected with `skills` is, does not cost the receipt, because configured packs are not stored. A shipped pack with a legacy `only` or `exclude` filter gets no receipt, because the attach already stages it in full.

### 3.1 Built in steps

A missing receipt only costs the full path, so the receipt can start small and cover more later. The [plan](attach-receipt-plan.md#tasks) builds it in this order:

| Step | What a match skips | Which jails can get a receipt |
| :--- | :--- | :--- |
| r3, r8, r9 | Nothing yet. They add helpers, gather the stamp, and write the receipt. From r9 until r10, each attach is a little slower | — |
| r10 | Resolving the configured packs and comparing them. The booted packs are **loaded again** from the running jail's tree | Those selecting only shipped packs and `file://` packs with no repo-relative source |
| r4 | Also the config check | The same |
| r6 | The same | Also those with fetched packs, `local` clones, and repo-relative sources |
| r7 | Also loading the booted packs, which the receipt now stores | The same |

- **Loading the booted packs again is safe.** Nothing edits a pack tree after its launch, and `loadPackTree` is what the full path calls, so both give the same packs. If it fails on a match, the attach falls back as it does today.
- **Until r6, a pack the step does not cover is `unstampable`.** That jail behaves exactly as it does now.
- **Until r7, the receipt holds no pack.** The storage rules above and the skill-payload row in [§4.1](#41-the-rows) apply from r7 on, because loading a tree reads the payloads itself.

## 4. The stamp

The stamp must name every input of the pack check, and every input of the config check except host facts ([§4.3](#43-host-facts-are-left-out)). The plan lists the [reads still to confirm](attach-receipt-plan.md#evidence) before each task relies on them. An input found there that no row covers changes this design.

### 4.1 The rows

A receipt matches only if every row below matches. The rows for clones and fetched packs, and the repo-relative part of the local-pack row, are [built in r6](#31-built-in-steps); the skill-payload row in r7.

| Input | Identity |
| :--- | :--- |
| Running jail | Jail name, setup name, live record's tree name, live launch id |
| Booted tree | Bytes of the tree's pack record and digest record |
| Skill payloads the booted packs use | File identity of each payload directory |
| yolo itself | Version labels, embedded-pack hash, and file identity of the executable |
| Config | Merged value, plus path and bytes of **every** file this attach's own load read, in order, and of the per-workspace file and the imported file, or absent ([why no list of missing files](#44-how-the-config-row-is-gathered)) |
| Pack lock and skills lock | Bytes, or absent |
| Local (`file://`) packs | File identity of every file staging would read: the pack's directory, and each repo-relative source outside it |
| Conventional local pack directory | The same, or absent |
| `local` clones, when the launch record says the clone's copy runs | The record's identity fields, the clone's resolved path, the file identity of the pack manifest **on disk**, and what the branch tip holds at the pack's directory and at each repo-relative source ([§4.2](#42-sources-outside-the-packs-directory)) |
| `local` clones, when it says origin's copy runs | That answer. The next row covers the copy itself |
| Fetched packs | The commit each ref names in the local mirror **now**, and that its checkout is complete |
| Command line | Workspace path, and the `-p` profile selection as parsed |
| Environment | Hash of `HOME`, the `XDG_*_HOME` variables, and every `YOLO_*` variable except five that change on each launch and would stop any match: `YOLO_WRAPPER_START_NS`, `YOLO_TRACEPARENT`, `YOLO_LAUNCH_INVOCATION`, `YOLO_LAUNCH_ID` and `YOLO_SESSION_ID`. A search of `internal/config`, `internal/packload` and `internal/packsrc` found no read of any of them |

**The effective pack list is stored, not compared.** It follows from the config, lock, local pack directory, command line, and environment rows, so when those match it is the same list. The rows for local packs, clones, and fetched packs are checked for each entry on the stored list. Working the list out again would repeat the loading a match is meant to avoid.

**File identity** means path, size, mode, modification time, change time, and inode. Change time is there because a tool can put a modification time back after an edit. It can also change when the content did not, and that costs only a full path.

**Included config files are named on purpose.** The current cache key hashes the user config and one workspace config file as bytes, plus the merged value. An edit that only moves lines in an included file leaves that key unchanged, and stored warnings carry line numbers.

**Two rules keep the stamp honest:**

1. **Stamp, work, stamp again.** The writer takes the stamp straight after the config load, before either check runs, and again before writing. Both use the merged value from that load. The second stamp takes its list of config files from a fresh, silent load ([§4.4](#44-how-the-config-row-is-gathered)). If the stamps differ, it writes nothing.
2. **No fresh files.** If any stamped file's change time is less than 2 seconds before the write, it writes nothing. An edit inside one clock tick could otherwise leave the identity unchanged.

**An input that cannot be stamped exactly also means no receipt:**

- a `local` clone set to run its uncommitted files (`dirty = true`)
- a configured pack whose own source is missing, including one a nested launch reads from the tree its outer jail delivered
- a repo-relative source that is missing on disk or at the branch tip
- a dangling link, a link cycle, or a tree over the existing 50,000-entry limit
- an executable that cannot be found, or an unreadable file
- a fetched pack whose own checkout is not complete, including one read from an older whole-repository checkout
- a launch inside a jail for that jail's own workspace, which reads the merged config the host delivered instead of the files

### 4.2 Sources outside the pack's directory

The fingerprints the config cache uses today cover only the pack's own directory: `localCloneKey` asks git for that one tree, and `localTreeFingerprint` walks only the `subdir`. Staging also reads the pack's repo-relative sources, so the receipt cannot reuse either identity as it is. With them, a commit to a shared `//` directory would leave the stamp equal, and the attach would lose its restart notice.

- **Which paths:** the writer works out the list from the pack's manifest, as [`ResolvePack`](../../internal/config/packresolve.go) does, and stores it. A match uses the stored list without reading the manifest again. That is safe because the manifest's own file identity is in the same row. Both names a manifest can have count, present or absent.
- **The manifest on disk counts even for a clean clone.** `ResolvePack` plans a clone's repo-relative sources from the working copy of the manifest and then stages them from the branch tip. An uncommitted manifest edit can therefore change what is staged.
- **What the branch tip holds** means git's mode, type and object id for each path, or the root tree's id when the path is the whole repository. The object id alone would miss a commit that only makes a single file executable.
- **`file://` packs:** repo-relative sources exist only for an entry with a `subdir`, and are read in place from the repository that `source` names. The same walk and the same limits apply to them.
- **Fetched packs need nothing more.** An attach's read-only resolution refuses a fetched pack that has repo-relative sources, so that attach stages in full and writes no receipt.

### 4.3 Host facts are left out

Full validation asks the machine questions that no row above answers. For example:

- whether a mount's source exists and where it resolves to ([`mounts.go`](../../internal/config/mounts.go))
- whether a `local_clones` path exists, is in a git clone, and has a remote ([`localclones.go`](../../internal/config/localclones.go))
- whether an HTTP proxy's workspace path exists ([`httpproxy.go`](../../internal/config/httpproxy.go)), or a listed device ([`validate.go`](../../internal/config/validate.go))
- which loopholes are installed

This list is not complete. **If one of these changes and nothing in the stamp does, a match repeats the old verdict.** Delete a mounted directory, for instance, and the attach does not warn about it.

**Today's attach does the same.** A config-cache hit skips full validation, and that cache's key names no host fact. A host-fact row in the stamp would not help: the miss it caused would go to the full path, hit the config cache, and print the same old verdict more slowly. Closing the gap means changing that cache, which also serves fresh launches and is outside this request. If its key ever gains a host fact, the stamp gains the same row.

**The receipt must not widen the gap.** Three rules ensure that, so a match skips full validation only where today's attach would skip it too:

1. The stamp covers everything the config cache's key covers.
2. A config the cache cannot key gets no receipt.
3. The verdict holds the config cache's key, and the config check matches only while that cache entry is still readable.

**What a match skips beyond today's cache hit** is the capability check, the pack-switch check, and the emptied-list notices. The capability check and the notices read the config, the packs, the `-p` selection and the environment, all of which are rows. So are the inputs of the pack-switch check: the user config and what the listed packs declare ([`AllowPackSwitchErrors`](../../internal/config/readableallow.go)).

### 4.4 How the config row is gathered

Nothing in the config loader lists the files a load looked for and did not find, and the receipt does not need it to. Every attach loads its config before it looks up a receipt ([§5.1](#51-the-config-check)). If a missing include has since appeared, that load reads it, the file is in the new list and not in the stored one, and the row differs.

- **The files a load read** come from its provenance, the record of which file wrote each value ([`Sources`](../../internal/config/sources.go)). It already holds each file's path and bytes, but no function returns them, so this design adds one. A file that holds no keys must be listed too.
- **Two files are named separately**, because provenance can leave them out: the per-workspace file ([`WorkspaceFilePath`](../../internal/config/workspacefile.go)), which is dropped when it sets nothing, and the imported file (`ReadImportedFile`).
- **The second stamp loads the config again.** Resolving packs reads the config files afresh, so an include that appeared after the attach's own load could shape the packs without being listed. A fresh load lists it, the stamps differ, and nothing is written. Only the full path pays for this load.
- **A match does not load again.** The pack check reads the bytes of each listed file once more, which catches an edit made while the launch waited. A file that appeared during that wait is seen by the next attach.

## 5. How an attach uses it

```mermaid
flowchart TD
  L[Load the config files, as today] --> V{Receipt matches?}
  V -- yes --> R1[Reprint stored notices]
  V -- no --> F1[Full config check]
  R1 --> G[Setup, runtime and early attach gate]
  F1 --> G
  G --> P{Receipt matches, checked again?}
  P -- yes --> R2[Reuse stored packs]
  P -- no --> F2[Full pack check, keep the result in memory]
  R2 --> C[Every later attach check, as today]
  F2 --> C
  C --> W[Under the launch lock, same tree: write the receipt if one is owed]
```

### 5.1 The config check

The config is always loaded from its files. The rest of the launch needs the merged value, error locations, and load warnings, and loading is what tells the stamp which files count. On a match, and while the config cache's entry is still readable ([§4.3](#43-host-facts-are-left-out)), the attach reprints the stored notices and skips the rest of [§2](#2-what-an-unchanged-attach-repeats-today)'s config work.

The check runs before the setup is resolved, and the jail's name depends on the setup. So it looks up the setup named by the flag, else by the loaded config, without prompting or refusing. If neither names one, there is no lookup. A wrong guess cannot give a wrong verdict: config validation finishes before the setup is known, so it cannot depend on it.

### 5.2 The pack check

The stamp is compared a second time here, because the launch may have waited on a lock in between. On a match the attach takes the booted packs (loaded from the tree, or from r7 the [stored ones](#31-built-in-steps)) and the stored difference, then does everything the full path does after comparing:

1. Maps skill payload targets for the running jail.
2. Points the process-wide skill and loophole records at the booted packs.
3. Prints one line per workspace-selected pack. These lines may not be suppressed ([`noteWorkspacePacks`](../../internal/cli/run/packs.go)).
4. Updates the pack loophole record from the stored names of the configured packs and their loopholes.
5. Marks each fetched checkout as used, so cleanup does not treat it as idle.

If the config changed after the jail started, the stored difference is not empty, and the attach prints the same restart notice as today.

### 5.3 Writing

- **Who:** only an attach that ran both checks in full, or ran one in full and matched the other. A fresh launch never writes one, because it never ran the attach's comparison. So the first attach to a jail takes the full path, and the second can match.
- **When:** under the launch lock, once the attach has confirmed that the running jail's tree is the one it checked. That point exists on Podman and on Apple Container, so both get the same behavior. A launch goes on without the lock when it cannot open the lock file; such an attach writes nothing.
- **How:** write a temporary file in the same directory, then rename it. A reader sees the old receipt or the new one, never part of one.
- **Failure:** a failed write is noted in the trace and otherwise ignored. It never fails or delays the attach with a retry.
- **Two attaches at once:** the lock orders the writes and the later one wins. Each wrote a true record of its own inputs.

### 5.4 Launches that neither read nor write one

- A trial config, a narrowed or environment-supplied pack list, or a sealed build.
- `--update`, `--dry-run`, a fresh home, or a launch told never to attach.
- A launch holding an early config approval or a cached-good fork build.
- A setup with no pack tree of its own per jail.
- A config that today's config cache cannot key.

## 6. What it must never do

- **Never refuse a launch.** A missing, damaged, or mismatched receipt means the full path, and only the full path can refuse.
- **Never match partly.** One differing row discards the whole receipt for that check.
- **Never store a failure.** An invalid config, an unmet capability (even one waved through by its environment override), or a pack that could not be read writes nothing.
- **Never stand in for a gate.** Config approval, setup and network checks, context mounts, credential grants, private HTTP, the contract check, and the fork-pin and patched-tree notices all run on every attach. [`OQ-RO3`](../reference/report-tiers.md#why-its-this-way) owes those notices each time.
- **Never add a switch.** There is no config key or flag. Deleting the file is always safe.

The receipt adds no new trust. Whoever can write beside the pack tree can already rewrite the live record that an attach follows.

## 7. How it is observed

Both spans gain a `receipt` attribute: `hit`, `miss`, or `ineligible`. A miss also carries `receipt_reason`, one word from a fixed list: `absent`, `unreadable`, `version`, `checksum`, `unstampable`, `config-cache` (its entry is gone or unreadable), or the name of the first stamp row that differed. No value of an input is recorded. A write that was skipped or failed records its reason the same way, with five more words: `unlocked`, `fresh`, `too-large`, `write-failed`, and `ineligible`.

## 8. What this will and will not reach

**This design is not shown to reach `< 500 ms` alone.** The three data sets disagree on what is left once both spans are gone entirely, which is the best case:

| Data set | Attach | Both spans | Left without them |
| :--- | ---: | ---: | ---: |
| The request's host log, 2026-12-24 | about 1.0–1.2 s | 916–1,002 ms | about 0.1–0.2 s |
| [One trace](warm-and-attach-launch-speed-plan.md#evidence), 2026-12-24, less the early approval and runtime probe since removed | about 1.7 s | 976 ms | about 750 ms |
| [Three attaches](warm-and-attach-launch-speed-plan.md#measured-attach-after-s1s3) at `808a15efe`, 2026-12-25, median | 624 ms | 232 ms | about 390 ms |

The last row is the only one taken on current code. It ran in a nested jail on a loaded machine with 13 packs, so it is not a host time. In the second row, `launch.prepare_pack_pins` (302 ms) is the largest remainder.

The receipt also costs something: it still loads the config and stamps files. The plan therefore measures before and after and records the target as met or not met. A miss is a finding for the next design. It is not a reason to skip a gate in [§6](#6-what-it-must-never-do).

**Done looks like this:**

- A second unchanged attach reports `receipt=hit` on both spans. Its trace shows no pack resolution and no capability check, and once r7 is built, no booted-manifest load.
- Its terminal output matches a full-path attach's.
- Changing any one row of [§4.1](#41-the-rows), or damaging the file, reports `miss` with a reason, and the attach behaves as it does today.
- A commit to a clone's repo-relative source gives a `miss` and the same restart notice as today.
- After a host fact changes, the output is the same with a receipt as without one.

## 9. Alternatives considered

| Alternative | Verdict |
| :--- | :--- |
| Widen the existing config-cache key only | Rejected. It leaves the pack check, the larger span, untouched. |
| Stamp host facts, or ask them again on a match | Rejected here. The full path would still replay the config cache's old verdict ([§4.3](#43-host-facts-are-left-out)). |
| Stamp a clone's whole commit instead of each path | Rejected. Every unrelated commit in the clone would cost a full path. |
| Give no receipt to any pack with repo-relative sources | Rejected. It is safe, but one such pack would turn the receipt off for the whole jail. |
| Skip loading the config on a match | Rejected. Later steps need the merged value and its file locations. |
| Reload the booted packs on every match and never store them | Used as the first step ([§3.1](#31-built-in-steps)), not as the end. It needs no pack codec, but reloading manifests is part of the cost being removed. |
| Build the codec, every stamp row and the reuse as one change | Rejected. It is too large to review or build in one piece, and the codec is not needed to skip pack resolution. |
| Keep loaded packs in a long-lived host process | Rejected. It adds a daemon and its own staleness problem to save a file read. |
| Let the fresh launch write the first receipt | Rejected for now. It saves one full attach per jail, and would need the launch to run the attach's comparison. |
| Expire receipts after a time | Rejected. A stamp is right or wrong whatever its age. |

## 10. Risks

| Risk | Mitigation |
| :--- | :--- |
| A new validation input is added and not stamped | One table-driven test covers each stamp row. The stamp code carries a comment naming both checks it covers. This relies partly on review. |
| A host fact changes and the old verdict is repeated | Inherited from the config cache and not widened ([§4.3](#43-host-facts-are-left-out)). A test compares the output with and without a receipt. |
| A new pack field is not stored | The write-time comparison fails, so no receipt is written and the trace says why. |
| Stamping large local packs costs as much as it saves | The plan measures it. The full path walks the same files today. |
| A frequently changing input means no attach ever matches | `receipt_reason` names the row. |

## Decision Ledger

These are the designer's decisions, which the owner may overturn. The request itself asked for a fail-closed receipt per running jail, keyed by the live-tree record and an identity stamp, that falls back to the full path on any mismatch or corruption.

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| AR-D1 | One receipt per running jail, stored beside its pack tree and removed with it | 2026-12-25 | [§3](#3-what-the-receipt-holds-and-where-it-lives) | `r1`–`r2`, `r9` |
| AR-D2 | Packs are stored only if they decode back to exactly what was loaded | 2026-12-25 | [§3](#3-what-the-receipt-holds-and-where-it-lives) | pending `r7` |
| AR-D3 | The stamp covers every input except host facts; an input that cannot be stamped means no receipt | 2026-12-25 | [§4](#4-the-stamp) | `r3`, `r8`, `r6`, `c0335f7a0` |
| AR-D4 | The config is still loaded on every attach; the receipt replaces only the check | 2026-12-25 | [§5.1](#51-the-config-check) | `r4` |
| AR-D5 | Each check compares the stamp itself, at the moment it uses the receipt | 2026-12-25 | [§5.2](#52-the-pack-check) | `r10`, `r4` |
| AR-D6 | Only an attach writes, under the launch lock, on Podman and Apple Container alike | 2026-12-25 | [§5.3](#53-writing) | `r9` |
| AR-D7 | No gate, notice, or disclosure is skipped, and there is no switch | 2026-12-25 | [§6](#6-what-it-must-never-do) | `r10`, `r4` |
| AR-D8 | `< 500 ms` is measured and reported, not promised | 2026-12-25 | [§8](#8-what-this-will-and-will-not-reach) | `r5` (`c0335f7a0`) |
| AR-D9 | Repo-relative sources are stamped path by path, with the manifest on disk that lists them | 2026-12-25 | [§4.2](#42-sources-outside-the-packs-directory) | `r6` |
| AR-D10 | Host facts keep the config cache's existing gap, and a match never skips full validation where that cache would not | 2026-12-25 | [§4.3](#43-host-facts-are-left-out) | `r4` |
| AR-D11 | The pack codec encodes `origDecl`, `sourcedSkills`, path-backed `projectionSource`/`embeddedMetadata`, and lossless `packdecl` manifests (via `internal/packdecl`); `embed.FS` and other non-path `fs.FS` sources are explicitly refused | 2026-12-25 | [§3](#3-what-the-receipt-holds-and-where-it-lives) | pending `r7` |
| AR-D12 | The config row lists the files each attach's own load read, not the files it missed; the writer's second stamp takes that list from a fresh load | 2026-12-25 | [§4.4](#44-how-the-config-row-is-gathered) | `r9`, `r4` |
| AR-D13 | The receipt is built in steps: first it reloads the booted packs and covers shipped and simple local packs, then it covers every pack source, then it stores the booted packs. Configured packs are never stored, only their names and loophole names | 2026-12-25 | [§3.1](#31-built-in-steps) | `r1`–`r4`, `r6`, `r8`–`r10` (`r7` pending) |
| AR-D14 | Designer's decision (owner may overturn): widen r9 to isolate `packHome(t)` in `internal/cli/run/packselection_test.go` via `t.Cleanup(packRecordScope())` and entry resets (`loopholes.ResetPackModules()`, `loopholes.ResetPackSupersessions()`, `jailcontent.SetPackSkillDirs(nil)`, `jailcontent.SetPackSkillTargets(nil)`, `jailcontent.SetLSPServers(nil)`), verified with the shuffled `TestLaunchBannerQualifiesAGatedEnvVariable` / `TestAnApprovedLegacyWorkspaceLaunchesWithNoPrompt` pair, rather than patching individual leaking tests or raising a `trunk` obstacle | 2026-12-25 | [Plan r9](attach-receipt-plan.md#task-r9-write-the-receipt) | `r9` |
