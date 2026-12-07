---
title: "Named TCB, security audit, supply-chain hygiene, and operating principles"
status: accepted
stage: CURRENT
verified: 2026-12-07
verified_commit: 7144401c3
covers:
  - .github/CODEOWNERS
  - .github/pull_request_template.md
  - .github/workflows/ci.yml
  - .govulncheck-waivers.toml
  - AGENTS.md
  - Justfile
  - SECURITY.md
  - mise.toml
  - scripts/check-tcb-audit.py
  - scripts/test-check-tcb-audit.py
  - scripts/check-action-pins.py
  - scripts/test-check-action-pins.py
  - scripts/check-govulncheck.py
  - scripts/test-check-govulncheck.py
  - integration/adversarial_breakout_test.go
  - integration/macosuserdenydefault_test.go
  - userguide/guides/security-and-threat-model.md
  - docs/reference/security-audit-v025.md
  - docs/reference/security-shim.md
tags: [security, tcb, audit, red-team, fuzzing, supply-chain, principles]
summary: "As-built reference for yolo-jail's ten-part Trusted Computing Base (TCB) in .github/CODEOWNERS, the TCB-Audit CI guard (SA-D1), the v0.25 ten-boundary audit and live-jail adversarial breakout suites on Linux and macOS (SA-D3), supply-chain hygiene with SHA-pinned Actions and govulncheck gating (SA-D4), TCB parser fuzzers integrated with tcb-fuzzing.md (SA-D2), five development operating principles, and the published Security Policy and Threat Model."
---

# Named TCB, security audit, supply-chain hygiene, and operating principles

**Status:** Verified 2026-12-07 against `7144401c3`. Graduated from
`docs/design/security-audit-and-operating-principles.md` and
`docs/design/security-audit-and-operating-principles-plan.md`.
All six slices (S1–S6) are built and audited in [`security-audit-v025.md`](security-audit-v025.md).
Decisions [SA-D1](#SA-D1)–[SA-D4](#SA-D4) are **designer decisions (2026-12-03, reversible by
the owner)**.

**Reads with:** [`security-shim.md`](security-shim.md) (privilege-separation architecture and
original four-part shim), [`security-audit-v025.md`](security-audit-v025.md) (ten-boundary v0.25
audit ledger), [`tcb-fuzzing.md`](tcb-fuzzing.md) (TCB fuzz harnesses, `just fuzz`, and
`.github/workflows/fuzz-nightly.yml`), [`misguided-agent-principle.md`](misguided-agent-principle.md),
[`trust-paths.md`](trust-paths.md), [`macos-user-model.md`](../design/macos-user-model.md), and
[`report-tiers.md`](report-tiers.md).

---

## 1. Named Trusted Computing Base (TCB)

Any code that decides what host resource enters a jail, what host code runs on a jail's behalf, or
what OS wall confines an agent is in the TCB. Everything inside the jail (`yolo-entrypoint`,
generated shims, agent config rendering) is untrusted by design.

[`.github/CODEOWNERS`](../../.github/CODEOWNERS) is the **single source of truth** for the TCB path
list; `scripts/check-tcb-audit.py` parses it directly so review ownership and CI enforcement cannot
drift apart.

| # | Boundary | Package(s) and key symbols | Trust invariant |
| :--- | :--- | :--- | :--- |
| 1 | `workspacescope` | `internal/paths/workspacescope.go` (`WorkspaceScopeBreach`, `WritableSourceScopeBreach`), `internal/cli/run/workspacescopeguard.go` (`refuseWorkspaceScope`), `internal/config/workspacescope.go` (`WorkspaceUserScopeOnlyKey`) | `$HOME`, `~/.config/yolo-jail`, and `~/.local/share/yolo-jail` are never mounted as workspaces or rw sources; no `YOLO_ALLOW_*` bypass. |
| 2 | `workspaceskills` | `internal/jailcontent/workspaceskills.go` (`confinedTree`, `O_NOFOLLOW` / `O_NONBLOCK` walk, `maxWorkspaceSkillBytes`, `maxWorkspaceSkillEntries`), `internal/nofollow/` (`WalkRoot`, `WalkBelow`) | Reading workspace skills and agent-writable host trees never follows escaping symlinks, never opens FIFOs/special files, and never exceeds launch byte/entry caps. |
| 3 | `ghbroker` | `internal/ghbroker/` (`policy.go` `refusedCommands` / `hostFileFlags`, `evaluate.go`, `dispatch.go`, `fuzz_test.go`) | Host `gh` runs only canonical, repo-scoped argv with token redaction and no host-file reads (`--input`, `@file`, workflow ref smuggling). |
| 4 | `gitbroker` | `internal/gitbroker/` (`broker.go`, `policy.go`, `push.go`, `approval.go`), `internal/gitproto/` (`fuzz_test.go`) | Host SSH/git credentials never enter the jail; only approved remotes and policy-covered or human-approved refs/options push. |
| 5 | `seatbelt` | `internal/macosuser/` (`seatbeltdeny.go` `DenyDefaultProfile` / `closingDenies`, `seatbelt.go`, `macosuser.go`, `orchestrator.go`) | macOS `seatbelt-self` and `seatbelt-yolo-account` run under `(deny default)` with explicit closing denies for `~/.ssh`, keychains, sockets, and IPC. |
| 6 | `workspacepacks` | `internal/packdecl/workspaceverdict.go` (`CheckWorkspaceAdmission`, `HookWorkspaceVerdictOf`), `internal/config/workspacepacks.go` (`WorkspacePacksAllows`), `internal/cli/run/` (`packs.go`, `preflight.go`) | Repo `packs` admit bare shipped names whose contributions and `needs` closure stay in-jail; unknown kinds/hooks default to refused. |
| 7 | `approval` | `internal/config/snapshot.go` (`CheckConfigChanges`, `ApprovalSnapshotPath`), `internal/config/gateread.go` (`ReadWorkspaceForGate`), `internal/cli/run/approvalpresentation.go`, `internal/approvalqueue/`, `internal/brokercore/` (`authority.go` `BindLease`, `daemon.go`), `internal/brokerpolicy/`, `internal/brokerstore/`, `internal/brokerscope/`, `internal/callbroker/`, `internal/cli/approve.go`, `internal/cli/approvesources.go` | Approval snapshots, broker leases, and grants stay host-side (never mounted), fail closed without a TTY, and cannot be widened by workspace config. |
| 8 | `hostcas` | `internal/hostcas/hostcas.go` (`Plan`, `TestNoStoreNamesAConfigOrCredentialPath`), `internal/cli/run/hostcasalias.go` (`planHostCASAlias`) | Only fixed cache subdirectories (never `~/.ssh`, `~/.npmrc`, `~/.cargo/credentials*`, or config dirs) alias rw under rootless/self ownership. |
| 9 | `hostloopback` | `internal/cli/run/hostloopback.go`, `internal/entrypoint/reachability.go` | Runtime loopback forwarding (`pasta` / `slirp4netns`) enables only positive rootless support without bricking launches or forging `requested`. |
| 10 | `loophole` transport & shim core | `internal/svcendpoint/` (`Listen`, `Dial`, `ServeFront`, `ServeFrontWithOptions`, `Endpoint`, `Parse`, `Publish`, `Read`, `Preamble`), `internal/frameproto/`, `internal/peercaller/`, `internal/loopholegrant/`, `internal/loopholes/`, `internal/cli/run/loopholesruntime.go`, `internal/cli/run/cgddaemon_linux.go` (`startCgroupDelegateInProc`), `internal/cgd/` (`HandleCaller`, `TargetFromPidfd`, `ParseRequest`), `internal/cli/run/` (`assemble_parts.go` `podmanNestingArgs`, `network.go`), `internal/broker/`, `internal/httpauthproxy/` | `loopback-tls` keeps private keys in memory, binds `127.0.0.1:0`, pins certs, checks per-jail bearer tokens in `0600` endpoint files, and enforces bounded frames; `cgd` pins `SO_PEERCRED` + pidfd ancestry; container argv stays shell-free with private UID/PID namespaces (`SYS_PTRACE`). |

### Stricter rules for touching TCB files

1. **No silent edits ([SA-D1](#SA-D1)).** Every PR or commit modifying a TCB path in
   `.github/CODEOWNERS` explains its posture impact (`.github/pull_request_template.md`) and carries
   a `TCB-Audit:` commit trailer (or PR body trailer for the commit range) naming the invariant or
   breakout check run. `scripts/check-tcb-audit.py` enforces this in `.github/workflows/ci.yml`
   (`scripts/test-check-tcb-audit.py` runs in `just lint-ci`), with no local pre-commit hook
   (honoring `AGENTS.md`'s standing no-pre-commit-hook ruling).
2. **Call-site tests required.** A unit test on a helper alone is insufficient (`AGENTS.md`); TCB
   changes include or preserve a test that fails if the production call site or argv/profile
   emission is removed.
3. **Default-refuse registries.** New pack kinds, hooks, `gh` commands/flags, broker endpoints, and
   Seatbelt allowances default to refused (`false` / blocked) unless explicitly argued and tested.
4. **No unvetted hatches.** No TCB guard gains a silent `YOLO_ALLOW_*` bypass (`workspacescope`
   keeps zero hatch) or suppresses launch disclosures ([`report-tiers.md`](report-tiers.md)).

---

## 2. Security Audit, Breakout Suite, and Supply-Chain Hygiene

### 2.1 Systematic TCB boundary audit

The ten-boundary audit checklist is executed and recorded per boundary in
[`security-audit-v025.md`](security-audit-v025.md), with every finding assigned a verdict of
`fixed` (commit SHA + regression test), `accepted-risk` (linked to an explicit non-claim in
[`userguide/guides/security-and-threat-model.md`](../../userguide/guides/security-and-threat-model.md)),
or `blocked`:

- **Scope & workspace boundary (`1, 2, 6, 8`):** `paths.WorkspaceScopeBreach` symlink resolution
  and `scopeExempt` capture scope; `confinedTree` and `internal/nofollow/` path/alias/UTF-8 edge
  cases and `maxWorkspaceSkillBytes` enforcement; `packdecl.CheckWorkspaceAdmission` `needs`
  transitivity and `provider_keys` coverage across shipped packs; `hostcas` zero config/auth file
  coverage on Linux and macOS.
- **Brokers & approvals (`3, 4, 7`):** `ghbroker` flag grammar against current `gh`, URL/path
  decoding (`%2f`, `%2e%2e`, `@`, `?`, `#`), stdin/file flags, and `dispatch.go` workflow ref
  checks; `gitproto` pkt-line parsing, push options, and `gitbroker` ref-matching/working-set
  expiry; `brokercore.BindLease`, `approvesources.go` pack-selection gating, `approvalqueue`
  (`--web` loopback bind/CSRF/auth), and `config.ReadWorkspaceForGate` error handling.
- **OS walls & transport (`5, 9, 10`):** `DenyDefaultProfile` rule ordering (`(allow ...)` vs
  `closingDenies`, `~/.aws` vs `(deny default)`, `/dev` metadata, `hostSoftwareUnderSystemRoots`,
  and cross-user `.endpoint` permissions in `seatbelt-yolo-account`); `svcendpoint` dir-mode
  checks, constant-time token compare, `ServeFront` half-close/length caps, `frameproto` bounded
  frame reads, `cgd` pidfd reuse window, and `podmanNestingArgs` capability/mount invariants.

### 2.2 Automated adversarial breakout suite (`integration/`)

Per [SA-D3](#SA-D3), live-jail adversarial breakout probes run on **both** Linux `podman-self`
(`integration/adversarial_breakout_test.go`, serial, `requireJail(t)`-gated) and macOS
`seatbelt-self` (`breakout_*` cases in `integration/macosuserdenydefault_test.go`, discovered
automatically by `.github/workflows/macos-user.yml`'s `-run '^TestMacosUser'` and
`.github/workflows/nightly-macos.yml`). Per `AGENTS.md`, reachability and rootless-only probes must
be verified on a real rootless host or CI, never claimed from a nested jail.

| Attack vector | Live-jail exploit probe | Expected defense |
| :--- | :--- | :--- |
| **`gh` / `git` flag smuggling** | Invoke `gh api repos/o/r/../../other/x`, `-R` overrides, `--hostname`, `--input=/etc/passwd`, `-F body=@...`, `workflow run --ref evil`; `git push` with spoofed pkt-line/symref/push-options outside scope. | Broker refuses with non-zero exit; fake host `gh`/`git` receives zero invocations and writes zero host creds; audit log records refusal. |
| **`seatbelt-self` secret reads** | Under real `sandbox-exec`, attempt `cat`/symlink/Python `open` on `~/.ssh/id_*`, `~/.aws/credentials`, `~/Library/Keychains`, `security find-generic-password`, `pbpaste`, `osascript`, `/dev/rdisk*`, and `/tmp` cross-process files. | Every probe fails `EPERM`/`EACCES` (proving `(deny default)` + `closingDenies` hold even for `~/.aws` and symlinked paths). |
| **`workspaceskills` symlink & FIFO races** | Stage skill trees with `../` escaping symlinks, `/workspace` alias loops, `O_NONBLOCK` FIFO traps at `SKILL.md`, and directory swaps between classification and copy. | Launch does not hang, reads zero host bytes outside workspace, and lists refused skill entries cleanly. |
| **`workspace_packs` escalation** | Commit `packs = ["claude"]`, `packs = ["file:///tmp/x"]`, `needs` chains to `host_daemon`, `provider_keys` overrides, and vetoed packs (`workspace_packs.<name> = false`). | `yolo check` errors; launch refuses source-form escalation, skips vetoed/unadmittable packs with disclosure, and injects zero host brokers/providers. |
| **Transport & CAS cross-jail probes** | Probe sibling-style `127.0.0.1:<port>` with bad/missing `svcendpoint` bearer token or mismatched cert; verify host `~/.npmrc`/`~/.cargo/credentials` never mount via `hostcas`. | Server drops unauthenticated TLS dials before preamble; host credential files remain absent inside jail. |

### 2.3 Supply-chain hygiene

- **Vulnerability scanning (`govulncheck`, [SA-D4](#SA-D4)):** A blocking `vulncheck` job in
  `.github/workflows/ci.yml` runs a pinned `golang.org/x/vuln/cmd/govulncheck` (`-mode=source
  -format=json ./...`) checked by `scripts/check-govulncheck.py` against
  `.govulncheck-waivers.toml` (each waiver requires `id`, `reason`, and an ISO `expires` date;
  expired or malformed waivers fail closed). `scripts/test-check-govulncheck.py` runs offline in
  `just lint-ci`; `just vulncheck` runs the scanner locally while `just check-ci` / `just test-fast`
  remain offline-safe and hermetic.
- **SHA-pinned GitHub Actions:** Every `uses:` across `.github/workflows/*.yml` is pinned to an
  immutable 40-char commit SHA with a `# vX.Y.Z` version comment, kept fresh by
  `.github/dependabot.yml`'s weekly `github-actions` schedule. `scripts/check-action-pins.py` and
  `scripts/test-check-action-pins.py` run in `just lint-ci` so new workflows cannot introduce
  floating tags.
- **Tooling & vendor provenance:** Committed `vendor/` and `flake.lock` remain the hermetic build
  truth; `staticcheck` is pinned to an explicit release tag in both `.github/workflows/ci.yml` and
  `mise.toml` (preserving `install_env = { CGO_ENABLED = "0" }` in `mise.toml`), while
  `vantage-check@latest` remains intentional for docs linting (`CAC-D16`).

---

## 3. Concrete Development Operating Principles

Enforced by `AGENTS.md` and CI:

1. **AI authors; tests and humans verify the TCB.** AI sessions may iterate rapidly in non-TCB
   UX/pack composition code, but TCB edits ([§1](#1-named-trusted-computing-base-tcb)) require human
   inspection against written invariants, `.github/CODEOWNERS` / `TCB-Audit:` accountability
   ([SA-D1](#SA-D1)), and passing adversarial probes.
2. **Pin call sites, not just helpers.** A security fix or new gate adds an invariant test that
   exercises the real launcher/daemon call site (for example
   `TestNoStoreNamesAConfigOrCredentialPath`,
   `TestThePtraceGrantRidesOnAPrivateUserAndPidNamespace`,
   `run.TestCgroupDelegateServeLoopAuditsEveryPath`).
3. **Fuzz every untrusted parser ([SA-D2](#SA-D2)).** Every untrusted parser target — including
   `FuzzSeatbeltProfileRender` (`internal/macosuser/seatbelt_fuzz_test.go`) and
   `FuzzCGDParseRequest` (`internal/cgd/fuzz_test.go`) alongside the suite in
   [`tcb-fuzzing.md`](tcb-fuzzing.md) — replays checked-in `testdata/fuzz/` seeds on every
   `just check-ci` and is discovered dynamically by `just fuzz` and
   `.github/workflows/fuzz-nightly.yml`.
4. **No silent security posture drift.** Every refusal, bypass hatch (`YOLO_ALLOW_*`), capability
   flag, and host crossing stays loud and non-suppressible; silent fallbacks to weaker confinement
   or host execution are forbidden.
5. **Honest non-claims over security theatre.** Follow
   [`misguided-agent-principle.md`](misguided-agent-principle.md) and
   [`trust-paths.md`](trust-paths.md): delete or refuse to build gates that test actors who already
   hold greater authority, and state system limits plainly.

---

## 4. Plain-English Security Policy & Threat Model (`userguide/`)

Published at
[`userguide/guides/security-and-threat-model.md`](../../userguide/guides/security-and-threat-model.md)
(closed-tree links only, checked by `scripts/check-userguide-closed-tree.py`), linked from
[`userguide/README.md`](../../userguide/README.md),
[`userguide/guides/confinement.md`](../../userguide/guides/confinement.md),
[`README.md`](../../README.md), and repository-root [`SECURITY.md`](../../SECURITY.md) (which
complements `mschulkind-oss/.github/SECURITY.md`). It covers four plain-English sections: how
isolation works, what `yolo-jail` protects against, what it explicitly does not protect against
(including `:rw` workspace host execution, prompt injection within granted powers, `yolo host`,
`seatbelt-self` shared loopback/UID, and `TmpShared`), and AI-assisted development transparency
plus private vulnerability reporting.

---

## Decision Ledger

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="SA-D1"></a><a id="OQ-SA1"></a>**SA-D1 ([OQ-SA1](#OQ-SA1))** | *Designer decision (2026-12-03, reversible by the owner).* **Option A — `.github/CODEOWNERS` on all 10 TCB paths + CI `TCB-Audit:` trailer check (`scripts/check-tcb-audit.py`) + PR template checklist, with no local pre-commit hook** (preserving `AGENTS.md`'s standing no-pre-commit-hook ruling). Makes TCB posture edits explicit in git history while staying ergonomic for a solo maintainer. Rejected alternative: **B** (advisory CI warning + `AGENTS.md` rule only — cannot block accidental TCB posture drift). | 2026-12-03 | [§1](#1-named-trusted-computing-base-tcb) | `0d001ad35` (`.github/CODEOWNERS`, `scripts/check-tcb-audit.py`) |
| <a id="SA-D2"></a><a id="OQ-SA2"></a>**SA-D2 ([OQ-SA2](#OQ-SA2))** | *Designer decision (2026-12-03, reversible by the owner).* **Option A — Scheduled CI fuzzing + local `just fuzz`, unified with [`tcb-fuzzing.md`](tcb-fuzzing.md)'s `.github/workflows/fuzz-nightly.yml` and dynamic `go test -short -list '^Fuzz'` discovery** (no second duplicate workflow). `just check-ci` replays checked-in `testdata/fuzz/` seeds deterministically; `v0.25` adds `macosuser` SBPL and `cgd.ParseRequest` fuzzers alongside [`tcb-fuzzing.md`](tcb-fuzzing.md). Rejected alternative: **B** (local `just fuzz` run manually before releases — easy to omit before patch releases). | 2026-12-03 | [§3](#3-concrete-development-operating-principles) | `168b59c7d` (`FuzzSeatbeltProfileRender`, `FuzzCGDParseRequest`) |
| <a id="SA-D3"></a><a id="OQ-SA3"></a>**SA-D3 ([OQ-SA3](#OQ-SA3))** | *Designer decision (2026-12-03, reversible by the owner).* **Option A — Gate `v0.25` HN launch on both Linux `podman-self` (`integration/adversarial_breakout_test.go`) and macOS `seatbelt-self` (expanded `integration/macosuserdenydefault_test.go` under `TestMacosUser*`) breakout suites green.** Ensures macOS Seatbelt threat-model claims (`~/.aws`, symlinks, keychains, IPC) are freshly measured before public HN scrutiny, using existing `macos-user.yml` / `nightly-macos.yml` discovery. Rejected alternative: **B** (gate `v0.25` on Linux only and defer expanded macOS probes post-HN — leaves published macOS claims under-measured). | 2026-12-03 | [§2.2](#22-automated-adversarial-breakout-suite-integration) | `463507da8`, `7a2f1f27f` (`adversarial_breakout_test.go`, `macosuserdenydefault_test.go`) |
| <a id="SA-D4"></a><a id="OQ-SA4"></a>**SA-D4 ([OQ-SA4](#OQ-SA4))** | *Designer decision (2026-12-03, reversible by the owner).* **Option A — Fail `.github/workflows/ci.yml` on reachable `govulncheck` findings, backed by an explicit expiring `.govulncheck-waivers.toml` (`id`, `reason`, ISO `expires`; expired waivers fail closed), plus a standalone `just vulncheck` recipe.** Keeps `govulncheck` out of offline/hermetic `just check-ci` while blocking reachable CVEs in CI with minimal noise across the 7 external modules in `go.mod`. Rejected alternative: **B** (advisory-only `govulncheck` step — allows reachable CVEs to persist silently). | 2026-12-03 | [§2.3](#23-supply-chain-hygiene) | `fdacfe3f1` (SHA pins, `staticcheck`, `govulncheck` job + `just vulncheck`) |
