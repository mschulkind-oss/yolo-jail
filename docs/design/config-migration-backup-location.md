---
title: "Where `yolo config migrate` keeps workspace backups: beside the file or under `.yolo/`"
date: 2026-12-26
status: in-review
stage: DESIGN
next: "Owner ruling on OQ-MB1: keep the shipped `.yolo/pre-migrate/` place for workspace originals, or put them back beside each file"
tags: [config, migration, git, workspace, design]
summary: "Since v0.22.0 a migrated workspace keeps its original config files under `.yolo/pre-migrate/`, built from an operator request with no owner ruling, while four rulings still describe `<name>.pre-migrate` beside each file. Records what ships, settles the layout, lists what each answer still needs, and asks the owner to keep or revert (OQ-MB1)."
design-audit:
  content-sha256: "71dbedc831a507383a9354cbe748d91df1b6660b7a036757c22221f9b1094964"
  open-oqs:
    - OQ-MB1
---

# Where `yolo config migrate` keeps workspace backups: beside the file or under `.yolo/`

**Status:** 2026-12-26. The move under `.yolo/pre-migrate/` is built (`39c0b4a41`, 2026-12-15) and
has shipped since v0.22.0. No owner ruling is recorded for it. Tree facts verified at `dca391990`.

> **In short.** The shipped place is the better one, because it keeps a leftover file out of every
> `git status`. But it changes a rule the owner wrote, so it stays provisional until the owner
> keeps it or reverts it.

**Why it matters.** The code, the user guide and the changelog say one thing, and four rulings say
another. Until one side changes, the next person to touch the migration cannot tell which is right.

**Cost.** Keeping the new place means originals live in two places: under `.yolo/pre-migrate/` for
workspace files, beside the file for user files.

**Start at [§5](#5-open-question)**, the one decision. [§4](#4-what-done-looks-like) lists the work
each answer leaves.

**Needs your ruling:** [OQ-MB1](#OQ-MB1).

**Reads with:** [`config-migration.md`](config-migration.md) (the accepted migration design) and
[`config/rulings.md`](../reference/config/rulings.md) (the standing rulings).

---

**Terms used below.**

- **Original**: a config file, or the symlink standing in for one, as it was before the migration.
  The migration keeps it as the backup.
- **Workspace file**: a config file inside the workspace being migrated, outside its `.yolo/`
  directory.
- **User file**: any other config file, such as `~/.config/yolo-jail/config.jsonc`, a file it
  includes, or a `--user-layer` file outside the workspace.
- **Rewrite in place**: a file already in TOML that the migration edits under its own name, for
  example to respell a renamed pack.
- **Journal**: the list of file moves the migration writes before the first move and removes after
  the last, so that an interrupted run can be finished
  ([RC-D45](../reference/config/rulings.md#RC-D45)).

## 1. The request and the rulings it changes

Before `39c0b4a41`, migrating a tracked `yolo-jail.jsonc` left this:

```console
$ git status --short
 D yolo-jail.jsonc
?? yolo-jail.jsonc.pre-migrate
?? yolo-jail.toml
```

An operator request (`YOLO-JAIL-35`) asked yolo to keep the backup under `.yolo/`, which git already
ignores, so that nobody has to avoid staging it.

Four rulings describe one rule for every file, `<name>.pre-migrate` beside it:

| Ruling | What the owner said | What it says about the place |
| :--- | :--- | :--- |
| [RC-D35](../reference/config/rulings.md#RC-D35), 2026-10-30 | The offer's words, including *"Converting keeps each original next to it, e.g. config.jsonc.pre-migrate."* | **In the owner's own words** |
| [RC-D41](../reference/config/rulings.md#RC-D41), 2026-11-01 | *"I ruled that the symlinks themselves would be moved. […] just do the dumb thing."* | In the row's text, not the quote |
| [RC-D71](../reference/config/rulings.md#RC-D71), 2026-11-07 | *"I don't want to edit the user's git exclude for them on migrate. remove that."* | In the row's text, not the quote |
| [RC-D75](../reference/config/rulings.md#RC-D75), 2026-11-25 | *"config migrate should always make the backup. we don't detect environmental things for this. just move the file, write the new one. always."* | In the row's text, not the quote |

The new place keeps what those quotes decide: a backup is always made, a link moves as a link, and
no ignore file of the user's is edited. What it changes is the place, and RC-D35 states that in the
owner's words. That is why the question goes to the owner and is not settled here.

## 2. What ships today

1. **Place.** A workspace file's original goes to
   `<workspace>/.yolo/pre-migrate/<path in the workspace>.pre-migrate`. A user file's original stays
   beside it as `<name>.pre-migrate` (`BackupPath`, `internal/configmigrate/plan.go`).
2. **No fallback to the repository root.** If the workspace has no `.yolo/` yet, the migration
   creates it.
3. **Links.** A linked workspace config moves under `.yolo/pre-migrate/` as a link, with its text
   unchanged. A *relative* link usually points nowhere from there. Moving it back makes it work
   again.
4. **Links rewritten in place.** The file the link points at is edited and the link stays. If that
   file is inside the workspace, its original goes under `.yolo/pre-migrate/`.
5. **`.yolo/` on another filesystem.** A hard link cannot cross filesystems, so the original is
   copied with its permission bits, synced, and only then removed (`linkNoReplace`,
   `internal/configmigrate/apply.go`; `TestCrossDeviceBackupAndReplaceFallback`). The migration
   needs no check for this beforehand and does not refuse.
6. **An old file that returns.** If a dotfiles tool restores a converted file, the launch still
   says that it came back ([RC-D70](../reference/config/rulings.md#RC-D70)). It looks for the
   original beside the file, then under `.yolo/pre-migrate/` in each directory above it.
7. **Wording.** The offer keeps RC-D35's sentence when only user files convert, and names
   `.yolo/pre-migrate/` when workspace files do.

`TestConfigMigrateAndSetLeaveOnlyTheirChangesInGitStatus` pins the result the request asked for: no
backup appears in `git status`.

### 2.1 Going back takes two moves

Restoring the original is not the same as undoing the migration. The converted file has to move
aside first:

```sh
mv yolo-jail.toml yolo-jail.toml.backup
mv .yolo/pre-migrate/yolo-jail.jsonc.pre-migrate yolo-jail.jsonc
```

- **With the second move alone,** both formats sit side by side and the next launch refuses,
  because yolo reads only one config format.
- **If the original is copied back instead of moved,** the launch says the old file came back after
  the migration, and advises removing it.
- **To undo a whole migration,** make both moves for every file its closing report lists. The order
  also covers a file rewritten in place, where the converted file holds the original's name.
- **The next launch may ask to approve the config again,** because the migration respelled the
  approval record to match the new files, and moving files back does not respell it again.

These steps are the same wherever the original is kept. Only the path in the second move changes.

### 2.2 What a refusal leaves behind

The migration prepares in this order: it stages each converted file under a hidden name beside its
destination, prepares the backup directories, writes the journal, then makes the moves. If it stops
before the journal is written:

| | State after the refusal |
| :--- | :--- |
| Config files, in the workspace and in the user's home | Unchanged, byte for byte. A link keeps its text |
| Journal | Not written, so launches do not refuse |
| Staged files | Removed |
| Converted files and backups | None exist |
| `.yolo/` | **May have changed.** It may now exist, along with `pre-migrate/` and empty directories inside it. Its `.gitignore` and `README.md` may have been written, or refreshed where the text was yolo's own |

The `.yolo/` changes stay ([PMB-D2](#PMB-D2)). They are what any launch would write, and the next run
uses them. A `.gitignore` the user edited is never touched (`EnsureWorkspaceStateDir`,
`internal/paths/paths.go`).

## 3. What the build still gets wrong

Both gaps matter only if the new place is kept. Reverting removes them.

1. **One sentence names the wrong place.** For a link rewritten in place, the launch offer says
   *"the original is kept beside the target as …"* and then prints a path under
   `.yolo/pre-migrate/` when the target is inside the workspace
   (`internal/cli/run/migrateoffer.go`). The closing report's sentence is correct.
2. **The ignore hint assumes `.yolo/` is ignored.** When git ignored an old file and does not ignore
   its backup, RC-D71 has the migration name the line to add. The build skips that check for every
   backup under `.yolo/pre-migrate/` (`planIgnores`, `internal/configmigrate/gitignore.go`). The
   assumption fails where the user has edited or emptied `.yolo/.gitignore`. There, the backup of a
   private `yolo-jail.local.jsonc` can be committed with no warning.

> [!WARNING]
> Asking git about the backup path at planning time is not enough to fix the second gap. In a
> workspace that has never launched, `.yolo/.gitignore` does not exist until the migration prepares
> its directories, so git would answer "not ignored" and the hint would be false.
> [PMB-D3](#PMB-D3) gives the rule.

## 4. What done looks like

### 4.1 If the new place is kept

- **Rulings.** A new row records the owner's words and amends RC-D35, RC-D41, RC-D71 and RC-D75 for
  workspace files only. RC-D70's row says where the original is looked for.
- **Migration design.** [`config-migration.md` §1](config-migration.md#1-what-youd-see) and
  [§4](config-migration.md#4-what-yolo-config-migrate-does) show both places.
- **The wrong sentence.** For a link rewritten in place, the offer says where the original really
  goes. A test covers a target inside the workspace and one outside it.
- **The ignore hint** follows [PMB-D3](#PMB-D3). Tests cover three workspaces: no `.yolo/` yet (no
  hint), yolo's own `.yolo/.gitignore` (no hint), and an emptied one (the hint names the backup).
- **Refusals** keep the contract in [§2.2](#22-what-a-refusal-leaves-behind). A test makes the
  directory preparation fail, for example with a symlink at `.yolo/pre-migrate`, and checks every
  row of that table except the last. It does not require `.yolo/` to be untouched. The error says
  that no config file was changed, where today it says *"nothing was changed"*.

### 4.2 If the originals go back beside each file

- **Place and wording.** Every new backup is `<name>.pre-migrate` beside its original. The offer
  uses RC-D35's sentence for every file. The tests that pin `.yolo/pre-migrate/` pin the old place
  instead.
- **User guide.** [`legacy-jsonc-config.md`](../../userguide/guides/legacy-jsonc-config.md) stops
  sending readers to `.yolo/pre-migrate/` for new migrations, in the same change as the code. It
  keeps one sentence saying that a workspace migrated by v0.22.0 or any later release before the
  revert still has its originals there.
- **Command help.** `yolo config migrate --help` names the old place again.
- **Workspaces already migrated.** Their originals are not moved. The launch keeps looking under
  `.yolo/pre-migrate/` for a file that came back.
- **Release note.** The changelog says that new workspace backups sit beside the file again.
- **This document** records the ruling. The four rulings stand as written.

## 5. Open question

1. 💬 **OQ-MB1: After a project's config is converted, should the old file be kept out of sight in `.yolo/pre-migrate/`, or beside the new one?**

   Dana's repository tracks `yolo-jail.jsonc`, and Dana runs `yolo config migrate`. Since v0.22.0,
   `git status` shows the old file deleted and `yolo-jail.toml` added, and the original is in
   `.yolo/pre-migrate/`, which git ignores. Before that, the original sat in the repository root as
   an untracked file until Dana deleted it. On 2026-10-30 you wrote the sentence the offer prints:
   *"Converting keeps each original next to it, e.g. config.jsonc.pre-migrate."* The move was built
   from an operator's request without asking you, so your sentence and the program now disagree for
   project files.

   - **A — Keep it in `.yolo/pre-migrate/`.** Dana commits without stepping around a leftover file.
     The closing report says where the original is, but Dana will not see it by listing the folder,
     and deleting `.yolo/` deletes it. Files in Dana's home config still keep theirs beside them, so
     there are two places to know. Two small fixes remain: one wrong sentence and one missing
     warning.
   - **B — Put it back beside the new file.** There is one rule everywhere, in your words, and Dana
     sees the original next to its replacement. It shows in `git status` until Dana deletes it. The
     change is undone after three releases, and projects converted in between keep their originals
     in `.yolo/`.

   <!-- vantage: question id=OQ-MB1 leaning="A (Keep it in .yolo/pre-migrate/) — the backup is rarely needed and commits are constant, so it should not be in the way of every commit." -->

   _Leaning:_ A (Keep it in .yolo/pre-migrate/) — the backup is rarely needed and commits are constant, so it should not be in the way of every commit.

   **Answer:**
   > _(empty — fill in when decided)_

## 6. Decision Ledger

Every row is the designer's decision, not an owner ruling, and the owner may overturn it. All of
them apply only if [OQ-MB1](#OQ-MB1) keeps the new place.

| ID | Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="OQ-MB2"></a>[OQ-MB2](#OQ-MB2) | *Designer's decision.* **Originals mirror their path in the workspace, `.yolo/pre-migrate/<path>.pre-migrate`, and links follow the same rule with their text unchanged.** Rejected: a flat `.yolo/<name>.pre-migrate` for root files only, with includes and links left beside their files. It leaves the leftover file in `git status` for those, and a flat name would collide for `a/extra.jsonc` and `b/extra.jsonc` if includes were added later | 2026-12-26 | [§2](#2-what-ships-today) | ✅ `TestWorkspaceMigrationBackupsGoUnderDotYolo`, `TestWorkspaceMigrationSymlinkBackupPreservesLinkTextUnderDotYolo` |
| <a id="PMB-D1"></a>PMB-D1 | *Designer's decision, recording the build.* **A `.yolo/` on another filesystem gets a synced copy, not a refusal.** Rejected: testing for it before the journal is written and refusing, which would stop a migration that can finish safely | 2026-12-26 | [§2](#2-what-ships-today) item 5 | ✅ `5cbc01f06`, `TestCrossDeviceBackupAndReplaceFallback` |
| <a id="PMB-D2"></a>PMB-D2 | *Designer's decision.* **A refusal before the journal leaves every config file unchanged and no journal, but leaves `.yolo/` as prepared, and the error claims only that no config file was changed.** Rejected: removing what the preparation created, because a launch running at the same time may already be using it | 2026-12-26 | [§2.2](#22-what-a-refusal-leaves-behind) | Behavior ✅; error wording and test — |
| <a id="PMB-D3"></a>PMB-D3 | *Designer's decision.* **The ignore hint for a workspace backup answers for the state after preparation.** A `.yolo/.gitignore` that is absent, or whose text yolo shipped, counts as ignoring the backup, because preparation writes the current text. With any other `.yolo/.gitignore`, git is asked, and RC-D71's rule applies unchanged. Without git there is no hint for these backups, as today | 2026-12-26 | [§3](#3-what-the-build-still-gets-wrong) item 2 | — |
