---
title: "Threat model: the macos-user host-side nix build step"
status: accepted
stage: DECIDED
next: "Retire the Q3 measurement steps in .github/workflows/macos-user.yml and integration/macosusersandboxstep_test.go, and fold the settled nix trust boundary into docs/reference/macos-user-nix-and-features.md on graduation"
tags: [design, macos-user, seatbelt, nix, security, threat-model]
summary: "Threat model and settled security posture for the macos-user backend's host-side nix materialization and in-sandbox daemon access. Q1 is closed by matched-bundle resolution (TM-D1); designer decisions TM-D2 and TM-D3 (2026-12-03, reversible by the owner) settle Q2 and Q3."
---

# Threat model: the macos-user host-side nix build step

**Status:** 2026-12-03 (audited at `d6e0b8df6ca2`). Runtime posture is in the tree; follow-up cleanup remains (retire the Q3 CI measurement steps and fold the threat model into [`macos-user-nix-and-features.md`](../reference/macos-user-nix-and-features.md) on graduation). [Q1](#Q1) is closed by matched-bundle resolution ([TM-D1](#TM-D1)); [Q2](#Q2) and [Q3](#Q3) are settled 2026-12-03 as designer decisions [TM-D2](#TM-D2) and [TM-D3](#TM-D3) (reversible by the owner). Original draft 2026-07-22.

> **In short.** On `macos-user`, provisioning runs an unconfined host-side `nix build` before entering Seatbelt, and the sandboxed agent also connects directly to the host nix daemon. Matched-bundle resolution closes flake hijacking structurally ([TM-D1](#TM-D1)), `--accept-flake-config` stays on yolo's own verified flake ([TM-D2](#TM-D2)), and nix build sandboxing stays the host daemon's `/etc/nix/nix.conf` policy rather than a per-invocation yolo flag ([TM-D3](#TM-D3)).

**Why it matters.** On macOS, the nix build sandbox is off by default, and workspace-declared `packages:` or direct in-sandbox daemon calls can trigger `_nixbld*` builds that run outside Seatbelt with broad filesystem read and network access.

**The shape.** `reporoot.Resolve` admits only a `SnapshotIdentity`-matched yolo-jail bundle, `darwinpkg.Materialize` evaluates that flake with `--accept-flake-config` and `--impure` (without forcing `--option sandbox true`), and the startup config-diff prompt remains the human gate on `packages:` edits.

**Cost.** Yolo does not enforce macOS nix build sandboxing on behalf of the host; hosts that want `_nixbld*` confinement for either `packages:` or in-sandbox `nix` builds must enable `sandbox = true` in `/etc/nix/nix.conf`.

**Start at [§2](#2-trust-boundary-and-attack-surface)** — the privilege inversion across both `macos-user` modes.

**Needs your ruling:** None. Every question is settled ([Decision Ledger](#7-decision-ledger)); [TM-D2](#TM-D2) and [TM-D3](#TM-D3) are designer decisions that the owner may overturn.

**Reads with:** [`../reference/macos-no-vm-direction.md`](../reference/macos-no-vm-direction.md) (why `macos-user` exists and how packages are materialized), [`../reference/macos-user-nix-and-features.md`](../reference/macos-user-nix-and-features.md) (how `macos-user` runs nix today), [`../reference/security-shim.md`](../reference/security-shim.md) (the privilege-separation model this backend differs from), [`../reference/config-safety.md`](../reference/config-safety.md) (the startup config-diff prompt).

---

## 1. What the build step is

**Scope:** the `macos-user` backend only — native macOS processes confined by Seatbelt with no VM, in both modes (`seatbelt-yolo-account` running as `_yolojail`, and `seatbelt-self` running as the invoking host user; [`mode.go:13-22`](../../internal/macosuser/mode.go#L13-L22)). Container backends never run a host-user native package build for the agent PATH and are out of scope.

`macos-user` has no OCI image. Before entering Seatbelt, `darwinpkg.Materialize` ([`materialize.go:70-96`](../../internal/darwinpkg/materialize.go#L70-L96)) materializes the native tool closure (the non-container floor plus config `packages:`) as a `buildEnv` profile for `darwinpkg.NativeSystem()` (`aarch64-darwin` or `x86_64-darwin`; [`darwinpkg.go:72`](../../internal/darwinpkg/darwinpkg.go#L72)) and places `<out>/bin` on the sandboxed agent's PATH.

When the inputs hash to the last recorded build and the GC root still points to that profile, `floorcache.go` returns the cached path without invoking `nix` ([`materialize.go:75-87`](../../internal/darwinpkg/materialize.go#L75-L87)). Otherwise, `materializeWithArgv` runs two host-side `nix` commands as the invoking host user (outside Seatbelt; the backend hard-refuses UID 0), both with `cmd.Dir = repoRoot` and the host environment plus `YOLO_EXTRA_PACKAGES` (`BuildEnv` at [`darwinpkg.go:117-132`](../../internal/darwinpkg/darwinpkg.go#L117-L132), `BuildFloorProfileArgv` at [`darwinpkg.go:163-185`](../../internal/darwinpkg/darwinpkg.go#L163-L185), and `UnavailableEvalArgv` at [`darwinpkg.go:189-201`](../../internal/darwinpkg/darwinpkg.go#L189-L201)):

```console
nix --extra-experimental-features 'nix-command flakes' --accept-flake-config \
    build --impure --out-link <gc-root> --print-out-paths --print-build-logs \
    .#packages.<system>.yoloNoncontainerProfile
nix --extra-experimental-features 'nix-command flakes' --accept-flake-config \
    eval --impure --json .#yoloUnavailablePackages.<system>
```

`yolo` never executes the build output host-side; it reads store out-paths from stdout and prepends `<out>/bin` to the sandbox PATH. Derivation realization is delegated to the host's multi-user nix daemon (`_nixbld*`).

Separately, the launch resolves the host's own `nix` binary into its `/nix/store/…/bin` directory, puts it on the sandbox PATH with `NIX_REMOTE=daemon` (`hostNixEnv` and `resolveHostNix`, [`hostnix.go:45-94`](../../internal/macosuser/hostnix.go#L45-L94)), and allows Seatbelt `network-outbound` to `/nix/var/nix/daemon-socket/socket` (`nixDaemonBlocks`, [`seatbeltdeny.go:886-910`](../../internal/macosuser/seatbeltdeny.go#L886-L910)).

## 2. Trust boundary and attack surface

| Component | Runs as | Confinement |
| :--- | :--- | :--- |
| Agent session (writes workspace) | `_yolojail` (`seatbelt-yolo-account`) or invoking user (`seatbelt-self`) | Seatbelt deny-by-default profile (`DenyDefaultProfile`), workspace ACL in account mode |
| **Host-side `nix` client (eval)** | **Invoking host user** | **None** |
| Derivation realization (build) | `_nixbld*` (host nix daemon) | macOS nix build sandbox — **off by default** |
| Resulting binaries on next agent's PATH | Agent user (`_yolojail` or invoking user) | Seatbelt profile |

The trust-boundary inversion is that inputs to the unconfined host-side `nix` step (`packages:` in workspace config) live in a directory a prior sandboxed agent could write, and the sandboxed agent itself is also a live client of the host nix daemon.

**Not reachable through intended inputs:**

- **Arbitrary host-user code execution during eval.** Nix evaluation is a restricted functional language with no shell-out unless `allow-unsafe-native-code-during-evaluation` is enabled (off by default), and `yolo` never executes the build output host-side.
- **Root execution.** `macos-user` refuses UID 0 and never runs `nix` under `sudo`.

**Reachable outcomes:**

1. **`_nixbld*`-level code execution** via an attacker-chosen package build (through `packages:` or directly through the in-sandbox `nix` client). With the macOS nix build sandbox off by default, a malicious builder runs as `_nixbld*` with broad filesystem read and network access — outside Seatbelt confinement, though not as the host user.
2. **Trusted-user daemon privileges in `seatbelt-self`.** When `seatbelt-self` runs on a host whose invoking user is in nix's `trusted-users`, the sandboxed agent connects to `/nix/var/nix/daemon-socket/socket` under that same UID (see [§3.3](#33-vector-c--direct-in-sandbox-nix-daemon-access)).

## 3. Reachable vectors

### 3.1 Vector A — workspace `packages:` via `YOLO_EXTRA_PACKAGES`

`packages:` from workspace config (`yolo-jail.toml`, or legacy `yolo-jail.jsonc`) is serialized into `YOLO_EXTRA_PACKAGES` and parsed by `flake.nix` via `builtins.getEnv` ([`flake.nix:346-350`](../../flake.nix#L346-L350)). The object form accepts an attacker-chosen `{"nixpkgs": "<commit>"}` and a `{"version": "…", "url": "mirror://…", "hash": "…"}` source override, bypassing `flake.lock`'s nixpkgs pin. The daemon fetches and builds that derivation as `_nixbld*` (sandbox off by default) and the output lands on the next agent's PATH.

*Mitigation present:* any `packages:` edit is a config change surfaced in the startup y/N config-diff prompt ([`config-safety.md`](../reference/config-safety.md)). `YOLO_EXTRA_PACKAGES` cannot inject `nixConfig` substituters or trusted public keys into `flake.nix`.

### 3.2 Vector B — `repoRoot` hijack (eliminated; [TM-D1](#TM-D1))

Historically, `reporoot.Resolve` walked up from `cwd` looking for any directory containing `flake.nix` + `go.mod`, which let a workspace-planted flake become `repoRoot` with no config-diff prompt and exposed `--impure` (`builtins.getEnv` host-env exfiltration) and `--accept-flake-config` (attacker substituters on trusted-user hosts).

That vector is closed structurally:

- `reporoot.Resolve` never reads `cwd` and **refuses `YOLO_REPO_ROOT`** ([`reporoot.go:95-146`](../../internal/reporoot/reporoot.go#L95-L146)). It accepts only a complete adjacent bundle beside the running executable or the installed bundle matching the launcher's compiled-in `SnapshotIdentity` and `BuildKind`.
- `run.go` gates `!repoRootOK` before `macos-user` dispatch ([`run.go:365-397`](../../internal/cli/run/run.go#L365-L397)), and `darwinpkg.materializeWithArgv` refuses an empty `repoRoot` so `exec.Cmd.Dir` can never inherit the caller's working directory ([`materialize.go:158-163`](../../internal/darwinpkg/materialize.go#L158-L163)).

> [!WARNING]
> **Do not reintroduce cwd discovery, env-var flake selection, or an empty `cmd.Dir` fallback in `reporoot` or `darwinpkg`.** Any path that lets a workspace-controlled directory become `repoRoot` immediately reopens host-env exfiltration via `--impure` and substituter poisoning via `--accept-flake-config` without triggering the config-diff prompt.

### 3.3 Vector C — direct in-sandbox nix daemon access

Both `macos-user` modes put the host's `nix` client on the sandbox PATH with `NIX_REMOTE=daemon` ([`hostnix.go:45-94`](../../internal/macosuser/hostnix.go#L45-L94)) and explicitly allow connecting to `/nix/var/nix/daemon-socket/socket` in Seatbelt (`nixDaemonBlocks`, [`seatbeltdeny.go:886-910`](../../internal/macosuser/seatbeltdeny.go#L886-L910)).

An agent can therefore submit an arbitrary derivation to the host's nix daemon **during its own session** — with no prior session, no host-side materialization step, and no config-diff prompt. Realization runs as `_nixbld*`, and on macOS the build sandbox is off by default, making `_nixbld*`-level code execution directly reachable. (Container backends on Linux delegate to the host nix daemon too, but the Linux nix build sandbox is on by default.)

The daemon's trust check differs sharply between the two `macos-user` modes:

| Mode | Sandbox UID | Nix daemon trust status |
| :--- | :--- | :--- |
| `seatbelt-yolo-account` | `_yolojail` | Not expected to be in `trusted-users`; restricted settings (`substituters`, `trusted-public-keys`, `sandbox`) are ignored by the daemon (inferred — `_yolojail`'s trust level is not probed). |
| `seatbelt-self` | Invoking host user | **Inherits the host user's `trusted-users` status** via daemon peer-credential checks (inferred from nix's `LOCAL_PEERCRED` model, unmeasured on hardware). On a host where the user is trusted (which `yolo check` advises in [`section_nix_probe.go:261-265`](../../internal/cli/check/section_nix_probe.go#L261-L265)), the sandboxed agent can pass `--option substituters`, `--option trusted-public-keys`, or `--option sandbox false` directly to the daemon. |

Because Vector C does not pass through any `nix` argv composed by `yolo`, no host-side CLI flag on `darwinpkg.Materialize` can close it.

## 4. Settled hardening posture

### 4.1 Matched-bundle `repoRoot` only ([TM-D1](#TM-D1) / [Q1](#Q1))

`reporoot.Resolve` binds every build to a `SnapshotIdentity`-matched bundle, refusing both cwd discovery and `YOLO_REPO_ROOT` ([`reporoot.go:95-146`](../../internal/reporoot/reporoot.go#L95-L146)). Earlier proposals to fence `repoRoot` under the workspace (H1), check a repo fingerprint (H2), or display `repoRoot` in the config-diff prompt (H3) are superseded by this stronger invariant.

### 4.2 Keep `--accept-flake-config` on yolo's own flake ([TM-D2](#TM-D2) / [Q2](#Q2))

Both `darwinpkg.nixFlags` ([`darwinpkg.go:105-110`](../../internal/darwinpkg/darwinpkg.go#L105-L110)) and `image.NixFlakeFlags` ([`nixflags.go:33-38`](../../internal/image/nixflags.go#L33-L38)) keep `--accept-flake-config`.

With [TM-D1](#TM-D1) in place, the only flake evaluated with `--accept-flake-config` is yolo-jail's own verified `flake.nix`, whose `nixConfig` declares only `https://yolo-jail.cachix.org` and its public key ([`flake.nix:13-16`](../../flake.nix#L13-L16)), and the daemon still gates substituter acceptance on `trusted-users`.

**Rejected alternative (H4 — drop `--accept-flake-config` and pin substituter flags in Go):** Dropping the flag without replacing it reintroduces `"ignoring untrusted flake configuration"` warnings and forces from-source builds; pinning the Cachix URL and public key in Go duplicates `flake.nix`'s `nixConfig` with a drift risk and no security gain once `repoRoot` is restricted to yolo's own matched bundle.

### 4.3 Leave nix build sandboxing to host `/etc/nix/nix.conf` ([TM-D3](#TM-D3) / [Q3](#Q3))

`darwinpkg.Materialize` does **not** pass `--option sandbox true` on yolo-triggered builds. Whether `_nixbld*` builds run sandboxed on macOS remains the host nix daemon's `/etc/nix/nix.conf` policy.

Three structural facts drive this decision:

1. **Restricted-setting noise on untrusted users.** `sandbox` is a restricted nix setting; on any host where the invoking user is not in `trusted-users`, `--option sandbox true` is ignored by the daemon and prints `ignoring the client-specified setting 'sandbox'` on every build while providing zero confinement.
2. **Vector C bypasses yolo's argv.** Passing `--option sandbox true` in `darwinpkg.Materialize` cannot confine derivations submitted by the agent over `/nix/var/nix/daemon-socket/socket` ([§3.3](#33-vector-c--direct-in-sandbox-nix-daemon-access)). Only host `nix.conf` (`sandbox = true`) covers both Vector A and Vector C uniformly.
3. **Unmeasured compatibility for arbitrary `packages:`.** The Q3 measurements ([§5](#5-measurements-q3-sandbox-feasibility)) confirmed that the floor `buildEnv` and `jq` build under `sandbox = true`, but arbitrary user `packages:` — especially macOS packages needing SDK frameworks or `__noChroot` — remain unmeasured; forcing `sandbox = true` unilaterally risks breaking user packages on trusted-user Macs without closing Vector C.

**Rejected alternative (pass `--option sandbox true` in `darwinpkg.Materialize`):** Adds warning spam on untrusted hosts, risks breaking user `packages:` on trusted hosts, and leaves Vector C unconfronted.

## 5. Measurements (Q3 sandbox feasibility)

Two `continue-on-error` measurement steps in [`.github/workflows/macos-user.yml`](../../.github/workflows/macos-user.yml) (lines 165 and 227, pinned by [`integration/macosusersandboxstep_test.go`](../../integration/macosusersandboxstep_test.go)) and one developer-Mac hand run ([`macos-user-suite-on-a-developer-mac.md`](macos-user-suite-on-a-developer-mac.md#7-measurements-this-run-produced)) tested macOS nix build sandboxing before [TM-D3](#TM-D3) was settled:

| Measurement | Runs / Host | Result | What it proved |
| :--- | :--- | :--- | :--- |
| Floor build (`yoloNoncontainerProfile`, `YOLO_EXTRA_PACKAGES` unset, `--option sandbox true`) | 6 CI runs on `macos-latest` (`36240337031`, `36319436117`, `36437881715`, `36575801495`, `36719581090`, `37121866798`) | `rc=0`, not VOID (`trusted-users = root runner`); `yolo-noncontainer-profile` (`buildEnv`) built locally under sandbox; 79 paths substituted; 0 failures, 0 policy refusals | With `cache.nixos.org` reachable, the floor realizes cleanly under `sandbox = true`, because only `buildEnv` builds locally. |
| Cache-miss rebuild (`nixpkgs#jq^*`, `--rebuild --option sandbox true`) | Developer Mac (macOS 26.5, `aarch64-darwin`, 91 s) and CI run `37121866798` (`0e34798c6`, 66 s) | Not VOID; `jq` built from source under sandbox; 0 policy refusals (`may not be deterministic` hash diff is a reproducibility note, not a sandbox refusal) | At least one real C compile in the floor works under `sandbox = true`. |

**Remained unmeasured:** rebuilding the rest of the floor closure from source, arbitrary workspace `packages:` (especially object-form pins bypassing `flake.lock`), and daemon behavior under `seatbelt-self` when the host user is in `trusted-users`.

## 6. Residual gaps and follow-up

| Residual gap | Current posture |
| :--- | :--- |
| macOS nix build sandbox off by default | Host `/etc/nix/nix.conf` choice ([TM-D3](#TM-D3)); shapes `_nixbld*` blast radius for both Vector A and Vector C. |
| `--impure` required for `YOLO_EXTRA_PACKAGES` | Structurally required by `flake.nix`; safe against workspace tampering because `repoRoot` is locked to yolo's own verified bundle ([TM-D1](#TM-D1)). |
| `seatbelt-self` + `trusted-users` daemon exposure | Documented in [§3.3](#33-vector-c--direct-in-sandbox-nix-daemon-access); worth noting in [`macos-user-nix-and-features.md`](../reference/macos-user-nix-and-features.md) so operators on `seatbelt-self` understand what daemon access implies when their user is trusted. |

**Follow-up work owed before graduation:**

1. Retire the two now-answered Q3 measurement steps from [`.github/workflows/macos-user.yml`](../../.github/workflows/macos-user.yml) and their pin tests in [`integration/macosusersandboxstep_test.go`](../../integration/macosusersandboxstep_test.go) (unless the owner overturns [TM-D3](#TM-D3)).
2. Fold the settled nix trust-boundary summary (including the `seatbelt-self` trusted-user daemon note and the host `nix.conf` sandbox guidance) into [`../reference/macos-user-nix-and-features.md`](../reference/macos-user-nix-and-features.md), then graduate this design doc.

## 7. Decision Ledger

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="TM-D1"></a><a id="Q1"></a>**TM-D1 ([Q1](#Q1))** | *Closed by events (`46655873`, 2026-08-31; `YOLO_REPO_ROOT` retirement).* `reporoot.Resolve` never reads `cwd`, refuses `YOLO_REPO_ROOT`, and admits only a complete adjacent or installed bundle matching the launcher's `SnapshotIdentity`; `darwinpkg.materializeWithArgv` refuses an empty `repoRoot`. Supersedes H1, H2, and H3 (structural fix, tier 1). | 2026-09-02 (strengthened by `YOLO_REPO_ROOT` retirement) | [§3.2](#32-vector-b--reporoot-hijack-eliminated-tm-d1), [§4.1](#41-matched-bundle-reporoot-only-tm-d1--q1) | ✅ |
| <a id="TM-D2"></a><a id="Q2"></a>**TM-D2 ([Q2](#Q2))** | *Designer decision (2026-12-03, reversible by the owner).* **Keep `--accept-flake-config`** in `darwinpkg.nixFlags` and `image.NixFlakeFlags`. With [TM-D1](#TM-D1) restricting `repoRoot` to yolo-jail's own `SnapshotIdentity`-matched flake, the flag only accepts `flake.nix`'s own Cachix config under the daemon's `trusted-users` gate. Rejected alternative: **H4** (drop `--accept-flake-config` and duplicate Cachix URL/key flags in Go — drift risk with no security gain). | 2026-12-03 | [§4.2](#42-keep---accept-flake-config-on-yolos-own-flake-tm-d2--q2) | ✅ |
| <a id="TM-D3"></a><a id="Q3"></a>**TM-D3 ([Q3](#Q3))** | *Designer decision (2026-12-03, reversible by the owner).* **Do not pass `--option sandbox true` from `darwinpkg.Materialize`; leave macOS nix build sandboxing to host `/etc/nix/nix.conf`.** Passing a restricted setting in yolo's argv spams warnings on untrusted-user hosts, risks breaking unmeasured user `packages:`, and cannot cover Vector C (direct in-sandbox daemon access). Rejected alternative: forcing `--option sandbox true` in yolo's argv. Follow-up: retire Q3 CI measurement steps and document the host `nix.conf` / `seatbelt-self` posture in reference docs. | 2026-12-03 | [§3.3](#33-vector-c--direct-in-sandbox-nix-daemon-access), [§4.3](#43-leave-nix-build-sandboxing-to-host-etcnixnixconf-tm-d3--q3), [§6](#6-residual-gaps-and-follow-up) | Runtime ✅; cleanup — |

## 8. Open questions

None. Every filed question is settled in the [Decision Ledger](#7-decision-ledger) ([Q1](#Q1)/[TM-D1](#TM-D1) closed in tree; [Q2](#Q2)/[TM-D2](#TM-D2) and [Q3](#Q3)/[TM-D3](#TM-D3) are designer decisions from 2026-12-03 that the owner may overturn).
