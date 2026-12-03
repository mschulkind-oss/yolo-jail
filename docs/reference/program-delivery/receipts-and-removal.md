---
title: "Program delivery: receipts, offline reconcile, and orphan removal"
status: current
stage: CURRENT
verified: 2026-12-03
verified_commit: d6e0b8df6
covers:
  - internal/entrypoint/receiptread.go
  - internal/entrypoint/reconcile.go
  - internal/entrypoint/catalog.go
  - internal/entrypoint/orphanremove.go
  - internal/entrypoint/bootsteps.go
  - internal/config/programs.go
  - internal/cli/programs.go
  - internal/macosuser/orchestrator.go
tags: [receipts, reconcile, orphans, autoprune, programs, reference]
summary: "How yolo records what a jail installed, compares receipts against disk offline, catalogs undeclared orphans from bytes minus declarations, and removes them explicitly or via user-scoped programs.autoprune."
---

# Receipts, offline reconcile, and orphan removal

**Status:** Verified 2026-12-03 against `d6e0b8df6`.

Every managed install leaves a receipt, every boot and `yolo programs ls` reconciles receipts and
catalogs orphans offline, and removal is an explicit act by default ([`OQ-PD4`](rulings.md#OQ-PD4),
[`OQ-PD7`](rulings.md#OQ-PD7), [`OQ-PD8`](rulings.md#OQ-PD8)).

---

## Receipts (`<workspace>/.yolo/receipts.jsonl`)

Every managed install yolo runs — npm launcher, installer launcher, capture materialize, and LSP
bootstrap — appends a JSON line to `<workspace>/.yolo/receipts.jsonl` recording declaration,
resolver, resolved identity (version or digest), landing path, act, and timestamp.

- It is a **per-workspace observation log** answering *what did this jail run?*
  ([`OQ-PD6`](rulings.md#OQ-PD6), [`OQ-PD19`](rulings.md#oq-pd19)).
- It is report-only; it never gates a launch ([`OQ-PD7`](rulings.md#OQ-PD7)).
- For `via: "installer"` captures, the capture store keeps a separate `capture-manifest.json` beside
  each entry ([`install-capture.md`](../install-capture.md)).

---

## Offline reconcile (`ReconcileInstalledPrograms`)

`ReconcileInstalledPrograms` (`internal/entrypoint/reconcile.go`) runs at boot alongside the orphan
catalog and on demand through `yolo programs ls` (`internal/cli/programs.go`). It performs three
pure-Go file-read comparisons with no subprocesses and no network access:

1. Each npm receipt's `resolved` version against the installed `package.json`.
2. Each installer receipt's `(size, sha256)` against a re-measure of its landing path.
3. The LSP sentinel (`~/.yolo-installed-lsps`) against what is actually present in `node_modules`
   and `$GOBIN`, in both directions.

A receipt-vs-disk mismatch prints a report naming `yolo pack update` to reassert the declaration
([`OQ-PD8`](rulings.md#OQ-PD8)). Reconcile never mutates disk (`TestReconcileTouchesNothing`).

---

## Orphan catalog and explicit removal

Dropping a pack removes its staged tree and generated launcher on the next launch, but **does not
auto-delete its installed program by default** ([`OQ-PD4`](rulings.md#OQ-PD4)).

**The candidate set is bytes minus declarations, never a record.** `InstalledOrphans`
(`internal/entrypoint/catalog.go`) compares what is on disk across the managed surfaces against what
the current launch declares. A leftover whose receipt or sentinel was lost is handled identically to
one with a record, and the catalog and removal act share one candidate function.

| Surface | Behavior |
| :--- | :--- |
| `yolo programs ls` | Read-only offline report: orphans with sizes, plus reconcile output |
| `yolo programs remove [NAME...]` | **Dry run** (default): prints every path it would unlink and exits |
| `yolo programs remove --apply [NAME...]` | Unlinks the planned paths (`--apply` matches `yolo prune`) |
| `programs.autoprune = true` | Boot removes cataloged orphans automatically; **default off, user-scope only** |

Load-bearing invariants of removal (`internal/entrypoint/orphanremove.go`):

- **Narrowing only:** passing `NAME...` narrows the orphan candidate set and can never widen it;
  naming a declared program exits 2 rather than producing an empty plan.
- **The plan is the announcement:** the plan enumerates the package directory, every
  `$NPM_CONFIG_PREFIX/bin` symlink resolving into it, and any `@scope` directory it empties;
  `--apply` unlinks exactly that set.
- **User-scope only:** `programs.autoprune` is read from user config only (`internal/config/programs.go`)
  and stays off on any malformed config, because a workspace config is agent-editable and autoprune
  deletes binaries out of the home.

---

## Autoprune boundaries

- **`$GOBIN` is excluded from `programs.autoprune` ([`OQ-PD20`](rulings.md#oq-pd20)):** `InstalledOrphans` keeps
  `OrphanGoBin` so `yolo programs ls` and explicit `yolo programs remove [--apply]` still report and
  can remove dropped `via: "source"` Go forks (whose `produces` may name `go/bin/<bin>`) and legacy
  `gopls` leftovers. `autopruneOrphans` filters out `OrphanGoBin` before `PlanOrphanRemovals` so
  boot autoprune never deletes user-installed `go install` binaries.
- **Confined roots on `macos-user` ([`OQ-PD28`](rulings.md#OQ-PD28)):** the macos-user bootstrap runs as the sandbox
  account outside Seatbelt, and its home directories link into the agent-writable workspace sidecar.
  `entrypoint.catalogConfinedOrphans` opens each managed directory component-by-component from the
  workspace's `.yolo` via `paths.OpenStateDirRoot` / `OpenStateSubdirRoot` (refusing symlinks), and
  only when the home link matches what the launch laid. If any root is refused, the boot prints the
  link and `sudo rm` fix and **removes nothing** (partial npm removal would strand bin links).
- **No `YOLO_` variable from `env_sources` ([`OQ-PD29`](rulings.md#OQ-PD29)):** neither the container boot nor the
  macos-user bootstrap accepts a `YOLO_` key from a composed `env_sources` file (which may include
  agent-writable workspace dotenv files), preventing a workspace file from enabling
  `YOLO_PROGRAMS_AUTOPRUNE=1` or redirecting other launcher contract variables
  (`entrypoint.launcherContractKey`).
