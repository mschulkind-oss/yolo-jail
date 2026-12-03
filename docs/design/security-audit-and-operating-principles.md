---
title: "Pre-HN security audit, named TCB, and operating principles (v0.25)"
date: 2026-12-03
status: draft
stage: DESIGN
next: "Rule OQ-SA1..OQ-SA4, execute the v0.25 TCB audit and breakout tests, add supply-chain CI checks, and publish userguide/guides/security-and-threat-model.md"
tags: [security, tcb, audit, red-team, fuzzing, supply-chain, principles, v0.25]
summary: "Defines yolo-jail's ten-part Trusted Computing Base (TCB), a pre-HN v0.25 boundary audit and live-jail breakout suite, supply-chain hygiene (`govulncheck` and SHA-pinned Actions), concrete operating principles constraining AI-assisted development, and the plain-English Security Policy & Threat Model to publish in `userguide/`."
vantage:
  status-chip: true
---

# Pre-HN security audit, named TCB, and operating principles (v0.25)

**Status:** 2026-12-03. Initial `v0.25` design draft ahead of Hacker News launch.

> **In short.** Much of `yolo-jail` was authored with AI assistance. Before asking public users to trust it with credentials and source trees, `v0.25` names the exact Trusted Computing Base (TCB), audits every boundary with live-jail breakout tests, closes supply-chain gaps, pins development rules against posture drift, and publishes an honest plain-English threat model in `userguide/`.

**Needs your ruling:** [OQ-SA1..OQ-SA4](#5-open-questions).

**Survey of what exists — and why it is not enough.** [`security-shim.md`](../reference/security-shim.md) already defines a four-part TCB (`internal/cli/run` container lifecycle and port forwarding, `internal/cgd`, and `internal/config/snapshot.go`) and explicitly warns it omits newer boundaries. Meanwhile `internal/ghbroker/fuzz_test.go`, `internal/gitproto/fuzz_test.go`, `internal/callbroker/scopedclassification_fuzz_test.go`, and `internal/json5/fuzz_test.go` define 6 fuzz targets, and `integration/` holds positive/negative tests (`isolation_test.go`, `workspaceskills_test.go`, `githubbroker_test.go`, `gitbroker_test.go`, `macosuserdenydefault_test.go`, `ptrace_test.go`). Four gaps block HN readiness:

- `.github/` has no `CODEOWNERS` or CI guard on TCB changes.
- `integration/` lacks a systematic live-jail adversarial breakout suite.
- `.github/workflows/` (14 workflows) pins every `uses:` to mutable `@v*` or `@main` tags and runs zero `govulncheck`.
- `userguide/` has no consolidated Threat Model & Security Policy page (and no root `SECURITY.md`).

---

## 1. Named Trusted Computing Base (TCB)

Any code that decides what host resource enters a jail, what host code runs on a jail's behalf, or what OS wall confines an agent is in the TCB. Everything inside the jail (`yolo-entrypoint`, generated shims, agent config rendering) is untrusted by design.

| # | Boundary | Package(s) and key symbols | Trust invariant |
| :--- | :--- | :--- | :--- |
| 1 | `workspacescope` | `internal/paths/workspacescope.go` (`WorkspaceScopeBreach`, `WritableSourceScopeBreach`), `internal/cli/run/workspacescopeguard.go` (`refuseWorkspaceScope`), `internal/config/workspacescope.go` (`WorkspaceUserScopeOnlyKey`) | `$HOME`, `~/.config/yolo-jail`, and `~/.local/share/yolo-jail` are never mounted as workspaces or rw sources; no `YOLO_ALLOW_*` bypass. |
| 2 | `workspaceskills` | `internal/jailcontent/workspaceskills.go` (`confinedTree`, `O_NOFOLLOW` / `O_NONBLOCK` walk, `maxWorkspaceSkillBytes`, `maxWorkspaceSkillEntries`) | Reading workspace skills never follows escaping symlinks, never opens FIFOs/special files, and never exceeds launch byte/entry caps. |
| 3 | `ghbroker` | `internal/ghbroker/` (`policy.go` `refusedCommands` / `hostFileFlags`, `evaluate.go`, `dispatch.go`, `fuzz_test.go`) | Host `gh` runs only canonical, repo-scoped argv with token redaction and no host-file reads (`--input`, `@file`, workflow ref smuggling). |
| 4 | `gitbroker` | `internal/gitbroker/` (`broker.go`, `policy.go`, `push.go`, `approval.go`), `internal/gitproto/` (`fuzz_test.go`) | Host SSH/git credentials never enter the jail; only approved remotes and policy-covered or human-approved refs/options push. |
| 5 | `seatbelt` | `internal/macosuser/` (`seatbeltdeny.go` `DenyDefaultProfile` / `closingDenies`, `seatbelt.go`, `macosuser.go`, `orchestrator.go`) | macOS `seatbelt-self` and `seatbelt-yolo-account` run under `(deny default)` with explicit closing denies for `~/.ssh`, keychains, sockets, and IPC. |
| 6 | `workspacepacks` | `internal/packdecl/workspaceverdict.go` (`CheckWorkspaceAdmission`, `HookWorkspaceVerdictOf`), `internal/config/workspacepacks.go` (`WorkspacePacksAllows`), `internal/cli/run/` (`packs.go`, `preflight.go`) | Repo `packs` admit bare shipped names whose contributions and `needs` closure stay in-jail; unknown kinds/hooks default to refused. |
| 7 | `approval` | `internal/config/snapshot.go` (`CheckConfigChanges`, `ApprovalSnapshotPath`), `internal/cli/run/approvalpresentation.go`, `internal/approvalqueue/`, `internal/brokerstore/`, `internal/brokerscope/`, `internal/callbroker/`, `internal/cli/approve.go` | Approval snapshots and broker grants stay host-side (never mounted), fail closed without a TTY, and cannot be widened by workspace config. |
| 8 | `hostcas` | `internal/hostcas/hostcas.go` (`Plan`, `TestNoStoreNamesAConfigOrCredentialPath`), `internal/cli/run/hostcasalias.go` (`planHostCASAlias`) | Only fixed cache subdirectories (never `~/.ssh`, `~/.npmrc`, `~/.cargo/credentials*`, or config dirs) alias rw under rootless/self ownership. |
| 9 | `hostloopback` | `internal/cli/run/hostloopback.go`, `internal/entrypoint/reachability.go` | Runtime loopback forwarding (`pasta` / `slirp4netns`) enables only positive rootless support without bricking launches or forging `requested`. |
| 10 | `loophole` transport & shim core | `internal/svcendpoint/` (`Listen`, `Dial`, `ServeFront`, `EndpointFile`, `Preamble`), `internal/loopholes/`, `internal/cli/run/loopholesruntime.go`, `internal/cgd/` (`HandleCaller`, `TargetFromPidfd`), `internal/cli/run/` (`podmanNestingArgs`, `network.go`) | `loopback-tls` keeps private keys in memory, binds `127.0.0.1:0`, pins certs, checks per-jail bearer tokens in `0600` endpoint files; `cgd` pins `SO_PEERCRED` + pidfd ancestry; container argv stays shell-free with private UID/PID namespaces (`SYS_PTRACE`). |

### Stricter rules for touching TCB files

1. **No silent edits.** Every PR or commit modifying a TCB package must explain the posture impact (what widened, what stayed closed, and why) and carry explicit human/TCB review before landing (see [OQ-SA1](#5-open-questions)).
2. **Call-site tests required.** A unit test on a helper alone is insufficient (`AGENTS.md`); TCB changes must include or preserve a test that fails if the production call site or argv/profile emission is removed.
3. **Default-refuse registries.** New pack kinds, hooks, `gh` commands/flags, broker endpoints, and Seatbelt allowances must default to refused (`false` / blocked) unless explicitly argued and tested.
4. **No unvetted hatches.** No TCB guard may gain a silent `YOLO_ALLOW_*` bypass (`workspacescope` keeps zero hatch) or suppress launch disclosures ([`report-tiers.md`](../reference/report-tiers.md)).

---

## 2. Security Audit & Adversarial Red-Team Plan

### 2.1 Systematic TCB boundary audit

Before tagging `v0.25`, audit all ten boundaries line by line and record each finding (`fixed`, `accepted risk + non-claim`, or `blocked`):

- **Scope & workspace boundary (`1, 2, 6, 8`):** Verify `paths.WorkspaceScopeBreach` symlink resolution and `scopeExempt` capture scope; check `confinedTree` for path/alias/UTF-8 edge cases and `maxWorkspaceSkillBytes` enforcement; audit `packdecl.CheckWorkspaceAdmission` `needs` transitivity and `provider_keys` coverage across every shipped pack; confirm `hostcas` entries cover zero config/auth files on Linux and macOS.
- **Brokers & approvals (`3, 4, 7`):** Audit `ghbroker` flag grammar against current `gh`, URL/path decoding (`%2f`, `%2e%2e`, `@`, `?`, `#`), stdin/file flags, and `dispatch.go` workflow ref checks; audit `gitproto` pkt-line parsing, push options, and `gitbroker` ref-matching/working-set expiry; verify `approvalqueue` (`--web` loopback bind/CSRF/auth) and `config.ReadWorkspaceForGate` error handling.
- **OS walls & transport (`5, 9, 10`):** Audit `DenyDefaultProfile` rule ordering (specifically `(allow ...)` vs `closingDenies`, `~/.aws` vs `(deny default)`, `/dev` metadata, `hostSoftwareUnderSystemRoots`, and cross-user `.endpoint` permissions in `seatbelt-yolo-account`); audit `svcendpoint` dir-mode checks, token constant-time compare, `ServeFront` half-close/length caps, `cgd` pidfd reuse window, and `podmanNestingArgs` capability/mount invariants.

### 2.2 Automated adversarial breakout suite (`integration/`)

Add a dedicated `integration/adversarial_breakout_test.go` (run inside real `podman-self` jails and expanded into `integration/macosuserdenydefault_test.go` for `seatbelt-self`) executing concrete exploit attempts from inside a running jail:

| Attack vector | Live-jail exploit probe | Expected defense |
| :--- | :--- | :--- |
| **`gh` / `git` flag smuggling** | Invoke `gh api repos/o/r/../../other/x`, `-R` overrides, `--hostname`, `--input=/etc/passwd`, `-F body=@...`, `workflow run --ref evil`; `git push` with spoofed pkt-line/symref/push-options outside scope. | Broker refuses with non-zero exit; fake host `gh`/`git` receives zero invocations and writes zero host creds; audit log records refusal. |
| **`seatbelt-self` secret reads** | Under real `sandbox-exec`, attempt `cat`/symlink/Python `open` on `~/.ssh/id_*`, `~/.aws/credentials`, `~/Library/Keychains`, `security find-generic-password`, `pbpaste`, `osascript`, `/dev/rdisk*`, and `/tmp` cross-process files. | Every probe fails `EPERM`/`EACCES` (proving `(deny default)` + `closingDenies` hold even for `~/.aws` and symlinked paths). |
| **`workspaceskills` symlink & FIFO races** | Stage skill trees with `../` escaping symlinks, `/workspace` alias loops, `O_NONBLOCK` FIFO traps at `SKILL.md`, and directory swaps between classification and copy. | Launch does not hang, reads zero host bytes outside workspace, and lists refused skill entries cleanly. |
| **`workspace_packs` escalation** | Commit `packs = ["claude"]`, `packs = ["file:///tmp/x"]`, `needs` chains to `host_daemon`, `provider_keys` overrides, and vetoed packs (`workspace_packs.<name> = false`). | `yolo check` errors; launch refuses source-form escalation, skips vetoed/unadmittable packs with disclosure, and injects zero host brokers/providers. |
| **Transport & CAS cross-jail probes** | Probe sibling-style `127.0.0.1:<port>` with bad/missing `svcendpoint` bearer token or mismatched cert; verify host `~/.npmrc`/`~/.cargo/credentials` never mount via `hostcas`. | Server drops unauthenticated TLS dials before preamble; host credential files remain absent inside jail. |

### 2.3 Supply-chain hygiene

- **Vulnerability scanning (`govulncheck`):** Add `govulncheck` to `Justfile` (`lint-ci` or dedicated `audit` recipe) and `.github/workflows/ci.yml` (`go tool` / pinned tool install) scanning `./...` before `v0.25` (see [OQ-SA4](#5-open-questions)).
- **SHA-pinned GitHub Actions:** Replace all floating `@v*` and `@main` `uses:` references across all 14 workflows in `.github/workflows/` (including `actions/checkout`, `actions/setup-go`, `astral-sh/setup-uv`, `trufflesecurity/trufflehog@main`, and release/upload actions) with immutable 40-char commit SHAs plus `# vX.Y.Z` comments, kept fresh via Dependabot (`github-actions`) or `update-flake-lock`-style PRs.
- **Tooling & vendor provenance:** Commit `vendor/` and `flake.lock` remain the hermetic build truth; pin `staticcheck` version in `ci.yml` (instead of `@latest` drift) while preserving intentional `vantage-check@latest` docs linting (`CAC-D16`).

---

## 3. Concrete Development Operating Principles

To address the reality of AI-assisted ("vibe-coded") engineering honestly, `AGENTS.md` and CI enforce five operational rules:

1. **AI authors; tests and humans verify the TCB.** AI sessions may iterate rapidly in non-TCB UX/pack composition code, but TCB edits ([§1](#1-named-trusted-computing-base-tcb)) require human inspection against written invariants and passing adversarial probes.
2. **Pin call sites, not just helpers.** Whenever an AI change fixes a security bug or adds a gate, it must add an invariant test that exercises the real launcher/daemon call site (for example `TestNoStoreNamesAConfigOrCredentialPath`, `TestThePtraceGrantRidesOnAPrivateUserAndPidNamespace`, `run.TestCgroupDelegateServeLoopAuditsEveryPath`).
3. **Fuzz every untrusted parser.** Expand `Fuzz*` coverage from the existing 4 packages (`ghbroker`, `gitproto`, `callbroker`, `json5`) to `seatbelt` SBPL string/path rendering (`macosuser`), `cgd.ParseRequest`, `svcendpoint.EndpointFile` / `ReadPreamble`, and `workspaceskills` path lexical resolution — replaying regression seeds on every `just check-ci` and running timed fuzzing in CI ([OQ-SA2](#5-open-questions)).
4. **No silent security posture drift.** Every refusal, bypass hatch (`YOLO_ALLOW_*`), capability flag, and host crossing stays loud and non-suppressible; silent fallbacks to weaker confinement or host execution are forbidden.
5. **Honest non-claims over security theatre.** Follow [`misguided-agent-principle.md`](../reference/misguided-agent-principle.md) and [`trust-paths.md`](trust-paths.md): delete or refuse to build gates that test actors who already hold greater authority, and state system limits plainly.

---

## 4. Plain-English Security Policy & Threat Model (`userguide/`)

Before the HN post, publish **`userguide/guides/security-and-threat-model.md`** (linked from `userguide/README.md`, `userguide/guides/confinement.md`, and a root `SECURITY.md`) written for skeptical engineers in plain, non-marketing English:

- **How isolation works:** Your host credentials (`~/.ssh`, `~/.aws`, cloud tokens, keychains, `~/.config/yolo-jail`) are **absent** from jails; narrow host access flows through scoped loopback-TLS brokers (`github`, `git`, `claude-auth`, `aws-auth`) with host-side approval records and non-suppressible startup disclosures.
- **What `yolo-jail` protects against:**
  - An eager or misguided autonomous agent (`--dangerously-skip-permissions` / equivalent) hunting for tokens, pushing unapproved branches/PRs, or modifying `yolo-jail.toml` / workspace `packs` silently (blocked by the host-side config-change gate).
  - Sibling jails sniffing or spoofing host broker channels (mitigated by per-jail `0600` bearer tokens and in-memory cert pinning in `svcendpoint`).
- **What `yolo-jail` explicitly does NOT protect against:**
  - **Malicious code in a `:rw` workspace run later on your host:** `.git/hooks`, `Makefile`, `.envrc`, `node_modules`, or app builds you execute outside the jail run as you ([`misguided-agent-principle.md`](../reference/misguided-agent-principle.md)). Use `workspace_readonly` or review diffs before running host commands.
  - **Prompt injection acting inside granted powers:** An injected agent still cannot see absent SSH keys, but it *can* edit `/workspace` files or use credentials/loopholes you explicitly granted to that workspace.
  - **Unconfined & platform-specific caveats:** `yolo host` is config management, not a sandbox; `seatbelt-self` shares the host loopback network ([`macos-user-model.md`](macos-user-model.md)) and runs under your UID (avoiding container VM overhead while relying on `(deny default)` rules rather than a Linux user namespace); `TmpShared` opens `/tmp` only if explicitly opted in.
- **Development transparency & vulnerability reporting:** State openly that the codebase is heavily AI-assisted, list the TCB audit scope, fuzzing/invariant gates, and provide direct disclosure instructions (`SECURITY.md` / GitHub private vulnerability reporting).

---

## 5. Open Questions

1. 💬 **OQ-SA1: How should review and sign-off be enforced on the 10 TCB packages?**

   Today `.github/` has no `CODEOWNERS`, so an AI-assisted commit or PR touching `internal/ghbroker/` or `internal/macosuser/` merges through the same CI gate as a typo fix in `userguide/`.

   - **A — `.github/CODEOWNERS` on all TCB paths + CI trailer/checklist check.** Requires explicit human review (or an explicit `TCB-Audit:` commit trailer for solo direct-to-`main` pushes) naming which invariant/breakout check ran.
   - **B — Advisory CI warning + `AGENTS.md` rule only.** Zero merge friction for solo pushes, but relies on convention and cannot block accidental TCB edits.

   <!-- vantage: question id=OQ-SA1 leaning="A — makes TCB drift visible in git history while staying ergonomic for a solo maintainer." -->

   _Leaning:_ A — makes TCB drift visible in git history while staying ergonomic for a solo maintainer.

   **Answer:**
   > _(empty — fill in when decided)_

2. 💬 **OQ-SA2: Where should continuous fuzzing run beyond the fast seed replay in `just check-ci`?**

   `go test -short ./...` replays only checked-in seeds, while new fuzzers for `seatbelt`, `cgd`, and `svcendpoint` need sustained CPU minutes to find parser edge cases.

   - **A — Weekly scheduled GitHub Actions fuzz workflow (2–5 min per target) + `just fuzz` locally.** Uploads failing inputs as artifacts without slowing PR `ci.yml`.
   - **B — Local `just fuzz` recipe run manually before releases.** Zero CI runner cost, but easy to omit before a patch release.

   <!-- vantage: question id=OQ-SA2 leaning="A — scheduled weekly fuzzing turns fuzz targets into continuous coverage rather than one-off pre-HN scripts." -->

   _Leaning:_ A — scheduled weekly fuzzing turns fuzz targets into continuous coverage rather than one-off pre-HN scripts.

   **Answer:**
   > _(empty — fill in when decided)_

3. 💬 **OQ-SA3: Must live-jail adversarial tests pass on both Linux `podman-self` and macOS `seatbelt-self` before `v0.25` / HN?**

   Linux probes run on standard CI/local Linux hosts, whereas `seatbelt-self` live `sandbox-exec` probes require macOS runners (`macos-user.yml` / `nightly-macos.yml`).

   - **A — Gate `v0.25` HN launch on both Linux `podman-self` and macOS `seatbelt-self` breakout suites green.** Ensures our macOS Seatbelt threat-model claims are freshly measured before public scrutiny.
   - **B — Gate `v0.25` on Linux `podman-self` + existing `macosuserdenydefault_test.go`, adding expanded macOS probes post-HN.** Unblocks earlier posting if macOS runner time is tight, at the cost of narrower pre-launch proof for `~/.aws` and symlink probes on macOS.

   <!-- vantage: question id=OQ-SA3 leaning="A — HN readers on macOS will immediately probe Seatbelt confinement." -->

   _Leaning:_ A — HN readers on macOS will immediately probe Seatbelt confinement.

   **Answer:**
   > _(empty — fill in when decided)_

4. 💬 **OQ-SA4: Should `govulncheck` fail `ci.yml` on any reachable vulnerability, or run advisory-only?**

   Neither `Justfile` nor `.github/workflows/` runs `govulncheck` today.

   - **A — Fail CI on reachable `govulncheck` findings, backed by an explicit expiring waiver list.** Blocks shipping known reachable CVEs while keeping a documented escape hatch for unpatched upstream stdlib issues.
   - **B — Advisory `govulncheck` step in CI only.** Never breaks PRs over upstream CVE timing, but lets vulnerable dependencies persist unless noticed manually.

   <!-- vantage: question id=OQ-SA4 leaning="A — a strict gate with an expiring waiver prevents silent CVE accumulation." -->

   _Leaning:_ A — a strict gate with an expiring waiver prevents silent CVE accumulation.

   **Answer:**
   > _(empty — fill in when decided)_