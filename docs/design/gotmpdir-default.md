---
title: "Default GOTMPDIR to /var/tmp in Linux container jails when /var/tmp is a separate writable mount"
date: 2026-12-19
status: accepted
stage: DECIDED
next: "Implement GT-D1 through GT-D4 in internal/entrypoint and scripts/tmp-leak-gate.py with unit tests"
tags: [entrypoint, gotmpdir, tmpfs, tmp-leak-gate, env]
summary: "Settled design for exporting GOTMPDIR=/var/tmp during Linux container boot whenever /var/tmp is a separate writable mount from /tmp, while preserving explicit overrides and keeping scripts/tmp-leak-gate.py's private TMPDIR isolation intact under Go 1.26."
vantage:
  status-chip: true
---

# Default `GOTMPDIR` to `/var/tmp` in Linux container jails when `/var/tmp` is a separate writable mount

**Status:** 2026-12-19. Nothing built yet. Evidence verified against `39b982782`.

> **In short.** Linux `podman-self` jails mount `/tmp` and `/var/tmp` as separate per-launch
> scratch mounts, yet `GOTMPDIR` is unset by default, so Go compilation and analysis tools pour
> gigabytes into `/tmp` alongside sockets and scratch worktrees while `/var/tmp` sits empty. A
> container-only boot step in `internal/entrypoint` exports `GOTMPDIR=/var/tmp` when `/var/tmp` is
> a searchable, writable directory on a different device from `/tmp` and `GOTMPDIR` is not already
> set, while `scripts/tmp-leak-gate.py` unsets an inherited `GOTMPDIR` so Go 1.26's `t.TempDir()`
> stays inside the gate's private `TMPDIR`.

**Why it matters.** On high-RAM Linux hosts (`>= 64 GiB`), `ephemeral_storage = "auto"` gives
`/tmp` and `/var/tmp` separate RAM-backed tmpfs mounts (`DefaultTmpfsScratchSizeBytes`, 1/16 of
host RAM clamped to 2–16 GiB each); on other Linux hosts it mounts separate named Podman scratch
volumes (`ScratchMountArgsSized` in [`runmount.go`](../../internal/cli/run/runmount.go)). Leaving
`GOTMPDIR` unset forces `go build`, `go test`, `go vet`, `staticcheck`, and `golangci-lint` to
share `/tmp` with sockets and scratch directories, hitting `/tmp ENOSPC` while `/var/tmp` stays
unused.

**The shape.** One container-only boot step (`export_gotmpdir`) right after
`export_chromium_executable_env` checks `os.Stat` device inequality (`st_dev`) and `access(2)`
search+write bits on `/var/tmp` and exports `GOTMPDIR=/var/tmp` via `setEnvBoth` when `GOTMPDIR`
is absent from `e.Vars`. Alongside it, [`scripts/tmp-leak-gate.py`](../../scripts/tmp-leak-gate.py)
drops an inherited `GOTMPDIR` before spawning its child under `TMPDIR=private`.

**Cost.** None to image size, `imageIdentity`, or non-Linux backends: no `flake.nix` changes, no
new persistent files, and no effect when `/var/tmp` shares `/tmp`'s device or is missing or
unwritable.

**Start at [§2](#2-design-decisions)** — the four decisions (`GT-D1`–`GT-D4`). Everything else
follows from them.

**Needs your ruling:** None. `GT-D1`–`GT-D4` are designer decisions grounded in the operator's
filed request and standing codebase invariants ([`DS-P3`](../reference/jail-home.md#DS-P3),
[`CE-D1`–`CE-D4`](chromium-executable-env.md#CE-D1), and the TMPDIR leak gate in
[`internal/testtmp/testtmp.go`](../../internal/testtmp/testtmp.go)); the owner may overturn any of
them.

**Reads with:** [`jail-home.md`](../reference/jail-home.md#the-storage-classes) (per-launch
scratch storage class covering `/tmp` and `/var/tmp`),
[`chromium-executable-env.md`](chromium-executable-env.md) (sibling container-only env-default
boot step), and [`BACKLOG.md`](../plans/BACKLOG.md#build-scratch) (earlier note on Go 1.26's
`GOTMPDIR` and `t.TempDir()` behavior).

---

## 1. Problem and current state

1. **Separate per-launch scratch mounts.** In Podman container launches,
   `ScratchMountArgsSized` ([`internal/cli/run/runmount.go`](../../internal/cli/run/runmount.go))
   mounts `/tmp` and `/var/tmp` as separate per-launch scratch mounts (two tmpfs mounts when
   `ResolveEphemeralStorage` selects `tmpfs`, or two separate named volumes in `volume` mode).
   Both belong to the **per launch** storage class
   ([`jail-home.md`](../reference/jail-home.md#the-storage-classes)) and are cleaned when the jail
   stops. During container boot, `scratch_permissions`
   ([`configureScratchPermissions`](../../internal/entrypoint/system_boot.go) /
   `configureScratchPermissionsDirs`) attempts to `chmod 01777` each existing `/tmp` and `/var/tmp`
   directory, silently skips missing directories, and logs a warning on `chmod` failure without
   refusing boot — so later boot steps cannot assume `/var/tmp` exists or is writable and must probe
   it explicitly.
2. **`GOTMPDIR` is unset in production.** No entrypoint boot step sets `GOTMPDIR` today, so Go
   tools write their temporary build trees (`go-build*`) under `TMPDIR` (`/tmp`), contending with
   AF_UNIX sockets, worktrees, and harness scratch directories while `/var/tmp` remains empty.
3. **Go 1.26 `t.TempDir()` interaction with the leak gate.** This repository targets `go 1.26.0`
   ([`go.mod`](../../go.mod)). In Go 1.26, `testing.T.TempDir()` roots its directory beneath
   `GOTMPDIR` whenever `GOTMPDIR` is set (confirmed by `go doc testing.T.TempDir` and already
   accounted for in tests such as
   [`internal/cli/check/inheritedscope_test.go`](../../internal/cli/check/inheritedscope_test.go)).
   [`scripts/tmp-leak-gate.py`](../../scripts/tmp-leak-gate.py) currently sets
   `TMPDIR=private` (`/tmp/yt.<8 chars>`, created by `make_private_dir` via
   `tempfile.mkdtemp(prefix="yt.", dir=base)`) without clearing `GOTMPDIR`. If `GOTMPDIR=/var/tmp`
   is inherited into `just test-fast` or `scripts/go-affected-test.py` unchanged, `t.TempDir()`
   writes into `/var/tmp` outside `private`, silently bypassing leak detection and escaping
   `testtmp.Isolate()`'s per-binary `TMPDIR` root
   ([`internal/testtmp/testtmp.go`](../../internal/testtmp/testtmp.go)).

---

## 2. Design decisions

All four decisions below are **designer's decisions** grounded in the operator's filed request and
existing entrypoint and leak-gate invariants; none is an owner ruling, and the owner may overturn
any of them.

### 2.1 Container-only entrypoint boot step (`GT-D1`)

Add a container-only boot step named `export_gotmpdir` to `bootSteps()` in
[`internal/entrypoint/bootsteps.go`](../../internal/entrypoint/bootsteps.go), placed immediately
after `export_chromium_executable_env` (which itself runs after both `hydrate_user_env` and
`scratch_permissions`, and before `generate_bashrc` and `execBash`), with:

- `run: exportGoTmpDirStep` calling `ExportGoTmpDirEnv(b.e)`.
- `noMark: true` — preserves the existing container perf-log label golden
  (`TestTheContainerPerfLogKeepsItsLabels` in
  [`internal/entrypoint/bootsteps_test.go`](../../internal/entrypoint/bootsteps_test.go)), matching
  `export_podman_required_conf` and `export_chromium_executable_env`.
- `notDarwin` set with a clear explanation (at least four words per
  `bootsteps_test.go`) — `macos-user` runs no Linux container scratch mounts and manages its own
  per-session temp dir.
- `notSessionPass: ""` — runs on both the jail's initial boot and attached `exec` session passes,
  because an attached session inherits the container's base environment rather than PID 1's mutated
  environment.
- Plain-language entry in `bootStepDoing["export_gotmpdir"]` in
  [`internal/entrypoint/bootstepwords.go`](../../internal/entrypoint/bootstepwords.go).
- Update `TestTheContainerBootRunsItsStepsInOrder` in
  [`internal/entrypoint/bootsteps_test.go`](../../internal/entrypoint/bootsteps_test.go) while
  keeping `TestTheMacosUserBootRunsItsStepsInOrder` and `TestTheContainerPerfLogKeepsItsLabels`
  unchanged.

When the predicate in [§2.2](#22-separate-writable-mount-predicate-and-override-precedence-gt-d2)
holds, export `GOTMPDIR=/var/tmp` via `setEnvBoth` so both `e.Vars` and the entrypoint process
environment carry it into interactive shells, non-interactive `yolo -- <cmd>` runs, and attached
`yolo exec` sessions.

**Rejected alternatives:**

- *Baking `ENV GOTMPDIR=/var/tmp` into `flake.nix`.* A static image `ENV` cannot tell whether
  `/var/tmp` is a separate writable mount in a given container setup, would point at a missing or
  unwritable `/var/tmp` on stripped/custom mounts, and would churn `imageIdentity`.
- *Exporting from a pack.* Scratch mount layout is a Linux container runtime property, not an
  optional pack concern; Go users in a jail do not select a dedicated Go-temp pack.

### 2.2 Separate writable mount predicate and override precedence (`GT-D2`)

Split the platform probe into `internal/entrypoint/gotmpdir.go`, `gotmpdir_linux.go`
(`//go:build linux`), and `gotmpdir_other.go` (`//go:build !linux`):

1. **Explicit override preservation (checked first).** Use `_, set := e.Lookup("GOTMPDIR")` before
   probing the filesystem. If `GOTMPDIR` is already present in `e.Vars` — whether non-empty (from
   user `env.set`, `env.sources`, `env.files`, pack env, or container env) or explicitly empty
   (`GOTMPDIR=""`, opting out back to `TMPDIR`) — return without modifying `e.Vars` or the process
   environment and without warning.
2. **Linux separate-writable-mount check.** On Linux (`separateWritableMount("/tmp", "/var/tmp")`):
   - `os.Stat` both `/tmp` and `/var/tmp` (following symlinks); if either fails or either is not a
     directory, return `false`.
   - Extract `*syscall.Stat_t` for both; if unavailable or `sa.Dev == sb.Dev` (same mount/device),
     return `false`.
   - Verify the jail user can both search and write `/var/tmp` using the vendored
     `golang.org/x/sys/unix` package (`unix.Access(varTmp, unix.X_OK) == nil` and
     `unix.Access(varTmp, unix.W_OK) == nil`, which also rejects read-only mounts with `EROFS`).
   - Keep the pure decision helper (`usableSeparateMount`) testable across platforms with an
     injected `access func(path string, mode uint32) error` check (using `unix.X_OK` and
     `unix.W_OK`, which `golang.org/x/sys/unix` exports on both Linux and Darwin), and inject the
     mount check into `ExportGoTmpDirEnv` via a package variable so `bootSteps()` call-site tests
     can drive both true and false branches without requiring root or real mounts.
3. **Non-Linux fallback.** On `!linux`, `separateWritableMount` unconditionally returns `false`.

**Rejected alternatives:**

- *Checking `e.Getenv("GOTMPDIR") == ""`.* Treating explicit `GOTMPDIR=""` as unset would override
  a user or pack that intentionally set an empty `GOTMPDIR` to keep Go using `TMPDIR`.
- *Checking `unix.W_OK` without `unix.X_OK`.* A directory with write permission but without search
  (`unix.X_OK`) cannot be traversed to create or open temporary files inside it.

### 2.3 Preserving `scripts/tmp-leak-gate.py` isolation under Go 1.26 (`GT-D3`)

In [`scripts/tmp-leak-gate.py`](../../scripts/tmp-leak-gate.py), when building the child
environment (`env = dict(os.environ, TMPDIR=private, TMP_LEAK_GATE_DIR=private)`), unset any
inherited `GOTMPDIR` (`env.pop("GOTMPDIR", None)`). Add a regression test in
[`scripts/test-tmp-leak-gate.py`](../../scripts/test-tmp-leak-gate.py) verifying that an inherited
`GOTMPDIR=/var/tmp` is dropped inside the gated command.

**Why unsetting `GOTMPDIR` is required over the alternatives:**

- *Leaving `GOTMPDIR=/var/tmp` inherited.* Under Go 1.26, `t.TempDir()` roots at `GOTMPDIR` when
  set, so leaked test directories would land in `/var/tmp` invisible to `tmp-leak-gate.py`'s
  `private` scan and outside `internal/testtmp.Isolate()`'s per-binary `TMPDIR` root.
- *Pinning `GOTMPDIR=private`.* Inside a test binary that calls `testtmp.Isolate()`, `Isolate()`
  redirects `TMPDIR` to a per-binary child directory (`<private>/tt...`) that its `release` hook
  removes; pinning `GOTMPDIR=private` would pull `t.TempDir()` back out of each binary's isolated
  root. Dropping `GOTMPDIR` lets both `go test` and `t.TempDir()` follow `TMPDIR` cleanly into both
  `private` and each binary's `Isolate()` root.
- *Creating `private` under `/var/tmp` instead of `/tmp`.* `make_private_dir` calls Python's
  `tempfile.mkdtemp(prefix="yt.", dir=base)`, whose random suffix is 8 characters. Under `/tmp`,
  `/tmp/yt.<8 chars>` is 16 bytes (exactly `testtmp.MaxShortDir`); under `/var/tmp`,
  `/var/tmp/yt.<8 chars>` is 20 bytes, exceeding `testtmp.MaxShortDir` (16 bytes, enforced by
  `test_a_clean_run_passes_and_leaves_no_private_dir` in
  [`scripts/test-tmp-leak-gate.py`](../../scripts/test-tmp-leak-gate.py) for AF_UNIX `sun_path`
  bounds) and causing `testtmp.ShortDir()` to fall back to `/tmp`.

### 2.4 Gate checks under inherited `GOTMPDIR=/var/tmp` and repeat-failure handling (`GT-D4`)

No edits to [`tools/gate/checks/lint-ci.json`](../../tools/gate/checks/lint-ci.json),
[`tools/gate/checks/test-fast.json`](../../tools/gate/checks/test-fast.json), or
[`tools/gate/checks/go-affected.json`](../../tools/gate/checks/go-affected.json) are required,
**and the build seat must actively verify all three check commands with `GOTMPDIR=/var/tmp`
explicitly supplied in their environment** (because an ordinary gate run on the current base does
not yet inherit `GOTMPDIR=/var/tmp`):

- **`lint-ci` (`GOTMPDIR=/var/tmp just lint-ci`, `scope: "tree"`, `tier: "heavy"`,
  `timeout_ms: 600000`)** is **not** wrapped by `scripts/tmp-leak-gate.py`; it runs
  `GOOS=linux|darwin` `go vet` and `staticcheck` directly with `GOTMPDIR=/var/tmp` active, checks
  `gofmt`, and runs `python3 scripts/test-tmp-leak-gate.py` (which verifies `GT-D3`).
- **`test-fast` (`GOTMPDIR=/var/tmp just test-fast`, `scope: "tree"`, `tier: "heavy"`,
  `timeout_ms: 1800000`)** wraps the entire
  `python3 scripts/go_packages.py run --batch-size 40 go test ...` invocation once in
  `scripts/tmp-leak-gate.py` (sharing one private `TMPDIR` across its 40-package batches), so it
  inherits `GT-D3` and keeps private `TMPDIR` leak detection intact under inherited
  `GOTMPDIR=/var/tmp`.
- **`go-affected` (`GOTMPDIR=/var/tmp python3 scripts/go-affected-test.py <BASE> HEAD`,
  `scope: "change"`, `tier: "fast"`, `budget_ms: 600000`)** invokes `scripts/tmp-leak-gate.py`
  separately for each 40-package batch (`TEST_BATCH_SIZE = 40`), runs every batch with
  `go test -short -trimpath -timeout=3h <batch>` (`SHORT_TEST_TIMEOUT = "3h"` in
  [`scripts/go_packages.py`](../../scripts/go_packages.py)), and returns the first nonzero exit
  code. Always pass explicit `<BASE> HEAD` revision arguments and verify stdout prints
  `go-affected: testing <N> package(s) (all)`: without revision arguments, `default_base` chooses
  `merge-base` with `origin/main` / `main` or `HEAD~1` (not necessarily the item's `BASE`), and a
  non-Go / non-global diff prints a skip notice and exits `0` without running a batch. Every batch
  inherits `GT-D3` and keeps private `TMPDIR` leak detection intact under inherited
  `GOTMPDIR=/var/tmp`. Note the two distinct checks this covers: running
  `GOTMPDIR=/var/tmp python3 scripts/go-affected-test.py <BASE> HEAD` directly verifies clean
  all-package execution under inherited `GOTMPDIR=/var/tmp`, whereas the gate runner itself
  measures and enforces `tools/gate/checks/go-affected.json`'s `600000 ms` `budget_ms` (the raw
  script does not enforce `budget_ms`).
- **Why `go-affected` expands to all packages and how to handle every repeat-failure mode (single
  or combined) without misclassifying it as a trunk blocker:**
  [`scripts/go-affected-test.py`](../../scripts/go-affected-test.py) lists
  `"scripts/tmp-leak-gate.py"` in `GLOBAL_FILES`, so modifying `scripts/tmp-leak-gate.py` causes
  `go-affected` (`scope: "change"`, `budget_ms: 600000`) to run all repository packages in
  40-package batches under `/tmp/yt.<8 chars>` — the same package workload as `test-fast`
  (`timeout_ms: 1800000`), but with a per-batch `tmp-leak-gate.py` boundary instead of
  `test-fast`'s single outer wrapper. Because `go-affected` has `"scope": "change"` (not a trunk
  proof check), a worker must **never** file `OBSTACLE: trunk` naming `go-affected` in `CHECKS`
  (that obstacle is rejected as a `no-op`). Because `scripts/go-affected-test.py` runs every batch
  while the gate runner independently enforces `budget_ms: 600000`, one run can fail **both** the
  budget and a batch test/leak check simultaneously. Handle each failure mode in order:
  1. **Transient or persistent `/tmp` `ENOSPC`:** Do not delete other runs' directories in `/tmp`.
     Retry once after shared `/tmp` headroom recovers. If `/tmp` remains persistently exhausted and
     blocks the gate command even after retry, report `OBSTACLE: tooling` naming the exact command,
     `df -h /tmp` evidence, and affected paths — never `OBSTACLE: trunk`.
  2. **Batch test or TMPDIR-leak/survivor failure in an untouched package (alone or alongside an
     over-budget verdict):** Triage the batch failure before timing so real defects are never
     masked by a budget overrun. Confirm the changed code itself is clean with targeted checks
     (`go test -short ./internal/entrypoint`, `python3 scripts/test-tmp-leak-gate.py`,
     `GOOS=linux`/`GOOS=darwin` `go vet ./internal/entrypoint`, `gofmt`), commit the change, and
     reproduce the failing package directly under
     `python3 scripts/tmp-leak-gate.py go test -short -count=1 ./<pkg>`. For a comparable baseline
     check on unmodified `BASE`, do **not** run bare `scripts/go-affected-test.py` on `BASE` (its
     `default_base` / `select` logic can skip or select different batches); instead replay the
     exact failing candidate 40-package batch on unmodified `BASE` through `BASE`'s
     `scripts/tmp-leak-gate.py` with the same package list, flags
     (`go test -short -trimpath -timeout=3h <exact batch packages>`), and environment.
     - If caused by the change, fix it in the commit.
     - If transient under load, retry once and continue to step 3 if only the budget fails.
     - If the failure reproduces on the unmodified base commit (`BASE`) under a `scope: "tree"`
       check (`test-fast` or `lint-ci`), file `OBSTACLE: trunk` naming only those exact
       `scope: "tree"` check IDs (`CHECKS: test-fast` or `CHECKS: lint-ci`) and `BASE` — never
       `go-affected`.
     - If the untouched-package leak/survivor failure persists reproducibly under `go-affected`'s
       per-batch `tmp-leak-gate.py` boundary on both the candidate and the exact-batch `BASE`
       replay (with or without a `> 600000 ms` budget overrun) while neither `test-fast` (single
       outer wrapper) nor `lint-ci` reproduces it on `BASE`, do **not** file `OBSTACLE: trunk`;
       report `OBSTACLE: tooling` with `COMMAND: python3 scripts/go-affected-test.py`, `EVIDENCE`
       (exact failing batch/package/test, leak/survivor and elapsed-time output on candidate and on
       the exact-batch `BASE` replay, plus confirmation that `test-fast` and `lint-ci` are green),
       and
       `PATHS: scripts/go-affected-test.py, scripts/tmp-leak-gate.py, tools/gate/checks/go-affected.json`
       plus the untouched failing package path.
  3. **Pure over-budget `go-affected` (`> 600000 ms` gate verdict) with `/tmp` healthy and every
     batch passing:** First retry once with a warm Go build cache after transient load settles. If
     the timed `go-affected` gate verdict still exceeds `budget_ms: 600000` with every batch
     passing while `GOTMPDIR=/var/tmp just test-fast` and `GOTMPDIR=/var/tmp just lint-ci` are
     green, do **not** file `OBSTACLE: trunk`; report `OBSTACLE: tooling` with
     `COMMAND: python3 scripts/go-affected-test.py`, `EVIDENCE` (measured gate elapsed duration vs
     `budget_ms: 600000`, confirming all batches passed and `test-fast`/`lint-ci` passed), and
     `PATHS: tools/gate/checks/go-affected.json, scripts/go-affected-test.py, scripts/tmp-leak-gate.py`.

---

## 3. Non-goals and forbidden behavior

- **Do not change `TMPDIR`.** Only `GOTMPDIR` is defaulted; `TMPDIR` remains untouched so tools and
  socket fixtures keep short `/tmp` paths.
- **Do not point `GOTMPDIR` at a durable directory.** Per [`DS-P3`](../reference/jail-home.md#DS-P3),
  scratch stays per-launch; `/var/tmp` in Linux Podman jails is a per-launch scratch mount.
- **Do not weaken `scripts/tmp-leak-gate.py`.** No opt-out switch is added; private `TMPDIR` leak
  detection remains unconditional.
- **Do not modify `flake.nix`, `macos-user`, or `yolo host`.** Linux container boot alone owns this
  default.

---

## 4. Decision Ledger

All `GT-D*` rows below are **designer's decisions** grounded in the operator's filed request and
existing container boot and leak-gate invariants; none is an owner ruling, and the owner may
overturn any of them.

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="GT-D1"></a>`GT-D1` | **Designer's decision (reversible by owner):** Implement as container-only boot step `export_gotmpdir` (`noMark: true`, `notDarwin` set, runs on session passes) immediately after `export_chromium_executable_env` in `internal/entrypoint/bootsteps.go`, exporting `GOTMPDIR=/var/tmp` via `setEnvBoth`. | 2026-12-19 | [§2.1](#21-container-only-entrypoint-boot-step-gt-d1) | No |
| <a id="GT-D2"></a>`GT-D2` | **Designer's decision (reversible by owner):** Preserve any explicit `GOTMPDIR` in `e.Vars` via `e.Lookup` (including explicit empty `""`); on Linux, require both `/tmp` and `/var/tmp` to be directories with differing `Stat_t.Dev` and `unix.Access` (`golang.org/x/sys/unix`) succeeding for both `unix.X_OK` and `unix.W_OK` on `/var/tmp`; on `!linux`, return `false`. | 2026-12-19 | [§2.2](#22-separate-writable-mount-predicate-and-override-precedence-gt-d2) | No |
| <a id="GT-D3"></a>`GT-D3` | **Designer's decision (reversible by owner):** Unset inherited `GOTMPDIR` (`env.pop("GOTMPDIR", None)`) in `scripts/tmp-leak-gate.py` so Go 1.26's `t.TempDir()` and `testtmp.Isolate()` stay inside the gate's short private `TMPDIR`, pinned by `scripts/test-tmp-leak-gate.py`. | 2026-12-19 | [§2.3](#23-preserving-scriptstmp-leak-gatepy-isolation-under-go-126-gt-d3) | No |
| <a id="GT-D4"></a>`GT-D4` | **Designer's decision (reversible by owner):** Leave `tools/gate/checks/{lint-ci,test-fast,go-affected}.json` unchanged, and require the build seat to run all three check commands with `GOTMPDIR=/var/tmp` explicitly supplied (`GOTMPDIR=/var/tmp just lint-ci`, `GOTMPDIR=/var/tmp just test-fast`, and `GOTMPDIR=/var/tmp python3 scripts/go-affected-test.py <BASE> HEAD` confirming `go-affected: testing <N> package(s) (all)` rather than a skip), distinguishing raw script execution from the gate runner's timed `go-affected` verdict (`budget_ms: 600000`). Because `go-affected` has `scope: "change"` (not a trunk check) and expands to all packages when `scripts/tmp-leak-gate.py` changes, handle repeat failures (single or combined) without naming `go-affected` in `OBSTACLE: trunk`: retry transient `/tmp` `ENOSPC` (persistent exhaustion -> `OBSTACLE: tooling`); triage untouched-package batch/leak failures first (fix if caused by the change; establish comparable `BASE` evidence by replaying the exact failing 40-package batch under `BASE`'s `scripts/tmp-leak-gate.py` with the same package list, flags, and environment rather than bare `go-affected-test.py`; file `OBSTACLE: trunk` only when reproduced on `BASE` under `scope: "tree"` checks `test-fast`/`lint-ci`; if a per-batch leak/survivor failure persists across candidate and exact-batch `BASE` replay with `test-fast`/`lint-ci` green -> `OBSTACLE: tooling`); and retry a pure over-budget passing `go-affected` run once with a warm cache (persistent `> 600000 ms` with green `test-fast`/`lint-ci` -> `OBSTACLE: tooling`). | 2026-12-19 | [§2.4](#24-gate-checks-under-inherited-gotmpdirvartmp-and-repeat-failure-handling-gt-d4) | No |

---

## 5. Build scope and verification

- **Files to add/edit on the `build` seat:**
  - `internal/entrypoint/gotmpdir.go` (new), `internal/entrypoint/gotmpdir_linux.go` (new),
    `internal/entrypoint/gotmpdir_other.go` (new), `internal/entrypoint/gotmpdir_test.go` (new)
  - `internal/entrypoint/bootsteps.go`, `internal/entrypoint/bootstepwords.go`,
    `internal/entrypoint/bootsteps_test.go`
  - `scripts/tmp-leak-gate.py`, `scripts/test-tmp-leak-gate.py`
- **Unit test coverage required:**
  - Separate-mount searchable+writable `/var/tmp` defaults `GOTMPDIR=/var/tmp` in both `e.Vars` and
    process env.
  - Same-device, missing, non-directory, unwritable (`unix.W_OK`), or non-searchable (`unix.X_OK`)
    `/var/tmp` leaves `GOTMPDIR` unset.
  - Explicit `GOTMPDIR` (non-empty and empty `""`) is preserved untouched.
  - `bootSteps()` call-site pin confirming `export_gotmpdir` runs in `bootContainer`, is excluded
    from `bootDarwin`, and invokes `ExportGoTmpDirEnv`.
  - `scripts/test-tmp-leak-gate.py` confirming an inherited `GOTMPDIR=/var/tmp` is dropped inside
    the gated command so private `TMPDIR` leak detection remains intact.
- **Verification and repeat-failure protocol for the build seat:**
  - Run targeted checks first: `go test -short ./internal/entrypoint`,
    `python3 scripts/test-tmp-leak-gate.py`, `GOOS=linux go vet ./internal/entrypoint`,
    `GOOS=darwin go vet ./internal/entrypoint`, and `gofmt -l` on touched Go files, then commit
    the candidate.
  - Explicitly verify all three named gate check commands with `GOTMPDIR=/var/tmp` supplied in the
    environment (fulfilling saved requirement 3, including unwrapped `lint-ci`):
    - `GOTMPDIR=/var/tmp just lint-ci`
    - `GOTMPDIR=/var/tmp just test-fast`
    - `GOTMPDIR=/var/tmp python3 scripts/go-affected-test.py <BASE> HEAD` — pass explicit candidate
      revisions and verify stdout prints `go-affected: testing <N> package(s) (all)` (so `default_base`
      / `select` does not skip or compare the wrong range); this verifies clean all-package
      execution under inherited `GOTMPDIR=/var/tmp`, while the gate runner separately measures and
      enforces `tools/gate/checks/go-affected.json`'s `600000 ms` `budget_ms`
  - When the timed `go-affected` gate check (`scope: "change"`, `budget_ms: 600000` in
    [`tools/gate/checks/go-affected.json`](../../tools/gate/checks/go-affected.json)) expands to
    all packages because `scripts/tmp-leak-gate.py` is in `GLOBAL_FILES`:
    - **Never** file `OBSTACLE: trunk` with `CHECKS: go-affected`; `go-affected` is a
      change-scoped gate check, not a trunk proof check, so tillr refuses it as a `no-op`.
    - **Transient or persistent `/tmp` `ENOSPC`:** Retry once after `/tmp` frees up (leaving other
      runs' directories untouched); if `/tmp` stays persistently full and prevents running the
      command, file `OBSTACLE: tooling` (naming the command, `df -h /tmp` evidence, and paths).
    - **Untouched-package test or leak/survivor failure (alone or combined with an over-budget
      `go-affected` verdict):** Triage the batch failure before timing using
      `python3 scripts/tmp-leak-gate.py go test -short -count=1 ./<pkg>`. For a comparable `BASE`
      baseline check, replay the exact failing candidate 40-package batch on unmodified `BASE`
      through `BASE`'s `scripts/tmp-leak-gate.py` with the same package list, flags
      (`go test -short -trimpath -timeout=3h <exact batch packages>`), and environment — do **not**
      rely on bare `scripts/go-affected-test.py` on `BASE`, which may skip or select different
      batches. Fix the failure if caused by the change; retry once if transient under load; if it
      reproduces on unmodified `BASE` under a `scope: "tree"` check (`test-fast` or `lint-ci`),
      file `OBSTACLE: trunk` citing only those `scope: "tree"` check IDs (never `go-affected`); if
      it persists reproducibly on both candidate and the exact-batch `BASE` replay under
      `go-affected`'s per-batch `tmp-leak-gate.py` boundary (with or without a `> 600000 ms`
      overrun) while `test-fast` and `lint-ci` on `BASE` remain green, file `OBSTACLE: tooling`
      naming `COMMAND: python3 scripts/go-affected-test.py`, `EVIDENCE` (exact failing
      batch/package/test, leak/survivor and elapsed-time output on candidate and exact-batch `BASE`
      replay, plus green `test-fast` and `lint-ci`), and
      `PATHS: scripts/go-affected-test.py, scripts/tmp-leak-gate.py, tools/gate/checks/go-affected.json`
      plus the untouched failing package path.
    - **Pure over-budget `go-affected` (`> 600000 ms` gate verdict) with `/tmp` healthy and every
      batch passing:** Retry once with a warm Go build cache after transient load settles; if the
      timed gate check still exceeds `budget_ms: 600000` with all batches passing while
      `GOTMPDIR=/var/tmp just test-fast` and `GOTMPDIR=/var/tmp just lint-ci` pass, file
      `OBSTACLE: tooling` with `COMMAND: python3 scripts/go-affected-test.py`, `EVIDENCE` (measured
      gate runtime vs `budget_ms: 600000`, all batches green, `test-fast` and `lint-ci` green), and
      `PATHS: tools/gate/checks/go-affected.json, scripts/go-affected-test.py, scripts/tmp-leak-gate.py`.
