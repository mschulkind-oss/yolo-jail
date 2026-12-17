---
status: accepted
stage: CURRENT
verified: 2026-12-17
verified_commit: 32fa28e20
covers:
  - internal/macosuser/seatbeltdeny.go
  - internal/macosuser/seatbeltdeny_test.go
  - integration/macosuserdenydefault_test.go
tags: [macos-user, seatbelt, chromium, playwright, tcb]
---

# Seatbelt `MachPortRendezvousServer` grant for headless Chromium

**Status:** Verified 2026-12-17 against `32fa28e20`. UNMEASURED: Mac witness W-CH1 is outstanding. No headless Chromium run inside a real `seatbelt-self` sandbox on a Mac is recorded, so whether the three-prefix grant is enough for Chromium is not yet observed. Track it in [macos-user-model-plan.md#W-CH1](../design/macos-user-model-plan.md#W-CH1).

> **In short.** Under `(deny default)`, a headless Chromium browser process cannot register its per-PID
> `MachPortRendezvousServer` service and dies at start. The deny-by-default profile therefore grants
> `mach-register` and `mach-lookup` for exactly three service-name prefixes, and no other Mach name.

macOS `seatbelt-self` is the run-as-you mode of the macos-user model: the sandboxed process runs as the
invoking user and is confined by the Seatbelt profile that `DenyDefaultProfile` renders. Playwright's headless
Chromium needs one Mach service to start. Without the grant, the browser fails with a
`bootstrap_check_in` permission error and a `SIGTRAP`.

## Principles and invariants

- **Bounded by prefix, never by a wildcard.** The grant names three `global-name-prefix` entries. No bare
  `mach-register` is allowed anywhere in the profile.
- **Mode-invariant.** The rule renders in every mode that renders the deny-by-default profile. No config knob
  and no branch on the run-as user (`TestDenyDefaultProfileRulesDoNotDependOnTheRunAsUser`).
- **Closing denies stay terminal.** The SBPL profile is last-match-wins. The grant sits after the semaphore
  allow and before the closing denies, so no grant can re-open a denied host service.
- **No overlap with host services.** The three prefixes are disjoint from the `com.apple.*` services the
  profile denies, including the keychain security service, the pasteboard, Apple Events and LaunchServices.
- **Any other browser channel needs verified need first.** A Canary, Edge or Brave prefix is not granted until
  a need is recorded under [MMP-D19](../design/macos-user-model-plan.md#MMP-D19).

> [!WARNING]
> **Honest non-claim: the Mach bootstrap namespace is shared.** Under `seatbelt-self`, sandboxed processes share
> the invoking user's Mach bootstrap namespace with unsandboxed host processes. A process outside the sandbox
> can register or look up a name under these three prefixes, and the reverse. The bound is by name prefix, not
> by owner. Two properties limit the surface: the bootstrap check-in rejects a duplicate registration, and
> Chromium's rendezvous server validates each message's kernel-supplied audit token against its own child PID
> map. yolo does not claim Mach namespace isolation between sandboxed and unsandboxed processes.

> [!WARNING]
> **Do not widen the grant to a bare `mach-register`.** Any new `mach-register` allow outside these three prefixes
> is a TCB change. It needs a `TCB-Audit:` trailer and a verified need, and the tests pin the exact rule set
> (`TestDenyDefaultProfileAllowsChromiumMachRendezvousPrefixesOnly`).

## Component table

| Component | Lives in |
| :--- | :--- |
| Profile rendering and the grant block | `internal/macosuser/seatbeltdeny.go` (`DenyDefaultProfile`, `chromiumMachRendezvousAllow`) |
| Test id for the block | `internal/macosuser/seatbeltdeny.go` (`ChromiumMachRendezvousAllowID`) |
| Unit pins of the block and its placement | `internal/macosuser/seatbeltdeny_test.go` |
| Production call site | `internal/macosuser` (`BuildRunPlanWithStages`, which renders the profile) |
| Integration declaration of the rule as unproven at runtime | `integration/macosuserdenydefault_test.go` |

## How the rule is rendered

`DenyDefaultProfile` writes the profile in a fixed order. The Chromium block follows the service blocks and the semaphore allow, and precedes the network blocks and the closing denies, so the closing denies stay terminal. The Chromium block is a single
`(allow mach-register mach-lookup …)` form whose `global-name-prefix` entries are the three prefixes. The block
carries a `;; #seatbelt-test-id:…#` marker so the tests can find it.

Two tests pin the rule from both sides. One pins the rendered rule set directly from `DenyDefaultProfile`. The
other pins the production path through `BuildRunPlanWithStages`, so deleting the call site fails a test, not
only the helper.

## Current values

Verified at `32fa28e20`. The prose above explains what the grant is for; this table holds the exact values.

| Value | Setting | Defined in |
| :--- | :--- | :--- |
| Test id | `chromium-mach-rendezvous-allow` | `internal/macosuser/seatbeltdeny.go` (`ChromiumMachRendezvousAllowID`) |
| Prefix 1 | `org.chromium.Chromium.MachPortRendezvousServer.` | `internal/macosuser/seatbeltdeny.go` (`chromiumMachRendezvousAllow`) |
| Prefix 2 | `com.google.Chrome.MachPortRendezvousServer.` | `internal/macosuser/seatbeltdeny.go` (`chromiumMachRendezvousAllow`) |
| Prefix 3 | `com.google.Chrome.for.Testing.MachPortRendezvousServer.` | `internal/macosuser/seatbeltdeny.go` (`chromiumMachRendezvousAllow`) |
| Rule operations | `mach-register`, `mach-lookup` (only these two, only under the three prefixes) | `internal/macosuser/seatbeltdeny.go` (`chromiumMachRendezvousAllow`) |

## Why it's this way

| ID | Ruling a maintainer would otherwise undo |
| :--- | :--- |
| <a id="CMR-D1"></a>CMR-D1 | **Emit the Chromium rendezvous rule unconditionally in `DenyDefaultProfile`.** No opt-in config key and no mode branching. Both run-as modes render the same rules, and a grant made on verified need ([MMP-D19](../design/macos-user-model-plan.md#MMP-D19)) is mode-invariant ([MMP-D1](../design/macos-user-model-plan.md#MMP-D1)). |
| <a id="CMR-D2"></a>CMR-D2 | **Bound `mach-register` and `mach-lookup` strictly to the three prefixes above**, under id `chromium-mach-rendezvous-allow`, placed after the semaphore allow and before the closing denies. A bare `mach-register` would let a sandboxed process register any host-visible name; the three exact prefixes are the smallest set a headless Chromium needs. |
| <a id="CMR-D3"></a>CMR-D3 | **Pin both `DenyDefaultProfile` and `BuildRunPlanWithStages` in unit tests, and require a `TCB-Audit:` trailer on any change here.** `internal/macosuser/seatbeltdeny.go` is a trusted-computing-base path ([Named Trusted Computing Base (TCB)](security-audit-and-operating-principles.md#1-named-trusted-computing-base-tcb)). The Mac check that proves the grant at runtime is run on `main` after landing and never gates the Linux landing; it is recorded as UNMEASURED above. |
