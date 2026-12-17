---
title: "JIT pack resolution — implementation plan seed"
date: 2026-12-10
status: draft
stage: DESIGN
next: "Wait on OQ-JPR1 in jit-pack-resolution.md, then expand this seed against the live tree"
depends-on:
  - jit-pack-resolution.md#OQ-JPR1
tags: [plan-seed, packs, packsrc, brokers, jit]
summary: "Design-stage seed parking the codebase touchpoints surfaced while auditing yolo pack install requirements for jit-pack-resolution.md; not a build hand-off until OQ-JPR1 is ruled."
vantage:
  status-chip: true
---

# JIT pack resolution — implementation plan seed

**Status:** 2026-12-10 — seeded during design; not a hand-off, and incomplete until [`jit-pack-resolution.md`](jit-pack-resolution.md) is accepted.

> **Precedence rule.** [`jit-pack-resolution.md`](jit-pack-resolution.md) wins on all behavior and trust-boundary decisions. No design decision is made in this seed.

## Surfaced touchpoints (verify against HEAD when expanding)

These locations surfaced during the design audit and should be re-checked by the planner once [OQ-JPR1](jit-pack-resolution.md#OQ-JPR1) is ruled:

1. **Pack store, local-clone commit resolution, and locking (`internal/packsrc/`, `internal/config/`):**
   - `internal/packsrc/store.go` — `Resolve`, `ResolveExisting`, `Materialize`, `existingFromStore` (`ErrNotCheckedOut` at line 1348), `resolveCommit` (lines 844, 854), `neverFetched` (lines 1364, 1367).
   - `internal/packsrc/workingtree.go` — `ResolveWorkingTree` (line 79: returns `(nil, "")` when `rec.Ref != ref`, without consulting `entry.Local` for the committed tree).
   - `internal/packsrc/refresh.go` — `Store.lockMirror` (line 1103), `WithLock`, `originLine` (line 251).
   - `internal/packsrc/lockeddefault.go` — `Store.ResolvePackDefault` (lines 17–45).
   - `internal/packsrc/lock.go` (line 113), `internal/packsrc/skillslock.go` (lines 41, 51), `internal/packsrc/skillpayload.go` (lines 122, 339–344, 803–829, 997), `internal/packload/forkpin.go` (lines 60, 65, 173).
   - `internal/config/packresolve.go` (lines 233–278) — add local-clone committed-tree fallback tier before bare mirror / remote fetch (`JPR-D2`).
   - `internal/config/editvalidation_sources.go` (lines 356–405) — `selectedFetchedPackRoot` currently bypasses `entry.Local` and calls `store.ResolveExisting` directly.
2. **Hot-path host brokers and `yolo approve` (`internal/config/`, `internal/gitbroker/`, `internal/ghbroker/`, `internal/brokercore/`, `internal/callbroker/`, `internal/cli/`):**
   - `internal/config/missingpack.go` (line 53) — remove blanket `entry.Local != ""` exclusion in `skippableMissingPack`; update `missingPackNote` (line 42) and `skippedProfileProblem` (line 119).
   - `internal/config/missingpackfetch.go` — `EnableMissingPackFetch`, `fetchMissingPackNow`, `!brokerlock.Held()` guard, `missingFetchMu` singleflight, and line 121/142 wording.
   - `internal/config/vanishedlocalpack.go` (`UserScopeSelectedPacksWithNotes`, `UserScopeSelectedPacksWithNotesScoped`) and `internal/config/readablebrokerselection.go` (`readableBrokerSelection`, line 92).
   - `internal/config/userselectiongap.go` (line 28).
   - Verify composition with [`git-broker.md`](../reference/git-broker.md#broker-selection-resilience-bsr) (`BSR-D1`–`BSR-D5`, [`OQ-BSR1`](../reference/git-broker.md#OQ-BSR1)) once its tasks land.
   - Broker call sites to pin with regression tests: `internal/gitbroker/policy.go:159`, `internal/ghbroker/workingset.go:75`, `internal/brokercore/timed.go:16`, `internal/callbroker/authority.go:112`, `internal/callbroker/context.go:205`, `internal/callbroker/snapshot_reader.go:94`, `internal/cli/approvesources.go:34`, `internal/cli/approve.go:408`.
3. **Non-launch host CLI verbs (`internal/cli/`, `internal/cli/run/`, `internal/cli/check/`):**
   - `internal/cli/run/liveapply.go:142` (`yolo config apply`) — ensure JIT pack resolution runs before `loadAndValidateConfig()` on the host.
   - `internal/cli/checkdeps.go` (`checkDeps`, `resolveConfiguredPackWithSpec`, `formatUnresolved` at line 399), `internal/cli/capturehost.go` (lines 637, 713), `internal/cli/packbuild.go:206`, `internal/cli/configpromote.go:739`, `internal/cli/activeprovider.go:62,90`, `internal/cli/allow.go:71`, `internal/cli/configwhy.go:121`, `internal/cli/packstatuskey.go:33`, `internal/cli/pack.go:1663`, `internal/cli/preparationscheduler.go:576,755`.
   - Blocked on [OQ-JPR1](jit-pack-resolution.md#OQ-JPR1) — `internal/cli/check/configcheck.go` (lines 75, 185–205) and `internal/cli/check/packs.go` (lines 282, 578–632) for genuinely uncached remote commits.
4. **Third-party loophole binary JIT fetch (`JPR-D5`, overturning `BP-D5`):**
   - `internal/cli/packbinaries.go:44` (`fetchPackBinaries`) — extract/reuse for host launch (`yolo`, `yolo host`), `yolo apply`, and `yolo host apply`.
   - `internal/cli/check/sections_loopholes.go:157` — update inert-binary diagnostic wording.
   - Update `docs/reference/pack-binaries.md` (`BP-D5`) and `docs/reference/loophole-system.md` (lines 452, 465, 1128).
5. **Advice strings and documentation sweep (`JPR-D6`):**
   - Production strings in `internal/cli/hostapplyremedy.go:171`, `internal/cli/check/nextsteps.go:288`, `internal/cli/pack.go:2195-2279`, `internal/cli/run/packrefresh.go:169`.
   - Docs and userguide updates across `docs/reference/pack-system.md`, `docs/reference/pack-binaries.md`, `docs/reference/loophole-system.md`, `docs/reference/config/validation.md`, `docs/reference/host-apply-staleness.md`, `userguide/guides/packs-and-skills.md`, `userguide/guides/writing-loopholes.md`, `userguide/guides/migrating-to-packs.md`, and `userguide/reference/cli-reference.md`.
