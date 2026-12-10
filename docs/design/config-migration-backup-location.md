---
title: "Where `yolo config migrate` keeps workspace backups: beside the file or under `.yolo/`"
date: 2026-12-10
status: draft
stage: DESIGN
next: "Owner ruling on OQ-MB1 and OQ-MB2"
tags: [config, migration, git, workspace, design]
summary: "Evaluates moving workspace-scope `.pre-migrate` backups from the tracked repository root into `.yolo/` against standing migration rulings (`RC-D35`, `RC-D41`, `RC-D71`, `RC-D75`)."
design-audit:
  content-sha256: "fea28ee20e25f3c05ef8a88998cf293ee9ad38406026d244858e9bdfb866ddcb"
  open-oqs:
    - OQ-MB1
    - OQ-MB2
---

# Where `yolo config migrate` keeps workspace backups: beside the file or under `.yolo/`

**Status:** 2026-12-10. Draft proposal prompted by Flapboard ticket `YOLO-JAIL-35` (operator request); nothing built. Standing rulings verified against `7ebac43d8`.

> **In short.** Keeping `yolo-jail.jsonc.pre-migrate` beside `yolo-jail.toml` leaves an untracked backup file in the repository root until the user deletes it, whereas moving workspace backups into `.yolo/` reverses four standing owner rulings (`RC-D35`, `RC-D41`, `RC-D71`, `RC-D75`) that mandate one uniform beside-the-file rule across all scopes.

**Why it matters.** After `yolo config migrate` converts a tracked `yolo-jail.jsonc` to `yolo-jail.toml`, `git status` shows an untracked `yolo-jail.jsonc.pre-migrate` in the repository root, forcing every commit to avoid staging it until the user deletes it by hand.

**Cost.** Moving workspace backups under `.yolo/` splits backup placement between workspace-scope files and user-scope files, updates the launch offer and report wording, and changes how came-back detection and symlink moves behave for workspace configs.

**Needs your ruling:** [OQ-MB1](#OQ-MB1), [OQ-MB2](#OQ-MB2).

**Reads with:** [`config-migration.md`](config-migration.md) (the accepted migration design), [`config/rulings.md`](../reference/config/rulings.md) (standing rulings `RC-D34`, `RC-D35`, `RC-D41`, `RC-D45`, `RC-D70`, `RC-D71`, `RC-D75`).

---

## 1. The problem and the collision

In a git-tracked workspace, migrating `yolo-jail.jsonc` to `yolo-jail.toml` leaves:

```sh
$ git status --short
 D yolo-jail.jsonc
?? yolo-jail.jsonc.pre-migrate
?? yolo-jail.toml
```

Ticket `YOLO-JAIL-35` asks yolo to store migration backup files under `.yolo/` (which is already gitignored in initialized workspaces) rather than in the tracked repository root.

That request directly collides with four standing owner rulings in [`config/rulings.md`](../reference/config/rulings.md):

- **[RC-D35](../reference/config/rulings.md#RC-D35)** (2026-10-30): ruled the launch offer wording verbatim — *"Converting keeps each original next to it, e.g. config.jsonc.pre-migrate."*
- **[RC-D41](../reference/config/rulings.md#RC-D41)** (2026-11-01): *"I ruled that the symlinks themselves would be moved. I did want to write a normal non-linked file, because we can't know how their dotfiles work or if it is like mine. just do the dumb thing."* Moving a symlink to `<name>.pre-migrate` in the same directory preserves any relative target unchanged.
- **[RC-D71](../reference/config/rulings.md#RC-D71)** (2026-11-07): `yolo config migrate` writes no `.gitignore` or `.git/info/exclude` entry; when git ignored an old name and does not ignore its new name or `<name>.pre-migrate` backup, the plan and report print the ignore line for the user to add.
- **[RC-D75](../reference/config/rulings.md#RC-D75)** (2026-11-24 / 2026-11-25): *"config migrate should always make the backup. we don't detect environmental things for this. just move the file, write the new one. always."*

Two downstream mechanisms also depend on `<name>.pre-migrate` sitting beside the original:

- **Came-back detection ([RC-D70](../reference/config/rulings.md#RC-D70)):** `cameBackAfterMigration` (`internal/config/newreadableconfig.go`) checks `<legacy>.pre-migrate` beside a colliding legacy file to tell whether a dotfiles manager or checkout restored a file that `yolo config migrate` already converted.
- **Journaled commit moves ([RC-D45](../reference/config/rulings.md#RC-D45)):** `stepBackup` and `stepReplace` (`internal/configmigrate/journal.go`) use same-directory rename, hard-link, and symlink steps so an interrupted commit always rolls forward cleanly.

## 2. Proposed behavior if workspace backups move under `.yolo/`

If the owner approves moving workspace backups under `.yolo/` ([OQ-MB1](#OQ-MB1)), the design settles the remaining mechanics as follows (designer proposal, subject to owner revision):

1. **Scope boundary.** Only workspace-scope files (files inside the workspace tree being migrated) use `.yolo/`. User-scope files (`~/.config/yolo-jail/config.jsonc`, user includes, `--user-layer` files outside the workspace) keep `<name>.pre-migrate` beside each original, because they have no workspace `.yolo/`.
2. **Always create `.yolo/` when needed.** Consistent with [RC-D75](../reference/config/rulings.md#RC-D75) (no environmental detection that changes backup placement), migrating a workspace file creates `.yolo/` through the workspace state-dir guard if it does not exist yet, rather than falling back to the repository root before a first launch.
3. **Journaled commit and crash recovery ([RC-D45](../reference/config/rulings.md#RC-D45)).** Before writing the journal, the commit ensures the backup directory exists and is synced. Because `.yolo/` lies inside the workspace, rename and hard-link moves stay on the same filesystem in the normal case; if `.yolo/` is on another filesystem (cross-device `EXDEV`), staging fails cleanly before the journal is written rather than half-moving originals.
4. **Came-back detection ([RC-D70](../reference/config/rulings.md#RC-D70)).** `cameBackAfterMigration` checks both the new `.yolo/` backup path (for workspace files) and the legacy beside-the-file `<name>.pre-migrate` path (for user files and already-migrated workspaces).
5. **Gitignore hints ([RC-D71](../reference/config/rulings.md#RC-D71)) and offer wording ([RC-D35](../reference/config/rulings.md#RC-D35)).** `planIgnores` (`internal/configmigrate/gitignore.go`) continues to run `gitexclude.Check` on each backup path: when `.yolo/` is already gitignored, no backup ignore hint is emitted; when `.yolo/` is not ignored, the existing hint names the backup path without editing any ignore file. The launch offer and closing report name the actual backup location(s) instead of claiming every original is kept next to its file.

## 3. Open questions

1. 💬 **OQ-MB1: Should workspace-scope `yolo config migrate` backups move under `.yolo/`, or stay beside each original file as standing rulings specify?**

   A tracked `yolo-jail.jsonc` migrated to `yolo-jail.toml` currently leaves an untracked `yolo-jail.jsonc.pre-migrate` in the repository root, matching [RC-D35](../reference/config/rulings.md#RC-D35), [RC-D41](../reference/config/rulings.md#RC-D41), [RC-D71](../reference/config/rulings.md#RC-D71), and [RC-D75](../reference/config/rulings.md#RC-D75).

   - **Option A — Move workspace-scope backups under `.yolo/`:** Keeps `git status` clean of untracked `.pre-migrate` files in the repo root; user-scope files stay beside their originals. Amends [RC-D35](../reference/config/rulings.md#RC-D35), [RC-D41](../reference/config/rulings.md#RC-D41), [RC-D71](../reference/config/rulings.md#RC-D71), and [RC-D75](../reference/config/rulings.md#RC-D75) for workspace-scope files.
   - **Option B — Keep backups beside each original file (decline `YOLO-JAIL-35`):** Preserves one uniform rule across all scopes and one-`mv` rollback; users delete `yolo-jail.jsonc.pre-migrate` after verifying `yolo-jail.toml`.

   <!-- vantage: question id=OQ-MB1 leaning="Option A — move workspace-scope backups under .yolo/ so tracked repositories stay clean without editing git ignore files." -->

   _Leaning:_ Option A — move workspace-scope backups under `.yolo/` so tracked repositories stay clean without editing git ignore files.

   **Answer:**
   > _(empty — fill in when decided)_

2. 💬 **OQ-MB2: If workspace backups move under `.yolo/`, what layout should they use, and how should symlinked workspace files behave?**

   A workspace can have root configs (`yolo-jail.jsonc`, `yolo-jail.local.jsonc`), subdirectory includes (e.g. `a/extra.jsonc` and `b/extra.jsonc`), and symlinked configs ([RC-D41](../reference/config/rulings.md#RC-D41)). Moving a relative symlink into a deeper directory changes what its relative target resolves to, though keeping its exact link text still records its original target for [RC-D70](../reference/config/rulings.md#RC-D70).

   - **Option A — Mirrored `.yolo/pre-migrate/<relpath>.pre-migrate` for all workspace files, symlinks included (keeping link text unchanged):** Collision-free for subdirectory includes and deterministic for came-back detection.
   - **Option B — Workspace-root files only, flat as `.yolo/<name>.pre-migrate`; subdirectory includes and symlinks stay beside their originals:** Narrowest change, avoids changing relative symlink resolution.

   <!-- vantage: question id=OQ-MB2 leaning="Option A — mirrored .yolo/pre-migrate/<relpath>.pre-migrate for all workspace files, keeping symlink text unchanged." -->

   _Leaning:_ Option A — mirrored `.yolo/pre-migrate/<relpath>.pre-migrate` for all workspace files, keeping symlink text unchanged.

   **Answer:**
   > _(empty — fill in when decided)_
