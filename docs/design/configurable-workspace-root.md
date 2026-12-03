---
title: "The configurable workspace root, and why the root is a deny prefix"
date: 2026-09-16
status: deprecated
tags: [macos-user, seatbelt, workspace, isolation, config, design]
summary: "SUPERSEDED 2026-12-03 by macos-user-model.md (OQ-MM1, MM-R1, MM-R2, and slices 12a/12b of macos-user-model-plan.md; closed by designer decision, reversible by the owner). Every macos-user launch in both seatbelt-self and seatbelt-yolo-account now runs under DenyDefaultProfile ((deny default) with arbitrary-path ancestorLiteralsAll), so sibling projects are unreadable regardless of location and §4's derived deny is moot. Under MM-R1 and slice 12b neither mode requires a mandatory projects folder, so §5's closed whitelist would contradict the ruled model. §5.1's case-folding and firmlink hardening in HomeContaining stays built as the interim account-mode check until slice 12b removes the in-home refusal."
stage: SUPERSEDED
next: "Nothing: superseded by macos-user-model.md (DenyDefaultProfile in both modes and slice 12b's removal of the in-home refusal); reopen only if a configurable shared-root feature is separately requested"
vantage:
  status-chip: true
---

# The configurable workspace root, and why the root is a deny prefix

> [!NOTE]
> **Superseded (2026-12-03, designer closure, reversible by the owner).** Verified against the tree
> at `d6e0b8df6`:
>
> - **Both modes run `DenyDefaultProfile`.** Since [slice 12a](macos-user-model-plan.md#MMP-D25)
>   (2026-11-03), `BuildRunPlanWithStages` ([`internal/macosuser/runplan.go`](../../internal/macosuser/runplan.go))
>   emits `DenyDefaultProfile` ([`internal/macosuser/seatbeltdeny.go`](../../internal/macosuser/seatbeltdeny.go))
>   for both `seatbelt-self` and `seatbelt-yolo-account`. Reads are `(deny default)` with
>   `ancestorLiteralsAll` walking from `/` for any path, so sibling projects are already unreadable
>   wherever the workspace lives. The old `(allow default)` `SeatbeltProfile`
>   ([`internal/macosuser/seatbelt.go`](../../internal/macosuser/seatbelt.go)) has zero production
>   launch callers (pending deletion in slice 13); only account-mode install capture
>   (`SeatbeltCaptureProfile`, [`internal/macosuser/capture.go`](../../internal/macosuser/capture.go))
>   still uses `(allow default)` over its throwaway staging root (`/Users/Shared/yolo-captures`),
>   not user workspaces. [§3](#3-the-finding-reads-are-allow-default)'s read-leak and
>   [§4](#4-the-proposal-derive-a-second-deny-from-the-root)'s derived deny are therefore moot.
> - **Neither mode requires a mandatory projects folder.** Under
>   [macos-user's ruled model](macos-user-model.md#7-the-ruled-model-two-modes-one-profile)
>   ([OQ-MM1](macos-user-model.md#OQ-MM1), `MM-R1`, `MM-R2`, owner rulings 2026-10-22),
>   `seatbelt-self` has no projects folder and already skips `HomeContaining`
>   (`runplan.go`), and [slice 12b](macos-user-model-plan.md) removes the `HomeContaining` refusal
>   in `seatbelt-yolo-account` too so workspaces inside `~` launch with traverse-only ancestor ACLs.
>   Replacing `HomeContaining` with [§5](#5-the-tightening-is-separable-and-cheaper)'s closed
>   whitelist would contradict `MM-R1` and slice 12b, and would reject non-home workspaces that
>   `DenyDefaultProfile` already confines.
> - **What remains from this doc.** [§5.1](#51-built-the-two-spellings-the-blacklist-can-know)
>   (built 2026-09-30: `HomeContaining` case-folding and the `/System/Volumes/Data/Users` firmlink
>   in [`internal/macosuser/macosuser.go`](../../internal/macosuser/macosuser.go),
>   `homespelling_test.go`, `homespelling_darwin_test.go`) stays in the tree as the interim
>   account-mode check — and for `macos-fix-permissions` and capture staging — until slice 12b
>   retires the launch-time in-home refusal. `/Users/Shared/yolo` (`macosuser.SharedRootDefault`)
>   stays as the optional pre-shared default root provisioned by `yolo yolo-account create`.
>
> Sections [§1](#1-what-this-decides)–[§7](#7-what-this-does-not-propose) below are preserved as the
> historical record of the pre-`DenyDefaultProfile` analysis.

**Status:** 2026-12-03 — **Superseded** by [`macos-user-model.md`](macos-user-model.md) and
[`macos-user-model-plan.md`](macos-user-model-plan.md) (designer closure, reversible by the owner).
All four open questions ([OQ-CW1](#OQ-CW1)–[OQ-CW4](#OQ-CW4)) are closed in the
[Decision ledger](#9-decision-ledger). Neither
[§4](#4-the-proposal-derive-a-second-deny-from-the-root)'s derived deny nor
[§5](#5-the-tightening-is-separable-and-cheaper)'s whitelist was built, and neither will be;
[§5.1](#51-built-the-two-spellings-the-blacklist-can-know) remains built as the interim
account-mode `HomeContaining` hardening.

**Needs your ruling:** None. Closed as superseded (designer closure, 2026-12-03, reversible by the owner).

**Scope: `macos-user` only.** The container backends bind the workspace at a fixed destination and
place no restriction on where it lives on the host, so none of this applies to them. On `macos-user`
there is no mount and no namespace: the agent runs as a second local account reading the same
filesystem you do, and the Seatbelt profile is the whole boundary.

**Reads with:** [`workspace-path-mirroring.md` §12.8](../reference/workspace-path-mirroring.md) (the
neutral-ground ruling this builds on), [`macos-user-nix-and-features.md`](../reference/macos-user-nix-and-features.md)
(the backend as built), [`../reference/macos-user-home-tiers.md`](../reference/macos-user-home-tiers.md) (where per-workspace
state lives, which is a different question — see [§7](#7-what-this-does-not-propose)).

## 1. What this decides

Today a `macos-user` workspace must live under `/Users/Shared/yolo`, and that path is hardcoded —
`macosuser.SharedRootDefault` is a function that returns a literal and reads no config. Two changes are wanted, and they are independent:

1. **Let the root be configured**, so a team or a person can keep projects somewhere else.
2. **Make the check a closed whitelist**, so paths that are neither the root nor a home stop being
   accepted by accident ([§5](#5-the-tightening-is-separable-and-cheaper)).

The second is cheap and wants doing regardless. The first looks equally cheap and is not, because of
[§3](#3-the-finding-reads-are-allow-default).

## 2. What the profile actually does

`macosuser.SeatbeltProfile` emits SBPL with `(allow default)` at the top and targeted denies below
it, last-match-wins. Reduced to its boundaries, with the workspace as `WS` and the sandbox account
home as `HOME`:

```scheme
(allow default)

;; boundary 1 — writes
(deny  file-write* (subpath "/"))
(allow file-write* (subpath WS) (subpath HOME)
                   (subpath "/tmp") (subpath "/private/tmp")
                   (subpath "/var/folders") (subpath "/private/var/folders")
                   (subpath "/dev"))

;; boundary 2 — other people's homes, and your other projects
(deny  file-read* (subpath "/Users"))
(allow file-read* (literal "/Users") (literal "/Users/Shared")
                  <one (literal) per intermediate dir of WS>
                  (subpath WS) (subpath HOME))

;; plus: /Volumes except the boot volume, raw disk and bpf devices,
;;       /Library/Keychains and /System/Library/Keychains
```

**Boundary 1 is anchored at `/` and is therefore root-agnostic.** Writes are denied everywhere and
re-allowed for the workspace, so wherever the workspace lives, the agent can only write inside it
(plus the temp dirs and its own home). Moving the root does not weaken this at all.

**Boundary 2 is anchored at `/Users`,** and that is the entire subject of this document.

## 3. The finding: reads are `(allow default)`

The profile does not deny reads and then allow a list. It **allows** reads and then denies a
handful of regions: `/Users`, `/Volumes` (minus the boot volume), the raw-disk and bpf devices,
`/Library/Keychains`, and — since 2026-09-18, one of the denies taken from
[`agent-safehouse.md`](../research/agent-safehouse.md) — `/System/Library/Keychains`. Everything else on the disk is readable — `/opt`, `/Library`,
`/Applications`, `/nix`, `/etc`, `/private/var`, all of it.

So the reason the agent cannot read your *other projects* is not that the shared root does anything.
It is that your other projects sit under `/Users`, which is denied, and only this workspace is
re-allowed out of it. The protection is a property of **where the projects are**, and the shared
root's only contribution is happening to be inside the denied region.

> [!IMPORTANT]
> **Move the root out of `/Users` and every sibling project becomes readable, with nothing in the
> profile, the launch or `yolo check` saying so.** A workspace at `/srv/projects/alpha` leaves
> `/srv/projects/beta` covered by `(allow default)`. The agent still cannot *write* it (boundary 1
> holds), and it can already read most of the disk — but the one region that was protected is the
> one the user just moved their work into.

That is why this is not a config-key ticket. The relaxation people ask for silently converts a
protected location into an unprotected one, which is the shape
[`seatbelt.go`](../../internal/macosuser/seatbelt.go) already names about itself: *"a security key
that lies is worse than one that refuses."*

### 3.1 A root inside `/Users` but outside `/Users/Shared` does not launch

`/Users/yolo` looks like the conservative choice — inside the denied region, not a user home — and
it is refused. `macosuser.HomeContaining` treats **any direct child of `/Users` other than
`Shared`** as a home, so `/Users/yolo/alpha` is rejected as living inside a home directory. The
profile's ancestor-literal helper is hardcoded the same way: it skips any path that is not under
`/Users/Shared/`, so such a workspace would also receive no traversal grants and tools that walk up
to a repository boundary would fail on the intermediate directories.

**So the root has exactly three shapes, and they are not equally good:**

| Root | Writes | Sibling projects | Launches? |
|---|---|---|---|
| Under `/Users/Shared/` (today's default) | confined | **not readable** | yes |
| Elsewhere under `/Users` (`/Users/yolo`) | confined | not readable | **no** — refused, and no traversal grants |
| Outside `/Users` (`/opt/src`, `/srv/projects`, a `/Volumes` mount) | confined | **readable, silently** | yes |

## 4. The proposal: derive a second deny from the root

The two things boundary 2 currently does are unrelated, and collapsing them into one `/Users` deny
is what couples the root's location to the isolation. Separate them:

```scheme
;; other people's homes — unchanged, and independent of the root
(deny  file-read* (subpath "/Users"))
(allow file-read* (literal "/Users") (literal "/Users/Shared") …)

;; your other projects — derived from the configured root
(deny  file-read* (subpath ROOT))
(allow file-read* <one (literal) per intermediate dir of WS under ROOT>
                  (subpath WS))
```

With that, an arbitrary root is as protected as `/Users/Shared/yolo` is today, and the ancestor
helper's base becomes the configured root instead of a constant. Two properties worth noting:

- **It is strictly better than the status quo even for the default root.** Today a sibling project
  under `/Users/Shared/yolo` is protected only *incidentally*, by the `/Users` deny. Under the
  proposal it is protected on purpose, by a rule that names the thing it is protecting.
- **It makes the config key honest.** The key then changes where projects live without changing what
  the sandbox can read, which is what a user assumes a path setting does.

The cost is that the profile grows one derived deny and one derived allow, and that
`ancestorLiterals` takes the root as a parameter rather than a constant. Both are small; the
argument for the doc is that nobody would have known to make them.

## 5. The tightening is separable, and cheaper

Independently of the key, the workspace check is an **open blacklist** — *"is this path inside a user
home?"* — where it wants to be a **closed whitelist** — *"is this path under the root?"*. A
blacklist admits anything nobody thought to exclude, and `HomeContaining` was a pure lexical compare
(`parent == "/Users"`), so four spellings passed it. All four were confirmed by reading the
function; that each reaches the same bytes on real macOS is reasoned from platform behaviour and has
not been measured on hardware:

| Spelling | Why it passed | Why it is the same directory | Since 2026-09-30 |
|---|---|---|---|
| `/USERS/alice/x`, `/users/alice/x` | `"/USERS" != "/Users"` | APFS is case-insensitive by default | refused |
| `/System/Volumes/Data/Users/alice/x` | the parent is `/System/Volumes/Data/Users` | `/Users` is a firmlink to it | refused |
| `/var/root/x` | not under `/Users` at all | it is root's home, which the check does not know about | **still passes** |

A whitelist closes all four at once and cannot be bypassed by a new spelling of a home, because it
stops asking about homes. `HomeContaining` still has work to do elsewhere and should stay for those
callers — `macos-fix-permissions` (which must be able to retrofit a root *before* it is the
configured one) and the capture store, which lives at a deliberate **sibling** of the shared root
that a tightened workspace check would refuse.

> [!WARNING]
> **Sequence the tightening before anyone relies on the blacklist.** A path like `/opt/src/alpha`
> launches today, so tightening later withdraws something people may already have built a workflow
> on. Landing the whitelist while the accepted set is still the default root costs nobody anything;
> landing it afterwards is a breaking change.

### 5.1 Built: the two spellings the blacklist can know

`HomeContaining` keeps the callers named above after any whitelist lands, so the case and firmlink
rows are closed in it rather than left for the whitelist. It stays lexical, because a workspace
need not exist yet and a dry-run builds the macOS plan on Linux. The two facts that make those
spellings one directory are therefore inputs to the comparison (`homeLayout`, with `macOSHomes` as
the default macOS layout), not syscalls:

- **The firmlink.** `/System/Volumes/Data/Users` is another spelling of `/Users`. A firmlink is
  not a symlink, so the launch's symlink resolution has nothing to rewrite there (reasoned, like
  the table).
- **Case.** Names compare case-insensitively. This is assumed rather than probed, because the error
  runs one way: on a case-sensitive volume a folded match can only refuse more.

**The `Shared` exemption is matched exactly**, so the change only ever moves a path from accepted
to refused: `/Users/SHARED/yolo/x` stays refused as a home, as it was before. Folding it would
accept a spelling `ancestorLiterals` does not treat as the shared root and, on a case-sensitive
volume, an account named `shared`.

`internal/macosuser/homespelling_test.go` drives each spelling through every caller: the launch,
`yolo check`, the plan invariants, `macos-fix-permissions` and the capture plan.
`homespelling_darwin_test.go` checks the firmlink against the Mac it runs on, logs whether that
Mac's volume folds case (the assumption above, so it does not fail either way), and refuses each
spelling that reaches the running user's real home after the launch's own symlink resolution. As
of 2026-09-30 it has not run on a Mac; the `check-macos` CI job runs it.

`/var/root` (the third row) is not closed, and neither is any spelling of a home this layout does
not list. Both wait on the whitelist, and so on [OQ-CW2](#OQ-CW2).

## 6. What else the key touches

Collected so an implementer does not discover them one at a time.

| Surface | What it needs |
|---|---|
| `macosuser.SharedRootDefault` | stays as the default; call sites stop treating it as the only value |
| `SharedRootProvisionCommands` | **already takes a `root` parameter** and defaults to `SharedRootDefault()` — `macos-setup` passes `""`, and the capture store passes its own staging root, so a non-default root is already provisioned in production. The provisioning half is built |
| `MacosSetup`, `MacosFixPermissions` | take no config today; they need the resolved root threaded in |
| `ancestorLiterals` | its `const base = "/Users/Shared/"` becomes the root ([§4](#4-the-proposal-derive-a-second-deny-from-the-root)) |
| The refusal message | names the *configured* root, not the constant |
| `yolo check` | has no shared-root section; it should probe that the root exists, is ACL'd, and contains the workspace |
| Config scope | the key must be **user-scope only** and read from the user file directly, or a committed workspace config authorises its own legality and [§5](#5-the-tightening-is-separable-and-cheaper) is undone |
| Every test and fixture hardcoding `/Users/Shared/yolo` | a seam, not a rewrite — see the deferral option in [`OQ-CW1`](#OQ-CW1) |

## 7. What this does not propose

- **Not a change to where per-workspace state lives.** `<workspace>/.yolo/home` stays; the Seatbelt
  profile's `(subpath WS)` allow already covers it and `macos-fix-permissions` already walks it.
  That question belongs to
  [`../reference/macos-user-home-tiers.md`](../reference/macos-user-home-tiers.md), and a dotted
  sibling of the projects root is specifically a bad answer, because `.yolo` holds `launch.log`
  (which tees a `--dry-run`'s full argv, credentials included) and verbatim archives of the user's
  own pre-yolo agent config.
- **Not a relaxation of neutral ground.** A workspace inside a user home stays refused. The recorded
  reason still holds: the alternative threads traversal ACLs through `/Users/<you>`, which is
  *"exactly where a stray grant silently exposes `~/.ssh`"* (`29b00697`).
- **Not a claim that the sandbox is otherwise tight.** It reads most of the disk by design, sees the
  full host process table (though, since 2026-09-18, not another process's argv or environment),
  and shares `/tmp` with the human. This document is about not making one
  of the few real read boundaries disappear by accident.
- **Not the single-shared-home question.** That `~/.ssh` and `~/Library` are machine-wide on this
  backend is a separate question, and it is answered: `HOME` stays the machine tier and a
  per-workspace tier of symlinks sits inside it
  ([`OQ-HT4`](../reference/macos-user-home-tiers.md#oq-ht4), which answers
  [`OQ-WP12`](../reference/workspace-path-mirroring.md#decision-ledger)).

## 8. Open questions

None. All four questions ([`OQ-CW1`](#OQ-CW1)–[`OQ-CW4`](#OQ-CW4)) were closed on 2026-12-03 as
superseded by [`macos-user-model.md`](macos-user-model.md) and
[`macos-user-model-plan.md`](macos-user-model-plan.md) (designer closure, reversible by the owner;
see [§9](#9-decision-ledger)).

## 9. Decision ledger

| ID | Ruling / Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="OQ-CW1"></a>[`OQ-CW1`](#OQ-CW1) | *Closed as superseded (designer closure, 2026-12-03, reversible by the owner).* No `macos_shared_root` config key and no new root seam: under [`macos-user-model.md`](macos-user-model.md#7-the-ruled-model-two-modes-one-profile) and [slice 12b](macos-user-model-plan.md), neither Seatbelt mode requires a mandatory projects folder, `DenyDefaultProfile` confines reads to the workspace regardless of path, and `SharedRootProvisionCommands` / `CaptureOptions.CaptureRoot` already parameterize the root where needed. | 2026-12-03 | [`macos-user-model.md`](macos-user-model.md#7-the-ruled-model-two-modes-one-profile) | `DenyDefaultProfile` in both modes (slice 12a); `/Users/Shared/yolo` stays default |
| <a id="OQ-CW2"></a>[`OQ-CW2`](#OQ-CW2) | *Closed as superseded (designer closure, 2026-12-03, reversible by the owner).* No closed whitelist replacing `HomeContaining`: doing so would contradict owner ruling `MM-R1` (2026-10-22) and [slice 12b](macos-user-model-plan.md) (which removes the `HomeContaining` launch refusal in account mode so `~/code/alpha` runs as `_yolojail`) and would reject non-home workspaces that `DenyDefaultProfile` already confines. [§5.1](#51-built-the-two-spellings-the-blacklist-can-know)'s lexical case-folding and firmlink hardening stays as the interim check until slice 12b lands. | 2026-12-03 | [`macos-user-model.md`](macos-user-model.md#decision-ledger) (`MM-R1`) | [§5.1](#51-built-the-two-spellings-the-blacklist-can-know) built (2026-09-30); slice 12b pending |
| <a id="OQ-CW3"></a>[`OQ-CW3`](#OQ-CW3) | *Closed as moot (designer closure, 2026-12-03, reversible by the owner).* No derived `(deny file-read* (subpath ROOT))` rule: `BuildRunPlanWithStages` emits `DenyDefaultProfile` (`(deny default)` + arbitrary-path `ancestorLiteralsAll`) for both `seatbelt-self` and `seatbelt-yolo-account`, so sibling projects are already unreadable anywhere on disk without a root-derived deny. | 2026-12-03 | [`macos-user-model-plan.md#MMP-D25`](macos-user-model-plan.md#MMP-D25) | built (slice 12a, 2026-11-03) |
| <a id="OQ-CW4"></a>[`OQ-CW4`](#OQ-CW4) | *Closed as superseded (designer closure, 2026-12-03, reversible by the owner).* No configurable projects root ships, so no non-`/Users` root ACL story gates this doc; hardware verification of inheriting/traverse ACLs outside `/Users/Shared/yolo` belongs to [slice 12b](macos-user-model-plan.md)'s Mac gate (`run-checks.sh --mode account` from a workspace inside a home). | 2026-12-03 | [`macos-user-model-plan.md`](macos-user-model-plan.md) (slice 12b) | pending Mac gate |

### Prior baseline rulings recorded on 2026-09-16

| Ruling | Status |
|---|---|
| **Neutral ground itself — a workspace never lives inside a user home** | **Overturned 2026-10-22** by owner ruling `MM-R1` and [`macos-user-model.md` §7](macos-user-model.md#7-the-ruled-model-two-modes-one-profile): the stray-grant risk is *"manageable, acceptable, not a blocker"*, `seatbelt-self` already skips `HomeContaining`, and [slice 12b](macos-user-model-plan.md) removes the refusal in `seatbelt-yolo-account`. |
| **`/Users/Shared/yolo` remains the default** | Stands for `yolo yolo-account create` (`macosuser.SharedRootDefault`), as an optional pre-shared root rather than a mandatory one. |
| **A3's 2026-07-23 drop of `macos_shared_root` is not a rejection of this design** | Historical note; no `macos_shared_root` key is added ([`OQ-CW1`](#OQ-CW1)). |
| **Writes are not part of this problem** | Stands under `DenyDefaultProfile`: `(deny default)` + `(allow file-write* (subpath WS))` is root-agnostic. |
