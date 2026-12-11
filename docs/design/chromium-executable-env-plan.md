---
title: "Implementation plan: export Chromium executable path defaults in container jails"
date: 2026-12-10
status: accepted
stage: DECIDED
planning-actions: none
next: "Execute Task t1 (implement export_chromium_executable_env in internal/entrypoint with unit tests)"
depends-on: [chromium-executable-env.md]
tags: [plan, entrypoint, chromium, playwright, puppeteer, env]
summary: "Single-task build hand-off to add the container-only export_chromium_executable_env boot step and unit tests in internal/entrypoint."
---

# Implementation plan: export Chromium executable path defaults in container jails

**Written against:** `415c946bfc65124d5890500d2992ec0955548413`, 2026-12-10. Planning only; no
runtime code changed by this document. **Design:**
[`chromium-executable-env.md`](chromium-executable-env.md) (`CE-D1`–`CE-D4`, designer decisions,
reversible by the owner).

Precedence: the design wins on behavior; the tree wins on cosmetic facts; this plan is advice and
is the first thing to be wrong. Stop and report without committing if a test does not fail as
predicted, a named file is dirty with someone else's work, a named symbol is gone, a fix needs a
file outside the task fence, or a gate fails outside scope.

## Map

| Path | Change |
| :--- | :--- |
| `internal/entrypoint/chromiumenv.go` | **New** — `PlaywrightChromiumExecutablePathEnv`, `PuppeteerExecutablePathEnv`, `ExportChromiumExecutableEnv(e *Env)`, `exportChromiumExecutableEnvStep(b *bootRun)`, and `exportChromiumExecutableEnvFrom(e *Env, candidates []string)`. |
| `internal/entrypoint/chromiumenv_test.go` | **New** — unit tests for candidate precedence, fallback, no-op cases, independent override preservation, session-pass idempotency, and `bootSteps()` call-site pinning. |
| `internal/entrypoint/bootsteps.go` | Wire `export_chromium_executable_env` (`run: exportChromiumExecutableEnvStep`, `noMark: true`, `notDarwin` reason, `notSessionPass: ""`) immediately after `export_podman_required_conf` (~line 359). |
| `internal/entrypoint/bootstepwords.go` | Add `bootStepDoing["export_chromium_executable_env"]` after `export_podman_required_conf` (~line 16). |
| `internal/entrypoint/bootsteps_test.go` | Insert `"export_chromium_executable_env"` after `"export_podman_required_conf"` in `TestTheContainerBootRunsItsStepsInOrder` (line 104); leave `TestTheMacosUserBootRunsItsStepsInOrder` and `TestTheContainerPerfLogKeepsItsLabels` unchanged. |

## Reuse and traps

- **Sibling to mirror:** `internal/entrypoint/podmanconf.go` (`ExportPodmanRequiredConf`,
  `exportPodmanRequiredConfStep`, `exportPodmanRequiredConfFrom`) and
  `internal/entrypoint/podmanconf_test.go` (`NewEnv(map[string]string{})`, `t.Setenv` +
  `os.Unsetenv` helper, `mustBootStep` + `isRun` call-site pin).
- **Existing helpers:** `StorePackagesBin()` (`internal/entrypoint/storepackages.go:68`) returns
  `/run/yolo/packages/bin`; `setEnvBoth(e, key, val)` (`internal/entrypoint/boot.go:1133`) sets
  both `e.Vars` and `os.Setenv`; `e.Getenv(name)` reads the current value.
- **Constraint — `notDarwin` word count:** `TestEveryBootStepRunsOrSaysWhy`
  (`internal/entrypoint/bootsteps_test.go:91-95`) fails if any non-empty exclusion reason has fewer
  than 4 whitespace-separated words.
- **Constraint — `noMark: true`:** `TestTheContainerPerfLogKeepsItsLabels`
  (`internal/entrypoint/bootsteps_test.go:146-173`) pins the container perf-log label golden; set
  `noMark: true` on `export_chromium_executable_env` so that golden remains unchanged.
- **Trap — `os.Stat` vs `os.Lstat`:** all three candidate paths (`/run/yolo/packages/bin/chromium`,
  `/bin/chromium`, `/usr/bin/chromium`) are symlinks into `/nix/store`. Use `os.Stat` (follows
  symlinks), never `os.Lstat`, and require `fi.Mode().IsRegular() && fi.Mode()&0o111 != 0`.
- **Trap — process env leakage in tests:** `setEnvBoth` calls `os.Setenv`. Clear both
  `PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH` and `PUPPETEER_EXECUTABLE_PATH` in tests using `t.Setenv`
  followed by `os.Unsetenv` (mirroring `unsetContainersConfOverride` in
  `internal/entrypoint/podmanconf_test.go:11-15`), and run `go test` under
  `umask 022 && python3 scripts/tmp-leak-gate.py`.

## Tasks

### Task t1: Export Chromium executable path defaults in container boot

- **Seat:** build
- **After:** none
- **Waits on questions:** none
- **Scope:** `internal/entrypoint/chromiumenv.go`, `internal/entrypoint/chromiumenv_test.go`,
  `internal/entrypoint/bootsteps.go`, `internal/entrypoint/bootstepwords.go`,
  `internal/entrypoint/bootsteps_test.go`
- **Verify:** `umask 022 && python3 scripts/tmp-leak-gate.py go test -short -timeout 120s ./internal/entrypoint && just lint-ci`
- **Criteria:**
  - **c1:** `internal/entrypoint/chromiumenv.go` exports `PlaywrightChromiumExecutablePathEnv` (`PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH`), `PuppeteerExecutablePathEnv` (`PUPPETEER_EXECUTABLE_PATH`), and `ExportChromiumExecutableEnv(e *Env)` probing `filepath.Join(StorePackagesBin(), "chromium")`, `"/bin/chromium"`, and `"/usr/bin/chromium"` in order via `os.Stat` for an executable regular file (`CE-D2`, `CE-D3`).
  - **c2:** When a candidate resolves, each variable is set via `setEnvBoth` only when `e.Getenv(name) == ""`; non-empty existing values are preserved independently with no warning, and absent/non-executable/directory candidates produce a quiet no-op (`CE-D2`, `CE-D3`, `CE-D4`).
  - **c3:** `internal/entrypoint/bootsteps.go` wires `export_chromium_executable_env` (`run: exportChromiumExecutableEnvStep`, `noMark: true`, `notDarwin` reason of at least 4 words, `notSessionPass: ""`) immediately after `export_podman_required_conf`, and `internal/entrypoint/bootstepwords.go` adds a plain-language `bootStepDoing` entry (`CE-D1`).
  - **c4:** `internal/entrypoint/bootsteps_test.go` updates `TestTheContainerBootRunsItsStepsInOrder` while keeping `TestTheMacosUserBootRunsItsStepsInOrder` and `TestTheContainerPerfLogKeepsItsLabels` green (`CE-D1`).
  - **c5:** `internal/entrypoint/chromiumenv_test.go` covers baked, store-delivered precedence, `/usr/bin/chromium` fallback, missing/directory/non-executable no-op, independent user overrides, idempotent re-runs, and a `bootSteps()` call-site pin (`mustBootStep` + `isRun`), passing `go test -short -timeout 120s ./internal/entrypoint` (`CE-D1`–`CE-D4`).

- **Settled, do not re-open:**
  - `CE-D1`: Container-only boot step `export_chromium_executable_env` (`noMark: true`, `notDarwin`
    set, `notSessionPass: ""`) immediately after `export_podman_required_conf` in `bootSteps()`.
  - `CE-D2`: Probe `filepath.Join(StorePackagesBin(), "chromium")`, `"/bin/chromium"`, and
    `"/usr/bin/chromium"` in order via `os.Stat` for an executable regular file
    (`fi.Mode().IsRegular() && fi.Mode()&0o111 != 0`); quiet no-op when none passes.
  - `CE-D3`: Export both `PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH` and `PUPPETEER_EXECUTABLE_PATH` via
    `setEnvBoth` when resolved.
  - `CE-D4`: Check each variable independently via `e.Getenv(name) == ""`; preserve any non-empty
    existing value with no warning; idempotent across repeated calls.

- **Preconditions:**
  - `git status --short` is clean; `mustBootStep`, `isRun`, `StorePackagesBin`, `setEnvBoth`, and
    `export_podman_required_conf` exist in `internal/entrypoint/`.
  - Stop and report without committing if any precondition fails, a test fails differently than
    predicted, or a fix requires files outside Scope.

- **Tests first:**
  Create `internal/entrypoint/chromiumenv_test.go` with tests covering:
  1. Baked `/bin/chromium` candidate exports both `PlaywrightChromiumExecutablePathEnv` and
     `PuppeteerExecutablePathEnv` to `e.Vars` and process env, and re-running is idempotent.
  2. Store-delivered candidate (`filepath.Join(tmpDir, "chromium")` simulating `StorePackagesBin()`)
     takes precedence over a present baked candidate.
  3. `/usr/bin/chromium` fallback is selected when earlier candidates are absent.
  4. Missing paths, directories, and non-executable regular files (`0o644`) are skipped silently,
     leaving both variables unset in `e.Vars` and `os.LookupEnv`.
  5. Independent override preservation: pre-setting `PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH` keeps it
     while still defaulting `PUPPETEER_EXECUTABLE_PATH` (and vice versa), with empty `e.Stderr`.
  6. Call-site pin `TestExportChromiumExecutableEnvStepIsWired`: `mustBootStep(t,
     "export_chromium_executable_env")` satisfies `isRun(s, exportChromiumExecutableEnvStep)`,
     `s.noMark == true`, `s.excludedFrom(bootContainer) == ""`, `s.notSessionPass == ""`, and
     `s.excludedFrom(bootDarwin) != ""`.

  ```go
  package entrypoint

  import (
  	"bytes"
  	"os"
  	"path/filepath"
  	"testing"
  )

  func unsetChromiumEnv(t *testing.T) {
  	t.Helper()
  	for _, name := range []string{PlaywrightChromiumExecutablePathEnv, PuppeteerExecutablePathEnv} {
  		t.Setenv(name, "")
  		_ = os.Unsetenv(name)
  	}
  }

  func writeExecutableFile(t *testing.T, path string) {
  	t.Helper()
  	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
  		t.Fatal(err)
  	}
  	if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o755); err != nil {
  		t.Fatal(err)
  	}
  }
  ```

  Run red command before implementing `chromiumenv.go`:
  `go test -short -timeout 60s -run 'TestExportChromiumExecutableEnv' ./internal/entrypoint`
  (fails to compile because `PlaywrightChromiumExecutablePathEnv`, `PuppeteerExecutablePathEnv`,
  `exportChromiumExecutableEnvFrom`, and `exportChromiumExecutableEnvStep` do not exist yet).

- **Change:**
  - `internal/entrypoint/chromiumenv.go` (new):
    - `const PlaywrightChromiumExecutablePathEnv = "PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH"`
    - `const PuppeteerExecutablePathEnv = "PUPPETEER_EXECUTABLE_PATH"`
    - `func ExportChromiumExecutableEnv(e *Env)` — calls `exportChromiumExecutableEnvFrom` with
      `[]string{filepath.Join(StorePackagesBin(), "chromium"), "/bin/chromium", "/usr/bin/chromium"}`.
    - `func exportChromiumExecutableEnvStep(b *bootRun)` — calls `ExportChromiumExecutableEnv(b.e)`.
    - `func exportChromiumExecutableEnvFrom(e *Env, candidates []string)` — resolves first
      candidate where `os.Stat` returns `fi.Mode().IsRegular() && fi.Mode()&0o111 != 0`; if found,
      sets each of the two vars via `setEnvBoth(e, name, path)` only when `e.Getenv(name) == ""`.
  - `internal/entrypoint/bootsteps.go`: add `export_chromium_executable_env` right after
    `export_podman_required_conf` (~line 359) with `run: exportChromiumExecutableEnvStep`,
    `noMark: true`, and `notDarwin` reason (>= 4 words).
  - `internal/entrypoint/bootstepwords.go`: add `"export_chromium_executable_env": "setting up default Chromium executable paths"` (or equivalent plain words).
  - `internal/entrypoint/bootsteps_test.go`: add `"export_chromium_executable_env"` after
    `"export_podman_required_conf"` in `TestTheContainerBootRunsItsStepsInOrder` (line 104).

- **Gates:**
  - `umask 022 && python3 scripts/tmp-leak-gate.py go test -short -timeout 120s ./internal/entrypoint`
  - `just lint-ci`

- **Fences:**
  - Tier-3 fence: do not edit `flake.nix`, `packs/chrome-devtools/`,
    `docs/design/chromium-executable-env.md`, or any `macos-user` boot steps.
  - Do not export `PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD`, `PUPPETEER_SKIP_DOWNLOAD`, or browser launch
    flags.

- **Commit:** `feat(entrypoint): export Chromium executable path defaults in container jails`

- **Report:** Red test command output, green gate outputs, and any tree drift observed.

## Ships with

- **Unit tests:** `internal/entrypoint/chromiumenv_test.go` (all cases above + call-site pin) and
  `internal/entrypoint/bootsteps_test.go` (`TestTheContainerBootRunsItsStepsInOrder` updated to
  include `"export_chromium_executable_env"`). `TestTheMacosUserBootRunsItsStepsInOrder` and
  `TestTheContainerPerfLogKeepsItsLabels` remain unchanged and green.
- **Docs:** No existing `docs/reference/` files mention `PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH` or
  `PUPPETEER_EXECUTABLE_PATH`; reference-doc graduation happens after landing.
- **Cheap and yours:** Exact helper name (`exportChromiumExecutableEnvFrom`), `bootStepDoing` wording,
  and `notDarwin` wording (>= 4 words).

## Don't

- Don't walk `$PATH` to locate `chromium` — workspace-local shims could hijack the jail default
  (`CE-D2`).
- Don't warn when either variable is already set — pointing Playwright or Puppeteer at a custom
  binary is intentional (`CE-D4`).
- Don't set `PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD`, `PUPPETEER_SKIP_DOWNLOAD`, or browser launch flags
  ([design §3](chromium-executable-env.md#3-non-goals-and-forbidden-behavior)).
