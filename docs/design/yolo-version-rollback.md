---
title: "Going back to a yolo that worked: every install already keeps the last three"
date: 2026-12-23
status: draft
stage: DESIGN
next: "Owner ruling on OQ-RB1, OQ-RB2 and OQ-RB3"
tags: [design, rollback, install, launch, recovery, storage]
summary: "A `yolo versions` command that lists the yolo installs still on this machine beside this workspace's past launches, launches once with an older one, or makes an older one the installed yolo again. Built on the existing flake-bundle generations; agent versions, per-project pins and retention are open."
vantage:
  status-chip: true
design-audit:
  content-sha256: "df57f39e3976f2339984e60f45556aa3f90c5c67ec41618d6e440ce0a022a282"
  open-oqs:
    - OQ-RB1
    - OQ-RB2
    - OQ-RB3
---

# Going back to a yolo that worked: every install already keeps the last three

**Status:** 2026-12-23. Draft from a filed request; nothing built. Tree facts verified at `2068dd8f6`. MEASURED at `d51fea583501`: an older install's own launcher finds its own files after the active link has moved ([§2](#2-what-exists-today)). UNMEASURED: a real jail launched that way.

> **In short.** Each `just install` leaves a complete, self-matching yolo on disk, host launcher included, so going back is a matter of choosing one and running it. What is missing is a command that lists them, says which ones this project launched with, and runs the one you pick.

**Why it matters.** When an upgrade breaks a workflow, the way back today is to find the old commit, check it out and install it again.

**The shape.** One host command, `yolo versions`, with three forms: list, `run` (one launch), and `use` (until the next install).

**Cost.** One new command family, one new field on a launch event, and more disk if [OQ-RB3](#OQ-RB3) keeps more installs (about 150 MB each).

**Start at [§3](#3-the-proposal).** The rest follows from the generation being the unit.

**Needs your ruling:** [OQ-RB1](#OQ-RB1), [OQ-RB2](#OQ-RB2), [OQ-RB3](#OQ-RB3).

**Reads with:** [`self-update.md`](../reference/self-update.md) (install channels), [`jail-history.md`](../reference/jail-history.md) (the event record), [`patched-forks.md`](../reference/patched-forks.md) (recovery hatches for agent builds), [`image-retention.md`](../reference/image-retention.md) (why old images are not kept).

---

## 1. Scope

The request asks for three things: list recent installs and past working launches, roll back or launch once with a chosen one, and consider the same for captured agent and pack versions. It names YOLO-JAIL-16 as the kind of break it means. In the tree that ticket is a launch that switched pi to a new Copilot route when the host had no login for it (`TestCopilotBridgeURLWithheldWhenHostCopilotAuthNotLoggedIn` in `internal/cli/run/wirebridgepack_test.go`).

**Terms:**

- **Generation** — one immutable staged install under `~/.local/share/yolo-jail/flake-bundles/<stamp>/`. An existing term, owned by `internal/flakebundle`. It is not a container image and holds no project state.
- **Active generation** — the one the `flake-bundle` symlink names. A running jail can be on another.
- **Chosen version** *(coined here)* — the install a person names to `yolo versions run` or `use`: a generation, a Homebrew keg (one installed version's folder) or a development bundle. It is not a project setting.

**Not covered:**

- Automatic rollback of any kind ([RB-D3](#RB-D3)).
- Undoing changes to config, credentials, agent history or project files.
- Downloading or rebuilding a version that is no longer on disk.

## 2. What exists today

| Piece | State today | Evidence |
| :--- | :--- | :--- |
| Host launcher for each generation | **Present.** Each generation holds `bin/<os>-<arch>/yolo`, and the installed launcher is a copy of that file. No separate store of host binaries is needed | `assembleBundle` in `tools/deploy/bundle.go`; [OQ-IP2](../reference/self-update.md#OQ-IP2) |
| An old launcher finding its own files | **Works.** It looks for the generation with its own snapshot identity when the active one differs | `resolveMatchingGeneration` in `internal/reporoot/reporoot.go` |
| How many are kept | The active one and the two newest others, plus any in use by a running jail or process, plus any under an hour old | `FlakeBundleKeep`, `GenerationGrace` in `internal/flakebundle/flakebundle.go`; [BGC-D5](../reference/bounded-pack-and-snapshot-gc/README.md#BGC-D5) |
| Homebrew | `yolo update` keeps the old keg until a `brew cleanup` | `BrewKeepOldKegEnv` in `internal/selfupdate/apply.go` |
| Which version a launch used | `launch.started` records the version string, not the snapshot identity. Two builds of one dirty tree share a version string | `recordLaunchOutcome` in `internal/cli/run/launchrecord.go`; [`self-update.md`](../reference/self-update.md#version-identity) |
| Whether it worked | `boot.ready`, `boot.refused`, `launch.done` with its exit code, and `jail.ended` | [Event catalogue](../reference/jail-history.md#event-catalogue) |
| Older agent builds | `YOLO_USE_CACHED_GOOD` runs an older good build, for patched forks and extensions only. The capture store otherwise keeps one build per selection | [Recovery hatches](../reference/patched-forks.md#85-recovery-hatches); [`agent-cli-copies.md`](../reference/agent-cli-copies.md) |

**The measurement (2026-12-23).** Two generations were laid out in a throwaway home with the active link on the second. The first one's own `yolo check` passed, naming its own `flake.nix`. With the first moved out of the generations folder, the same binary refused, saying the installed files "were built for a different yolo".

**Rulings that bound the design:**

- **Nothing in yolo reads the event record to make a decision** ([JH-D2](../reference/jail-history.md#JH-D2)). The jail can write that file, so it may inform a person and never select a binary.
- **A failed build never falls back to an older one by itself** ([OQ-PPX3](../reference/pi-extensions.md#OQ-PPX3)): *"we don't want to automatically roll back to some other version because warnings may be missed"*. That ruling is about agent builds; this design holds yolo itself to it.
- **Superseded images are not kept to go back to** ([OQ-LS3](../reference/image-retention.md#why-its-this-way)). An older yolo may have to rebuild its image.

## 3. The proposal

Every decision here is the designer's and the owner may overturn it. The three questions in [§6](#6-open-questions) are left open.

### 3.1 Listing

```console
$ yolo versions
Installed yolo versions on this machine (newest first):
  ID                      VERSION                 LAST LAUNCH HERE   BOOTED  ENDED
* 20261223T091502Z-4121   0.24.0+12.g1a2b3c4d5e6f today 09:20        yes     exit 1
  20261221T170344Z-9907   0.24.0+3.g9f8e7d6c5b4a  Dec 22 18:41       yes     exit 0
  20261219T112010Z-3310   0.23.0+105.gd51fea583501 never             -       -
* = the installed yolo

Launch once with one:   yolo versions run <ID>
Install one again:      yolo versions use <ID>
```

- **Rows come from the disk**, never from the event record. A generation that fails bundle validation is listed as `incomplete` and cannot be chosen.
- **The last three columns come from this workspace's event record** and only inform. yolo prints what happened and never the word "good": a launch can boot, exit 0 and still have broken the workflow.
- **Matching.** `launch.started` gains the snapshot identity. An older event is matched by version string; when that fits several rows, each shows `unclear`. A missing record, or a launch with no boot event, shows `-`.
- **A past launch whose version is gone** is listed below the table with its version string and "no longer on this machine".
- **Outside a workspace** the three columns are left out. `--json` carries the same facts.
- With one version on disk, it prints that row and says there is nothing older to go back to.

### 3.2 Launching once

`yolo versions run <ID> [launch arguments]` replaces itself with the chosen version's own launcher and passes the arguments through unchanged, so `yolo versions run <ID> host -- claude` works at the host too. It changes no installed file, and the next plain `yolo` is the installed one.

1. **Resolve** the ID by exact name or unique prefix. None or several matches refuses and prints the list.
2. **Hold it.** Under the lock the reaper's deletions take, update the generation's modification time and validate it. The reaper's one-hour grace then covers the gap until the jail or process is visible to it. If it is already gone, refuse and print the list.
3. **Check for a running jail.** If the arguments would start a jail and this workspace has one running, refuse and name `yolo stop`: the launch would attach to the running jail's binaries, not the chosen ones. If the runtime cannot say, refuse with its error.
4. **Compare the configured packs.** Ask both launchers for the effective config (`yolo config dump`) and compare the pack lists. If they differ, or the old launcher fails, refuse and name the difference. A yolo from before TOML config otherwise starts with no packs and no warning ([`config-migration.md`](config-migration.md#1-what-youd-see)).
5. **Say what is happening** in one line, naming both versions and that an image build may follow, then exec.

### 3.3 Going back until the next install

`yolo versions use <ID>` makes the chosen generation the installed yolo: it copies that generation's launcher over the running launcher's path by atomic rename, then moves the active link.

- **A crash between the two steps is safe**, because the copied launcher finds its own generation by identity.
- **Two at once** end with each file written whole by one of them, and a launcher that still finds its own generation.
- **Running jails are untouched**, as with an install.
- **Nothing is pinned.** The next `just install` replaces it as usual.
- **The way forward is printed**, by full path, because the older yolo may not have this command: `<generation>/bin/<os>-<arch>/yolo versions use <newer ID>`.

### 3.4 Channels and places

| Where | List | `run` | `use` |
| :--- | :--- | :--- | :--- |
| `just install`, Linux and macOS | generations | yes | yes |
| Homebrew | kegs still on disk | yes | refuses, naming `run`: Homebrew owns its links |
| Development launcher | development bundles | yes | refuses, naming `run`: the next run rebuilds from the checkout |
| Release archive | itself only | nothing older to run | refuses, naming the release download |
| Inside a jail | refuses, saying to run it on the host | refuses | refuses |

Podman, Apple Container and macos-user behave alike, since the chosen launcher starts its own backend. On macos-user the "running jail" is this workspace's live session.

### 3.5 Pointing people at it

When a jail's boot refuses and another valid version is on disk, the refusal's next steps include `yolo versions`. The condition reads the disk, not the event record.

## 4. Alternatives considered

| Alternative | Verdict |
| :--- | :--- |
| A separate store of old host launchers | Rejected: each generation already holds its matched launcher |
| Moving only the active link | Rejected: the newer launcher refuses files built for another yolo |
| Going back automatically after a failed launch | Rejected: it hides the failure ([OQ-PPX3](../reference/pi-extensions.md#OQ-PPX3)) |
| Marking a version "known good" from exit codes | Rejected: the breaks this is for often boot and exit cleanly |
| A `YOLO_*` variable instead of a command | Rejected: a variable cannot list what there is to choose |

## 5. Risks

| Risk | Handling |
| :--- | :--- |
| An older yolo lacks a later security fix | Host only, chosen by a person, named on every such launch |
| Machine-wide services are shared, and an older launcher meets newer ones | UNMEASURED. The build must launch an older generation beside a jail from the active one and check both keep their brokers |
| Files a newer yolo wrote are unreadable to an older one | The pack comparison covers config only. Other state is unsurveyed; the plan must list what each version writes under the shared storage |
| The old image is gone and must be rebuilt | Said before the launch. Image retention does not change |

**What done looks like.** After two installs, `yolo versions` shows both with this project's last launch of each. `yolo versions run <older>` starts a jail whose `yolo --version --full` prints the older snapshot identity, and a plain `yolo` afterwards starts the newer. `yolo versions use <older>` makes plain `yolo` the older one, and the printed command undoes it. Each refusal above names its next step.

## 6. Open questions

1. 💬 **OQ-RB1: When I go back to an earlier launch, should my agents go back too?**

   Sam's jail worked on Monday. On Tuesday Sam upgrades yolo, and the same launch also picks up a newer pi. Something breaks. Sam runs `yolo versions run` with Monday's yolo, and gets Monday's yolo with Tuesday's pi. If pi was the cause, nothing has improved, and yolo has no record of which pi Monday used.

   - **A — yolo only.** Sam sees yolo versions and nothing about agents. For a patched fork or extension, Sam can still use the existing `YOLO_USE_CACHED_GOOD`. For any other agent there is no way back.
   - **B — yolo first, agents second.** The first release goes back on yolo only, but each launch starts recording its agent and pack versions, so the list shows that pi changed too. A second release lets Sam pick an older agent build that is still on disk. Keeping those builds costs disk nobody has measured: today one build is kept for each.
   - **C — everything, config included.** Sam picks Monday's launch and gets Monday's yolo, agents, packs and config. Config edits made since are ignored for that launch, and Sam may have to approve the old config again.

   <!-- vantage: question id=OQ-RB1 leaning="B (yolo first, agents second) — the list can then show whether yolo or the agent changed, before we pay to keep old agent builds." -->

   _Leaning:_ B (yolo first, agents second) — the list can then show whether yolo or the agent changed, before we pay to keep old agent builds.

   **Answer:**
   > _(empty — fill in when decided)_

2. 💬 **OQ-RB2: Can one project stay on an older yolo while the others move on?**

   Sam has ten projects, and the new yolo breaks one. Sam can type `yolo versions run <ID>` for every launch of that project, or run `yolo versions use <ID>` and take all ten back. The request speaks of rolling back "a workspace", which could mean either.

   - **A — No per-project setting.** Sam retypes the longer command for that project until it is fixed. No project can be left behind unnoticed.
   - **B — A per-project pin.** Sam pins once, and plain `yolo` there uses the old version, printing a line at each launch that names the pin and how to remove it. Upgrades and security fixes skip that project until Sam does, and the pinned version stays on disk for as long.

   <!-- vantage: question id=OQ-RB2 leaning="A (No per-project setting) — a pin keeps a project off security fixes, and it can be added later if retyping proves painful." -->

   _Leaning:_ A (No per-project setting) — a pin keeps a project off security fixes, and it can be added later if retyping proves painful.

   **Answer:**
   > _(empty — fill in when decided)_

3. 💬 **OQ-RB3: How far back should I be able to go?**

   Sam installs yolo four times on Tuesday and finds on Wednesday that something broke. Sam runs `yolo versions` and sees only Tuesday's last three installs, because yolo keeps the installed one and the two before it. Monday's version, the one that worked, is already deleted. Each install takes about 150 MB on Linux (152 MB of binaries measured for one processor type).

   - **A — Keep three, as now.** No extra disk. Someone who installs often can go back a few hours; someone who installs monthly can go back months.
   - **B — Keep three, plus the last install of each of the past seven days that had one.** Sam finds Monday's version on Wednesday. At most seven more installs, about 1 GB, and only for people who install daily.
   - **C — Keep the last ten.** Simple to explain, up to about 1.5 GB for everyone who has installed ten times, and still only a day or two for a heavy installer.

   <!-- vantage: question id=OQ-RB3 leaning="B (Keep three, plus one per day for a week) — breaks are often noticed a day later, and only frequent installers pay for it." -->

   _Leaning:_ B (Keep three, plus one per day for a week) — breaks are often noticed a day later, and only frequent installers pay for it.

   **Answer:**
   > _(empty — fill in when decided)_

## 7. Decision ledger

All rows are designer decisions of 2026-12-23, reversible by the owner. None is an owner ruling.

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="RB-D1"></a>RB-D1 | The generation is the unit of rollback; no separate store of host launchers | 2026-12-23 | [§2](#2-what-exists-today) | — |
| <a id="RB-D2"></a>RB-D2 | One command family, `yolo versions`, with `run` and `use`; `run` passes its arguments to the chosen launcher unchanged | 2026-12-23 | [§3](#3-the-proposal) | — |
| <a id="RB-D3"></a>RB-D3 | Going back is always a person's explicit act, never automatic | 2026-12-23 | [§2](#2-what-exists-today) | — |
| <a id="RB-D4"></a>RB-D4 | The event record informs the list and selects nothing; `launch.started` gains the snapshot identity | 2026-12-23 | [§3.1](#31-listing) | — |
| <a id="RB-D5"></a>RB-D5 | `run` refuses over a running jail, and when the two launchers read different pack lists | 2026-12-23 | [§3.2](#32-launching-once) | — |
| <a id="RB-D6"></a>RB-D6 | `use` lasts until the next install and prints the way forward | 2026-12-23 | [§3.3](#33-going-back-until-the-next-install) | — |
