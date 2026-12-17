---
title: "Implementation plan: Shared data artifacts, catalogs, and copy-on-write exposure"
date: 2026-12-15
status: accepted
stage: DECIDED
planning-actions: none
next: "Run live-host container integration suite (`just test`), wire automatic `sharedartifacts.Broker` lifecycle into `yolo run`, and verify macOS `clonefile`/Seatbelt paths on a Mac"
depends-on:
  - shared-data-artifacts.md
tags: [plan, storage, artifacts, catalogs, reflink, live-apply]
summary: "Three-slice build hand-off implementing the settled shared data artifacts design (OQ-SDA1 through OQ-SDA3, SDA-D1 through SDA-D9): host content-addressed store with pin-aware 50 GiB LRU, hardened extraction, public/private classification, fail-closed cow with per-consumer attribution, config schema, loopback-TLS broker, and yolo artifacts CLI."
vantage:
  status-chip: true
---

# Implementation plan: Shared data artifacts, catalogs, and copy-on-write exposure

**Written against:** `94b69651e`, 2026-12-15. **Design:** [`shared-data-artifacts.md`](shared-data-artifacts.md) (all three owner rulings [`OQ-SDA1`](shared-data-artifacts.md#OQ-SDA1)–[`OQ-SDA3`](shared-data-artifacts.md#OQ-SDA3) settled 2026-12-15; [`SDA-D1`](shared-data-artifacts.md#SDA-D1)–[`SDA-D9`](shared-data-artifacts.md#SDA-D9)).

**Implementation status (2026-12-15):** Slices 1–3 (`t1`–`t3`) and the Slice 4 acceptance test (`integration/sharedartifacts_test.go`) are implemented and compile-checked under `go test -short ./integration` and `GOOS=darwin GOARCH=arm64 go build ./cmd/... ./internal/...`. Remaining live-host work: running the full container integration suite (`just test` on a rootless Podman host), wiring automatic `sharedartifacts.Broker` daemon startup/pin/unpin into `yolo run` (currently tested via `internal/sharedartifacts/broker_test.go` and `yolo artifacts`), and verifying macOS `clonefile`/Seatbelt paths on a Mac.

> **Precedence rule.** [`shared-data-artifacts.md`](shared-data-artifacts.md) wins on all behavior decisions. No design decision is made in this plan.

## Map

| Path | Slice | Change |
| :--- | :--- | :--- |
| `internal/paths/paths.go`, `internal/paths/paths_test.go` | Slice 1 | Add `SharedArtifactsLeaf`, `JailSharedArtifactsDir` (`/var/lib/yolo-artifacts/ro`), `SharedArtifactsDir()`, and `SharedArtifactsDirUnder(home)` beside `GlobalCache()` (never inside `GlobalCache()`, which is mounted `:rw`). |
| `internal/sharedartifacts/classify.go`, `classify_test.go` | Slice 1 | Public HTTP(S) zero-approval vs. private `yolo request` / `yolo allow` classification ([`OQ-SDA2`](shared-data-artifacts.md#OQ-SDA2), `SDA-D2`), SHA-256 digest validation, and duplicate/conflicting catalog entry checks (`SDA-D8`). |
| `internal/sharedartifacts/extract.go`, `extract_test.go` | Slice 1 | Hardened built-in extraction (`raw`, `tar`, `tar.gz`, `zip`) rejecting `..`, absolute paths, symlink/hardlink escapes, device/FIFO nodes, setuid/setgid bits, and enforcing entry/expansion/uncompressed caps (`SDA-D1`, `SDA-D8`). |
| `internal/sharedartifacts/clone_linux.go`, `clone_darwin.go`, `clone_other.go` | Slice 1 | Platform `FICLONE` (`reflink`) and APFS `clonefile(2)` primitives plus `statfs` filesystem probes. |
| `internal/sharedartifacts/tiers.go`, `tiers_test.go`, `tiers_linux_test.go` | Slice 1 | `default` / `fast` / `cold` tier resolution ([`OQ-SDA1`](shared-data-artifacts.md#OQ-SDA1), `SDA-D5`), per-tier `ro`/`cow` capability probing (`SDA-D4`), fail-closed `cow` refusal naming cloning-capable tiers and exact upfront byte cost, and `AllowFullCopy` opt-in with per-consumer attribution in `consumers.json` ([`OQ-SDA3`](shared-data-artifacts.md#OQ-SDA3)). |
| `internal/sharedartifacts/store.go`, `store_test.go` | Slice 1 | Content-addressed store (`<tier-root>/sha256/<digest>/`), singleflight + per-digest `flock` (`SDA-D6`), atomic staging + SHA-256 verification (`SDA-D8`), running-jail pins, and pin-aware 50 GiB LRU eviction ([`OQ-SDA1`](shared-data-artifacts.md#OQ-SDA1)). |
| `internal/config/`, `internal/render/configkeys.go`, `internal/cli/config_ref.txt` | Slice 2 | Add user/workspace `[[artifact_catalogs]]` and `[[artifacts]]` config tables, user-scope `[storage]` artifact tier roots (`fast`/`cold`), `changetiming.go` `live` classification, and `yolo request` / `yolo allow` private artifact approval wiring ([`OQ-SDA2`](shared-data-artifacts.md#OQ-SDA2), `SDA-D5`). |
| `internal/cli/run/mounts.go`, `internal/macosuser/` | Slice 3 | Pre-mount `/var/lib/yolo-artifacts/ro` read-only into container jails (and Seatbelt read-only grant under `macos-user`), and release running-jail pins on exit ([`OQ-SDA1`](shared-data-artifacts.md#OQ-SDA1), `SDA-D3`). |
| `internal/cli/`, `internal/prune/`, `internal/cli/stores/` | Slice 3 | Wire host artifact broker behind loopback-TLS doorway (`tiers`, `list`, `ensure`, `status`), add `yolo artifacts list|tiers|ensure|status [--json]`, and surface cached bytes, active pins, and consumer full-copy attribution in `yolo stores` and `yolo prune` (`SDA-D3`, `SDA-D9`). |

## Reuse and traps

- **Existing clone patterns:** `internal/capture/clone_linux.go` (`FICLONE`) and `internal/capture/clone_darwin.go` (`unix.Clonefile`).
- **Trap — `GlobalCache()` is read-write in jails:** Never place the host-owned artifact store under `paths.GlobalCache()`; jails mount `GlobalCache()` read-write at `~/.cache`, whereas shared artifacts must stay host-writable only and mounted `:ro` at `/var/lib/yolo-artifacts/ro`.
- **Trap — darwin-only compilation on Linux:** Verify `GOOS=darwin GOARCH=arm64 go build ./cmd/... ./internal/...` whenever touching platform-split clone/statfs code.
- **Trap — TMPDIR leak gate:** Run every `go test` under `umask 022 && python3 scripts/tmp-leak-gate.py`.

## Tasks

### Task t1: Core host artifact store, hardened extraction, trust classification, and fail-closed `cow` (Slice 1)

- **Seat:** build
- **After:** none
- **Waits on questions:** none
- **Scope:** `internal/paths/paths.go`, `internal/paths/paths_test.go`, `internal/sharedartifacts/*`
- **Verify:** `umask 022 && python3 scripts/tmp-leak-gate.py go test -short ./internal/sharedartifacts ./internal/paths` and `GOOS=darwin GOARCH=arm64 go build ./cmd/... ./internal/...`
- **Criteria:**
  - **c1:** Content-addressed store writes atomically via `<tier-root>/staging/<digest>.part` -> `sha256` verify -> hardened extract -> atomic rename to `<tier-root>/sha256/<digest>/`, with singleflight + per-digest `flock` deduplication (`SDA-D6`, `SDA-D8`).
  - **c2:** Pin-aware 50 GiB (`DefaultMaxBytes = 50 << 30`) LRU eviction prunes oldest unpinned artifacts first and never evicts artifacts pinned by a running jail ([`OQ-SDA1`](shared-data-artifacts.md#OQ-SDA1)).
  - **c3:** Hardened built-in extraction (`raw`, `tar`, `tar.gz`, `zip`) rejects `..`, absolute paths, symlink/hardlink escapes, device/FIFO nodes, and setuid/setgid bits, and enforces entry (50,000), expansion ratio (100x), and uncompressed (64 GiB) caps (`SDA-D1`, `SDA-D8`).
  - **c4:** `ClassifyArtifact` / `ClassifyCatalog` allow public HTTP(S) catalogs and digest-pinned public artifacts with zero host credentials without approval, while classifying authenticated/local/non-HTTP(S) sources as private ([`OQ-SDA2`](shared-data-artifacts.md#OQ-SDA2), `SDA-D2`).
  - **c5:** `ProbeTierCapabilities` reports truthful `ro`/`cow` and filesystem support; `ExposeArtifact` in `cow` mode fails closed with `*CowRefusalError` naming cloning-capable tiers and exact upfront byte cost when block cloning is unsupported, and records full-copy bytes against `ConsumerID` in `consumers.json` only when `AllowFullCopy` is explicitly set ([`OQ-SDA3`](shared-data-artifacts.md#OQ-SDA3), `SDA-D4`).

### Task t2: Config schema, tier roots, and private artifact approval integration (Slice 2)

- **Seat:** build
- **After:** t1
- **Waits on questions:** none
- **Scope:** `internal/config/`, `internal/render/configkeys.go`, `internal/cli/config_ref.txt`, `internal/cli/run/posturelock_test.go`
- **Verify:** `umask 022 && python3 scripts/tmp-leak-gate.py go test -short ./internal/config ./internal/render ./internal/cli/run`
- **Criteria:**
  - **c1:** Parse and validate `[[artifact_catalogs]]`, `[[artifacts]]`, and user-scope `[storage]` `fast`/`cold` artifact tier roots (`SDA-D5`), rejecting workspace-specified host paths and conflicting duplicate digests (`SDA-D8`).
  - **c2:** Classify `[[artifact_catalogs]]` and `[[artifacts]]` in `changetiming.go` as `live` via the host artifact broker (`SDA-D3`).
  - **c3:** Route private artifacts through `yolo request` / `yolo allow` ([`OQ-SDA2`](shared-data-artifacts.md#OQ-SDA2), `SDA-D2`).

### Task t3: Host artifact broker, jail mounts, `yolo artifacts` CLI, and `yolo stores`/`yolo prune` integration (Slice 3)

- **Seat:** build
- **After:** t2
- **Waits on questions:** none
- **Scope:** `internal/cli/`, `internal/cli/run/mounts.go`, `internal/macosuser/`, `internal/prune/`, `internal/cli/stores/`
- **Verify:** `just check-ci`
- **Criteria:**
  - **c1:** Pre-mount `/var/lib/yolo-artifacts/ro` read-only in container jails (and Seatbelt `:ro` grant under `macos-user`) and release running-jail pins on exit ([`OQ-SDA1`](shared-data-artifacts.md#OQ-SDA1), `SDA-D3`).
  - **c2:** Serve `tiers`, `list`, `ensure`, and `status` over the pre-wired loopback-TLS doorway and expose `yolo artifacts list|tiers|ensure|status [--json]` matching Goldfish conventions (`SDA-D3`, `SDA-D9`).
  - **c3:** Surface cached bytes, active running-jail pins, tier capabilities, and per-consumer full-copy attribution in `yolo stores` and `yolo prune` ([`OQ-SDA1`](shared-data-artifacts.md#OQ-SDA1), [`OQ-SDA3`](shared-data-artifacts.md#OQ-SDA3), `SDA-D9`).
