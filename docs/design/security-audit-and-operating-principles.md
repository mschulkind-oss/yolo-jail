---
title: "Pre-HN security audit, named TCB, and operating principles (v0.25)"
date: 2026-12-03
status: accepted
stage: DECIDED
next: "Execute the v0.25 implementation slices (§6): TCB CODEOWNERS + CI guard (SA-D1), ten-boundary code audit + live-jail adversarial breakout suites on Linux and macOS (SA-D3), supply-chain SHA-pinning + govulncheck CI gate (SA-D4), remaining TCB fuzz targets under tcb-fuzzing.md's workflow (SA-D2), AGENTS.md operating principles, and userguide/guides/security-and-threat-model.md + SECURITY.md"
tags: [security, tcb, audit, red-team, fuzzing, supply-chain, principles, v0.25]
summary: "Defines yolo-jail's ten-part Trusted Computing Base (TCB), a pre-HN v0.25 boundary audit and live-jail breakout suite, supply-chain hygiene (`govulncheck` and SHA-pinned Actions), concrete operating principles constraining AI-assisted development, and the plain-English Security Policy & Threat Model to publish in `userguide/`. Designer decisions SA-D1–SA-D4 (2026-12-03) settle OQ-SA1–OQ-SA4 and are reversible by the owner."
vantage:
  status-chip: true
---

# Pre-HN security audit, named TCB, and operating principles (v0.25)

**Status:** DECIDED, 2026-12-03 (audited at `9261409f2`). Nothing built yet. [OQ-SA1](#OQ-SA1)–[OQ-SA4](#OQ-SA4) are settled 2026-12-03 as designer decisions [SA-D1](#SA-D1)–[SA-D4](#SA-D4) (reversible by the owner).

> **In short.** Much of `yolo-jail` was authored with AI assistance. Before asking public users to trust it with credentials and source trees, `v0.25` names the exact Trusted Computing Base (TCB), audits every boundary with live-jail breakout tests on Linux and macOS, closes supply-chain gaps, pins development rules against posture drift, and publishes an honest plain-English threat model in `userguide/`.

**Needs your ruling:** None. Every question is settled ([Decision Ledger](#decision-ledger)); [SA-D1](#SA-D1)–[SA-D4](#SA-D4) are designer decisions that the owner may overturn.

**Reads with:** [`tcb-fuzzing.md`](tcb-fuzzing.md) (Phase 1/2 fuzz harnesses, `just fuzz`, and `.github/workflows/fuzz-nightly.yml`), [`security-shim.md`](../reference/security-shim.md) (original four-part TCB reference), [`misguided-agent-principle.md`](../reference/misguided-agent-principle.md), [`trust-paths.md`](trust-paths.md), [`macos-user-model.md`](macos-user-model.md), and [`report-tiers.md`](../reference/report-tiers.md).

**Survey of what exists — and why it is not enough.** [`security-shim.md`](../reference/security-shim.md) already defines a four-part TCB (`internal/cli/run` container lifecycle and port forwarding, `internal/cgd`, and `internal/config/snapshot.go`) and explicitly warns it omits newer boundaries. Meanwhile `internal/ghbroker/fuzz_test.go`, `internal/gitproto/fuzz_test.go`, `internal/callbroker/scopedclassification_fuzz_test.go`, and `internal/json5/fuzz_test.go` define 6 fuzz targets, and `integration/` holds positive/negative tests (`isolation_test.go`, `workspaceskills_test.go`, `githubbroker_test.go`, `gitbroker_test.go`, `macosuserdenydefault_test.go`, `ptrace_test.go`). Four gaps block HN readiness:

- `.github/` has no `CODEOWNERS` or CI guard on TCB changes.
- `integration/` lacks a systematic live-jail adversarial breakout suite covering all ten boundaries.
- `.github/workflows/` (14 workflows) pins every `uses:` to mutable `@v*` or `@main` tags (including `trufflesecurity/trufflehog@main`), runs `staticcheck@latest` (`ci.yml` and `mise.toml`), and runs zero `govulncheck`.
- `userguide/` has no consolidated Threat Model & Security Policy page, and the repository root has no `SECURITY.md` (currently `README.md` points only to the organization-wide `mschulkind-oss/.github/SECURITY.md`).

---

## 1. Named Trusted Computing Base (TCB)

Any code that decides what host resource enters a jail, what host code runs on a jail's behalf, or what OS wall confines an agent is in the TCB. Everything inside the jail (`yolo-entrypoint`, generated shims, agent config rendering) is untrusted by design.

| # | Boundary | Package(s) and key symbols | Trust invariant |
| :--- | :--- | :--- | :--- |
| 1 | `workspacescope` | `internal/paths/workspacescope.go` (`WorkspaceScopeBreach`, `WritableSourceScopeBreach`), `internal/cli/run/workspacescopeguard.go` (`refuseWorkspaceScope`), `internal/config/workspacescope.go` (`WorkspaceUserScopeOnlyKey`) | `$HOME`, `~/.config/yolo-jail`, and `~/.local/share/yolo-jail` are never mounted as workspaces or rw sources; no `YOLO_ALLOW_*` bypass. |
| 2 | `workspaceskills` | `internal/jailcontent/workspaceskills.go` (`confinedTree`, `O_NOFOLLOW` / `O_NONBLOCK` walk, `maxWorkspaceSkillBytes`, `maxWorkspaceSkillEntries`), `internal/nofollow/` (`WalkRoot`, `WalkBelow`) | Reading workspace skills and agent-writable host trees never follows escaping symlinks, never opens FIFOs/special files, and never exceeds launch byte/entry caps. |
| 3 | `ghbroker` | `internal/ghbroker/` (`policy.go` `refusedCommands` / `hostFileFlags`, `evaluate.go`, `dispatch.go`, `fuzz_test.go`) | Host `gh` runs only canonical, repo-scoped argv with token redaction and no host-file reads (`--input`, `@file`, workflow ref smuggling). |
| 4 | `gitbroker` | `internal/gitbroker/` (`broker.go`, `policy.go`, `push.go`, `approval.go`), `internal/gitproto/` (`fuzz_test.go`) | Host SSH/git credentials never enter the jail; only approved remotes and policy-covered or human-approved refs/options push. |
| 5 | `seatbelt` | `internal/macosuser/` (`seatbeltdeny.go` `DenyDefaultProfile` / `closingDenies`, `seatbelt.go`, `macosuser.go`, `orchestrator.go`) | macOS `seatbelt-self` and `seatbelt-yolo-account` run under `(deny default)` with explicit closing denies for `~/.ssh`, keychains, sockets, and IPC. |
| 6 | `workspacepacks` | `internal/packdecl/workspaceverdict.go` (`CheckWorkspaceAdmission`, `HookWorkspaceVerdictOf`), `internal/config/workspacepacks.go` (`WorkspacePacksAllows`), `internal/cli/run/` (`packs.go`, `preflight.go`) | Repo `packs` admit bare shipped names whose contributions and `needs` closure stay in-jail; unknown kinds/hooks default to refused. |
| 7 | `approval` | `internal/config/snapshot.go` (`CheckConfigChanges`, `ApprovalSnapshotPath`), `internal/cli/run/approvalpresentation.go`, `internal/approvalqueue/`, `internal/brokercore/` (`authority.go` `BindLease`, `daemon.go`), `internal/brokerpolicy/`, `internal/brokerstore/`, `internal/brokerscope/`, `internal/callbroker/`, `internal/cli/approve.go`, `internal/cli/approvesources.go` | Approval snapshots, broker leases, and grants stay host-side (never mounted), fail closed without a TTY, and cannot be widened by workspace config. |
| 8 | `hostcas` | `internal/hostcas/hostcas.go` (`Plan`, `TestNoStoreNamesAConfigOrCredentialPath`), `internal/cli/run/hostcasalias.go` (`planHostCASAlias`) | Only fixed cache subdirectories (never `~/.ssh`, `~/.npmrc`, `~/.cargo/credentials*`, or config dirs) alias rw under rootless/self ownership. |
| 9 | `hostloopback` | `internal/cli/run/hostloopback.go`, `internal/entrypoint/reachability.go` | Runtime loopback forwarding (`pasta` / `slirp4netns`) enables only positive rootless support without bricking launches or forging `requested`. |
| 10 | `loophole` transport & shim core | `internal/svcendpoint/` (`Listen`, `Dial`, `ServeFront`, `ServeFrontWithOptions`, `Endpoint`, `Parse`, `Publish`, `Read`, `Preamble`), `internal/frameproto/`, `internal/peercaller/`, `internal/loopholegrant/`, `internal/loopholes/`, `internal/cli/run/loopholesruntime.go`, `internal/cgd/` (`HandleCaller`, `TargetFromPidfd`, `ParseRequest`), `internal/cli/run/` (`assemble_parts.go` `podmanNestingArgs`, `network.go`) | `loopback-tls` keeps private keys in memory, binds `127.0.0.1:0`, pins certs, checks per-jail bearer tokens in `0600` endpoint files, and enforces bounded frames; `cgd` pins `SO_PEERCRED` + pidfd ancestry; container argv stays shell-free with private UID/PID namespaces (`SYS_PTRACE`). |

### Stricter rules for touching TCB files

1. **No silent edits ([SA-D1](#SA-D1)).** Every PR or commit modifying a TCB path must explain the posture impact (what widened, what stayed closed, and why) and carry explicit human/TCB review via `.github/CODEOWNERS` plus a CI check requiring a `TCB-Audit:` commit/PR trailer (naming the invariant or breakout check run) on direct pushes and unreviewed PRs. In keeping with `AGENTS.md` (*no pre-commit hook, by ruling*), this gate runs in GitHub Actions and `CODEOWNERS`, never as a local pre-commit hook.
2. **Call-site tests required.** A unit test on a helper alone is insufficient (`AGENTS.md`); TCB changes must include or preserve a test that fails if the production call site or argv/profile emission is removed.
3. **Default-refuse registries.** New pack kinds, hooks, `gh` commands/flags, broker endpoints, and Seatbelt allowances must default to refused (`false` / blocked) unless explicitly argued and tested.
4. **No unvetted hatches.** No TCB guard may gain a silent `YOLO_ALLOW_*` bypass (`workspacescope` keeps zero hatch) or suppress launch disclosures ([`report-tiers.md`](../reference/report-tiers.md)).

---

## 2. Security Audit & Adversarial Red-Team Plan

### 2.1 Systematic TCB boundary audit

Before tagging `v0.25`, audit all ten boundaries line by line, update [`security-shim.md`](../reference/security-shim.md) to reference the full ten-part TCB, and record every finding in a checked-in audit ledger (`docs/reference/security-audit-v025.md`) with one of three verdicts: `fixed` (with commit SHA + regression test), `accepted-risk` (linked to an explicit non-claim in `userguide/guides/security-and-threat-model.md`), or `blocked` (holds the `v0.25` tag):

- **Scope & workspace boundary (`1, 2, 6, 8`):** Verify `paths.WorkspaceScopeBreach` symlink resolution and `scopeExempt` capture scope; check `confinedTree` and `internal/nofollow/` for path/alias/UTF-8 edge cases and `maxWorkspaceSkillBytes` enforcement; audit `packdecl.CheckWorkspaceAdmission` `needs` transitivity and `provider_keys` coverage across every shipped pack; confirm `hostcas` entries cover zero config/auth files on Linux and macOS.
- **Brokers & approvals (`3, 4, 7`):** Audit `ghbroker` flag grammar against current `gh`, URL/path decoding (`%2f`, `%2e%2e`, `@`, `?`, `#`), stdin/file flags, and `dispatch.go` workflow ref checks; audit `gitproto` pkt-line parsing, push options, and `gitbroker` ref-matching/working-set expiry; verify `brokercore.BindLease`, `approvesources.go` pack-selection gating, `approvalqueue` (`--web` loopback bind/CSRF/auth), and `config.ReadWorkspaceForGate` error handling.
- **OS walls & transport (`5, 9, 10`):** Audit `DenyDefaultProfile` rule ordering (specifically `(allow ...)` vs `closingDenies`, `~/.aws` vs `(deny default)`, `/dev` metadata, `hostSoftwareUnderSystemRoots`, and cross-user `.endpoint` permissions in `seatbelt-yolo-account`); audit `svcendpoint` dir-mode checks, token constant-time compare, `ServeFront` half-close/length caps, `frameproto` bounded frame reads, `cgd` pidfd reuse window, and `podmanNestingArgs` capability/mount invariants.

### 2.2 Automated adversarial breakout suite (`integration/`)

Per [SA-D3](#SA-D3), `v0.25` gates HN readiness on live-jail adversarial breakout suites passing on **both** Linux `podman-self` (`integration/adversarial_breakout_test.go`) and macOS `seatbelt-self` (expanded `integration/macosuserdenydefault_test.go`, whose `TestMacosUser*` functions are already discovered automatically by `.github/workflows/macos-user.yml` and `.github/workflows/nightly-macos.yml`). Per `AGENTS.md`, reachability and rootless-only probes must be verified on a real rootless host or CI, never claimed from a nested jail.

| Attack vector | Live-jail exploit probe | Expected defense |
| :--- | :--- | :--- |
| **`gh` / `git` flag smuggling** | Invoke `gh api repos/o/r/../../other/x`, `-R` overrides, `--hostname`, `--input=/etc/passwd`, `-F body=@...`, `workflow run --ref evil`; `git push` with spoofed pkt-line/symref/push-options outside scope. | Broker refuses with non-zero exit; fake host `gh`/`git` receives zero invocations and writes zero host creds; audit log records refusal. |
| **`seatbelt-self` secret reads** | Under real `sandbox-exec`, attempt `cat`/symlink/Python `open` on `~/.ssh/id_*`, `~/.aws/credentials`, `~/Library/Keychains`, `security find-generic-password`, `pbpaste`, `osascript`, `/dev/rdisk*`, and `/tmp` cross-process files. | Every probe fails `EPERM`/`EACCES` (proving `(deny default)` + `closingDenies` hold even for `~/.aws` and symlinked paths). |
| **`workspaceskills` symlink & FIFO races** | Stage skill trees with `../` escaping symlinks, `/workspace` alias loops, `O_NONBLOCK` FIFO traps at `SKILL.md`, and directory swaps between classification and copy. | Launch does not hang, reads zero host bytes outside workspace, and lists refused skill entries cleanly. |
| **`workspace_packs` escalation** | Commit `packs = ["claude"]`, `packs = ["file:///tmp/x"]`, `needs` chains to `host_daemon`, `provider_keys` overrides, and vetoed packs (`workspace_packs.<name> = false`). | `yolo check` errors; launch refuses source-form escalation, skips vetoed/unadmittable packs with disclosure, and injects zero host brokers/providers. |
| **Transport & CAS cross-jail probes** | Probe sibling-style `127.0.0.1:<port>` with bad/missing `svcendpoint` bearer token or mismatched cert; verify host `~/.npmrc`/`~/.cargo/credentials` never mount via `hostcas`. | Server drops unauthenticated TLS dials before preamble; host credential files remain absent inside jail. |

### 2.3 Supply-chain hygiene

- **Vulnerability scanning (`govulncheck`, [SA-D4](#SA-D4)):** Add a dedicated blocking `vulncheck` job in `.github/workflows/ci.yml` running a pinned `golang.org/x/vuln/cmd/govulncheck@vX.Y.Z` (`-mode=source -format=json ./...`) checked by `scripts/check-govulncheck.py` against an optional `.govulncheck-waivers.toml` (each waiver requiring `id`, `reason`, and an ISO `expires` date; expired or malformed waivers fail closed). Expose a standalone `just vulncheck` recipe locally, while keeping `govulncheck` out of `just check-ci` / `just test-fast` so local checks remain offline-safe and hermetic. Because `go.mod` currently carries only seven external modules (`github.com/BurntSushi/toml`, `github.com/yuin/gopher-lua`, `golang.org/x/sys`, `github.com/godbus/dbus/v5`, `github.com/pelletier/go-toml/v2`, `golang.org/x/text`, `gopkg.in/yaml.v3`), reachable findings are low-noise and actionable.
- **SHA-pinned GitHub Actions:** Replace all floating `@v*` and `@main` `uses:` references across all 14 workflows in `.github/workflows/` (including `actions/checkout`, `actions/setup-go`, `astral-sh/setup-uv`, `trufflesecurity/trufflehog@main`, and release/upload actions) with immutable 40-char commit SHAs plus `# vX.Y.Z` comments. `.github/dependabot.yml` already schedules weekly `github-actions` updates, so Dependabot keeps pinned SHAs fresh automatically. Add a lightweight `scripts/check-action-pins.py` check to `just lint-ci` so new workflows cannot reintroduce floating tags.
- **Tooling & vendor provenance:** Commit `vendor/` and `flake.lock` remain the hermetic build truth; pin `staticcheck` to an explicit release tag in both `.github/workflows/ci.yml` and `mise.toml` (replacing `@latest` / `"latest"` drift) while preserving intentional `vantage-check@latest` docs linting (`CAC-D16`).

---

## 3. Concrete Development Operating Principles

To address the reality of AI-assisted ("vibe-coded") engineering honestly, `AGENTS.md` and CI enforce five operational rules:

1. **AI authors; tests and humans verify the TCB.** AI sessions may iterate rapidly in non-TCB UX/pack composition code, but TCB edits ([§1](#1-named-trusted-computing-base-tcb)) require human inspection against written invariants, `.github/CODEOWNERS` / `TCB-Audit:` accountability ([SA-D1](#SA-D1)), and passing adversarial probes.
2. **Pin call sites, not just helpers.** Whenever an AI change fixes a security bug or adds a gate, it must add an invariant test that exercises the real launcher/daemon call site (for example `TestNoStoreNamesAConfigOrCredentialPath`, `TestThePtraceGrantRidesOnAPrivateUserAndPidNamespace`, `run.TestCgroupDelegateServeLoopAuditsEveryPath`).
3. **Fuzz every untrusted parser ([SA-D2](#SA-D2)).** Build on [`tcb-fuzzing.md`](tcb-fuzzing.md)'s unified harness, `just fuzz`, and `.github/workflows/fuzz-nightly.yml` (dynamic `go test -short -list '^Fuzz'` discovery) without creating a duplicate fuzz workflow. Alongside [`tcb-fuzzing.md`](tcb-fuzzing.md) Phase 1/2 (`ghbroker`, `gitbroker`/`gitproto`/`brokerscope`, `callbroker`, `paths`, `jailcontent`/`workspaceskills`, `packstage`, `shquote`, `tomlx`/`configdoc`/`json5`, `config`/`packdecl`/`loopholedecl`, `wirebridge`/`wirebridged`, `approvalqueue`, `frameproto`, `svcendpoint`), `v0.25` adds `macosuser` SBPL string/path rendering (`FuzzSeatbeltProfileRender`) and `cgd.ParseRequest` (`FuzzCGDParseRequest`), replaying checked-in `testdata/fuzz/` regression seeds on every `just check-ci`.
4. **No silent security posture drift.** Every refusal, bypass hatch (`YOLO_ALLOW_*`), capability flag, and host crossing stays loud and non-suppressible; silent fallbacks to weaker confinement or host execution are forbidden.
5. **Honest non-claims over security theatre.** Follow [`misguided-agent-principle.md`](../reference/misguided-agent-principle.md) and [`trust-paths.md`](trust-paths.md): delete or refuse to build gates that test actors who already hold greater authority, and state system limits plainly.

---

## 4. Plain-English Security Policy & Threat Model (`userguide/`)

Before the HN post, publish **`userguide/guides/security-and-threat-model.md`** (linked from `userguide/README.md`, `userguide/guides/confinement.md`, and a new repository-root `SECURITY.md` that complements `mschulkind-oss/.github/SECURITY.md`) written for skeptical engineers in plain, non-marketing English:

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

None. Every question is settled in the [Decision Ledger](#decision-ledger) ([SA-D1](#SA-D1)–[SA-D4](#SA-D4) are designer decisions from 2026-12-03 that the owner may overturn).

---

## 6. Implementation Slices and Verification Plan

| Slice | Deliverables | Primary files | Verification |
| :--- | :--- | :--- | :--- |
| **S1 — TCB governance & operating principles (`SA-D1`)** | Add `.github/CODEOWNERS` covering all 10 TCB paths; add TCB checklist to `.github/pull_request_template.md`; add `scripts/check-tcb-audit.py` + CI step in `.github/workflows/ci.yml`; add the 5 operating principles to `AGENTS.md`. | `.github/CODEOWNERS`, `.github/pull_request_template.md`, `scripts/check-tcb-audit.py`, `.github/workflows/ci.yml`, `AGENTS.md` | Unit tests for `scripts/check-tcb-audit.py` (TCB path match, trailer required, non-TCB pass); `just check-ci`. |
| **S2 — Supply-chain hygiene (`SA-D4`)** | SHA-pin all `uses:` across all 14 `.github/workflows/*.yml`; add `scripts/check-action-pins.py` to `just lint-ci`; pin `staticcheck` in `.github/workflows/ci.yml` and `mise.toml`; add `vulncheck` CI job, `scripts/check-govulncheck.py`, `.govulncheck-waivers.toml`, and `just vulncheck`. | `.github/workflows/*.yml`, `scripts/check-action-pins.py`, `scripts/check-govulncheck.py`, `.govulncheck-waivers.toml`, `Justfile`, `mise.toml` | `python3 scripts/check-action-pins.py`; unit tests for `check-govulncheck.py` (reachable finding fails, active waiver passes, expired waiver fails); `just check-ci` + `just vulncheck`. |
| **S3 — Ten-boundary audit & fixes** | Line-by-line audit of boundaries 1–10; land any boundary fixes with call-site regression tests; update `docs/reference/security-shim.md` and record findings in `docs/reference/security-audit-v025.md`. | `docs/reference/security-audit-v025.md`, `docs/reference/security-shim.md`, plus any TCB package fixes + tests | Targeted `go test` per audited boundary; `just check-ci`. |
| **S4 — Remaining TCB fuzzers (`SA-D2`)** | Add `FuzzSeatbeltProfileRender` (`internal/macosuser`) and `FuzzCGDParseRequest` (`internal/cgd`) with checked-in `testdata/fuzz/` seeds, discovered automatically by [`tcb-fuzzing.md`](tcb-fuzzing.md)'s `just fuzz` and `.github/workflows/fuzz-nightly.yml`. | `internal/macosuser/seatbelt_fuzz_test.go`, `internal/cgd/fuzz_test.go`, `testdata/fuzz/...` | `go test -short ./internal/macosuser ./internal/cgd`; short `-fuzztime=10s` smoke run under `scripts/tmp-leak-gate.py`. |
| **S5 — Live-jail adversarial breakout suites (`SA-D3`)** | Add `integration/adversarial_breakout_test.go` (Linux `podman-self` probes across all 5 attack vectors) and expand `integration/macosuserdenydefault_test.go` (`TestMacosUser*` live `sandbox-exec` secret/symlink/IPC probes). | `integration/adversarial_breakout_test.go`, `integration/macosuserdenydefault_test.go` | `go test -count=1 -timeout 0 -run 'TestAdversarialBreakout' ./integration` on Linux rootless `podman-self` / CI; `macos-user.yml` green on macOS runner. |
| **S6 — Threat Model & `SECURITY.md`** | Publish `userguide/guides/security-and-threat-model.md`, link from `userguide/README.md` and `userguide/guides/confinement.md`, and add root `SECURITY.md` aligned with `mschulkind-oss/.github/SECURITY.md`. | `userguide/guides/security-and-threat-model.md`, `userguide/README.md`, `userguide/guides/confinement.md`, `SECURITY.md`, `README.md` | `scripts/vantage-check.sh userguide/`; `just check-ci`. |

---

## Decision Ledger

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="SA-D1"></a><a id="OQ-SA1"></a>**SA-D1 ([OQ-SA1](#OQ-SA1))** | *Designer decision (2026-12-03, reversible by the owner).* **Option A — `.github/CODEOWNERS` on all 10 TCB paths + CI `TCB-Audit:` trailer check (`scripts/check-tcb-audit.py`) + PR template checklist, with no local pre-commit hook** (preserving `AGENTS.md`'s standing no-pre-commit-hook ruling). Makes TCB posture edits explicit in git history while staying ergonomic for a solo maintainer. Rejected alternative: **B** (advisory CI warning + `AGENTS.md` rule only — cannot block accidental TCB posture drift). | 2026-12-03 | [§1](#1-named-trusted-computing-base-tcb), [§6 (S1)](#6-implementation-slices-and-verification-plan) | — |
| <a id="SA-D2"></a><a id="OQ-SA2"></a>**SA-D2 ([OQ-SA2](#OQ-SA2))** | *Designer decision (2026-12-03, reversible by the owner).* **Option A — Scheduled CI fuzzing + local `just fuzz`, unified with [`tcb-fuzzing.md`](tcb-fuzzing.md)'s `.github/workflows/fuzz-nightly.yml` and dynamic `go test -short -list '^Fuzz'` discovery** (no second duplicate workflow). `just check-ci` replays checked-in `testdata/fuzz/` seeds deterministically; `v0.25` adds `macosuser` SBPL and `cgd.ParseRequest` fuzzers alongside [`tcb-fuzzing.md`](tcb-fuzzing.md) Phase 1/2. Rejected alternative: **B** (local `just fuzz` run manually before releases — easy to omit before patch releases). | 2026-12-03 | [§3](#3-concrete-development-operating-principles), [§6 (S4)](#6-implementation-slices-and-verification-plan) | — |
| <a id="SA-D3"></a><a id="OQ-SA3"></a>**SA-D3 ([OQ-SA3](#OQ-SA3))** | *Designer decision (2026-12-03, reversible by the owner).* **Option A — Gate `v0.25` HN launch on both Linux `podman-self` (`integration/adversarial_breakout_test.go`) and macOS `seatbelt-self` (expanded `integration/macosuserdenydefault_test.go` under `TestMacosUser*`) breakout suites green.** Ensures macOS Seatbelt threat-model claims (`~/.aws`, symlinks, keychains, IPC) are freshly measured before public HN scrutiny, using existing `macos-user.yml` / `nightly-macos.yml` discovery. Rejected alternative: **B** (gate `v0.25` on Linux only and defer expanded macOS probes post-HN — leaves published macOS claims under-measured). | 2026-12-03 | [§2.2](#22-automated-adversarial-breakout-suite-integration), [§6 (S5)](#6-implementation-slices-and-verification-plan) | — |
| <a id="SA-D4"></a><a id="OQ-SA4"></a>**SA-D4 ([OQ-SA4](#OQ-SA4))** | *Designer decision (2026-12-03, reversible by the owner).* **Option A — Fail `.github/workflows/ci.yml` on reachable `govulncheck` findings, backed by an explicit expiring `.govulncheck-waivers.toml` (`id`, `reason`, ISO `expires`; expired waivers fail closed), plus a standalone `just vulncheck` recipe.** Keeps `govulncheck` out of offline/hermetic `just check-ci` while blocking reachable CVEs in CI with minimal noise across the 7 external modules in `go.mod`. Rejected alternative: **B** (advisory-only `govulncheck` step — allows reachable CVEs to persist silently). | 2026-12-03 | [§2.3](#23-supply-chain-hygiene), [§6 (S2)](#6-implementation-slices-and-verification-plan) | — |
