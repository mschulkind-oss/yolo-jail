---
title: "macOS support matrix — every runtime × builder × config"
status: in-review
stage: DESIGN
next: "Nothing until Nix drops Intel Macs, when nixpkgs 26.05's security support ends on 2026-12-31; then rule OQ-MX1, which the maintainer deferred until then on 2026-10-05"
tags: [research, macos, tracker, ci]
---

# macOS support matrix — every runtime × builder × config

**Status:** a live tracker, reconciled against the tree **2026-08-23**, with the `macos-user` cells
updated **2026-09-11** from a session on real hardware and a doc sweep of **2026-09-24** that moved
the cells later rulings and builds had overtaken (each says so with that date). Cells
carry the date they were last checked; an undated cell is from the 2026-07 era
and has not been re-measured. The 2026-08-23 pass was written from a Linux jail and verified no cell
on a Mac; [M] cells restate what a Mac session recorded, with its date. **Two Mac sessions have
landed since** — 2026-09-10 (the four manual checks) and 2026-09-11 (five provisioner measurements
plus one new defect) — and both moved cells here rather than only their own docs. **Two hardware
instruments now run unattended**: the `macos-user` CI job on GitHub's `macos-latest`
([`macos-user.yml`](../../.github/workflows/macos-user.yml), since 2026-09-12, scheduled) and the
Apple Container parity job on a self-hosted Mac
([`apple-container.yml`](../../.github/workflows/apple-container.yml), since 2026-09-14,
dispatch-only). A cell a test on either job pins is marked [CI]. On **2026-10-05** the
maintainer deferred [OQ-MX1](#OQ-MX1), what replaces the Intel runner, until Nix actually drops
Intel Macs.

**Needs your ruling:** [OQ-SH1](#OQ-SH1), whether macos-user self-hosting is worth pursuing; it blocks nothing. [OQ-MX1](#OQ-MX1) (what replaces `macos-26-intel`) was deferred in review on 2026-10-05 until Nix actually drops Intel Macs, when nixpkgs 26.05's security support ends on 2026-12-31, and is 🔒 until then. [OQ-MX2](#decision-ledger) is moot since 2026-09-30: the three `packages:` tests no longer fail on the nightly's runner. *MX* stands for this matrix; the prefix was coined for these two questions on 2026-09-26.

> [!NOTE]
> **Code citations name a FILE, not a line** (since 2026-09-24). The line numbers this tracker
> carried had drifted and were removed rather than refreshed; resolve a citation by the symbol
> beside it.

> **NOTE:** The Go port is complete. This matrix remains the authoritative
> state-of-the-macOS-backend; keep it updated as the source of truth for
> what's built/proven/pending.

**Purpose:** track macOS coverage across the whole cross-product so nothing
ships half-done. yolo's rule ([`fill-the-matrix-principle.md`](../reference/fill-the-matrix-principle.md)) is "fill the matrix, one
path per cell." This is that matrix, with honest status. Update it as cells go
green.

**Legend:** ✅ works + verified · 🟡 built, unverified on real HW · 🔜 designed,
not built · ⬜ N/A / not applicable · ❌ known-broken/blocked.

Verification tiers: **[L]** verified on Linux (unit tests / this jail's real
nix+podman) · **[M]** needs a real Mac · **[CI]** covered by CI.

> [!WARNING]
> **A ✅ in this matrix is a dated measurement, not a standing guarantee.** Two
> of the 2026-07 ✅ cells describe a build the maintainer's Mac no longer runs:
> at 2026-08-19 that machine's installed `yolo` was **531 commits stale** and its
> config still used the **removed `agents` key**, so no current `yolo` launches
> there at all. Re-read every [M] cell as *"true of the build tested on the date
> shown."*

---

## 0. The platform deadline — `x86_64-darwin` is on a clock

**This is the most important row in the document, because it has an expiry date
and nothing else here does.** Verified against `flake.nix` 2026-08-23.

- **nixpkgs 26.11 has DROPPED `x86_64-darwin`.** It does not deprecate it; it
  **throws** — `Nixpkgs 26.11 has dropped support for x86_64-darwin`. Because
  the flake's `pkgs` is evaluated for every system `flake-utils` enumerates,
  that throw took out *every* host-side nix call on an Intel Mac, `nix eval
  .#installPrefix` included — which is what the integration suite's staleness
  oracle runs.
- **26.05 is the LAST branch supporting it**, and is security-fixed only to the
  **end of 2026**. The flake pins it for that one system and deliberately not
  for `aarch64-darwin`, so real Mac users stay on 26.11:
  `nixpkgs-x86-darwin.url = "github:nixos/nixpkgs/nixpkgs-26.05-darwin"`
  (`flake.nix`, selected at `flake.nix`; commit `927fb9f`, 2026-08-18).
- **Why this is CI and not a hypothetical Intel-Mac user.** The macOS nightly
  must run on `macos-26-intel` (`.github/workflows/nightly-macos.yml`)
  because GitHub's Apple Silicon runners cannot nest a VM for Podman Machine —
  so the only hosted runner exercising the macOS code paths is x86_64. GitHub
  plans to retire Intel runner images around late 2027 (`nightly-macos.yml`),
  and macOS 26 (Tahoe) is the last Intel macOS — so **two independent clocks run
  on this runner**, nixpkgs 26.05's security window and GitHub's image retirement.
- **When 26.05 lapses the podman suite needs a new home:** the self-hosted arm64
  Mac that already runs the Apple Container job, macos-user-only macOS tests, or
  riding the frozen 26.05 pin until GitHub retires the image
  ([OQ-MX1](#OQ-MX1)). **A deadline, not a bug, and the choice is deferred until it
  arrives** (ruled in review 2026-10-05): it is made when 26.05's security support ends on
  2026-12-31, not before.

> [!WARNING]
> **The recorded diagnosis for this was exactly backwards for 29 nights.** The
> nightly went red on 2026-07-21 (the flake.lock bump that crossed 26.11) and
> stayed red for 29 consecutive nights while the roadmap recorded *"nix is broken
> on that runner, not in our tree."* It was our flake, on every Intel Mac,
> reproducible in 0.2s with `nix eval .#installPrefix`. Four nights were spent
> re-triggering a run that could not have passed. **Reach for the 0.2s eval
> before blaming a runner.**

## 0.1 CI status — the macOS nightly

| Fact | Value | Checked |
|---|---|---|
| Nightly (latest) | **GREEN on 2026-09-24**, after a week of mixed nights. Read the [workflow's run list](https://github.com/mschulkind-oss/yolo-jail/actions/workflows/nightly-macos.yml) rather than this cell for the current state | 2026-09-24 |
| `macos-user` job | **GREEN** on every scheduled run checked (2026-09-15 → 2026-09-24); on 2026-09-24 it measured in-sandbox `nix` ([run 36050645052](https://github.com/mschulkind-oss/yolo-jail/actions/runs/36050645052)) | 2026-09-24 |
| Nightly, 2026-08-23 | **GREEN** — run `32623453131`, `build-image` success, `integration-macos` success, suite `ok … 3915.734s` | 2026-08-23 |
| Previous night | `32557449248` — `FAIL … 5073.141s` | 2026-08-22 |
| The real 08-22 failure | `TestExtraPackageLibFarm` at **1216.11s** against the job's 1200s cap — the only one. Fixed by an explicit 40-minute `withTimeout(nixBuildJailTimeout)` on both `packages:`-setting tests (`01a51dc4`, `integration/packages_test.go`); the lib farm then passed at 812.37s | 2026-08-23 |
| **Darwin warmup: RUNS, and stays** | Skipped from 2026-08-23 (`e5b60902`), when every darwin launch realised an image and the warmup wasted 12m0s a night, to 2026-09-25 (`0c4bdbee`), once the stock short-circuit stopped that. MEASURED on the eight nightlies of 2026-09-26 → 2026-09-29: it warmed 91 of 93 shards in 1m59s–4m45s, each shard's first container test fell back to its steady-state cost, and no test timed out ([`agent-install-in-ci.md`](../reference/agent-install-in-ci.md#suite-warmup)). Linux CI keeps it too | 2026-09-30 |
| Image-skew oracle on darwin | **auto-downgraded to `warn`** — a Linux-runner-built image can never match a darwin `nix eval`, so on a Mac you do **not** get the stale-image protection. Check by hand | 2026-08-23 |

- **The three `packages:`-declaring tests do not fail on the builder-less nightly runner**
  ([OQ-MX2](#decision-ledger), moot 2026-09-30). `TestExtraPackageLibFarm` and
  `TestDevPackageLinksRuntimeLib` declare `packages:`, so they need a non-stock image, and the
  nightly's `build-image` job realizes those variants on Linux and pushes them to the project's
  Cachix, so the Mac substitutes them rather than building (`nightly-macos.yml`, the "non-stock
  variants" block of the build step). `TestExtraPackagesFromMountedStore` skips on
  `GOOS != "linux"` before it launches (`integration/packages_test.go`), since store delivery is
  Linux-only. MEASURED in the scheduled run of 2026-09-29, `36566584474`: the first two PASS
  (676.51s, 431.33s), the third SKIP. A cache miss would make the two baked-path tests build and
  fail again, and that failure is the one worth seeing: a stale or unbuilt image is never a
  basis for an integration result.

**Observed since (2026-09-30):** with the skip in place, on the nightlies of
2026-09-22 → 2026-09-25, a shard's first container test took 129s–562s; with the
warmup back it costs what the same test costs later in the run
([`agent-install-in-ci.md`](../reference/agent-install-in-ci.md#suite-warmup)).

---

## 1. The three macOS runtimes (where the agent runs)

| Runtime | Kind | Status | Notes |
|---|---|---|---|
| **podman** | container in one shared podman-machine VM | ✅ [L/CI] | first-class; the reference macOS container path |
| **Apple Container (AC)** | one lightweight VM per container | 🟡 [M] | default macOS runtime; early-stage — hit limits in the 2026-07 session (bind-mount cap, `:ro` ignored, no `--net=host`, OCI convert). ⚠ *`:ro` ignored* is **refuted on `container` 1.1.0** (measured 2026-09-14, [`backend-parity.md`](../reference/backend-parity.md#apple-container-read-only-and-single-file-binds)); a container→host connection carrying nothing is the limit measured instead (2026-09-15) |
| **macos-user** | native macOS user + Seatbelt, NO VM | ✅ [M] *(2026-07-21 build)* + ⚠ | **PROVEN on real HW 2026-07-21** (macOS 26.5 arm64): Seatbelt launch runs the agent as `_yolojail`, `packages:` via native darwin nix (buildEnv) with `which just` → `/nix/store/…` ([OQ-1](../plans/runbooks/macos-user-manual-checks.md#OQ-1) path_helper fix holds), finding-6 password set, fresh-inode re-exec (no SIGKILL), host creds invisible, teardown idempotent. **Runbook → [macos-user-manual-checks.md](../plans/runbooks/macos-user-manual-checks.md).** **⚠ The backend has changed underneath that proof (see the row below).** |
| ↳ *macos-user, since 2026-07-21* | — | ✅ [M] *(2026-09-11)* | **What moved, and what it means for the ✅ above.** (a) ~~Pack staging has never run on a Mac~~ — **RAN 2026-09-11**: `StagePackCommands` staged the session's two local packs (44 + 3 files) and the surfaces rendered from them, including a `config-overlay` key reaching `claude/settings` and two `shared_credentials` symlinks. (b) **The confinement half was re-measured 2026-08-19** by running the work under the profile a real `--dry-run` emits: `go build ./...`, full `go test -short ./...` (58 pkgs) and `just test-fast` pass; SSH keys/`~/.claude`/`~/.aws`/keychains all `Operation not permitted`. (c) ~~The `sudo -u _yolojail` launch itself is still unproven end-to-end~~ — **PROVEN 2026-09-10** (runbook item 1) and exercised four more times 2026-09-11. (d) **`workspace_readonly` was a silent no-op here until 2026-08-23** (see [§3](#3-feature--runtime-coverage-does-each-yolo-capability-work-per-runtime)). (e) ~~**NEW 2026-09-11: the launch does not forward a command faithfully**~~ — **FIXED 2026-09-12**: `sudo --login` joined multi-line commands and let an intermediate shell expand `$VAR` first, silently and with exit 0; the flag is gone from the launch argv and `PlanInvariants` refuses it on both argvs. Verified on hardware both ways, including that [`OQ-1`](../plans/runbooks/macos-user-manual-checks.md#OQ-1)'s acceptance bar does not depend on it ([no `sudo --login` anywhere in this backend](../reference/macos-user-provisioning.md#no-sudo---login-anywhere-in-this-backend)). (f) **NEW 2026-09-12, also fixed the same day: a stale layout link from a DELETED workspace bricked every later launch whose packs did not declare that path** — a core `.claude.json` redirect needed `~/.claude` as a directory, and `MkdirAll` through a dangling symlink fails; found by the first hardware run of the macos-user twins. 📄 [../plans/runbooks/macos-user-manual-checks.md](../plans/runbooks/macos-user-manual-checks.md) |

## 2. Builder (how the Linux image / packages get built) — CONTAINER RUNTIMES ONLY

macos-user needs **no builder** (native darwin nix, no Linux image). The builder
question exists only for podman/AC.

| Builder | Runtime | Status | Notes |
|---|---|---|---|
| **Cachix / prebuilt download** | any | 🟡 | THE happy path. **"Account deferred" is stale (checked 2026-08-23):** the substituter + public key are live (`flake.nix`, `730c258`), the `yolo-jail` cache and the `CACHIX_AUTH_TOKEN` secret both exist, and yolo passes `--accept-flake-config` on every nix invocation so the flake's own cache is actually consulted (`internal/image/nixflags.go`, `internal/darwinpkg/darwinpkg.go`). Remaining: the **Mac download proof**, and that is now all — **the push is confirmed** (2026-09-02, from the Actions log: run `31749547095`, `v0.8.0`, both arches pushed, and the same run substituted the four this-repo-source paths back from `yolo-jail.cachix.org`). Two caveats: the push is tag-triggered so the cache holds release closures only (every release since `v0.8.0` has pushed — `v0.10.0` on 2026-09-18), and the claim above about `--accept-flake-config` was true of yolo's Go invocations but **false of CI's six `nix build` calls** until 2026-09-02, so off-release CI runs were rebuilding the closure from source. No build → no builder needed. |
| **Container builder** (nix+sshd container on the runtime) | **podman** | ✅ [L] | **proven end-to-end in-jail**: image built, `ssh-ng` build ran inside container, result read back. `packages.builderImage` in flake. |
| **Container builder** | **Apple Container** | ✅ [M] | **PROVEN on real HW 2026-07-17** (macOS 26.5 arm64, AC 0.12.3, nix 2.34.7): AC pulled the GHCR image, ran it with internal-network IP `192.168.64.2:22`, host nix `store info` → `Trusted: 1`, proof build returned `AC-CONTAINER-BUILDER-WORKS`. No `-p` needed — AC's per-container VM IP is directly reachable. **Runbook → docs/plans/runbooks/mac-ac-container-builder.md.** |
| **Container builder → CLI wiring** | podman + AC | ✅ [L] *(2026-08-23)* | **The "Go-port gap" in [§5](#5-roadmap-ordered) item 3 is CLOSED.** `internal/containerbuilder` was resurrected (`8abb67ce`) and wired into the image path (`c2f0b941`), both 2026-07-21: `internal/image/autoload.go` imports it and calls it through the `BuildOffload` seam, which is a nil-returning stub on Linux and in tests. |
| **QEMU `darwin.linux-builder`** | any container rt | ❌ removed | **DROPPED — Open Decision #3 RESOLVED 2026-07-23** (see `linux-builder-lifecycle.md` (archived 2026-09-09; git has it) (`linux-builder-lifecycle.md`, archived 2026-09-09 — the removal is DONE; the mechanism is in [`image-staging-vs-baking.md`](../reference/image-staging-vs-baking.md#the-macos-linux-builder-for-a-linux-reader))). The container builder is the sole shipped builder on both runtimes. The AC-can't-host-sshd unknown that justified keeping QEMU as a fallback is discharged (AC hosting PROVEN 2026-07-17, row above). `internal/builder` + the `yolo builder` commands are being deleted, not reworked. **Done — verified 2026-08-23: `internal/builder` does not exist**, and `yolo check`'s Image Build section plus `nixdiag.LinuxBuilderRemedy` are rewired onto the container builder. |
| nix-darwin `linux-builder` | any | ⬜ | user-side; only if they already run nix-darwin. Documented, not ours to install. |

## 3. Feature × runtime coverage (does each yolo capability work per runtime?)

Rows marked **(2026-08-23)** were re-derived from the tree by this pass; the rest
are from the 2026-07 era and were not re-measured. Cells marked **(2026-09-16)**
were re-derived again by a doc sweep, which found four macos-user cells naming a
mechanism the tree no longer has: two asserted a gap that is CLOSED (host bytes
now cross the mount boundary by copy; skills and briefings are delivered), one
named a generator that no longer runs here, one a host service that now does.
**A ❌ rots the same way a ✅ does**, and less visibly — nobody re-checks a cell
that says the thing does not work.

| Capability | podman | Apple Container | macos-user |
|---|---|---|---|
| Run agent in jail | ✅ [L] | 🟡 [M] | ✅ [M] *(07-21 build; see [§1](#1-the-three-macos-runtimes-where-the-agent-runs) ↳ row)* |
| `packages:` (nix) | ✅ via image | 🟡 via image | ✅ native nix buildEnv [M] — system from `NativeSystem()`, **not** hardcoded `aarch64-darwin` (2026-08-23). The attr is `yoloNoncontainerProfile` (`darwinpkg.FloorProfileAttr`): the declared packages **plus the floor** (2026-09-24). ⚠ The floor is the image's **core** only, not its extras — an open gap against [`OQ-P1`](../reference/macos-user-provisioning.md#oq-p1)'s *"everything the image bakes"* |
| `YOLO_STORE_PACKAGES=1` (store-delivered packages) | ⬜ **ignored, and the launch says so** — needs a Linux host; the podman VM shares no store (2026-09-24) | ⬜ **ignored, and says so** — AC cannot bind-mount the host store | ⬜ **ignored, and says so** (`dbdd1024`, 2026-09-24) — this backend already takes `packages:` from the store. Baking stays the only path on the container Macs by [OQ-1](../reference/image-staging-vs-baking.md#why-its-this-way) (2026-08-25) |
| `nix` usable inside the jail | ❌ **possible, not planned for now** (ruled 2026-09-24); the podman-only expert opt-in is in [`macos.md`](../../userguide/guides/macos.md#nested-nix-builds-inside-the-jail-advanced) | ❌ **possible, not planned for now** (ruled 2026-09-24) | ✅ [CI] **2026-09-24** — the host's own `nix` client on the sandbox PATH, `NIX_REMOTE=daemon` (`1e659e63`; [reference](../reference/macos-user-nix-and-features.md#nix-inside-the-sandbox)). Still INFERRED for Determinate and nix-darwin layouts |
| Build when uncached | ✅ container builder [L] | ✅ container builder [M] | ⬜ (native, no build offload) |
| **Bind mounts at all** | ✅ | ✅ (with the `:ro` caveat below) | ❌ **none — structural** (2026-08-23; `internal/macosuser/runplan.go`, `seatbelt.go`). **What crosses instead is a COPY** (2026-09-16): the launcher composes the bytes host-side and stages them ROOT-OWNED under `/var/yolo-jail`, which the sandbox reads and cannot write (`internal/cli/run/macosctxtree.go` for host bytes, `macoshomeoverlay.go` for composed content; staged by `macosuser.BuildRunPlan`'s stage commands). So a row below is blocked only where a copy cannot stand in — an arbitrary user DIRECTORY a context mount names (config `mounts`, a pack's directory `mount`), delivered as a root-owned link where the sandbox can reach it and refused, named, elsewhere ([`context-mounts.md`](../reference/context-mounts.md#delivery-on-macos-user)). A directory `host_files` source and a pack's single-file `mount` are copied since 2026-10-05 ([CX-D25](../reference/context-mounts.md#CX-D25)), unmeasured on a Mac. This cell said every mount-dependent row below inherited the ❌ until 2026-09-16; two of them no longer do. |
| `/ctx/` mounts read-only | ✅ (`:ro` honored) | ✅ **MEASURED 2026-09-14 on hardware** — `container` 1.1.0 HONORS `:ro`; version-gated at `acROBindsFloor`, skipped w/ warning below it and when the version is unreadable ([`backend-parity.md`](../reference/backend-parity.md#apple-container-read-only-and-single-file-binds)) | ❌ **not honored — no mounts exist here** (2026-08-23). The old "🟡 Seatbelt subpath deny" cell conflated `workspace_readonly` with config `mounts`; they are different keys. |
| `workspace_readonly` | ✅ (`-v …:ro`, `internal/cli/run/mounts.go`) | ✅ **from `container` 1.1.0 (measured 2026-09-14)**; not enforced → **warns** below the floor | ✅ [L] **since 2026-08-23 only** (`d0961f2c`) — and it was a **silent no-op before that**. Now native SBPL: **one** `(deny file-write* …)` form carrying one `(subpath <ws>/<rel>)` clause per entry (not one deny per entry — corrected 2026-08-23), emitted AFTER the writable-set allow (last-match-wins), `internal/macosuser/seatbelt.go`. Absolute/escaping entries are dropped, not emitted. **The config self-lock since 2026-10-04**: any entry adds the workspace config file (and a symlinked config's target, wherever it sits) to the same deny form, as the container backends bind it `:ro` (`macosuser.workspaceReadonlyRels`); unmeasured on a Mac. |
| `per_side_paths` | ✅ (per-side shadow mounts; root `.venv` + `node_modules` by default) | 🟡 [M] (container pipeline; unverified on AC) | ❌ **unenforceable → WARNS** (2026-08-23). Per-side shadowing needs a mount namespace and Seatbelt cannot fork a path — `internal/macosuser/orchestrator.go`. Warning shipped in the same commit as the row above, on the rule that a new default silently absent on one backend repeats the defect being fixed. Since 2026-10-04 the warning names each default the workspace uses as well as the user's entries, and uv is redirected (`UV_PROJECT_ENVIRONMENT=.venv-macos-user`). |
| `host_files` | ✅ | 🟡 [M] (container pipeline; unverified on AC) | 🟡 **partial** (2026-09-13). Source-**less** entries stage. A source-bearing entry whose `source` is a **file** is now DELIVERED — the launcher copies it into a root-owned tree under `/var/yolo-jail` that the sandbox reads and cannot write (`internal/cli/run/macosctxtree.go`), so the surface composes the user's own bytes; unit-tested, **not measured on Mac hardware**. A **directory** `source` is DELIVERED by the same copy since 2026-10-05, confined to the folder and capped (32 MiB and 4096 files and folders per entry, 64 MiB and 8192 per launch; over it, the launch stops naming the entry); unit-tested, **not measured on Mac hardware**. ⚠ This row read *"source-bearing entries are FILTERED OUT ... there is no `/ctx/host-user` to carry a host file into"* from 2026-08-23 until then, which was true of the mechanism of the day. |
| **pack surfaces** | ✅ [L] via `:ro` `/ctx/packs` | 🟡 [M] (container pipeline; unverified on AC) | ✅ **[M] RAN 2026-09-11** — staged root-owned to `/var/yolo-jail/packs/<session>` by `StagePackCommands`, and the surfaces rendered from it (see [§1](#1-the-three-macos-runtimes-where-the-agent-runs)'s ↳ row, item (a)). ⚠ This cell read *"wired 2026-08-12, NEVER RUN ON A MAC"* until 2026-09-24, thirteen days after that row recorded the run. |
| **skills / briefings** | ✅ (bind mounts) | 🟡 [M] (container pipeline; unverified on AC) | ✅ **delivered by COPY since 2026-09-03** (`ef0282ab`). The host composes the same trees the container path mounts, from the same two declaration lists (`buildMacosHomeOverlay`), lays them out BY DESTINATION, stages them root-owned, and the boot copies them over the sandbox home (`entrypoint.InstallHomeOverlay`); a missing overlay degrades to a warning. Verified on a Mac by `TestDarwinBootstrapInstallsTheHomeOverlay`, which runs in the `check-macos` CI job [M][CI]. **The enforcement primitive followed on 2026-09-27 (G14):** the copy was WRITABLE where a bind is `:ro`, and the launch said so; the session's Seatbelt profile now denies every write, rename and delete of what was copied, at the physical path in the workspace sidecar, and the note is retired (`macosuser.ResolveHomeReadonly`). ⚠ The rules are Linux-pinned; the kernel's refusal is asserted by two Mac tests that have not run. ⚠ **Until 2026-09-27 the copy also deleted the state dir ABOVE pi's, omp's, agy's and opencode's destinations on every launch** (G36, [the fix](../reference/macos-user-home-tiers.md#the-overlay-replaces-its-destinations-and-nothing-else)); the Mac test for it, `TestMacosUserOverlayInstallKeepsTheAgentStateBesideItsSkills`, has not run yet. ⚠ This cell read *"do not reach this home at all … there are none"* from 2026-08-23 until 2026-09-16, thirteen days after the copy shipped. |
| MCP preset wrappers | ✅ | 🟡 [M] (container pipeline; unverified on AC) | ❌ **not generated — SKIPPED BY RULING, and the launch says so** (Open Decision #4, resolved 2026-09-03). The bodies are Linux-absolute — `/usr/bin/chromium`, `exec /bin/node`, `/etc/fonts` in `mcp_wrappers.go`, no `GOOS` guard — and this backend bakes no image, so `DarwinEnvFrom` sets `Env.SkipMCPPresets`: no wrappers are written, the npm packages behind them are not installed either, no agent's MCP config gets an entry for a preset (since 2026-10-04; until then each named the missing `mcp-wrappers` `node`), and `RunDarwinBootstrap` warns whenever `mcp_presets` is non-empty, naming each preset it left out and `mcp_servers` as the way to configure a server here. `GenerateMCPWrappers` is now reached only from the Linux boot and from `yolo check`'s container-shaped preflight. ⚠ This cell said the darwin bootstrap runs it unconditionally, leaving "three dead files in a Mac home" — true of the mechanism until 2026-09-03, and "harmless until exec'd" stopped being true the day `mcp_presets` reached a real Mac config. |
| loopholes / host services | ✅ | ❌ **starts, cannot be reached** (2026-09-18) — the OpenAI service is the one AC starts, but on `container` 1.1.0 a container→host connection completes its handshake and carries nothing (measured 2026-09-15, `TestAppleContainerReachesHostLoopback`, and the same on every CI run through 2026-10-03); every pack loophole is reported inert with that reason (`36c47baa`). Local Network privacy, the likely culprit behind the published-port fault, is not the cause here on the evidence, and Apple's documented `--localhost` route is unmeasured ([`backend-parity.md`](../reference/backend-parity.md#container-to-host-reachability-on-apple-container)) | 🟡 **every admitted HOST loophole starts; no JAIL daemon does** (2026-09-18). The macos-user arm routes through `startLoopholesDisclosed` like every other backend, so the allow-list of one is gone — measured on a bare `"packs": ["claude"]`, the openai-auth broker AND claude's oauth broker start. The sandbox uid is granted each endpoint by ACL (`macosuser.EndpointGrantCommands`, from `BuildRunPlan`'s stage commands). **The credential service stays the only FAIL-CLOSED one.** The jail-side half runs nothing at all: the same config declares THREE jail daemons and each is DECLINED BY NAME at launch, because `YOLO_JAIL_DAEMONS` is a container argv and `internal/macosuser` has no consumer for it. A loophole this backend cannot serve is inert and DISCLOSED as inert, with no pack exempt from that report — the `withoutOpenAIAuthPack` carve-out was deleted on 2026-09-18, having made the one service the backend actually starts the single pack the launch said nothing about. ⚠ This cell said "none start here" and called `EndpointGrantCommands` a built-but-uncalled primitive with zero production call sites; both stopped being true when the broker was wired to this arm. ⚠ **This cell went on to say Track L part 1 was NOT STARTED and the broker's spawn printed no host-exec disclosure** — false since `c28bfde7` (2026-09-17), which put this arm on the general `startLoopholesDisclosed` path, disclosure included. What remains is the jail half, blocked on [`OQ-DP8`](../reference/declaration-parity.md#decision-ledger) and [`OQ-DP9`](../reference/declaration-parity.md#decision-ledger) (since built: [reference](../reference/macos-user-nix-and-features.md#the-jail-daemons-run-in-the-sandbox)). |
| `env_sources` (API keys) | ✅ | ✅ | ✅ [L] (fixed 2026-07) |
| `security.blocked_tools` | ✅ | ✅ | ✅ [L] (baked into bootstrap) |
| `mise_tools`/`mcp`/`lsp` | ✅ | ✅ | ✅ [L] (baked into bootstrap) — but see the MCP-wrapper row |
| bridge networking (nested podman) | ✅ [L] | ⬜ (AC networks internally) | ⬜ (no container) |
| GPU passthrough | ⬜ macOS has none | ⬜ | ⬜ |
| Resource limits | via machine VM | ✅ native `--cpus/--memory` | ❌ Seatbelt has no cgroups |
| Isolation strength | VM | VM (per-container) | Seatbelt (weaker; documented) |

> [!WARNING]
> **A config key that is accepted and does nothing is worse than one that
> refuses** — the lesson `workspace_readonly` cost. It was delivered *only* as a
> container `-v …:ro` bind, so macos-user accepted the key and silently provided
> no protection, from the backend's introduction until 2026-08-23. Neither the
> config validator nor this matrix caught it; this matrix in fact recorded it as
> 🟡 *"Seatbelt [L]"*, which was a cell asserting a mechanism that did not exist.
> **When adding a row here, check the key is READ on that backend, not merely
> valid in the schema.** The fix was cheap once seen — Seatbelt already expresses
> the same policy natively — which is the point: the cost was never the fix, it
> was the months of believing the cell.

## 4. What's PROVEN vs. what's the next gate

**Proven on Linux/podman (this session):**
- Container builder image builds from the flake (`packages.builderImage`), and a
  real `ssh-ng` build runs inside it and returns its result. [L]
- macos-user native darwin package layer: buildEnv materialization yields exactly
  the declared packages (verified with real nix). [L]
- All the wiring/config-surface for macos-user (runtime select, dispatch, check
  gating, env_sources, blocked_tools, mcp/lsp). [L] + 1481 unit tests.

**The single most important Mac test — ✅ DONE (2026-07-17), AC column unblocked:**
> Can Apple Container run `builderImage` with its sshd reachable by the host nix
> daemon over ssh-ng? **YES.** AC pulled the GHCR image directly (no OCI-convert
> needed), ran it with an internal-network IP, and host nix built through it
> (`Trusted: 1` → `AC-CONTAINER-BUILDER-WORKS`). AC is now a fully-supported
> container-builder path alongside podman. Next: wire the CLI orchestration
> ([§5](#5-roadmap-ordered) item 3).

**macos-user end-to-end — ✅ DONE (2026-07-21), macos-user column unblocked:**
> Does the native no-VM backend run an agent as `_yolojail` under Seatbelt with
> `packages:` materialized via native aarch64-darwin nix? **YES.** All four J2
> behaviors (fresh-inode re-exec, Go bootstrap self-exec, finding-6 password,
> [OQ-1](../plans/runbooks/macos-user-manual-checks.md#OQ-1) path_helper acceptance bar — `which just` → `/nix/store/…`), plus
> creds-invisible and teardown idempotence, observed on real HW (macOS 26.5
> arm64). Re-measured 2026-09-10 in [macos-user-manual-checks.md](../plans/runbooks/macos-user-manual-checks.md#3-the-acceptance-bar--packages-reaches-the-agent).

**Other Mac-only gates (rewritten 2026-08-23).** The single sentence this
replaces named only the AC "run agent in jail" row. The actual list, in the
order a Mac session should attack it:

1. ~~**The Mac's config still uses the removed `agents` key**~~ — **CLOSED.** The key is `packs`
   on that machine and `yolo check` is green there (41 passed, 4 warnings, 2026-09-11); the
   installed binary is current, `just install` having run in that session. What the staleness cost
   is recorded above.
2. ~~**The `sudo -u _yolojail` pack-staging step**~~ — **CLOSED 2026-09-11.** The user switch and
   the staging above it both ran; see row (a) and (c) of the macos-user delta row in
   [§1](#1-the-three-macos-runtimes-where-the-agent-runs).
3. **D4's one download proof** ([§2](#2-builder-how-the-linux-image--packages-get-built--container-runtimes-only) Cachix row).
4. **The AC "run agent in jail" row** — the original entry, still open.
5. **A2's hard error on a genuinely darwin-less package** — never exercised,
   because the only packages the Mac session used (`jq`, `just`) *do* build on
   darwin. It is implemented (revival plan A2, shipped 2026-09-04); only the live
   exercise is owed.

📄 [../plans/runbooks/macos-user-manual-checks.md](../plans/runbooks/macos-user-manual-checks.md)
is the collected list of what only a Mac can verify, and
[../plans/environment-manager-plan.md](../plans/environment-manager-plan.md) Phase 7 owns the
`guest` notch's Mac step.

## 5. Roadmap (ordered)

1. ✅ **[M] Prove the AC container builder** — DONE 2026-07-17 (real HW, see [§4](#4-whats-proven-vs-whats-the-next-gate)
   and the runbook). AC joins podman as a proven container-builder path.
2. ✅ **[M] macos-user end-to-end** — DONE 2026-07-21 (real HW, see [§4](#4-whats-proven-vs-whats-the-next-gate) and
   [macos-user-manual-checks.md](../plans/runbooks/macos-user-manual-checks.md#3-the-acceptance-bar--packages-reaches-the-agent)). The **path_helper login-shell PATH fix**
   (`.zprofile`/`.zshrc`/`.bash_profile` re-prepend the sandbox PATH after macOS
   path_helper) holds: `which just` → `/nix/store/…/bin/just`, not Homebrew's
   `/usr/local/bin`. Two jail-side fixes landed from the run: `--accept-flake-config`
   in `darwinpkg.nixFlags()` (honor the flake's own cachix substituter) and a
   linux-tag move of `resolveContainerCgroup` (darwin staticcheck FP).
3. ✅ **Wire the container builder into the CLI run/check path** — **DONE
   2026-07-21** (revival plan **J3**): `8abb67ce` resurrected
   `internal/containerbuilder` and added the session lifecycle; `c2f0b941` wired
   the offload into `AutoLoadImage`. Verified 2026-08-23 at
   `internal/image/autoload.go` (import, and the call through
   `BuildOffload`, a nil-returning stub on Linux and in tests). The
   Go-port-gap narrative below is the 2026-07-19 record of the problem, kept
   because it is why the package exists twice in git history:
   It shipped in Python 2026-07-17
   (`container_builder.py`'s `builder_session`: pull → run → wait-reachable →
   yield nix `--builders` line → ephemeral teardown, threaded through
   `image.auto_load_image`), proven end-to-end against real podman + nix in-jail.
   **Go-port gap (2026-07-19):** the Go port never wired the on-demand container
   builder into its image path — there is no Go equivalent of the builder-session
   threading. `internal/containerbuilder` was a straight port of the session
   logic but had zero importers, so it was deleted (`b3477fb`); resurrect it from
   git history when the CLI run/check wiring lands (J3).
4. ✅ **Publish `builderImage` to GHCR** — DONE + LIVE + PUBLIC. The
   `push-builder-image` job ran on the v0.6.0 release and pushed
   `ghcr.io/mschulkind-oss/yolo-jail-builder:{0.6.0,latest}` (arm64/linux,
   verified: anonymous pull HTTP 200, sshd :22). Package was flipped Public
   once in GHCR settings — visibility is a persistent per-PACKAGE property, so
   every future release's tags inherit it; no per-release action needed. (The
   auto-PATCH step was removed: it 404'd on the one case that mattered — first
   creation, which the default token can't admin — and was a no-op otherwise.)
5. ✅ **Remove the VM builder** (`internal/builder` + the `yolo builder` commands).
   Superseded by removal (Open Decision #3, 2026-07-23) — the container builder
   is the sole builder, so there is nothing to rework onto launchd.
   **DONE — verified 2026-08-23: `internal/builder` does not exist**, and both
   `yolo check`'s Image Build section and `nixdiag.LinuxBuilderRemedy` point at
   the container builder.
6. 🟡 **Turn on Cachix** — **the substituter is ON** (`flake.nix`,
   `730c258`, 2026-07-20), and `--accept-flake-config` is passed on every nix
   invocation so it is actually consulted (`internal/image/nixflags.go`,
   `internal/darwinpkg/darwinpkg.go`). Cache, account and
   `CACHIX_AUTH_TOKEN` all exist. What is left is the Mac **download** proof,
   and only that: the first push was confirmed 2026-09-02 from the Actions log
   ([§2](#2-builder-how-the-linux-image--packages-get-built--container-runtimes-only) Cachix row). Removes the builder entirely for cached images.
7. ~~QEMU `darwin.linux-builder` as the documented fallback~~ — REMOVED
   (Open Decision #3, 2026-07-23). No longer a documented fallback; the
   container builder is the sole builder. A user's own nix-darwin
   `linux-builder` remains only as a personal escape hatch (row above).
8. 💬 <a id="OQ-MX1"></a>**[OQ-MX1](#OQ-MX1): Decide what replaces `macos-26-intel` once Nix drops Intel Macs**

   Waits on Nix's support for Intel Macs ending: nixpkgs 26.05, the last branch supporting
   them, is security-fixed only to 2026-12-31, and the maintainer deferred the choice until then. The
   background, and each option's cost in full, are in
   [Replacing `macos-26-intel`](#replacing-macos-26-intel--the-background-and-each-options-cost).
   - **(A)** Move the podman macOS suite onto the self-hosted Mac, dispatched the way the
     Apple Container job is.
   - **(B)** Drop the container-backend macOS tests to macos-user only, on GitHub's hosted
     `macos-latest`.
   - **(C)** Keep the Intel runner on the frozen 26.05 pin until GitHub retires the image.

   <!-- vantage: question id=OQ-MX1 leaning="(A): move the podman macOS suite onto the self-hosted Mac that already runs the Apple Container job. Podman stays a supported Mac runtime on Apple Silicon for features Apple Container lacks, and uptime-shaped coverage is the trade already accepted there. (B) is the fallback if a full run on one machine is too slow." -->

   _Leaning:_ **(A).** The runner exists and already carries one Mac backend. Podman stays a
   supported Mac runtime on Apple Silicon too, for the shared Claude login and published ports
   Apple Container lacks ([`macos.md`](../../userguide/guides/macos.md#choosing-a-setup)), so
   its hardware coverage is worth keeping, and coverage shaped like the Mac's uptime is the trade
   already accepted for Apple Container. (B) is the cheap fallback if a full run on one machine
   proves too slow. Option C keeps covering Intel Macs, where the guide sends Intel users, but only
   postpones the choice to late 2027.

   **Answer:**
   > **Deferred in review 2026-10-05, none of the options:** *"defer until it happens."* What
   > replaces the Intel runner is decided when Nix actually drops Intel Macs, that is when
   > nixpkgs 26.05's security support ends on 2026-12-31, and not before. Until then the podman
   > macOS suite stays on `macos-26-intel` on the 26.05 pin. The question is 🔒 until that date;
   > its options and leaning are to be re-checked against the runners of the day when it is
   > asked again.

9. 💬 <a id="OQ-SH1"></a>**[OQ-SH1](#OQ-SH1): Is macos-user self-hosting worth pursuing at all?** (maintainer; blocks nothing)

   <!-- vantage: question id=OQ-SH1 -->

   A macos-user jail cannot launch another one: `sudo` cannot run inside a Seatbelt sandbox, and
   a sandbox refuses any profile but its own (measured 2026-09-03;
   [DP-D14](../reference/declaration-parity.md#ruled-divergences)).
   Options when filed:

   - develop the pieces inside a macos-user jail, which works today;
   - use a podman jail on the Mac;
   - start a VM through Virtualization.framework, unproven;
   - a scoped sudoers rule, root-equivalent unless pinned exactly;
   - a host daemon that starts jails, rejected as the `docker.sock` pattern.

   Moved here on 2026-10-16 from the deleted `macos-revival-and-distribution-plan.md`, where it
   was SH-1 (*SH*: self-hosting).

### Replacing `macos-26-intel` — the background and each option's cost

[OQ-MX1](#OQ-MX1), roadmap item 8 above, was NEW, added 2026-08-23. See
[§0](#0-the-platform-deadline--x86_64-darwin-is-on-a-clock): 26.05 is the last branch supporting
`x86_64-darwin` and is security-fixed only to the end of 2026, while the
nightly must stay on an Intel runner because GitHub's Apple Silicon runners
cannot nest a VM for Podman Machine. Deadline-driven, not
defect-driven, and the only item in the roadmap list with a date attached; the
maintainer deferred the ruling on 2026-10-05 until the window closes. *(The id was minted 2026-09-26 so the question can be
linked.)*

**Restated 2026-09-30.** When this was filed the self-hosted option meant standing up a
runner. One exists now: the maintainer registered a Mac on 2026-09-14 and it runs
[`apple-container.yml`](../../.github/workflows/apple-container.yml), dispatched by a
launchd agent on the Mac while it is awake. That workflow's header measured what such a
runner gives: coverage shaped like the Mac's uptime, not like a cron. And
[`mac-actions-runner.md`](../reference/mac-actions-runner.md) records that moving the
podman suite there was considered and deferred on 2026-09-14. The options, lettered here
for the first time:
- **(A)** Move the podman macOS suite onto the self-hosted Mac, dispatched the way the
  Apple Container job is. Keeps real Podman Machine coverage on arm64. Cost: runs happen
  only while the Mac is awake, and today's twelve hosted shards become one machine, so a
  full run takes hours longer.
- **(B)** Drop the container-backend macOS tests to macos-user only, which runs on GitHub's
  hosted `macos-latest`. Cost: podman on macOS loses its only hardware coverage; the
  argv-level Linux tests remain.
- **(C)** Keep the Intel runner on the frozen 26.05 pin after its security window closes,
  until GitHub retires the image (planned around late 2027). Cost: the flake keeps an
  unpatched nixpkgs for `x86_64-darwin`, which is also what a real Intel Mac user gets.

## 6. Cross-refs
- **[runbooks/mac-ac-container-builder.md](../plans/runbooks/mac-ac-container-builder.md)** — Mac test (zero-sudo) for the gating AC-builder cell.
- **[runbooks/macos-user-manual-checks.md](../plans/runbooks/macos-user-manual-checks.md)** — what only a Mac can verify about the macos-user backend.
- [image-staging-vs-baking.md](../reference/image-staging-vs-baking.md#the-macos-linux-builder-for-a-linux-reader) — the container builder that offloads a Mac's Linux image build, and why a Mac needs one, explained for a Linux reader.
- [macos-no-vm-direction.md](../reference/macos-no-vm-direction.md) — the "pursue both backends" decision.
- [macos-user-nix-and-features.md](../reference/macos-user-nix-and-features.md) — the macos-user backend's reference: native nix, and the surface a container would have given you.
- [image-staging-vs-baking.md](../reference/image-staging-vs-baking.md#the-binary-cache) — the binary cache, the prebuilt-download happy path.
- **[macos-user-manual-checks.md](../plans/runbooks/macos-user-manual-checks.md)** — what only a Mac can verify on the macos-user backend, item by item, with each item's automated twin and the open threads; [environment-manager-plan.md](../plans/environment-manager-plan.md) Phase 7 owns the `guest` notch's Mac step.
- [provisioner-sets.md](../reference/provisioner-sets.md) — absorbed `noncontainer-nix-environment.md` on 2026-09-11, split on 2026-09-20, and graduated to `docs/reference/provisioner-sets.md`. Its [Decision Ledger](../reference/provisioner-sets.md#decision-ledger) (`N2`, [`OQ-NX2`](../reference/provisioner-sets.md#OQ-NX2), [`OQ-NX6`](../reference/provisioner-sets.md#OQ-NX6)) records the shipped nix-profile work; the survey half, [provisioner-evidence.md](../design/provisioner-evidence.md), is where [macOS vs Linux coverage and freshness](../design/provisioner-evidence.md#37-macos-vs-linux-coverage-freshness-and-the-traps) measured the `x86_64-darwin` drop probe-by-probe and where its retraction lives.

## Decision Ledger

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| [OQ-MX1](#OQ-MX1) | **Deferred until it happens, none of the options:** what replaces `macos-26-intel` is decided when Nix drops Intel Macs, when nixpkgs 26.05's security support ends on 2026-12-31; until then the podman macOS suite stays on the Intel runner and the 26.05 pin | 2026-10-05 | [OQ-MX1](#OQ-MX1), [§0](#0-the-platform-deadline--x86_64-darwin-is-on-a-clock) | deferred |
| OQ-MX2 | **Moot:** the three `packages:`-declaring tests no longer fail on the builder-less nightly runner, so no skip is needed. The nightly substitutes their image variants from Cachix, and the store-delivery test skips off Linux; a cache miss failing them is the wanted signal | 2026-09-30 | [§0.1](#01-ci-status--the-macos-nightly) | ✅ measured 2026-09-29 |
