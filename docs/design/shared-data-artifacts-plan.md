---
title: "Implementation plan: Shared data artifacts, catalogs, and copy-on-write exposure"
date: 2026-12-15
status: accepted
stage: DECIDED
planning-actions: none
next: "Close remaining Slice 1 fail-closed deltas (t1: ExposeArtifact pre-copy ledger validation and tar.zst config/extractor alignment), finish Slice 2 tier-root/live-timing/private-approval wiring (t2), and wire automatic sharedartifacts.Broker lifecycle, tier mounts, and macOS Seatbelt reads into yolo run (t3)"
depends-on:
  - shared-data-artifacts.md
tags: [plan, storage, artifacts, catalogs, reflink, live-apply]
summary: "Three-slice build hand-off implementing the settled shared data artifacts design (OQ-SDA1 through OQ-SDA3, SDA-D1 through SDA-D9): Slice 1 core store/extraction/classification/cow (landed, with fail-closed attribution and tar.zst alignment closure in t1), Slice 2 config/tier-roots/approval wiring (t2), and Slice 3 broker daemon/mounts/CLI/stores/prune wiring (t3)."
vantage:
  status-chip: true
---

# Implementation plan: Shared data artifacts, catalogs, and copy-on-write exposure

**Written against:** `8afab5ca8`, 2026-12-18 (originally written against `94b69651e`, 2026-12-15). **Design:** [`shared-data-artifacts.md`](shared-data-artifacts.md) (all three owner rulings [`OQ-SDA1`](shared-data-artifacts.md#OQ-SDA1)–[`OQ-SDA3`](shared-data-artifacts.md#OQ-SDA3) settled 2026-12-15; [`SDA-D1`](shared-data-artifacts.md#SDA-D1)–[`SDA-D9`](shared-data-artifacts.md#SDA-D9)).

**Implementation status (2026-12-18, verified at `8afab5ca8`):**

- **Already landed on trunk:**
  - Slice 1 core: `internal/paths/paths.go` (`SharedArtifactsLeaf`, `JailSharedArtifactsDir`, `SharedArtifactsDir`, `SharedArtifactsDirUnder`, `SharedArtifactsDirEnv`, `SharedArtifactsEndpointEnv`) and `internal/sharedartifacts/` (`store.go` atomic staging/singleflight/per-digest `flock`/50 GiB pin-aware `EvictLRU`, `extract.go` hardened `raw`/`tar`/`tar.gz`/`tgz`/`zip` extraction with 50,000-entry/100x/64 GiB caps, `classify.go` public/private rules and duplicate-digest checks, `tiers.go` `ProbeTierCapabilities`/`*CowRefusalError`/`ConsumerLedger`, and `clone_{linux,darwin,other}.go`).
  - Slice 2 base config: `internal/config/artifacts.go` (`LoadArtifactCatalogs`, `LoadArtifacts`, host-path refusal, duplicate-digest checks) and `internal/cli/config_ref.txt` entries.
  - Slice 3 partial surface: `internal/sharedartifacts/broker.go` (`Broker`, `StartLoopbackTLSBroker`), `internal/cli/artifacts.go` (`yolo artifacts tiers|list|status|ensure [--json]`), `internal/cli/run/sharedartifacts.go` + `internal/cli/run/assemble.go` (default-tier RO Podman mount planning), `internal/cli/stores/inventory.go`, `internal/prune/sharedartifacts.go`, `internal/macosuser/runplan.go` (`SharedArtifactReads` Seatbelt plumbing), and `integration/sharedartifacts_test.go`.
- **Remaining unbuilt work (scoped into `t1`–`t3` below):**
  - `t1` (Slice 1 closure): fail-closed pre-copy `ConsumerLedger` validation in `ExposeArtifact` (`tiers.go`), and fail-closed `tar.zst` alignment across `extract.go`, `internal/config/artifacts.go`, `internal/cli/config_ref.txt`, and unit tests.
  - `t2` (Slice 2 closure): user-scope `[storage]` `fast`/`cold` artifact tier-root config loading, `internal/changetiming/changetiming.go` `AppliedNow` classification for `artifact_catalogs`/`artifacts`, and real `yolo request`/`yolo allow` private artifact approval wiring.
  - `t3` (Slice 3 closure): `yolo internal daemon` + `yolo run` automatic `sharedartifacts.Broker` startup, `FastRoot`/`ColdRoot`/`EndpointFile` population in `planSharedArtifacts` and `loadArtifactsCLIOptions`, automatic jail pin/unpin lifecycle on launch/exit, `macosuser.SharedArtifactReads` runtime population, and live-host/macOS verification.

> **Precedence rule.** [`shared-data-artifacts.md`](shared-data-artifacts.md) wins on all behavior decisions. No design decision is made in this plan.

## Map

| Path | Slice | Change |
| :--- | :--- | :--- |
| `internal/paths/paths.go`, `internal/paths/paths_test.go` | Slice 1 | Add `SharedArtifactsLeaf`, `JailSharedArtifactsDir` (`/var/lib/yolo-artifacts/ro`), `SharedArtifactsDir()`, and `SharedArtifactsDirUnder(home)` beside `GlobalCache()` (never inside `GlobalCache()`, which is mounted `:rw`). |
| `internal/sharedartifacts/classify.go`, `classify_test.go` | Slice 1 | Public HTTP(S) zero-approval vs. private `yolo request` / `yolo allow` classification ([`OQ-SDA2`](shared-data-artifacts.md#OQ-SDA2), `SDA-D2`), SHA-256 digest validation, and duplicate/conflicting catalog entry checks (`SDA-D8`). |
| `internal/sharedartifacts/extract.go`, `extract_test.go`, `internal/config/artifacts.go`, `artifacts_test.go`, `internal/cli/config_ref.txt` | Slice 1 | Hardened built-in extraction (`raw`, `tar`, `tar.gz`/`tgz`, `zip`) rejecting `..`, absolute paths, symlink/hardlink escapes, device/FIFO nodes, setuid/setgid bits, and enforcing entry/expansion/uncompressed caps (`SDA-D1`, `SDA-D8`); fail-closed `tar.zst` rejection aligned across config validation, `config_ref.txt`, and `ExtractArchive`. |
| `internal/sharedartifacts/clone_linux.go`, `clone_darwin.go`, `clone_other.go` | Slice 1 | Platform `FICLONE` (`reflink`) and APFS `clonefile(2)` primitives plus `statfs` filesystem probes. |
| `internal/sharedartifacts/tiers.go`, `tiers_test.go`, `tiers_linux_test.go` | Slice 1 | `default` / `fast` / `cold` tier resolution ([`OQ-SDA1`](shared-data-artifacts.md#OQ-SDA1), `SDA-D5`), per-tier `ro`/`cow` capability probing (`SDA-D4`), fail-closed `cow` refusal naming cloning-capable tiers and exact upfront byte cost, and `AllowFullCopy` opt-in with pre-copy `ConsumerLedger` validation and `consumers.json` attribution ([`OQ-SDA3`](shared-data-artifacts.md#OQ-SDA3)). |
| `internal/sharedartifacts/store.go`, `store_test.go` | Slice 1 | Content-addressed store (`<tier-root>/sha256/<digest>/`), singleflight + per-digest `flock` (`SDA-D6`), atomic staging + SHA-256 verification (`SDA-D8`), running-jail pins, and pin-aware 50 GiB LRU eviction ([`OQ-SDA1`](shared-data-artifacts.md#OQ-SDA1)). |
| `internal/config/`, `internal/changetiming/changetiming.go`, `internal/render/configkeys.go`, `internal/cli/request.go`, `internal/cli/allow.go`, `internal/cli/config_ref.txt` | Slice 2 | User/workspace `[[artifact_catalogs]]` and `[[artifacts]]` config tables (landed), user-scope `[storage]` artifact tier roots (`fast`/`cold`), `changetiming.AppliedNow` classification, and `yolo request` / `yolo allow` private artifact approval wiring ([`OQ-SDA2`](shared-data-artifacts.md#OQ-SDA2), `SDA-D5`). |
| `internal/cli/run/sharedartifacts.go`, `internal/cli/run/assemble.go`, `internal/macosuser/runplan.go` | Slice 3 | Pre-mount `/var/lib/yolo-artifacts/ro` (plus configured `fast`/`cold` roots) read-only into container jails, populate `macosuser` `SharedArtifactReads` Seatbelt grants, publish `YOLO_SHARED_ARTIFACTS_ENDPOINT`, and release running-jail pins on exit ([`OQ-SDA1`](shared-data-artifacts.md#OQ-SDA1), `SDA-D3`). |
| `internal/internaldaemon/internaldaemon.go`, `internal/cli/internal.go`, `internal/cli/artifacts.go`, `internal/prune/sharedartifacts.go`, `internal/cli/stores/inventory.go` | Slice 3 | Wire `sharedartifacts.Broker` as a host daemon subcommand (`tiers`, `list`, `ensure`, `status`, `unpin`), feed resolved `FastRoot`/`ColdRoot` into `yolo artifacts`, and keep cached bytes, active pins, and consumer full-copy attribution surfaced in `yolo stores` and `yolo prune` (`SDA-D3`, `SDA-D9`). |

## Reuse and traps

- **Existing clone patterns:** `internal/capture/clone_linux.go` (`FICLONE`) and `internal/capture/clone_darwin.go` (`unix.Clonefile`).
- **Trap — `GlobalCache()` is read-write in jails:** Never place the host-owned artifact store under `paths.GlobalCache()`; jails mount `GlobalCache()` read-write at `~/.cache`, whereas shared artifacts must stay host-writable only and mounted `:ro` at `/var/lib/yolo-artifacts/ro`.
- **Trap — darwin-only compilation on Linux:** Verify `GOOS=darwin GOARCH=arm64 go build ./cmd/... ./internal/...` whenever touching platform-split clone/statfs code.
- **Trap — TMPDIR leak gate:** Run every `go test` under the Go leak gate that `just test-fast` uses: `umask 022 && go run -mod=vendor ./tools/devgate packages run --leak-gate go test -mod=vendor -short -trimpath -timeout=3h -- <./pkg ...>`. Packages after `--` must match `go run -mod=vendor ./tools/devgate packages` output exactly (for example `./internal/cli`).

## Tasks

### Task t1: Core host artifact store, hardened extraction, trust classification, and fail-closed `cow` (Slice 1)

> **Already landed on trunk (`8afab5ca8`) — do not rewrite from scratch:** `internal/paths/paths.go` (`SharedArtifacts*`), `internal/sharedartifacts/store.go` (atomic staging/singleflight/per-digest `flock`, pin-aware 50 GiB `EvictLRU`), `internal/sharedartifacts/classify.go` (`ClassifyArtifact`, `ClassifyCatalog`, `ValidateCatalogEntries`), `internal/sharedartifacts/extract.go` (hardened `raw`/`tar`/`tar.gz`/`tgz`/`zip` extraction with 50,000-entry/100x/64 GiB caps), `internal/sharedartifacts/tiers.go` (`ProbeTierCapabilities`, `*CowRefusalError`, `ConsumerLedger`), and `internal/sharedartifacts/clone_{linux,darwin,other}.go`. This task closes the two remaining Slice 1 fail-closed gaps below and verifies the complete Slice 1 surface.

- **Seat:** build
- **After:** none
- **Waits on questions:** none
- **Scope:** `internal/sharedartifacts/tiers.go`, `internal/sharedartifacts/tiers_test.go`, `internal/sharedartifacts/extract.go`, `internal/sharedartifacts/extract_test.go`, `internal/config/artifacts.go`, `internal/config/artifacts_test.go`, `internal/cli/config_ref.txt`
- **Verify:** `umask 022 && go run -mod=vendor ./tools/devgate packages run --leak-gate go test -mod=vendor -short -trimpath -timeout=3h -- ./internal/sharedartifacts ./internal/paths ./internal/config ./internal/cli` and `GOOS=darwin GOARCH=arm64 go build ./cmd/... ./internal/...` (authorized verification seat runs and attaches the full four-package suite; see `c3` for read-only review seats whose shim blocks `git clone`)
- **Criteria:**
  - **c1:** In `internal/sharedartifacts/tiers.go`, when `ExposeArtifact` runs in `ModeCOW` with unsupported block cloning and `AllowFullCopy: true`, resolve and validate the `ConsumerLedger` **before** calling `copyTree`, in this order (the designer's decision, 2026-12-19, which the owner may overturn):
    1. Use `req.Ledger` when it is non-nil and its `Root` is non-empty.
    2. Otherwise use a ledger rooted at `req.Tiers.DefaultRoot` when that is non-empty, carrying over `req.Ledger.Now` when `req.Ledger` is non-nil. A non-nil ledger with an empty `Root` falls back to `DefaultRoot`; it is not refused.
    3. Otherwise fail closed, copying no bytes, with an error that says no consumer ledger root was available for `consumers.json` attribution. No config key sets `DefaultRoot`: production callers in `internal/cli/artifacts.go` fill it from `paths.SharedArtifactsDir()`, which is empty only when the home directory resolves to `/`. So the error names no config key. Its next step is: run with a real home directory so the shared artifacts store resolves.

    Clean up `req.TargetPath` if `RecordFullCopy` returns an error ([`OQ-SDA3`](shared-data-artifacts.md#OQ-SDA3), `SDA-D4`). Pin three cases in `internal/sharedartifacts/tiers_test.go`: a non-nil ledger with empty `Root` plus a configured `DefaultRoot` copies and records in `consumers.json` under `DefaultRoot`; neither root refuses with no bytes at `req.TargetPath`; a `RecordFullCopy` failure removes `req.TargetPath`.
  - **c2:** Align fail-closed `tar.zst` handling across config validation, `yolo config-ref`, and extraction (`SDA-D1`, `SDA-D8`): remove `"tar.zst"` from `validArtifactFormats` in `internal/config/artifacts.go`, update its format error text and `internal/cli/config_ref.txt` to list only the supported v1 formats (`raw`, `tar`, `tar.gz`, `tgz`, `zip`) while explaining that `tar.zst` is unsupported in v1, and update `ExtractArchive` (`internal/sharedartifacts/extract.go`) so `FormatTarZst` returns an actionable refusal naming those supported v1 formats. Pin both `ExtractArchive(..., FormatTarZst, ...)` (`internal/sharedartifacts/extract_test.go`) and config validation rejection of `format = "tar.zst"` (`internal/config/artifacts_test.go`) with unit tests.
  - **c3:** Verify the already-landed Slice 1 core (`store.go`, `extract.go`, `classify.go`, `tiers.go`, `clone_*.go`, `internal/paths`) together with `c1`–`c2` passes the full four-package leak-gated short suite (`umask 022 && go run -mod=vendor ./tools/devgate packages run --leak-gate go test -mod=vendor -short -trimpath -timeout=3h -- ./internal/sharedartifacts ./internal/paths ./internal/config ./internal/cli`) and `GOOS=darwin GOARCH=arm64 go build ./cmd/... ./internal/...`. An authorized verification seat (build or test-run seat where `git clone` for local `file://` fixtures is permitted) must run that full four-package leak-gated suite on the exact candidate tree and attach its passing result. A read-only review seat whose shim blocks `git clone` for unrelated local `file://` fixtures in `./internal/cli` verifies the attached full-suite result for the exact candidate tree and runs locally `umask 022 && go run -mod=vendor ./tools/devgate packages run --leak-gate go test -mod=vendor -short -trimpath -timeout=3h -- ./internal/sharedartifacts ./internal/paths ./internal/config`, `umask 022 && go run -mod=vendor ./tools/devgate packages run --leak-gate go test -mod=vendor -short -trimpath -timeout=3h -run 'Test(Artifacts|ConfigRef)' -- ./internal/cli`, and `GOOS=darwin GOARCH=arm64 go build ./cmd/... ./internal/...`.

### Task t2: Config schema, tier roots, and private artifact approval integration (Slice 2)

> **Already landed on trunk (`8afab5ca8`):** `[[artifact_catalogs]]` and `[[artifacts]]` parsing, workspace host-path rejection, and duplicate/conflicting digest checks in `internal/config/artifacts.go`. Remaining work below covers `[storage]` tier roots, `changetiming.AppliedNow`, and real `yolo request`/`yolo allow` wiring.

- **Seat:** build
- **After:** t1
- **Waits on questions:** none
- **Scope:** `internal/config/`, `internal/changetiming/changetiming.go`, `internal/render/configkeys.go`, `internal/cli/request.go`, `internal/cli/allow.go`, `internal/cli/config_ref.txt`, `internal/cli/run/posturelock_test.go`
- **Verify:** `umask 022 && go run -mod=vendor ./tools/devgate packages run --leak-gate go test -mod=vendor -short -trimpath -timeout=3h -- ./internal/config ./internal/changetiming ./internal/render ./internal/cli ./internal/cli/run`
- **Criteria:**
  - **c1:** Parse and validate user-scope `[storage]` `fast`/`cold` artifact tier roots (`SDA-D5`) into `sharedartifacts.TierConfig`, keeping workspace-specified host paths and conflicting duplicate digests rejected (`SDA-D8`).
  - **c2:** Classify `artifact_catalogs` and `artifacts` in `internal/changetiming/changetiming.go` as `AppliedNow` via the host artifact broker (`SDA-D3`), updating any affected timing/render tests.
  - **c3:** Wire private artifacts through `yolo request` (`internal/cli/request.go`) and `yolo allow` (`internal/cli/allow.go`) so host-approved private artifacts flow into `Approved` checks instead of only refusing with a message ([`OQ-SDA2`](shared-data-artifacts.md#OQ-SDA2), `SDA-D2`).

### Task t3: Host artifact broker, jail mounts, `yolo artifacts` CLI, and `yolo stores`/`yolo prune` integration (Slice 3)

> **Already landed on trunk (`8afab5ca8`):** `internal/sharedartifacts/broker.go` (`Broker`, `StartLoopbackTLSBroker`), `internal/cli/artifacts.go` (`yolo artifacts list|tiers|ensure|status [--json]`), default-tier RO Podman mount planning (`internal/cli/run/sharedartifacts.go`, `internal/cli/run/assemble.go`), `internal/macosuser/runplan.go` `SharedArtifactReads` Seatbelt plumbing, `internal/cli/stores/inventory.go`, `internal/prune/sharedartifacts.go`, and `integration/sharedartifacts_test.go`. Remaining work below wires the live daemon, configured tier roots, macOS runtime reads, and automatic pin/unpin lifecycle.

- **Seat:** build
- **After:** t2
- **Waits on questions:** none
- **Scope:** `internal/internaldaemon/internaldaemon.go`, `internal/cli/internal.go`, `internal/cli/artifacts.go`, `internal/cli/run/sharedartifacts.go`, `internal/cli/run/assemble.go`, `internal/macosuser/runplan.go`, `internal/prune/sharedartifacts.go`, `internal/cli/stores/inventory.go`
- **Verify:** `just check-ci`
- **Criteria:**
  - **c1:** Populate configured `FastRoot`, `ColdRoot`, and `EndpointFile` in `planSharedArtifacts` (`internal/cli/run/sharedartifacts.go`) and `loadArtifactsCLIOptions` (`internal/cli/artifacts.go`), populate `macosuser` `SharedArtifactReads` at runtime from the assembled plan, and automatically release running-jail pins on jail exit ([`OQ-SDA1`](shared-data-artifacts.md#OQ-SDA1), `SDA-D3`).
  - **c2:** Wire `sharedartifacts.Broker` (`tiers`, `list`, `ensure`, `status`, `unpin`) into `internal/internaldaemon/internaldaemon.go` and `internal/cli/internal.go`, start it automatically from `yolo run` when artifacts/catalogs are configured, and route in-jail `yolo artifacts` through `YOLO_SHARED_ARTIFACTS_ENDPOINT` (`SDA-D3`, `SDA-D9`).
  - **c3:** Verify cached bytes, active running-jail pins, configured `fast`/`cold` tier capabilities, and per-consumer full-copy attribution remain surfaced accurately in `yolo stores` and `yolo prune` (`SDA-D9`, [`OQ-SDA1`](shared-data-artifacts.md#OQ-SDA1), [`OQ-SDA3`](shared-data-artifacts.md#OQ-SDA3)).
