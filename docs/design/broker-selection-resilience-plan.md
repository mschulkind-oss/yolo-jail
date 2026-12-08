---
title: "Broker selection resilience: companion plan seed"
date: 2026-12-08
status: draft
stage: DESIGN
depends-on:
  - broker-selection-resilience.md#OQ-BSR1
next: "Wait for OQ-BSR1 ruling in broker-selection-resilience.md, then complete this seed into a tree-grounded build hand-off"
tags: [plan, broker, approvals, packs, reliability, v0.22]
summary: "Companion plan seed for broker selection resilience: records the code seams surfaced during design (retry outside brokerlock, local-clone fallback, yolo approve last-line cause + yolo history recording, and OQ-BSR1-gated unrelated-pack isolation) without pre-empting the planner or OQ-BSR1."
---

# Broker selection resilience: companion plan seed

**Status:** 2026-12-08 — seeded during design (at `d4170e8d1853a`); not a hand-off, and incomplete until [`broker-selection-resilience.md`](broker-selection-resilience.md) is accepted and [`OQ-BSR1`](broker-selection-resilience.md#OQ-BSR1) is ruled.

**Precedence:** [`broker-selection-resilience.md`](broker-selection-resilience.md) wins on behavior; the tree wins on cosmetic facts. Do not build directly from this seed — a planner completes it against the current tree once [`OQ-BSR1`](broker-selection-resilience.md#OQ-BSR1) is ruled.

## Seams surfaced during design

- **Broker authority readers (`internal/config/`):**
  - `BrokeredGrantKindsWithNotes` and `BrokeredGrantKindsForRepo` in `internal/config/readableallow.go:1284-1351` (calling `UserScopeConfigWithSources` and `readableBrokerSelection` in `internal/config/readablebrokerselection.go:41`).
  - `UserScopeSelectedPacksWithNotes` and `UserScopeSelectedPacksWithNotesScoped` in `internal/config/vanishedlocalpack.go:30-116` (calling `LoadPacks` and `selectedPackDeclarationsDetailedWithStore` in `internal/config/selectedpacks.go:122`).
  - `skippableMissingPack` in `internal/config/missingpack.go:49-79` — currently hard-refuses `entry.Local != ""` at line 53; `BSR-D2` relaxes only the `WorkingTreeFallback` + `missingArtifactKinds` case while preserving `namedLikeAShippedPack`, duplicate-name, and `skippedProfileProblem` guards.
  - Lock check: `brokerlock.Held()` (already imported in `internal/config/missingpackfetch.go`) gates `BSR-D1` retries so no sleep ever runs under a broker store lock.
- **Atomic write audit (`internal/config/`, `internal/packsrc/`):**
  - Check whether any production writer of user config, included fragments, or `packs.lock.json` still uses non-atomic `os.WriteFile` (`internal/configedit/` already uses atomic rename; check `internal/config/snapshot.go:709` and `internal/packsrc/` lockfile writers during planning).
- **Diagnostics in `yolo approve` and `yolo history` (`BSR-D3`):**
  - `internal/cli/approve.go:409-413` prints `s.ApprovalDiagnostic` on Line 1 and `"yolo approve: this request came from ..."` on Line 2; `internal/brokerhook/brokerhook.go:514-530` (`failureLine`, `FailureLineMax = 240`) keeps only the last non-empty line. Fold the compact cause into the final line before trailing advice.
  - `internal/cli/approvesources.go:34-130` builds `diagnostics` and sets `ApprovalStatus = "unknown"` + `ApprovalDiagnostic`.
  - `internal/gitbroker/policy.go:159-185` and `internal/ghbroker/workingset.go:75` evaluate standing authority; check how `gitbroker`/`ghbroker` emit `jailhistory` events (see `internal/brokerstore/record.go:38-55`) so `authorityErr` is recorded cleanly in `yolo history` without leaking secrets.
- **Gated on [`OQ-BSR1`](broker-selection-resilience.md#OQ-BSR1):**
  - Blocked on [`OQ-BSR1`](broker-selection-resilience.md#OQ-BSR1) — decides whether `skippableMissingPack` and `approvalStores()` stay fail-closed on unreadable *present* manifests in unrelated packs (Option A) or isolate shipped `git`/`github` brokers from them with a loud note (Option B).
  - Existing tests to check and update/extend when planning: `internal/config/missingpackauthority_test.go`, `internal/config/unrelatedpack_test.go`, `internal/cli/approvevanishedpack_test.go`, `internal/gitbroker/unrelatedpack_test.go`.

## Notes for the planner

- Check whether `docs/reference/git-broker.md#ID-14` needs an amendment paragraph when `BSR-D1`–`BSR-D3` (and the ruled [`OQ-BSR1`](broker-selection-resilience.md#OQ-BSR1) outcome) ship.
- Remember `AGENTS.md` testing rules: event-driven tests only (inject the retry sleep/clock seam rather than sleeping in tests), pin call sites (not only helpers), and check `.github/CODEOWNERS` for `TCB-Audit:` trailer requirements on commits touching broker/config TCB paths.
