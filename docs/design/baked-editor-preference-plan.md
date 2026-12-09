---
title: "Remove baked neovim, VISUAL=nvim, vi/vim aliases, and host nvim-config mount: build hand-off"
date: 2026-12-09
tags: [plan, image, flake, core-floor, env, preferences]
summary: "Tree-grounded implementation hand-off for removing baked neovim from coreFloorNames and darwinpkg.ImageCoreNames, dropping hardcoded VISUAL=nvim and vi/vim aliases with a one-time launch disclosure when no editor is configured, deleting the host ~/.config/nvim mount and nvim_config boot step, and reconciling embedded texts, goldens, docs, and tests."
status: accepted
stage: DECIDED
planning-actions: none
next: "Execute Tasks t1–t3 in order (floor/image + mount/boot deletion, VISUAL/aliases + one-time launch disclosure, and embedded texts/goldens/docs reconciliation)"
depends-on:
  - baked-editor-preference.md
---

# Remove baked neovim, `VISUAL=nvim`, `vi`/`vim` aliases, and host nvim-config mount: build hand-off

**Written against:** `46e1c41154ff308a6ca380862ff9de17d10f19f5`, 2026-12-09. Planning only; no
runtime changed by this document. **Design:**
[`baked-editor-preference.md`](baked-editor-preference.md) ([`OQ-ED1`](baked-editor-preference.md#OQ-ED1),
[`OQ-ED2`](baked-editor-preference.md#OQ-ED2), [`OQ-ED3`](baked-editor-preference.md#OQ-ED3) ruled
2026-12-08; [`ED-D1`](baked-editor-preference.md#ED-D1) implementation scope). Precedence: the
design wins on behavior; the tree wins on cosmetic facts; this plan is advice and is first to be
wrong. Never twist code to match an overtaken plan.

## Map

| Path | Change |
| :--- | :--- |
| `flake.nix`, `internal/darwinpkg/floor.go` | Remove `"neovim"` from `coreFloorNames` in `flake.nix` and `ImageCoreNames` in `internal/darwinpkg/floor.go` (keeping the drift gate green and leaving all other `coreFloorNames` entries untouched per [`ED-D1`](baked-editor-preference.md#ED-D1)). Remove `$out/ctx/host-nvim-config` from `/ctx` `mkdir` in `flake.nix`. |
| `internal/cli/run/assemble.go`, `internal/cli/run/loopholeinert.go`, `internal/paths/contextdir.go`, `internal/entrypoint/boot.go`, `internal/entrypoint/bootsteps.go`, `internal/entrypoint/bootstepwords.go` | Delete the `--- host nvim config ---` bind in `assemble.go`, the macos-user `~/.config/nvim` disclosure in `loopholeinert.go`, `paths.ContextHostNvimDir` and its `ReservedContextPaths` entry in `contextdir.go`, `hostNvimConfig` and `copyHostNvimConfig` in `boot.go`, and the `nvim_config` boot step in `bootsteps.go` and `bootstepwords.go` ([`OQ-ED2`](baked-editor-preference.md#OQ-ED2)). |
| `internal/cli/run/assemble.go`, `internal/cli/run/run.go`, `internal/entrypoint/shell.go` | Remove `-e VISUAL=nvim` from `assemble.go` and `export VISUAL=nvim`, `alias vi='nvim'`, and `alias vim='nvim'` from `shell.go` ([`OQ-ED1`](baked-editor-preference.md#OQ-ED1), [`OQ-ED3`](baked-editor-preference.md#OQ-ED3)). Keep `EDITOR=cat`. Add a one-time launch disclosure on stderr when no `VISUAL` / editor is configured ([`OQ-ED1`](baked-editor-preference.md#OQ-ED1)). |
| `internal/cli/run/assemble_test.go`, `internal/cli/run/seal_test.go`, `internal/cli/run/ctxmountsrw_test.go`, `internal/cli/run/hosthometier_test.go`, `internal/cli/run/macosuserkeynotices_test.go`, `internal/config/mounts_test.go`, `internal/entrypoint/bootsteps_test.go`, `internal/entrypoint/shell_test.go` | Update existing tests that asserted `VISUAL=nvim`, `alias vi/vim`, `/ctx/host-nvim-config`, `nvim_config`, or the macos-user nvim notice, and add caller-driven tests pinning the removals and the one-time no-editor launch disclosure. |
| `internal/cli/briefing.txt`, `internal/cli/briefingclaims_test.go`, `internal/cli/config_ref.txt`, `internal/jailcontent/builtinskills/configuring-the-jail/SKILL.md`, `internal/jailcontent/testdata/mechanics-copy-container.golden`, `internal/jailcontent/testdata/mechanics-rootless-container.golden`, `AGENTS.md`, `docs/reference/context-mounts.md`, `docs/reference/jail-home.md`, `docs/reference/storage-and-config.md`, `docs/reference/tool-provisioning.md` | Remove stale claims of baked `nvim`, `VISUAL=nvim`, and `/ctx/host-nvim-config`; keep `AGENTS.md` free of any new aliasing rule ([`OQ-ED3`](baked-editor-preference.md#OQ-ED3)); pin embedded briefing/config-ref claims with tests. |

## Reuse and engineering choices

- **Constraint (floor drift gate):** `internal/darwinpkg/floor.go` (`ImageCoreNames`) is checked
  against `flake.nix`'s `coreFloorNames` by unit tests (`internal/darwinpkg/`). Remove `"neovim"`
  from both in the same commit; do not touch any other `coreFloorNames` entry
  ([`ED-D1`](baked-editor-preference.md#ED-D1)).
- **Constraint (one-time no-editor launch disclosure):** Per
  [`OQ-ED1`](baked-editor-preference.md#OQ-ED1) Option A, when `VISUAL` is not configured by the
  user (check the composed user env / `env_sources` / pack channel env before launch — not the
  host's ambient `VISUAL` unless forwarded), emit a single stderr notice on the launch stream (e.g.
  beside `warnIfNoPacks` in `internal/cli/run/run.go`) explaining that no editor (`VISUAL`) is
  configured and naming the next step (`yolo config set` / `env` + `install.mise` or `packages`).
  Follow the repo's happy-path principle (every notice names the easiest next step) and suppress it
  once the user configures `VISUAL` (and keep it off for sealed capture/fork-build launches where
  user config is withheld).
- **Constraint (both `VISUAL` copies and `EDITOR=cat`):** `assemble.go` (`-e VISUAL=nvim`) and
  `shell.go` (`export VISUAL=nvim`) are independent copies. Remove both while leaving
  `-e EDITOR=cat` and `export EDITOR=cat` intact.
- **Constraint (tests that used `~/.config/nvim` as a fixture):** `hosthometier_test.go` and
  `ctxmountsrw_test.go` used `~/.config/nvim` as an unconditional host grant fixture; update them to
  use a real remaining host grant (or declared mount) rather than weakening their assertions.
  `seal_test.go` lists `"VISUAL": true` in its allowed env keys; remove it if no longer emitted by
  base env assembly.
- **Constraint (Mac & image-size verification on Linux):** Live `macos-user` execution
  ([§6](baked-editor-preference.md#6-what-done-looks-like) item 4) and cross-generation OCI image
  byte comparison ([§6](baked-editor-preference.md#6-what-done-looks-like) item 6) cannot run in
  Linux unit tests; verify them via `internal/darwinpkg/floor.go`'s drift gate, unit tests, and the
  `flake.nix` diff, leaving live macOS verification as a Mac witness.

## Traps and gates common to every implementation task

- **Event-driven tests only:** No sleeps or elapsed-time bounds.
- **Temp-dir hygiene:** Every test runs under `scripts/tmp-leak-gate.py`; use `t.TempDir()` and
  `testtmp.ChildEnv`.
- **Caller-driven tests:** Every new or updated test must fail if the production removal is reverted
  (e.g. re-adding `"neovim"` to `coreFloorNames`, `-e VISUAL=nvim`, `export VISUAL=nvim`,
  `alias vi='nvim'`, `paths.ContextHostNvimDir`, or `nvim_config`).
- **Markdown verification:** Run `uvx vantage-check` on every changed `.md` file.
- **Nested-jail verification:** For `cmd/`/`internal/` and `flake.nix` changes, run
  `just build-dev-bundle` and verify from a throwaway workspace before landing; leave full
  `just check-ci` and full slow integration suite to the combined landing gate.

## Tasks

### Task t1: Remove `neovim` from core floor and delete host nvim-config mount and `nvim_config` boot step

- **Seat:** build
- **After:** none
- **Waits on questions:** none
- **Scope:** `flake.nix`, `internal/darwinpkg/floor.go`, `internal/paths/contextdir.go`, `internal/cli/run/assemble.go`, `internal/cli/run/loopholeinert.go`, `internal/entrypoint/boot.go`, `internal/entrypoint/bootsteps.go`, `internal/entrypoint/bootstepwords.go`, `internal/config/mounts_test.go`, `internal/cli/run/ctxmountsrw_test.go`, `internal/cli/run/hosthometier_test.go`, `internal/cli/run/macosuserkeynotices_test.go`, `internal/entrypoint/bootsteps_test.go`, `internal/entrypoint/boot_test.go`
- **Verify:** `go test -short -timeout 120s ./internal/darwinpkg ./internal/paths ./internal/config ./internal/entrypoint ./internal/cli/run`
- **Criteria:**
  - **c1:** `"neovim"` is removed from `coreFloorNames` in `flake.nix` and `ImageCoreNames` in `internal/darwinpkg/floor.go`; no other `coreFloorNames` entry is changed ([`ED-D1`](baked-editor-preference.md#ED-D1)), and the `darwinpkg` drift gate passes.
  - **c2:** `$out/ctx/host-nvim-config` is removed from `flake.nix`, and `paths.ContextHostNvimDir` and its `ReservedContextPaths` entry are removed from `internal/paths/contextdir.go` ([`OQ-ED2`](baked-editor-preference.md#OQ-ED2)).
  - **c3:** The host `~/.config/nvim` bind in `internal/cli/run/assemble.go`, the macos-user `~/.config/nvim` disclosure in `internal/cli/run/loopholeinert.go`, `copyHostNvimConfig` in `internal/entrypoint/boot.go`, and the `nvim_config` step in `internal/entrypoint/bootsteps.go` / `bootstepwords.go` are deleted ([`OQ-ED2`](baked-editor-preference.md#OQ-ED2)).
  - **c4:** Updated and new unit tests verify that a launch with `~/.config/nvim` present on the host neither mounts `/ctx/host-nvim-config`, runs an `nvim_config` boot step, nor emits the retired macos-user nvim notice, and all targeted package tests pass.
- **Settled, do not re-open:** [`ED-D1`](baked-editor-preference.md#ED-D1) (neovim alone; touch no other floor entry), [`OQ-ED2`](baked-editor-preference.md#OQ-ED2) Option C (delete, no opt-in pack).
- **Tests first:** Add/update tests in `internal/cli/run/assemble_test.go`, `internal/cli/run/macosuserkeynotices_test.go`, `internal/entrypoint/bootsteps_test.go`, and `internal/config/mounts_test.go` asserting no `/ctx/host-nvim-config` mount, no `nvim_config` step, and no macos-user nvim notice even when `~/.config/nvim` exists.
- **Change:** Remove `"neovim"` from `flake.nix` and `internal/darwinpkg/floor.go`; remove `$out/ctx/host-nvim-config` from `flake.nix`; remove `ContextHostNvimDir` from `internal/paths/contextdir.go`; delete the host nvim mount block in `assemble.go`, the macos-user nvim notice in `loopholeinert.go`, `copyHostNvimConfig` in `boot.go`, and `nvim_config` in `bootsteps.go` / `bootstepwords.go`; update fixture tests (`ctxmountsrw_test.go`, `hosthometier_test.go`, `boot_test.go`) to remain meaningful without `~/.config/nvim`.
- **Fence:** Do not change `VISUAL`, `EDITOR`, `.bashrc` aliases, or embedded prose/docs in this task.
- **Commit:** `refactor(image): remove baked neovim and host nvim-config mount`

### Task t2: Remove `VISUAL=nvim` and `vi`/`vim` aliases and add one-time no-editor launch disclosure

- **Seat:** build
- **After:** t1
- **Waits on questions:** none
- **Scope:** `internal/cli/run/assemble.go`, `internal/cli/run/run.go`, `internal/cli/run/assemble_test.go`, `internal/cli/run/seal_test.go`, `internal/entrypoint/shell.go`, `internal/entrypoint/shell_test.go`
- **Verify:** `go test -short -timeout 120s ./internal/cli/run ./internal/entrypoint`
- **Criteria:**
  - **c1:** `-e VISUAL=nvim` is removed from `internal/cli/run/assemble.go` and `export VISUAL=nvim` is removed from `internal/entrypoint/shell.go`, while `-e EDITOR=cat` and `export EDITOR=cat` remain intact ([`OQ-ED1`](baked-editor-preference.md#OQ-ED1)).
  - **c2:** `alias vi='nvim'` and `alias vim='nvim'` are removed from `internal/entrypoint/shell.go` ([`OQ-ED3`](baked-editor-preference.md#OQ-ED3)).
  - **c3:** When a non-sealed launch has no `VISUAL` configured by the user (in `env` / `env_sources` / pack env), the launch discloses once on stderr that no editor is configured and gives the actionable next step; when the user configures `VISUAL`, the disclosure is not emitted ([`OQ-ED1`](baked-editor-preference.md#OQ-ED1)).
  - **c4:** Caller-driven unit tests in `internal/cli/run/` and `internal/entrypoint/shell_test.go` pin the absence of `VISUAL=nvim` and `alias vi`/`alias vim`, the retention of `EDITOR=cat`, and the one-time no-editor disclosure (both unset and user-configured cases).
- **Settled, do not re-open:** [`OQ-ED1`](baked-editor-preference.md#OQ-ED1) Option A (`VISUAL` unset unless user names one, one-time launch disclosure, `EDITOR=cat` stays), [`OQ-ED3`](baked-editor-preference.md#OQ-ED3) Option B (drop aliases, no new `AGENTS.md` rule).
- **Tests first:** Add failing tests in `internal/cli/run/assemble_test.go` (no `-e VISUAL=nvim`, `EDITOR=cat` present, one-time disclosure when `VISUAL` unset and silent when `VISUAL` configured) and `internal/entrypoint/shell_test.go` (no `export VISUAL=nvim`, no `alias vi=`/`alias vim=`, `export EDITOR=cat` present).
- **Change:** Remove `-e VISUAL=nvim` from `assemble.go` (and update `seal_test.go` if needed); remove `export VISUAL=nvim`, `alias vi='nvim'`, and `alias vim='nvim'` from `shell.go`; implement the one-time no-editor launch disclosure helper in `internal/cli/run/` and wire it into the launch path beside `warnIfNoPacks`.
- **Fence:** Do not add any new config key for editors ([`OQ-ED1`](baked-editor-preference.md#OQ-ED1)), do not add a general aliasing rule to `AGENTS.md` ([`OQ-ED3`](baked-editor-preference.md#OQ-ED3)), and do not edit embedded briefing/config-ref/docs yet.
- **Commit:** `feat(run): unset VISUAL by default, drop vi/vim aliases, and disclose missing editor once`

### Task t3: Reconcile embedded texts, goldens, `AGENTS.md`, and reference docs

- **Seat:** build
- **After:** t2
- **Waits on questions:** none
- **Scope:** `internal/cli/briefing.txt`, `internal/cli/briefingclaims_test.go`, `internal/cli/config_ref.txt`, `internal/jailcontent/builtinskills/configuring-the-jail/SKILL.md`, `internal/jailcontent/testdata/mechanics-copy-container.golden`, `internal/jailcontent/testdata/mechanics-rootless-container.golden`, `AGENTS.md`, `docs/reference/context-mounts.md`, `docs/reference/jail-home.md`, `docs/reference/storage-and-config.md`, `docs/reference/tool-provisioning.md`
- **Verify:** `go test -short -timeout 120s ./internal/cli ./internal/jailcontent && uvx vantage-check docs/reference/context-mounts.md docs/reference/jail-home.md docs/reference/storage-and-config.md docs/reference/tool-provisioning.md`
- **Criteria:**
  - **c1:** `internal/cli/briefing.txt` and `internal/cli/config_ref.txt` no longer claim baked `nvim` or `/ctx/host-nvim-config`, and `internal/cli/briefingclaims_test.go` pins that neither claims baked `nvim`.
  - **c2:** `internal/jailcontent/builtinskills/configuring-the-jail/SKILL.md` and its `mechanics-*-container.golden` files no longer list `/ctx/host-nvim-config` as a reserved context path, and `go test -short ./internal/jailcontent` passes.
  - **c3:** `AGENTS.md` removes `but VISUAL=nvim` from its env-hygiene line without adding any new aliasing rule ([`OQ-ED3`](baked-editor-preference.md#OQ-ED3)), and `docs/reference/{context-mounts,jail-home,storage-and-config,tool-provisioning}.md` no longer claim baked `neovim`, `VISUAL=nvim`, or `/ctx/host-nvim-config`.
  - **c4:** Every changed Markdown document passes `uvx vantage-check`.
- **Settled, do not re-open:** [`OQ-ED1`](baked-editor-preference.md#OQ-ED1), [`OQ-ED2`](baked-editor-preference.md#OQ-ED2), [`OQ-ED3`](baked-editor-preference.md#OQ-ED3) (no new aliasing rule in `AGENTS.md`).
- **Tests first:** Add tests in `internal/cli/briefingclaims_test.go` asserting `briefing.txt` and `config_ref.txt` do not claim baked `nvim` or `/ctx/host-nvim-config`.
- **Change:** Update embedded texts, golden files, `AGENTS.md`, and the four reference docs; run `go test -short ./internal/cli ./internal/jailcontent` and `uvx vantage-check` on each changed Markdown doc.
- **Fence:** Do not edit `CHANGELOG.md` (written at release time).
- **Commit:** `docs: remove baked neovim, VISUAL=nvim, and host-nvim-config claims`
