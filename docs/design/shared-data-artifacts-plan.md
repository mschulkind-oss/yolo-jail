---
title: "Shared data artifacts: implementation plan seed"
date: 2026-12-11
status: draft
stage: DESIGN
next: "Wait on OQ-SDA1, OQ-SDA2, and OQ-SDA3 in shared-data-artifacts.md, then expand this seed against the live tree"
depends-on:
  - shared-data-artifacts.md#OQ-SDA1
  - shared-data-artifacts.md#OQ-SDA2
  - shared-data-artifacts.md#OQ-SDA3
tags: [plan-seed, storage, artifacts, catalogs, reflink, live-apply]
summary: "Design-stage seed parking the codebase touchpoints surfaced while drafting shared-data-artifacts.md; not a build hand-off until OQ-SDA1 through OQ-SDA3 are ruled."
vantage:
  status-chip: true
---

# Shared data artifacts: implementation plan seed

**Status:** 2026-12-11. Seeded during design; not a hand-off, and incomplete until [`shared-data-artifacts.md`](shared-data-artifacts.md) is accepted.

> **Precedence rule.** [`shared-data-artifacts.md`](shared-data-artifacts.md) wins on all behavior decisions. No design decision is made in this seed.

## Surfaced touchpoints (verify against HEAD when expanding)

These locations surfaced during design and should be re-checked by the planner once [OQ-SDA1](shared-data-artifacts.md#OQ-SDA1), [OQ-SDA2](shared-data-artifacts.md#OQ-SDA2), and [OQ-SDA3](shared-data-artifacts.md#OQ-SDA3) are ruled:

1. **Config schema and validation ([`SDA-D2`](shared-data-artifacts.md#SDA-D2), [`SDA-D5`](shared-data-artifacts.md#SDA-D5)):**
   - `internal/config/`: add `[[artifact_catalogs]]` and `[[artifacts]]` config parsing, digest/URL validation, and `changetiming.go` classification (`live` via artifact broker).
   - Check `internal/render/configkeys.go`, `internal/cli/config_ref.txt`, and `internal/cli/run/posturelock_test.go` for new config keys.
2. **Host artifact store, tiers, and GC ([`SDA-D5`](shared-data-artifacts.md#SDA-D5), [`SDA-D6`](shared-data-artifacts.md#SDA-D6), blocked on [OQ-SDA1](shared-data-artifacts.md#OQ-SDA1)):**
   - `internal/paths/`: coordinate artifact tier roots with [`good-citizen-storage-management.md`](./good-citizen-storage-management.md) storage tier resolution (`cache_root`, `fast`/`cold` roots).
   - `internal/prune/` and `internal/cli/stores/`: integrate pin-aware artifact cache reporting and LRU eviction.
   - New `internal/artifacts/` package: content-addressed store, singleflight staging, `sha256` verification, hardened archive extraction (`tar`/`gz`/`zst`/`zip`), and filesystem `reflink`/`clonefile` probe + clone helpers.
3. **Host artifact broker and in-jail CLI ([`SDA-D3`](shared-data-artifacts.md#SDA-D3), [`SDA-D4`](shared-data-artifacts.md#SDA-D4), [`SDA-D9`](shared-data-artifacts.md#SDA-D9)):**
   - Wire into the pre-wired loopback-TLS doorway from [`zero-restart-live-operation.md`](zero-restart-live-operation.md) so the artifact broker starts on demand without restarting running jails.
   - `internal/cli/run/mounts.go` and `internal/macosuser/`: pre-mount `/var/lib/yolo-artifacts/ro` read-only (or grant read-only access under Seatbelt).
   - `internal/cli/`: add `yolo artifacts list|tiers|ensure|status` with `--json` support matching Goldfish conventions.
