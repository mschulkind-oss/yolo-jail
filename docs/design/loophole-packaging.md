---
title: "Loophole packaging — the two questions still open"
date: 2026-08-13
status: accepted
stage: BUILT
next: "Fold LP-D1–LP-D3 (adding an LP-D1 anchor) into docs/reference/loophole-system.md, update packJailEnvProblems's OQ-LP5 doc comment in internal/loopholedecl/packshipped.go, repoint the code comments citing loophole-packaging.md, and retire this stub once the owner confirms LP-D2–LP-D3"
tags: [loopholes, packs, config, guest]
summary: "A stub. The loophole packaging design is built and its as-built account is docs/reference/loophole-system.md; its two remaining questions (OQ-LP5 on pack-shipped jail_env and OQ-LP7 on a guest field census) are settled 2026-12-07 as designer decisions LP-D2 and LP-D3 (reversible by the owner), beside LP-D1."
---

# Loophole packaging — the two questions still open

**Status:** 2026-12-07 (audited at `2090709c0b63`). The design itself graduated on 2026-08-13 and
its as-built account is [`../reference/loophole-system.md`](../reference/loophole-system.md).
The two remaining questions ([OQ-LP5](#OQ-LP5) and [OQ-LP7](#OQ-LP7)) are settled 2026-12-07 as
designer decisions [LP-D2](#LP-D2) and [LP-D3](#LP-D3) (reversible by the owner), beside the
earlier implementation decision [LP-D1](#LP-D1). All three match what is built in the tree; no
code work remains before graduation. **MEASURED (unit tests, 2026-12-07):** `internal/loopholedecl`
(`TestPackShipped*`, `TestJailEnv*`), `internal/render` (`TestGuestNotchSentenceHasExactlyOneHome`,
`TestNotchUnbuiltNamesTheVerbItWasGiven`, `TestTarget*`), `internal/packload`
(`TestAudioPackPointersAreDeliveredOnlyWhereTheLoopholeBinds`,
`TestOnlyABoundLoopholesWithheldPointerIsWordedAsBound`,
`TestABoundPointersNotchClauseOutranksTheLaunchsReason`), `internal/cli/check`
(`TestCheckPredictsABoundLoopholeServedWhereItsBindsGo`), `internal/cli/run`
(`TestABoundLoopholesPointerReachesOnlyTheJailThatBindsIt`,
`TestMacosUserHandsTheSandboxNoAudioPointer`, `TestTheHostWordsAGatedBoundPointerAsTheHostsOwn`),
and `internal/cli` (`TestHostEnvWithholdsTheAudioPointers`) all pass.

> **In short.** `jail_env` stays refused for pack-shipped loopholes because `[[env]]` with
> `served_by` (including bound loopholes under `LP-D1`) covers every shipped consumer without a
> cross-kind collision pass (`LP-D2`); `render.KindGuest` keeps borrowing `HostFields()`
> fail-closed until the Linux `guest` notch (Phase 7.2) lands with a real `render.Guest`
> constructor and consumer (`LP-D3`).

**Needs your ruling:** None. Every question is settled ([Decision Ledger](#decision-ledger));
[LP-D2](#LP-D2)–[LP-D3](#LP-D3) are designer decisions from 2026-12-07 that the owner may
overturn.

> [!IMPORTANT]
> **The design is BUILT, and this file is no longer where it is described.**
> [`../reference/loophole-system.md`](../reference/loophole-system.md) is the as-built
> account: the `loophole` contribution kind, the activation model, the pack-shipped subset,
> the crossing enumeration, the install/enable scope split, the placement rule, and the
> Decision Ledger where every settled `OQ-LP` and `OQ-A` id resolves. The transport is
> [`../reference/loophole-transport.md`](../reference/loophole-transport.md); the wire is
> [`../reference/loophole-protocol.md`](../reference/loophole-protocol.md).
>
> **This stub now holds only the settled [LP-D1](#LP-D1)–[LP-D3](#LP-D3) ledger rows and the
> [OQ-LP5](#OQ-LP5) / [OQ-LP7](#OQ-LP7) anchors** so inbound links keep resolving until they
> graduate into [`../reference/loophole-system.md`](../reference/loophole-system.md) and code
> comments citing this file are repointed.

Neither settlement requires code changes: both match what is already built.

> [!NOTE]
> **Two pieces of the old body did NOT graduate, and are cited from Go.** They live in git
> history only — `git show 9190a4d1^:docs/design/loophole-packaging.md` is the last revision
> that carried them:
>
> - **"The finding"** (finding 2 of the old body) — the loophole commands load config with no schema
>   pass, so an entry `yolo check` rejects was honored by `yolo loopholes list` and its
>   `doctor_cmd` would have run on the host. Its live form is `config.LoopholeEntryErrors` and
>   `TestEvilDoctorWorkspaceEntryIsRefused`.
> - **risk R5** — the doc/code drift where `knownHostServiceKeys` contradicted the keys the
>   loader reads. Its live form is that census in `internal/config/config.go` and
>   `TestInlineLoopholeKeysLoaderReadsAreKnown`. ⚠ **Not to be confused with
>   [`loophole-system.md`](../reference/loophole-system.md#principles)'s own `R5`**
>   (*install is user-scope; enable is either scope*), which is an unrelated rule — a mechanical
>   repoint of the Go citations would have resolved and meant something else.
>
> Everything else the body held is in
> [`loophole-system.md`](../reference/loophole-system.md).

## Background to the two questions

### `jail_env` and the pack-shipped subset

Background to [OQ-LP5](#OQ-LP5).

The pack-shipped subset refuses `jail_env` because it emits container environment variables
into the same target namespace the `env` contribution kind claims, and cross-kind collisions
are not detected — the footprint's collision key is `{kind, target}`, so two *different*
kinds claiming one target can never collide. The refusal buys yolo out of a fourth bespoke
collision pass.

**The shipped `audio` pack paid this cost until 2026-10-04, and no longer does.** A loophole's
`jail_env` is *conditional on the loophole being active*; the `env` kind is unconditional. So
`PULSE_SERVER` and `PIPEWIRE_REMOTE`, declared through `env`, were set on **every** launch that
selected the pack, including on a machine where no socket ever crossed. That was worse than a dead
pointer at the host: `yolo host -- claude` handed the agent `PULSE_SERVER=unix:/run/pulse/native`,
and libpulse given that value never tries the host's own `$XDG_RUNTIME_DIR/pulse/native`, so
selecting the pack broke the host's audio (MEASURED 2026-10-04 with `sox`). The macos-user
sandbox got both variables too.

[LP-D1](#LP-D1) closed that without `jail_env`: the pack's `env` names its loophole as
`served_by`, and a loophole that binds sockets or devices into a jail counts as served exactly
where a launch's container argv carries its binds. So the variables now follow the binds, which
is the condition `jail_env` would have given them. What is left of the cost is narrower: a pack
whose variables should follow a loophole that neither runs a jail daemon nor binds anything into
the jail has no name to give `served_by`. No shipped pack has one.

One tempting justification does **not** hold and should not be re-offered: the kinds'
namespaces are not disjoint by luck. `program` and `blocked-tool` already share the bin-name
target namespace by design (a tool can be both blocked and pack-declared, and gets a blocker and
a launcher), so nothing is being *preserved* — what is being avoided is the collision pass
itself, which is purely additive. (This sentence used to name `launch` as `program`'s partner;
that kind was retired on 2026-09-12, its flags moving into the `autonomy` kind's postures, and
the argument is unchanged by the substitution.)

**Verified 2026-09-09, re-checked 2026-09-24, 2026-10-04, and 2026-12-07 (`af3dee788548`).**
The refusal is `packJailEnvProblems` in `internal/loopholedecl` (`packshipped.go`), whose own doc
comment names [OQ-LP5](#OQ-LP5) and this resolution path. `packs/audio/pack.toml` (migrated from
`pack.json` to TOML) declares both variables through `[[env]]` with `served_by = "audio"` since
[LP-D1](#LP-D1). No shipped pack declares a loophole that wants conditional environment variables
without either a `jail_daemon` (`aws-auth`, `codex-auth`, `git`) or host binds/devices (`audio`).

**Settled ([LP-D2](#LP-D2)):** keep `jail_env` refused for pack-shipped loopholes. `[[env]]` with
`served_by = "<loophole>"` covers every shipped consumer without adding a fourth bespoke
cross-kind collision pass to `packload.Collisions`. Revisit only if a future pack ships a
loophole that neither runs a `jail_daemon` nor binds host sockets/devices and cannot tolerate
unconditional `[[env]]`; adding the cross-kind pass then is purely additive.

### `guest` and `HostFields()`

Background to [OQ-LP7](#OQ-LP7).

A loophole is **incoherent at the `host` target** — it is a host daemon whose only client is a
container, so with no jail there is no client and nothing for the endpoint file to be mounted
into — and it is **coherent at `guest`**, which is a real process on the real machine under an
LSM or Seatbelt profile. `Target.Fields()` nonetheless funnels both into the host field set.

**Verified 2026-09-09, re-checked 2026-09-24 and 2026-12-07 (`af3dee788548`).**
`Target.Fields()` in `internal/render` (`fieldset.go`) is a switch that **names** `KindGuest` in
its `default` branch, deliberately, so the fail-closed choice is on the record rather than a
fallthrough. Its own comment states the half that is settled and the half that is not — `guest`
must not fall into the *jail* set, which would honor `mount` / `reads-host` / `state` at a notch
with no mount namespace to honor them with, and its real census is Phase 7's work to state.

**The backend is not idle, so that is not why this blocks nothing.** `macos-user` — which
[`declaration-parity.md` §8](declaration-parity.md#8-the-guest-notch-is-not-a-backend) calls *the
guest notch by another name* — has started the WHOLE host-service set since 2026-09-17, through
the same spawn boundary a container launch uses: `run.Run`'s native arm calls
`startLoopholesDisclosed`, and `macosuser.EndpointGrantCommands` ACL-grants each published
endpoint across the uid split. So the first loophole on that backend is not a prospect — loopholes
run there today.

What blocks nothing is the FUNNEL, and it remains unexercised for `KindGuest`: `render.KindGuest`
still has no constructor (`Jail`, `Host`, and `Preview` are the only constructors in
`internal/render/target.go`). Named setups replaced the top-level `confinement` key and `--at`
flag on 2026-11-03 ([`named-setups.md`](../reference/named-setups.md#removed-spellings)): `yolo apply --setup
seatbelt-self` returns `render.NotchUnbuilt("apply")` on Linux (pointing at the launch on macOS),
and `macos-user` setups (`seatbelt-self`, `seatbelt-yolo-account`) map to `setup.KindGuest` /
`render.KindGuest` while reasoning from `render.GuestProfileMacOS()` rather than from
`Target.Fields()`. `Target.Fields()` now has two production callers — `ReconcileRenderedSurfaces`
and `ReconcileHostPackResults` in `internal/entrypoint/surfacereconcile.go` (added for `US-D4`) —
and both query only `Honors(packdecl.KindConfig)`, which is `true` on both `JailFields()` and
`HostFields()`. Meanwhile, the sibling guest-notch questions in
[`environment-manager-user-stories.md`](environment-manager-user-stories.md) settled as
`US-D1`–`US-D10` and `Q9` and advanced to `stage: BUILT` on 2026-12-02.

**Settled ([LP-D3](#LP-D3)):** keep `KindGuest` borrowing `HostFields()` (fail-closed) until the
Linux `guest` notch (Phase 7.2, `bwrap` + Landlock) lands with a real `render.Guest` constructor
and a consumer that distinguishes `KindGuest` from `KindHost`; split a dedicated `GuestFields()`
census then, and not before.

## Open questions

None. Every filed question is settled in the [Decision Ledger](#decision-ledger)
([OQ-LP5](#OQ-LP5)/[LP-D2](#LP-D2) and [OQ-LP7](#OQ-LP7)/[LP-D3](#LP-D3) are designer decisions
from 2026-12-07 that the owner may overturn).

## Decision Ledger

| ID | Decision | Date | Settled in | Built |
| :--- | :--- | :--- | :--- | :--- |
| <a id="LP-D1"></a>LP-D1 | *Implementation decision, taken under the maintainer's 2026-10-04 delegation ("make them and build it … adjust later"); reversible.* It extends [NC-D16](../plans/notch-convergence.md#NC-D16)'s **served at this notch** to a **bound loophole** (a term this ledger coins): a loophole that runs no `jail_daemon` but declares `host_bind_mounts` or `host_devices`. One is served at a notch when that notch's container command line carries its binds, decided by the predicate the bind loop already asks (`loopholes.Set.JailBoundNames`, over `admitsJailSideEffects`: active, the origin gate, the runtime's own skip). So it is never served at the host, which starts no jail, nor on macos-user, whose sandbox binds nothing. There is no new manifest field: a pack `env` contribution names the loophole with the existing `served_by`, which packdecl does not check against declared daemons. `packs/audio` declares it, so `PULSE_SERVER` and `PIPEWIRE_REMOTE` reach only a container jail that binds the loophole. Every other launch withholds them and names them, saying what they point at and why it has none (`packload.CredentialScope.UnservedEnvLines`), and `yolo check` predicts the same served set. That why is the notch's own, never a reason the launch gives for a daemon or a doorway: `yolo host --` gives a doorway's reason to every pointer a profile or platform gates, so a gated pointer at a bound loophole would otherwise tell the user that switching the loophole on opens a doorway, which no switch does for a bind. [OQ-LP5](#OQ-LP5) stayed open at the time and `jail_env` stayed refused (subsequently settled by [LP-D2](#LP-D2)). Known leftovers: a launch with the loophole on still sets a socket's variable on a host missing that socket (`PULSE_SERVER` with no pulse socket, `PIPEWIRE_REMOTE` with no `pipewire-0`), since that bind is skipped with a warning and the pointer is not; an attach composes from the current `loopholes` switch while the running jail's binds are the ones it started with; the macos-user launch still discloses the loophole's mounts, which that backend does not make; and a launch's pack-environment banner still lists both variables as set beside the line naming them withheld, as it does for every `served_by` pointer a launch withholds | 2026-10-04 | [Background](#jail_env-and-the-pack-shipped-subset) | ✅ `TestAudioPackPointersAreDeliveredOnlyWhereTheLoopholeBinds`, `TestABoundLoopholesPointerReachesOnlyTheJailThatBindsIt`, `TestMacosUserHandsTheSandboxNoAudioPointer`, `TestHostEnvWithholdsTheAudioPointers`, `TestCheckPredictsABoundLoopholeServedWhereItsBindsGo`, `TestOnlyABoundLoopholesWithheldPointerIsWordedAsBound`, `TestABoundPointersNotchClauseOutranksTheLaunchsReason`, `TestTheHostWordsAGatedBoundPointerAsTheHostsOwn` |
| <a id="LP-D2"></a><a id="OQ-LP5"></a>**LP-D2 ([OQ-LP5](#OQ-LP5))** | *Designer decision (2026-12-07, reversible by the owner).* **Keep `jail_env` refused for pack-shipped loopholes.** `[[env]]` with `served_by = "<loophole>"` (covering both `jail_daemon` loopholes and bound loopholes under [LP-D1](#LP-D1)) satisfies every shipped pack (`packs/audio/pack.toml`, `packs/aws-auth/pack.toml`, `packs/codex/pack.toml`, `packs/git/pack.toml`) without adding a fourth bespoke cross-kind collision pass to `packload.Collisions`. Revisit only if a future pack ships a loophole with neither a `jail_daemon` nor host binds/devices that cannot tolerate unconditional `[[env]]`; adding the cross-kind pass then is purely additive. Rejected alternative: allowing `jail_env` on pack-shipped loopholes now by adding a cross-kind collision pass in `packload.Collisions` (speculative complexity with zero shipped consumers). | 2026-12-07 | [Background](#jail_env-and-the-pack-shipped-subset) | shipped (no code change; update `packJailEnvProblems`'s doc comment when this stub retires) |
| <a id="LP-D3"></a><a id="OQ-LP7"></a>**LP-D3 ([OQ-LP7](#OQ-LP7))** | *Designer decision (2026-12-07, reversible by the owner).* **Keep `KindGuest` borrowing `HostFields()` (fail-closed) until the Linux `guest` notch (Phase 7.2, `bwrap` + Landlock) lands; split a dedicated `GuestFields()` census then, and not before.** `render.KindGuest` has no constructor (`internal/render/target.go`), `macos-user` reasons from `render.GuestProfileMacOS()` rather than `Target.Fields()`, and `Target.Fields()`'s only production callers (`ReconcileRenderedSurfaces` and `ReconcileHostPackResults`, `internal/entrypoint/surfacereconcile.go`) query only `Honors(packdecl.KindConfig)` (true on both `JailFields()` and `HostFields()`). Keeping `KindGuest` in the fail-closed `HostFields()` default prevents accidental over-permission (`mount`, `reads-host`, `state`) without inventing a third field set ahead of its consumer. Rejected alternative: introducing `GuestFields()` now with no `render.Guest` constructor or `KindGuest` consumer (dead vocabulary that drifts before Phase 7.2 specifies what Linux `guest` honors). | 2026-12-07 | [Background](#guest-and-hostfields) | shipped (no code change; split `GuestFields()` when Phase 7.2 lands) |
