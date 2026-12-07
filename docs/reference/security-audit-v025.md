---
status: current
verified: 2026-12-07
verified_commit: ff6331d4e
covers:
  - .github/CODEOWNERS
  - internal/paths/workspacescope.go
  - internal/cli/run/workspacescopeguard.go
  - internal/config/workspacescope.go
  - internal/jailcontent/workspaceskills.go
  - internal/nofollow/
  - internal/ghbroker/
  - internal/gitbroker/
  - internal/gitproto/
  - internal/macosuser/
  - internal/packdecl/workspaceverdict.go
  - internal/config/workspacepacks.go
  - internal/cli/run/packs.go
  - internal/cli/run/preflight.go
  - internal/config/snapshot.go
  - internal/config/gateread.go
  - internal/cli/run/approvalpresentation.go
  - internal/approvalqueue/
  - internal/brokercore/
  - internal/brokerpolicy/
  - internal/brokerstore/
  - internal/brokerscope/
  - internal/callbroker/
  - internal/cli/approve.go
  - internal/cli/approvesources.go
  - internal/hostcas/
  - internal/cli/run/hostcasalias.go
  - internal/cli/run/hostloopback.go
  - internal/entrypoint/reachability.go
  - internal/svcendpoint/
  - internal/frameproto/
  - internal/peercaller/
  - internal/loopholegrant/
  - internal/loopholes/
  - internal/cli/run/loopholesruntime.go
  - internal/cli/run/cgddaemon_linux.go
  - internal/cgd/
  - internal/cli/run/assemble_parts.go
  - internal/cli/run/network.go
  - internal/broker/
  - internal/httpauthproxy/
tags: [security, tcb, audit, v0.25]
summary: "Pre-HN v0.25 ten-boundary security audit ledger covering all ten TCB boundaries in .github/CODEOWNERS, findings from TCB fuzzers and adversarial breakout suites, and their fixed or accepted-risk verdicts."
---

# v0.25 Ten-Boundary TCB Security Audit Ledger

**Status:** CURRENT as of 2026-12-07, audited against `ff6331d4e`.

This ledger records the pre-HN `v0.25` line-by-line audit of all ten Trusted Computing Base (TCB)
boundaries defined in
[the design's §1](../design/security-audit-and-operating-principles.md#1-named-trusted-computing-base-tcb)
and enforced via [`.github/CODEOWNERS`](../../.github/CODEOWNERS), following
[§2.1's audit checklist](../design/security-audit-and-operating-principles.md#21-systematic-tcb-boundary-audit).
Every finding carries one of three verdicts:

- `fixed` — resolved in a committed change with a regression test (commit SHA and test name recorded)
- `accepted-risk` — documented design limit linked to an explicit non-claim in
  [Security and Threat Model](../../userguide/guides/security-and-threat-model.md#what-yolo-does-not-protect-against)
- `blocked` — unresolved blocker holding `v0.25` (none remaining)

Cross-boundary supply-chain and governance controls landed alongside this audit:
[`.github/CODEOWNERS`](../../.github/CODEOWNERS) and `scripts/check-tcb-audit.py` (`0d001ad35`),
SHA-pinned GitHub Actions, pinned `staticcheck`, and `govulncheck` gating (`fdacfe3f1`), and the
plain-English threat model and root `SECURITY.md` (`cdbe2d64d`).

---

## Boundary 1 — `workspacescope`

**Paths:** `internal/paths/workspacescope.go`, `internal/cli/run/workspacescopeguard.go`,
`internal/config/workspacescope.go`

**What was audited ([design §2.1](../design/security-audit-and-operating-principles.md#21-systematic-tcb-boundary-audit)):**
- `paths.WorkspaceScopeBreach` and `paths.WritableSourceScopeBreach` bidirectional containment
  (`ScopeIsRoot`, `ScopeContainsRoot`, `ScopeInsideRoot`) and `resolveScopePath` symlink
  resolution on both workspace and boundary roots (`$HOME`, `~/.local/share/yolo-jail`,
  `~/.config/yolo-jail`).
- `paths.scopeExempt` capture-store exemption (`CapturesDir()` only, disabled for
  `WritableSourceScopeBreach`) and `paths.GuestRealHome` uid-ownership validation.
- `run.refuseWorkspaceScope` call-site enforcement before launch log creation, with zero
  `YOLO_ALLOW_*` bypass.

**Findings:**
- **No defects found.** Targeted tests `TestWorkspaceScope*`, `TestScopeBreach*`, and
  `TestScopeExemption*` pass across `internal/paths`, `internal/cli/run`, and `internal/capture`.
- **Workspace trust boundary (`accepted-risk`):** A valid project workspace mounted `:rw` can still
  contain build scripts, git hooks, or config files that execute as the user if run later on the
  host. Linked non-claim:
  [Malicious code in a writable workspace](../../userguide/guides/security-and-threat-model.md#what-yolo-does-not-protect-against).

---

## Boundary 2 — `workspaceskills`

**Paths:** `internal/jailcontent/workspaceskills.go`, `internal/nofollow/`

**What was audited ([design §2.1](../design/security-audit-and-operating-principles.md#21-systematic-tcb-boundary-audit)):**
- `confinedTree.resolve` lexical symlink traversal inside `os.Root`, `underSpelling` alias
  matching, `maxLinkHops` (40) cycle bounding, and `excluded` filtering (`.git`, `.yolo`,
  `perSide`).
- `O_NOFOLLOW | O_NONBLOCK | O_CLOEXEC` (plus `O_DIRECTORY` for directories) opens from `rootFD`
  and `internal/nofollow/` (`Walk`, `WalkBelow`, `WalkRoot`, `UntrustedLinkError`) against
  TOCTOU symlink swaps and FIFO blocking.
- `maxWorkspaceSkillBytes` (32 MiB) and `maxWorkspaceSkillEntries` (4096) caps and `maxSkillPath`
  (512 bytes) path bounding.

**Findings:**
- **Breakout & race-harness verification (`fixed`):** Live-jail adversarial probe
  `TestAdversarialBreakoutWorkspaceSkillsSymlinkAndFIFO` (`integration/adversarial_breakout_test.go`,
  `463507da8`, exempted from VM-share FIFO check in `b2af1c6` / `b2afeb1c6`) verified escaping
  symlinks and planted FIFOs neither hang launches nor leak host bytes. Unit pins
  `TestWorkspaceLayer*` (`internal/jailcontent`) and `TestWalk*` / `TestResolve*`
  (`internal/nofollow`) pass.
- **Same-filesystem hard links (`accepted-risk`):** `internal/nofollow` documents that a hard link
  to a file outside the tree appears as a regular file inside it (an agent can only hard-link a
  file it can already read on the same filesystem). Linked non-claim:
  [A determined adversary](../../userguide/guides/security-and-threat-model.md#what-yolo-does-not-protect-against).

---

## Boundary 3 — `ghbroker`

**Paths:** `internal/ghbroker/` (`policy.go`, `evaluate.go`, `dispatch.go`, `api.go`, `fuzz_test.go`)

**What was audited ([design §2.1](../design/security-audit-and-operating-principles.md#21-systematic-tcb-boundary-audit)):**
- `ghbroker` command and flag grammar against `gh` (`refusedCommands`, `hostFileFlags`,
  `atFileFlags`, `hostFilePositionals`, `readOnly`).
- `apiEndpointPath` and `apiPathProblem` URL/path decoding (`%2f`, `%2e%2e`, double-encoding `%25`,
  non-UTF-8, control chars, backslashes, `?`, `#`, and `repos/OWNER/REPO` prefix encoding).
- `dispatch.go` workflow dispatch checks (`dispatchOf`, `apiDispatch`, `onDefaultBranch`,
  `pinnedDispatchArgv`, `fieldRoot`) pinning `refs/heads/<default>`.

**Findings:**
- **Live-jail startup read allowlist in breakout harness (`fixed`):**
  `TestAdversarialBreakoutGHFlagSmuggling` (`463507da8`) surfaced that `ghbroker` performs
  read-only startup/metadata reads before evaluating smuggled flags; `7a2f1f27f` updated the
  breakout harness assertion to allow those startup reads while still asserting zero host writes
  or smuggled flag execution (`TestAdversarialBreakoutGHFlagSmuggling`).
- **Fuzz & grammar regression:** `Fuzz*` and `TestGrammar*` (`internal/ghbroker`) pass.
- **Prompt injection within granted powers (`accepted-risk`):** A `gh` operation covered by an
  explicitly granted scope/set executes as granted. Linked non-claim:
  [Prompt injection that acts inside powers you granted](../../userguide/guides/security-and-threat-model.md#what-yolo-does-not-protect-against).

---

## Boundary 4 — `gitbroker`

**Paths:** `internal/gitbroker/` (`broker.go`, `policy.go`, `push.go`, `approval.go`),
`internal/gitproto/` (`pktline.go`, `receivepack.go`, `fuzz_test.go`)

**What was audited ([design §2.1](../design/security-audit-and-operating-principles.md#21-systematic-tcb-boundary-audit)):**
- `gitproto.Reader` and `ReadCommands` pkt-line framing (`MaxPacket`, `MaxCommandBytes` 32 MiB with
  `packetOverhead` accounting, rejection of `push-cert`, `Delim`/`ResponseEnd` in command/option
  lists, invalid object IDs, and control-byte refs).
- `gitbroker` `coverForSnapshot` ref matching (`create-branch`, `branch`, `tag`), working-set
  lifecycle, and timed-grant expiry (`LiveAt`).

**Findings:**
- **Breakout & fuzz verification (`fixed`):** `TestAdversarialBreakoutGitPushSmuggling`
  (`463507da8`) verifies spoofed pkt-line/symref/push-options outside scope are refused with zero
  host `git` push invocations; `Fuzz*` (`internal/gitproto`, `internal/gitbroker`) and
  `TestTimed*` (`internal/gitbroker`) pass.
- **Prompt injection within granted branch/tag scope (`accepted-risk`):** Pushes matching an
  explicitly granted branch or tag pattern are permitted by design. Linked non-claim:
  [Anything you grant](../../userguide/guides/security-and-threat-model.md#what-yolo-does-not-protect-against).

---

## Boundary 5 — `seatbelt`

**Paths:** `internal/macosuser/` (`seatbeltdeny.go`, `seatbelt.go`, `macosuser.go`, `orchestrator.go`,
`seatbelt_fuzz_test.go`)

**What was audited ([design §2.1](../design/security-audit-and-operating-principles.md#21-systematic-tcb-boundary-audit)):**
- `DenyDefaultProfile` SBPL rule ordering (`(deny default)` first, write allowances before
  `readonlyDenies` / `homeReadonlyDenies`, all allowances before `closingDenies` ending with
  `(deny appleevent-send)`).
- Coverage of `~/.aws`, `~/.ssh`, Keychains, `/dev` metadata, `hostSoftwareUnderSystemRoots`
  (`/usr/local`), and `sbplStr` string escaping.
- Cross-user `.endpoint` ACL permissions (`EndpointGrantCommands` in `internal/macosuser/macosuser.go`:
  read-only file ACE + directory search ACE only, 0600 endpoint in 0700 dir).

**Findings:**
- **Cross-platform SBPL render fuzzer (`fixed`):** Added `FuzzSeatbeltProfileRender`
  (`internal/macosuser/seatbelt_fuzz_test.go`, `168b59c7d`) asserting balanced parentheses, no
  unescaped quote/newline breakout from `sbplStr`, presence of `(deny default)`, and zero
  `(allow ...)` rules after `closingDenies`; checked-in seeds replay under `just check-ci`.
- **Live `sandbox-exec` breakout probes (`fixed`):** Expanded `integration/macosuserdenydefault_test.go`
  (`463507da8`) with `~/.aws/credentials`, `pbpaste`, workspace symlink to host secret, and Python
  `open(...)` probes failing `EPERM`/`EACCES` under real `sandbox-exec`, preserving
  `TestMacosUserDenyDefaultRegistryMatchesTheProfile` and
  `TestMacosUserDenyDefaultCasesAreWellFormed`.
- **Shared loopback & UID on `seatbelt-self` (`accepted-risk`):** `seatbelt-self` runs under the
  user's UID and shares the Mac loopback network; `TmpShared` opens `/tmp` only when explicitly
  opted in via `macos_user_shared_tmp`. Linked non-claims:
  [Shared network on the Seatbelt setups](../../userguide/guides/security-and-threat-model.md#what-yolo-does-not-protect-against)
  and
  [Scratch folders you opt in to sharing](../../userguide/guides/security-and-threat-model.md#what-yolo-does-not-protect-against).

---

## Boundary 6 — `workspacepacks`

**Paths:** `internal/packdecl/workspaceverdict.go`, `internal/config/workspacepacks.go`,
`internal/cli/run/packs.go`, `internal/cli/run/preflight.go`

**What was audited ([design §2.1](../design/security-audit-and-operating-principles.md#21-systematic-tcb-boundary-audit)):**
- `packdecl.CheckWorkspaceAdmission` and `HookWorkspaceVerdictOf` default-refuse behavior for
  unknown kinds/hooks, `host_keychain_env`, `host_daemon`, `via = "brew"`, `scope != "workspace"`,
  and patched extensions.
- `BuildProviderKeyIndex` and `provider_keys` enforcement across `env`, `config`, `config-overlay`,
  `config-list`, and `autonomy` contributions.
- `needs` transitive closure evaluation and `WorkspacePacksAllows` user-scope veto enforcement.

**Findings:**
- **Live-jail breakout verification (`fixed`):** `TestAdversarialBreakoutWorkspacePacksEscalation`
  (`463507da8`) verifies `yolo check` errors on unadmittable/source-form workspace packs, and
  launches skip vetoed/unadmittable packs with non-suppressible disclosure and zero host
  brokers/providers injected. `TestWorkspace*` (`internal/packdecl`, `internal/config`) pass.

---

## Boundary 7 — `approval`

**Paths:** `internal/config/snapshot.go`, `internal/config/gateread.go`,
`internal/cli/run/approvalpresentation.go`, `internal/approvalqueue/`, `internal/brokercore/`,
`internal/brokerpolicy/`, `internal/brokerstore/`, `internal/brokerscope/`, `internal/callbroker/`,
`internal/cli/approve.go`, `internal/cli/approvesources.go`

**What was audited ([design §2.1](../design/security-audit-and-operating-principles.md#21-systematic-tcb-boundary-audit)):**
- `config.ReadWorkspaceForGate` strict parsing, provenance checks (`brokeredOutsideProblems`,
  `readableScopeOutsideProblems`), and host-side `ApprovalSnapshotPath` storage.
- `brokercore.BindLease` lease binding and `internal/cli/approvesources.go` user-scope pack
  selection gating (`ApprovalStatus = "unknown"` when selection is incomplete).
- `internal/approvalqueue/server` loopback-only `127.0.0.1` listener, exact `Host` / `Origin` /
  `Sec-Fetch-Site` CSRF checks, one-time code exchange, and `FuzzApprovalHTTPHandler`.

**Findings:**
- **No defects found.** `TestReadWorkspaceForGate*`, `TestApprovalConfig*` (`internal/config`),
  `TestApproval*` (`internal/cli`), and `internal/brokercore` / `internal/approvalqueue/server`
  tests (including `FuzzApprovalHTTPHandler` seed replay) pass.

---

## Boundary 8 — `hostcas`

**Paths:** `internal/hostcas/hostcas.go`, `internal/cli/run/hostcasalias.go`

**What was audited ([design §2.1](../design/security-audit-and-operating-principles.md#21-systematic-tcb-boundary-audit)):**
- Every `hostcas` store entry on Linux and macOS (`TestNoStoreNamesAConfigOrCredentialPath`),
  confirming only cache subdirectories (never `~/.ssh`, `~/.npmrc`, `~/.cargo/credentials*`, or
  `~/.config/*`) are aliased, and only under rootless podman or `seatbelt-self` ownership.

**Findings:**
- **Live-jail breakout verification (`fixed`):** `TestAdversarialBreakoutTransportAndHostCAS`
  (`463507da8`) confirms host `~/.npmrc` and `~/.cargo/credentials` remain absent inside the jail.
  `TestNoStoreNamesAConfigOrCredentialPath` (`internal/hostcas`) passes.
- **Path-keyed cache poisoning (`accepted-risk`):** Aliasing a writable package cache allows a
  compromised jail to write into that cache directory; `yolo-jail` defends against an eager helper,
  not a determined adversary. Linked non-claim:
  [A determined adversary](../../userguide/guides/security-and-threat-model.md#what-yolo-does-not-protect-against).

---

## Boundary 9 — `hostloopback`

**Paths:** `internal/cli/run/hostloopback.go`, `internal/entrypoint/reachability.go`

**What was audited ([design §2.1](../design/security-audit-and-operating-principles.md#21-systematic-tcb-boundary-audit)):**
- Positive-only rootless `pasta` / `slirp4netns` capability probing (`host.security.rootless`),
  preservation of explicit `network.mode`, `YOLO_NO_HOST_LOOPBACK` opt-out, and disposition
  reporting (`requested`, `shared`, `unsupported`, `unknown`).

**Findings:**
- **No defects found.** `TestHostLoopback*` (`internal/cli/run`) passes.
- **Nested-jail verification limit (`accepted-risk`):** Podman-in-podman forces `--net=host` and
  `--userns=host`, so nested jails cannot verify rootless bridge forwarding; rootless host / CI
  carries that proof. Linked non-claim:
  [A determined adversary](../../userguide/guides/security-and-threat-model.md#what-yolo-does-not-protect-against).

---

## Boundary 10 — `loophole` transport & shim core

**Paths:** `internal/svcendpoint/`, `internal/frameproto/`, `internal/peercaller/`,
`internal/loopholegrant/`, `internal/loopholes/`, `internal/cli/run/loopholesruntime.go`,
`internal/cli/run/cgddaemon_linux.go`, `internal/cgd/`, `internal/cli/run/assemble_parts.go`,
`internal/cli/run/network.go`, `internal/broker/`, `internal/httpauthproxy/`

**What was audited ([design §2.1](../design/security-audit-and-operating-principles.md#21-systematic-tcb-boundary-audit)):**
- `svcendpoint` `0700` directory / `0600` endpoint-file checks, `subtle.ConstantTimeCompare` bearer
  token verification, in-memory cert pinning, and `ServeFront` / `ServeFrontWithOptions` framing.
- `frameproto` bounded frame reads and `cgd` `SO_PEERCRED` + `TargetFromPidfd` + `Target.Alive`
  re-check before `cgroup.procs` write.
- `podmanNestingArgs` hardcoded capability set (`SYS_PTRACE` only with private UID/PID namespaces
  and default seccomp) and shell-free argv assembly.
- `.github/CODEOWNERS` coverage of host-side daemon packages.

**Findings:**
- **Missing `.github/CODEOWNERS` entries (`fixed`):** Added `/internal/broker/` and
  `/internal/httpauthproxy/` to [`.github/CODEOWNERS`](../../.github/CODEOWNERS) under Boundary 10
  so host daemon lifecycle and HTTP/SSE auth-proxy code carry TCB review and `TCB-Audit:`
  enforcement.
- **Cross-platform `cgd` request fuzzer (`fixed`):** Added `FuzzCGDParseRequest`
  (`internal/cgd/fuzz_test.go`, `168b59c7d`) asserting panic-freedom and `ValidateCgroupName` /
  `ParseMemoryValue` bounds on every accepted request; checked-in seeds replay under
  `just check-ci`.
- **Live-jail transport breakout probe (`fixed`):** `TestAdversarialBreakoutTransportAndHostCAS`
  (`463507da8`) verifies unauthenticated `svcendpoint` loopback-TLS dials are dropped before the
  preamble. Unit and call-site tests (`internal/svcendpoint`, `internal/frameproto`, `internal/cgd`,
  `TestThePtraceGrantRidesOnAPrivateUserAndPidNamespace`,
  `TestCgroupDelegateServeLoopAuditsEveryPath`) pass.
- **Container kernel/runtime and `cgd` pidfd reuse window (`accepted-risk`):** A container
  boundary relies on the host kernel and runtime, and `cgd` `join` accepts the microsecond PID
  reuse window between `Target.Alive` and `write(2)` (moving an unrelated process into a child
  cgroup under the jail's own cgroup can only lower its limits). Linked non-claim:
  [A determined adversary](../../userguide/guides/security-and-threat-model.md#what-yolo-does-not-protect-against).
