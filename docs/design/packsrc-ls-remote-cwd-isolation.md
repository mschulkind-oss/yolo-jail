---
title: "Isolate internal/packsrc ls-remote runs from the caller working directory"
status: accepted
stage: DECIDED
updated: 2026-12-25
tags:
  - packsrc
  - git
  - security
  - testing
summary: "Run repo-less git ls-remote probes in internal/packsrc from a non-repository working directory with GIT_CEILING_DIRECTORIES so they neither read an untrusted workspace's .git/config (DS-D3) nor trigger tillr's live-repo git/hooks-bypass shim in lane runs, while keeping core.hooksPath=/dev/null and testsupport.HermeticGitEnv intact."
---

# Isolate `internal/packsrc` `ls-remote` runs from the caller working directory

**Status:** Settled design (not yet built). Zero open questions remain; all decisions below (`PS-LR1`–`PS-LR3`) are designer's decisions that the owner may overturn.

> **In short.** `internal/packsrc` must keep `-c core.hooksPath=/dev/null` on every store run and `testsupport.HermeticGitEnv` on every fixture run. The only `internal/packsrc` commands refused by `tillr-shim (git/hooks-bypass)` in lane runs are the two repo-less `git ls-remote` probes in `Store.remoteDefaultBranch` and `Store.probeBranches`, which currently pass `dir == ""` and inherit the caller's working directory. Executing those repo-less `ls-remote` probes from a freshly created empty per-invocation temporary directory (`os.MkdirTemp("", "yolo-packsrc-ls-remote-*")`, removed via `defer os.RemoveAll`) with `GIT_CEILING_DIRECTORIES` set to its parent fixes lane-run failures and closes a production `DS-D3` workspace-config leak without touching `tillr` or weakening git hygiene.

---

## 1. Problem and current state

In the current tree:

- **Store git hygiene is required and tested.** `storeGitConfig` ([`internal/packsrc/store.go`](../../internal/packsrc/store.go)) and `storeGCConfig` pass `-c core.hooksPath=/dev/null`, `-c core.fsmonitor=false`, `-c maintenance.auto=false`, and `-c gc.auto=0` (or `gc.autoDetach=false`) on every `Store` git run so a host user's global `core.hooksPath` or `init.templateDir` hooks never execute inside yolo's bare pack mirrors or materialized pack trees. `TestStoreRunsNoHookFromTheUsersConfig` and `TestGitCmdTurnsHooksAndFsmonitorOff` ([`internal/packsrc/hostgitconfig_test.go`](../../internal/packsrc/hostgitconfig_test.go)) pin this contract.
- **Empty `dir` inherits the process working directory.** `(*Store).gitCmdWith` ([`internal/packsrc/store.go`](../../internal/packsrc/store.go)) prepends `--git-dir=<abs dir>` and sets `cmd.Dir = dir` when `dir != ""`, and leaves both unset when `dir == ""`.
- **Two repo-less `ls-remote` sites pass `dir == ""`:**
  1. `(*Store).remoteDefaultBranch` ([`internal/packsrc/refresh.go`](../../internal/packsrc/refresh.go)): `s.runIn(b, "", "ls-remote", "--symref", "--", repo, "HEAD")`
  2. `(*Store).probeBranches` ([`internal/packsrc/refresh.go`](../../internal/packsrc/refresh.go)): `s.runIn(b, "", args...)` where `args` begins with `"ls-remote", "--", repo`
- **Two consequences of inheriting the caller's working directory:**
  1. **Production `DS-D3` leak.** When `yolo` launches from a workspace repository, `git ls-remote` runs `setup_git_directory_gently()` from `cmd.Dir == ""`, discovers the workspace's `.git` directory, and reads the workspace's `.git/config`. Standing ruling [`DS-D3`](../reference/jail-home.md#DS-D3) (also summarized in [`pack-worktree-visibility-and-pruning.md`](pack-worktree-visibility-and-pruning.md)) forbids host code from running `git` inside a workspace repository.
  2. **Lane-worker `git/hooks-bypass` refusal.** Inside a `tillr` lane run, `go test` executes with its working directory inside the lane worktree. `tillr-shim`'s live-repository detector walks up from `cmd.Dir` (honoring `GIT_CEILING_DIRECTORIES`), resolves the live repository's common `.git` directory, and refuses `-c core.hooksPath=/dev/null` with `tillr-shim (git/hooks-bypass)`. That fails `TestLaunchCheckProbesEveryMirrorAtTheSameTime` ([`internal/packsrc/refreshcheck_test.go`](../../internal/packsrc/refreshcheck_test.go)), `TestLaunchCheckPolicyIsUnifiedZeroCooldown` ([`internal/packsrc/freshness_test.go`](../../internal/packsrc/freshness_test.go)), and higher-level `internal/cli` launch tests that probe pack remotes.
- **Why other `git` call sites are not refused:**
  - Mirror commands pass `dir = mirror` (setting `--git-dir=<abs mirror>` and `cmd.Dir = mirror` under `Store.Dir`, outside the live repository).
  - `(*Store).fetchMirror`'s `clone` ([`internal/packsrc/store.go`](../../internal/packsrc/store.go)) targets a mirror path outside the live repository, and `tillr-shim` also exempts `init`/`clone` with `core.hooksPath=/dev/null`.
  - User-clone readers pass `-C <clone>` targeting the clone directory rather than inheriting the live worktree.
  - `testsupport.HermeticGitEnv` ([`internal/testsupport/gitconfig.go`](../../internal/testsupport/gitconfig.go)) passes `core.hooksPath=/dev/null` via `GIT_CONFIG_COUNT`/`GIT_CONFIG_KEY_*`/`GIT_CONFIG_VALUE_*` (environment scope, not argv `-c`) against isolated temporary fixture repositories; `tillr-shim`'s `hooks-bypass` rule inspects argv only and never refuses `HermeticGitEnv`.

---

## 2. Design decisions

### 2.1 Keep `core.hooksPath=/dev/null` and isolate repo-less `ls-remote` (`PS-LR1`)

**Designer's decision; the owner may overturn this.** `storeGitConfig`, `storeGCConfig`, and `testsupport.HermeticGitEnv` remain unchanged. `(*Store).remoteDefaultBranch` and `(*Store).probeBranches` execute `git ls-remote` from a freshly created empty per-invocation directory with repository discovery capped at its parent:

1. **Fresh empty working directory (`cmd.Dir`):** Create a unique empty temporary directory per invocation via `os.MkdirTemp("", "yolo-packsrc-ls-remote-*")` (honoring `$TMPDIR` and `testtmp.Isolate`), resolve `abs` via `filepath.Abs` (and `resolved` via `filepath.EvalSymlinks` when available for Darwin parity), assign `cmd.Dir = abs`, and remove the directory with `defer os.RemoveAll(abs)` as soon as the command finishes (leaving zero `TMPDIR` leaks). Because the directory is freshly created and empty, neither `<dir>/.git` nor a bare-repository layout (`HEAD`/`objects`/`refs`) can exist at `cmd.Dir` itself — unlike reusing `Store.Dir` or `os.TempDir()`, which may already contain or be a git repository.
2. **No `--git-dir`:** Repo-less `ls-remote` probes query an explicit remote URL (`-- <repo>`) and must not pass `--git-dir`, avoiding reading any mirror or workspace repository config.
3. **Ceiling (`GIT_CEILING_DIRECTORIES`):** Set `GIT_CEILING_DIRECTORIES` in `cmd.Env` (replacing any inherited `GIT_CEILING_DIRECTORIES` entry rather than appending a duplicate key) to `filepath.Dir(abs)` — and when `filepath.EvalSymlinks` yields a distinct parent path (as on macOS `/var` -> `/private/var`), include both lexical and resolved parents joined by `string(os.PathListSeparator)`. Because `cmd.Dir` itself is empty and discovery stops before ascending into `filepath.Dir(abs)`, neither `git` nor `tillr-shim` discovers any repository even when `Store.Dir`, `$TMPDIR`, or the process working directory lies inside a git worktree.

### 2.2 Dedicated helper; leave `gitCmd("", ...)` and `-C` callers intact (`PS-LR2`)

**Designer's decision; the owner may overturn this.** Keep `(*Store).gitCmd` / `(*Store).gitCmdWith` semantics for `dir == ""` unchanged so `-C <clone>` callers (`internal/packsrc/localclones.go`, `localcopy.go`, `patchbranch.go`, `patchbranchcopy.go`, `patchbranchtips.go`, `workingtree.go`) keep working with relative or absolute `-C` paths and `TestGitCmdNamesTheRepositoryItRunsIn` continues to pass unchanged. Expose a focused internal helper pair (for example, `(*Store).gitCmdOutsideRepo(ctx, args...) (*exec.Cmd, func(), error)` and `(*Store).runOutsideRepo(b, args...)`) built on top of `gitCmd` so unit tests can assert `cmd.Dir` (an empty directory), `GIT_CEILING_DIRECTORIES`, and cleanup directly on the constructed `*exec.Cmd`, matching the existing testability split documented on `(*Store).gitCmd`.

### 2.3 Separate the undiagnosed `prefetchBlobs` Refresh timeout (`PS-LR3`)

**Designer's decision; the owner may overturn this.** A separate report noted that a wider `-run` selection including `Refresh` tests hit the 10-minute `go test` timeout with a goroutine stack in `(*Store).prefetchBlobs` ([`internal/packsrc/store.go`](../../internal/packsrc/store.go)). `prefetchBlobs` runs with `dir = mirror` (`--git-dir=<abs mirror>`) and is not refused by `git/hooks-bypass`. Because the two behaviors are independent and the timeout is undiagnosed, track the `prefetchBlobs` Refresh investigation in a separate follow-up part ordered after the `ls-remote` fix lands so reproduction runs cleanly without `git/hooks-bypass` failures.

---

## 3. Non-goals and forbidden behavior

- **Never drop or conditionally weaken `-c core.hooksPath=/dev/null`** in `storeGitConfig` or `storeGCConfig` (re-opens pack mirrors to host user hooks and violates `TestStoreRunsNoHookFromTheUsersConfig` / `TestGitCmdTurnsHooksAndFsmonitorOff`).
- **Never weaken `testsupport.HermeticGitEnv` or `testsupport.ArmGitConfigTripwire`.**
- **Never depend on `tillr` shim bypasses (`TILLR_SHIM_BYPASS_*`) or block this fix on an upstream `tillr` release.**
- **Never rewrite `cmd.Dir` globally for `dir == ""`** in `gitCmdWith`, which would break relative `-C` paths in local-clone readers.

---

## 4. Verification and observable acceptance

The build change implementing `PS-LR1` and `PS-LR2` is complete when:

1. `(*Store).remoteDefaultBranch` and `(*Store).probeBranches` construct their `ls-remote` commands with a freshly created empty per-invocation temporary `cmd.Dir` (`os.MkdirTemp("", "yolo-packsrc-ls-remote-*")`, removed via `defer os.RemoveAll`), no `--git-dir`, and `GIT_CEILING_DIRECTORIES` naming the parent directory (lexical and symlink-resolved when distinct).
2. Unit tests in `internal/packsrc` directly pin the empty `cmd.Dir`, its removal on cleanup, `GIT_CEILING_DIRECTORIES`, non-repository status even when `$TMPDIR` and cwd point inside a git repository, and end-to-end immunity to a hostile `.git/config` in the process's working directory (for example via `t.Chdir` into a fixture git repository whose `.git/config` rewrites the remote URL).
3. `TestLaunchCheckProbesEveryMirrorAtTheSameTime`, `TestLaunchCheckPolicyIsUnifiedZeroCooldown`, `TestStoreRunsNoHookFromTheUsersConfig`, `TestGitCmdTurnsHooksAndFsmonitorOff`, and `TestGitCmdNamesTheRepositoryItRunsIn` pass under `go test -short` inside a lane worktree.

The follow-up implementing `PS-LR3` runs after the `ls-remote` change lands, reproduces a wider `go test -short -run 'Refresh'` selection in `internal/packsrc` under a bounded timeout, and either fixes a confirmed `prefetchBlobs` hang with a regression test or records concrete non-reproduction timing evidence without speculative edits.

---

## 5. Decision ledger

| ID | Decision | Provenance & Date | Settled in |
| :--- | :--- | :--- | :--- |
| <a id="PS-LR1"></a>`PS-LR1` | Keep `-c core.hooksPath=/dev/null` in `storeGitConfig`/`storeGCConfig` and leave `testsupport.HermeticGitEnv` unchanged; run repo-less `ls-remote` in `Store.remoteDefaultBranch` and `Store.probeBranches` with `cmd.Dir` set to a freshly created empty per-invocation temporary directory (`os.MkdirTemp("", "yolo-packsrc-ls-remote-*")`, removed via `defer os.RemoveAll`), no `--git-dir`, and `GIT_CEILING_DIRECTORIES` set to its parent directory (lexical and symlink-resolved). **Rejected:** reusing `Store.Dir` or `os.TempDir()` directly with a parent ceiling (neither excludes an existing `.git` directory at `Store.Dir` or `os.TempDir()` itself); removing `core.hooksPath=/dev/null` from `storeGitConfig` (breaks host-hook isolation); waiting on an upstream `tillr` shim change (leaves the production `DS-D3` workspace-cwd leak open); passing `--git-dir=<mirror>` (unavailable in `remoteDefaultBranch` before first clone). | **Designer's decision; the owner may overturn this.** 2026-12-25 | [Section 2.1](#21-keep-corehookspathdevnull-and-isolate-repo-less-ls-remote-ps-lr1) |
| <a id="PS-LR2"></a>`PS-LR2` | Add a dedicated repo-less helper (`gitCmdOutsideRepo`/`runOutsideRepo`) for `ls-remote` instead of changing `cmd.Dir` for all `dir == ""` calls in `gitCmdWith`, keeping `-C` local-clone readers and `TestGitCmdNamesTheRepositoryItRunsIn` untouched while making `cmd.Dir` and `GIT_CEILING_DIRECTORIES` directly unit-testable. **Rejected:** rewriting `cmd.Dir` for every `dir == ""` call (breaks relative `-C` arguments). | **Designer's decision; the owner may overturn this.** 2026-12-25 | [Section 2.2](#22-dedicated-helper-leave-gitcmd--and--c-callers-intact-ps-lr2) |
| <a id="PS-LR3"></a>`PS-LR3` | Split the undiagnosed 10-minute `Refresh` test timeout with a stack in `Store.prefetchBlobs` into an independent follow-up (`prefetch-hang`) ordered after `ls-remote-cwd`. **Rejected:** bundling an undiagnosed timeout into the deterministic `ls-remote` cwd fix (blocks unblocking lane tests) or dropping the report without follow-up. | **Designer's decision; the owner may overturn this.** 2026-12-25 | [Section 2.3](#23-separate-the-undiagnosed-prefetchblobs-refresh-timeout-ps-lr3) |
