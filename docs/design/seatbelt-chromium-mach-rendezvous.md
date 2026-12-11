---
title: "Seatbelt MachPortRendezvousServer grant for Playwright headless Chromium"
status: accepted
stage: DECIDED
next: "Execute Task t1 in seatbelt-chromium-mach-rendezvous-plan.md to implement ChromiumMachRendezvousAllowID in internal/macosuser/seatbeltdeny.go, pin it in internal/macosuser/seatbeltdeny_test.go, and record MMP-D38 and Mac check witness W-CH1 in docs/design/macos-user-model-plan.md"
depends-on:
  - macos-user-model-plan.md
tags: [macos-user, seatbelt, chromium, playwright, tcb]
vantage:
  status-chip: true
---

# Seatbelt `MachPortRendezvousServer` grant for Playwright headless Chromium

**Status:** 2026-12-11. Design settled by designer decision (from an operator request; the owner may
overturn any row in [§4](#4-decision-ledger)). Not yet built: execute Task `t1` in
[the companion build plan](seatbelt-chromium-mach-rendezvous-plan.md) to land the Go
implementation, unit tests, `MMP-D38`, and Mac check witness `W-CH1` in
[macos-user-model-plan.md](macos-user-model-plan.md#mac-checks).

## 1. Problem

Under macOS `seatbelt-self` (the run-as-you mode of [macos-user's ruled model](macos-user-model.md#7-the-ruled-model-two-modes-one-profile)),
launching Playwright headless Chromium (`--headless --no-sandbox --disable-gpu
--user-data-dir=<writable-dir>`) crashes immediately with `SIGTRAP`:

```text
FATAL:base/apple/mach_port_rendezvous_mac.cc:159 Check failed: kr == KERN_SUCCESS. bootstrap_check_in org.chromium.Chromium.MachPortRendezvousServer.<pid>: Permission denied (1100)
```

On macOS, Chromium's browser process uses `bootstrap_check_in` (the Mach bootstrap API that registers
a named service in the user's Mach bootstrap namespace) to publish a per-PID
`MachPortRendezvousServer.<pid>` service, and child processes call `mach-lookup` against that name to
exchange initial Mach ports. Because [`DenyDefaultProfile`](../../internal/macosuser/seatbeltdeny.go)
starts with `(deny default)` and grants no `mach-register` rules and only an explicit `com.apple.*`
`mach-lookup` allowlist (`serviceBlocks`), Chromium aborts before any page loads.

## 2. TCB boundary analysis and honest non-claims

[`internal/macosuser/seatbeltdeny.go`](../../internal/macosuser/seatbeltdeny.go) is inside yolo's
**Trusted Computing Base (TCB)** — the security-critical path set defined in
[Named Trusted Computing Base (TCB)](../reference/security-audit-and-operating-principles.md#1-named-trusted-computing-base-tcb)
and listed in [`.github/CODEOWNERS`](../../.github/CODEOWNERS). Any change to the rendered
**Seatbelt** (macOS's kernel-enforced `sandbox-exec` mechanism) profile must keep these boundaries:

- **No overlap with host system services.** The three permitted service-name prefixes —
  `org.chromium.Chromium.MachPortRendezvousServer.`,
  `com.google.Chrome.MachPortRendezvousServer.`, and
  `com.google.Chrome.for.Testing.MachPortRendezvousServer.` — are disjoint from every `com.apple.*`
  host service (keychain `com.apple.SecurityServer` / `securityd`, pasteboard
  `com.apple.pasteboard.1`, Apple Events `com.apple.coreservices.appleevents`, and LaunchServices
  `com.apple.coreservices.launchservicesd`).
- **Closing denies stay terminal.** **SBPL** (**Sandbox Profile Language**, the Scheme-based policy
  language evaluated by Seatbelt) is last-match-wins. Placing the new allow block after
  `serviceBlocks()` and `posixSemAllow()`, and before `closingDenies(hostHome)`, keeps
  `service-deny`, `library-keychains-deny`, and the final `appleevent-send-deny` terminal so nothing
  can re-open a denied host service.
- **No bare `mach-register` wildcard.** Only `global-name-prefix` entries for the three named
  Chromium/Chrome rendezvous prefixes are allowed. Any `mach-register` outside those three prefixes
  remains denied by `(deny default)`.
- **Honest non-claim on shared Mach bootstrap namespace.** Under `seatbelt-self`, sandboxed processes
  share the invoking user's Mach bootstrap namespace (the per-session Mach service registry) with
  unsandboxed host processes. Allowing `mach-register` and `mach-lookup` on these three prefixes
  means a sandboxed process can attempt to look up a host Chrome/Chromium browser's rendezvous
  service name if it guesses the host PID, or race to register a suffix before an unused PID takes
  it. Two kernel/Chromium properties limit that surface: `bootstrap_check_in` rejects duplicate
  registration of an already-registered service name, and Chromium's `MachPortRendezvousServer`
  validates each incoming message's kernel-supplied **audit token** (an unforgeable caller identity
  structure carrying the peer PID) against its own spawned-child PID map, rejecting non-child
  callers. Even so, yolo does not claim Mach bootstrap namespace isolation between sandboxed and
  unsandboxed processes under `seatbelt-self`.

## 3. Design decisions

### 3.1 Unconditional grant in `DenyDefaultProfile`, no config knob (`CMR-D1`)

Emit the rendezvous allow block unconditionally in
[`DenyDefaultProfile`](../../internal/macosuser/seatbeltdeny.go), with no opt-in config key and no
branching on `ProfileParams.RunAsUser` or self vs. account mode.

- **Mode invariance:** [`TestDenyDefaultProfileRulesDoNotDependOnTheRunAsUser`](../../internal/macosuser/seatbeltdeny_test.go)
  pins the standing ruling from [macos-user's ruled model](macos-user-model.md#7-the-ruled-model-two-modes-one-profile)
  that both `seatbelt-self` and `seatbelt-yolo-account` render identical rules.
- **Verified-need precedent:** Matches [MMP-D1](macos-user-model-plan.md#MMP-D1) (literal SBPL
  rendered per session), [MMP-D19](macos-user-model-plan.md#MMP-D19) (grant only on verified need),
  and [MMP-D37](macos-user-model-plan.md#MMP-D37) (unconditional inter-process communication (IPC)
  grant in `DenyDefaultProfile` after `serviceBlocks()`).

### 3.2 Exact bounded prefix set and block shape (`CMR-D2`)

Add an exported test-ID constant `ChromiumMachRendezvousAllowID = "chromium-mach-rendezvous-allow"`
and a helper function in [`internal/macosuser/seatbeltdeny.go`](../../internal/macosuser/seatbeltdeny.go)
rendered immediately after `posixSemAllow()` and before `networkBlocks(...)` / `closingDenies(hostHome)`:

- ASCII-only comments matching the rest of the rendered profile, stating the honest non-claim above.
- Marker line `;; #seatbelt-test-id:chromium-mach-rendezvous-allow#`.
- Exact rule form:

```scheme
(allow mach-register mach-lookup
    (global-name-prefix "org.chromium.Chromium.MachPortRendezvousServer.")
    (global-name-prefix "com.google.Chrome.MachPortRendezvousServer.")
    (global-name-prefix "com.google.Chrome.for.Testing.MachPortRendezvousServer."))
```

The prefix set is bounded to these exact three entries. Any additional browser channel prefix (for
example Canary, Edge, or Brave) is excluded unless a future verified need is recorded under
[MMP-D19](macos-user-model-plan.md#MMP-D19).

### 3.3 Verification, TCB registry, and Mac handoff (`CMR-D3`)

- **TCB audit trailer:** Because [`internal/macosuser/seatbeltdeny.go`](../../internal/macosuser/seatbeltdeny.go)
  is under `/internal/macosuser/` in [`.github/CODEOWNERS`](../../.github/CODEOWNERS), the
  implementation commit must include a `TCB-Audit:` trailer naming the invariant and test run
  ([Stricter rules for touching TCB files](../reference/security-audit-and-operating-principles.md#stricter-rules-for-touching-tcb-files)).
- **Unit tests** in [`internal/macosuser/seatbeltdeny_test.go`](../../internal/macosuser/seatbeltdeny_test.go)
  must pin:
  1. The exact `(allow mach-register mach-lookup ...)` block with all three `global-name-prefix`
     entries across minimal, full, and empty `ProfileParams`.
  2. Placement before `closingDenies` (`service-deny` and `library-keychains-deny`).
  3. Absence of any bare `(allow mach-register)` or unexpected `mach-register` allow anywhere else in
     the rendered profile.
  4. Production call-site coverage through `BuildRunPlanWithStages`
     ([Concrete Development Operating Principles](../reference/security-audit-and-operating-principles.md#3-concrete-development-operating-principles)
     principle #2: pin the production call site, not only `DenyDefaultProfile` directly), while keeping
     `TestDenyDefaultProfileRulesDoNotDependOnTheRunAsUser`,
     `TestDenyDefaultProfileClosingBlockFollowsEveryAllow`, and
     `TestDenyDefaultProfileParensBalance` green.
- **Companion plan update:** The build commit updates
  [`macos-user-model-plan.md`](macos-user-model-plan.md#implementation-decisions) to add an
  implementation decision row (`MMP-D38`) in its
  [Implementation decisions](macos-user-model-plan.md#implementation-decisions) table and add witness
  `W-CH1` under [Mac checks](macos-user-model-plan.md#mac-checks) (see [§5](#5-mac-checks)).

## 4. Decision ledger

All rows below are **designer decisions** (from an operator request) applying standing rulings
[MMP-D1](macos-user-model-plan.md#MMP-D1), [MMP-D19](macos-user-model-plan.md#MMP-D19), and
[MMP-D37](macos-user-model-plan.md#MMP-D37). The owner may overturn any row.

| ID | Decision | Authority | Rationale |
| :--- | :--- | :--- | :--- |
| <a id="CMR-D1"></a>CMR-D1 | **Emit the Chromium rendezvous Mach rule unconditionally in `DenyDefaultProfile`, with no opt-in config knob and no mode branching.** | Designer decision (operator request; owner may overturn) | Matches [MMP-D1](macos-user-model-plan.md#MMP-D1), [MMP-D19](macos-user-model-plan.md#MMP-D19), and [MMP-D37](macos-user-model-plan.md#MMP-D37), and preserves mode-invariance pinned by `TestDenyDefaultProfileRulesDoNotDependOnTheRunAsUser`. |
| <a id="CMR-D2"></a>CMR-D2 | **Bound `mach-register` and `mach-lookup` strictly to three `global-name-prefix` entries** (`org.chromium.Chromium.MachPortRendezvousServer.`, `com.google.Chrome.MachPortRendezvousServer.`, `com.google.Chrome.for.Testing.MachPortRendezvousServer.`) under id `chromium-mach-rendezvous-allow`, placed after `posixSemAllow()` and before `closingDenies(hostHome)`. | Designer decision (operator request; owner may overturn) | Prevents any bare `mach-register` wildcard, keeps `closingDenies` last-match-wins terminal, and requires future verified need ([MMP-D19](macos-user-model-plan.md#MMP-D19)) for any other browser channel. |
| <a id="CMR-D3"></a>CMR-D3 | **Pin both `DenyDefaultProfile` and `BuildRunPlanWithStages` in unit tests, require a `TCB-Audit:` trailer, and record Mac witness `W-CH1` in [Mac checks](macos-user-model-plan.md#mac-checks).** | Designer decision (operator request; owner may overturn) | Enforces TCB operating principles ([Named Trusted Computing Base (TCB)](../reference/security-audit-and-operating-principles.md#1-named-trusted-computing-base-tcb)) and [mac-handoff skill](../../.pi/skills/mac-handoff/SKILL.md) rules without gating Linux landing on a Mac run. |

## 5. Mac checks

Per the [mac-handoff skill](../../.pi/skills/mac-handoff/SKILL.md), real-Mac verification runs on
`main` after Linux landing and never gates landing. The build commit adds numbered witness `W-CH1`
under [Mac checks](macos-user-model-plan.md#mac-checks) covering:

- **Setup:** a fresh workspace under `seatbelt-self` at the first `main` commit containing
  `ChromiumMachRendezvousAllowID` (or later), using the installed or dev-bundle `yolo` built from
  `main`.
- **Positive check:** launch Playwright headless Chromium with
  `--headless --no-sandbox --disable-gpu --user-data-dir=<writable-dir>` and confirm it starts and
  exits cleanly with no `MachPortRendezvousServer` `SIGTRAP` / `Permission denied (1100)` error.
- **Negative check:** attempt a `mach-register` (`bootstrap_check_in`) for an arbitrary service name
  outside the three permitted prefixes inside the same sandbox and confirm Seatbelt denies it.
- **Report back:** command outputs, exit codes, and any `log show --last 5m --predicate 'sender == "Sandbox"'`
  denial lines referencing `mach-register` or `MachPortRendezvousServer`.
