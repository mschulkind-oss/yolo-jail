---
title: "Plan: macOS VM runtime comparison — remaining §4.4 follow-ups"
date: 2026-12-08
status: accepted
stage: DECIDED
planning-actions: none
next: "Run Tasks m1 (pre-filing VZ verification and maintainer Feedback Assistant submission) and m2 (krunkit 1.3.2 debug-log / Lima krunkit diagnosis of libkrun free page reporting) on an Apple Silicon Mac, then record both outcomes in Task m3"
depends-on:
  - macos-vm-runtime-comparison.md
tags: [plan, research, macos, apple-container, podman, libkrun, virtiofs, memory]
summary: "Execution plan for the two remaining Mac-host follow-ups owed by [§4.4 of the runtime comparison](macos-vm-runtime-comparison.md#44-still-owed): pre-filing VZ checks plus maintainer submission of the [§4.3](macos-vm-runtime-comparison.md#43-draft-feedback-assistant-request) Feedback Assistant request, and a krunkit 1.3.2 debug-log (or Lima krunkit) run to determine why libkrun 1.19.0 free page reporting returned no memory on macOS. No yolo production code changes belong to this plan."
vantage:
  status-chip: true
---

# Plan: macOS VM runtime comparison — remaining follow-ups

**Status:** 2026-12-08 (refreshed 2026-12-16 against `4b5be5f5dc80b37d8dc3c4e83d2037ac7ebce57f`; originally `d4170e8d1853a797c598607c68adf503154836ab`).
**Research:** [`macos-vm-runtime-comparison.md`](macos-vm-runtime-comparison.md) (no open questions).
**Precedence:** [`macos-vm-runtime-comparison.md`](macos-vm-runtime-comparison.md) owns the findings
and scope; the current tree owns repository facts; this plan is execution advice.

## Scope and boundaries

This research document owns **no yolo production code changes**. Every product follow-up it
identified is tracked separately or explicitly ruled out:

| Follow-up | Status / owner |
| :--- | :--- |
| OrbStack as a Podman host | Ruled 2026-10-06 (`ORB-D1`–`ORB-D3`) in [`orbstack-as-a-podman-host.md`](orbstack-as-a-podman-host.md) and [`orbstack-as-a-podman-host-plan.md`](orbstack-as-a-podman-host-plan.md) |
| VM-local volumes on Apple Container and Podman Machine | Designed in [`vm-local-volumes.md`](../design/vm-local-volumes.md) and [`vm-local-volumes-plan.md`](../design/vm-local-volumes-plan.md) |
| Docker Desktop benchmark or backend | Ruled out by the maintainer (2026-10-03; commercial licence) |
| Mutagen synced shares | Ruled out by the maintainer (2026-10-04) |
| Forking Apple Container to attach `VZVirtioTraditionalMemoryBalloonDevice` ([§4.2](macos-vm-runtime-comparison.md#42-adding-a-balloon-to-apple-container-ourselves)) | Not planned unless host-side measurement disproves `lima-vm/lima#4220` |
| **Owed items ([§4.4](macos-vm-runtime-comparison.md#44-still-owed), this plan)** | 1) Pre-filing VZ checks + maintainer Feedback Assistant submission ([§4.3](macos-vm-runtime-comparison.md#43-draft-feedback-assistant-request), also [`roadmap.md` item 66](../plans/roadmap.md#waiting-on-a-mac-ci-a-rootless-host-or-an-outside-account)); 2) `krunkit` 1.3.2 debug-log / Lima `krunkit` diagnosis of libkrun free page reporting ([§4.4](macos-vm-runtime-comparison.md#44-still-owed)) |

## Existing artifacts — reuse, do not rebuild

| Artifact | Location | Role |
| :--- | :--- | :--- |
| Benchmark and memory scripts (`Containerfile`, `wl.sh`, `memsess.sh`, `pressure.py`) | [`macos-vm-runtime-comparison.md` Appendix A](macos-vm-runtime-comparison.md#appendix-a-the-scripts) | Exact workload and memory-reclaim harness to reuse when capturing Feedback Assistant attachments (`memsess.sh`) and diagnosing libkrun (`memsess.sh`, `pressure.py`). Note: `.github/workflows/ac-volume-probe.yml` already extracts `Containerfile` and `wl.sh` from Appendix A by heading; do not alter those heading names. |
| Unsigned `krunkit` 1.3.2 / `libkrun` 1.19.0 setup | [`macos-vm-runtime-comparison.md` Appendix B](macos-vm-runtime-comparison.md#appendix-b-setting-up-the-libkrun-machine) | Ad-hoc codesigning with `ent.plist` and `~/.config/bench-krun/containers.conf` override for Podman Machine `bench-krun`. |
| Draft Feedback Assistant request | [`macos-vm-runtime-comparison.md` §4.3](macos-vm-runtime-comparison.md#43-draft-feedback-assistant-request) | Complete title, area, type, summary, measured table, and pre-filing verification checklist; only the `Filed:` line awaits the FB number and date. |

## Map and fences

| Task | Seat | Primary paths | Fence |
| :--- | :--- | :--- | :--- |
| `m1` | `test-run` | None in repo (Apple Silicon Mac host + Apple Feedback Assistant) | Read-only in the repository. Verify the two [§4.3](macos-vm-runtime-comparison.md#43-draft-feedback-assistant-request) pre-filing claims on macOS, capture `memsess.sh` output and `sysdiagnose`, and hand off to the maintainer to file the Feedback Assistant request. Do not edit yolo Go/Nix/pack code. |
| `m2` | `test-run` | None in repo (Apple Silicon Mac host) | Read-only in the repository. Diagnose libkrun 1.19.0 free page reporting via `krunkit` 1.3.2 debug logging (falling back to Lima's `krunkit` driver). Do not test Docker Desktop; do not edit yolo Go/Nix/pack code. |
| `m3` | `docs` | `docs/research/macos-vm-runtime-comparison.md`, `docs/research/macos-vm-runtime-comparison-plan.md`, `docs/plans/roadmap.md` | Docs-only closure once `m1` and `m2` report results. Keep Appendix A script headings intact (used by `.github/workflows/ac-volume-probe.yml`). |

## Traps

- **Mac-host-only execution.** Neither `m1` nor `m2` can run on Linux or inside a Linux container; both require a real Apple Silicon Mac with macOS Virtualization.framework / Hypervisor.framework.
- **`footprint` is blind to libkrun guest memory.** As [§4](macos-vm-runtime-comparison.md#4-memory-does-a-vm-give-a-freed-2-gib-back) records, `footprint` reports ~305 MiB for a 3.6 GiB `krunkit` process; read `ps -o rss=` and `vmmap -summary` (physical footprint) alongside `vm_stat`'s compressor count.
- **`pressure.py` stresses the host Mac.** It pushes ~9 GiB into the macOS compressor and evicts most of the file cache. Run it only on an idle Mac nobody is actively using.
- **Feedback Assistant filing is owner-only.** An automated runner can gather the pre-filing checks, `memsess.sh` output, and `sysdiagnose`, but submitting the Feedback Assistant ticket requires the maintainer's Apple account.
- **Do not touch `Containerfile` / `wl.sh` headings in Appendix A.** `.github/workflows/ac-volume-probe.yml` extracts both scripts from [`macos-vm-runtime-comparison.md`](macos-vm-runtime-comparison.md#appendix-a-the-scripts) by exact heading match (`### \`Containerfile\`` and `### \`wl.sh\``).

## Tasks

### Task m1: Verify VZ pre-filing facts on macOS and file the Feedback Assistant request

- **After:** none
- **Seat:** test-run
- **Waits on questions:** none
- **Verify:** Capture guest `/sys/bus/virtio/devices/*/features`, the [Appendix A](macos-vm-runtime-comparison.md#appendix-a-the-scripts) memory session script output for `container`, a `sysdiagnose` archive, and the filed Feedback Assistant `FB` number and date on an Apple Silicon Mac host
- **Criteria:**
  - **c1:** Inside an Apple Container guest on the current macOS release, read `/sys/bus/virtio/devices/*/features` and record whether Virtualization.framework still omits `VIRTIO_BALLOON_F_REPORTING` (bit 5).
  - **c2:** Confirm whether the `lima-vm` issue `#4220` traditional-balloon finding (lowering `VZVirtioTraditionalMemoryBalloonDevice` target does not reduce host footprint) still stands on the current macOS release.
  - **c3:** Collect the [§4.3](macos-vm-runtime-comparison.md#43-draft-feedback-assistant-request) attachments (the [Appendix A](macos-vm-runtime-comparison.md#appendix-a-the-scripts) memory session script, its container TSV output, and a `sysdiagnose` taken while the VM holds the freed 2 GiB) and have the maintainer file the Feedback Assistant request drafted in [§4.3](macos-vm-runtime-comparison.md#43-draft-feedback-assistant-request), returning the `FB` number and filing date (or a documented decision not to file if Apple has already added free page reporting).

### Task m2: Diagnose why libkrun 1.19.0 free page reporting returned no memory on macOS

- **After:** none
- **Seat:** test-run
- **Waits on questions:** none
- **Verify:** Capture `krunkit` 1.3.2 debug-level logs during the [Appendix A](macos-vm-runtime-comparison.md#appendix-a-the-scripts) memory session script for `krun` (and, if inconclusive, Lima `krunkit` driver memory session, memory pressure script, `vmmap -summary`, and `vm_stat` output) on an idle Apple Silicon Mac host
- **Criteria:**
  - **c1:** Run `krunkit` 1.3.2 (with `libkrun` 1.19.0, per [Appendix B](macos-vm-runtime-comparison.md#appendix-b-setting-up-the-libkrun-machine)) at its debug log level during the 2 GiB allocate-and-free cycle using the [Appendix A](macos-vm-runtime-comparison.md#appendix-a-the-scripts) memory session script in `krun` mode and record whether guest free-page reports reach `libkrun`'s balloon device (`MADV_FREE` calls logged vs. absent).
  - **c2:** If debug logging does not settle why host memory was not reclaimed (for example, reports reach the device yet macOS still compresses the VM under host memory pressure), run the fallback arm with Lima's `krunkit` driver on the same Mac and record `ps -o rss=`, `vmmap -summary`, and `vm_stat` compressor counts before and after running the [Appendix A](macos-vm-runtime-comparison.md#appendix-a-the-scripts) memory pressure script to separate a Podman Machine / `bench-krun` configuration issue from a Hypervisor.framework + `MADV_FREE` behavior on this macOS release.
  - **c3:** Produce a clear, measured finding stating the root cause (or narrowing it to a specific upstream `libkrun`/`krunkit`/macOS layer) without testing Docker Desktop.

### Task m3: Record remaining follow-up outcomes in the research doc and close this plan

- **After:** m1, m2
- **Seat:** docs
- **Waits on questions:** none
- **Scope:** `docs/research/macos-vm-runtime-comparison.md`, `docs/research/macos-vm-runtime-comparison-plan.md`, `docs/plans/roadmap.md`
- **Verify:** `scripts/vantage-check.sh docs/research/macos-vm-runtime-comparison.md docs/research/macos-vm-runtime-comparison-plan.md docs/plans/roadmap.md && python3 scripts/check-answered-questions.py`
- **Criteria:**
  - **c1:** Update [§4.3 of `macos-vm-runtime-comparison.md`](macos-vm-runtime-comparison.md#43-draft-feedback-assistant-request) with the Feedback Assistant `FB` number, filing date, and current-macOS pre-filing check results from `m1` (keeping [Appendix A](macos-vm-runtime-comparison.md#appendix-a-the-scripts) script headings unchanged).
  - **c2:** Update [§4](macos-vm-runtime-comparison.md#4-memory-does-a-vm-give-a-freed-2-gib-back) and [§4.4](macos-vm-runtime-comparison.md#44-still-owed) of [`macos-vm-runtime-comparison.md`](macos-vm-runtime-comparison.md#which-macos-vm-runs-a-python-django-and-postgres-workload-best) with the measured `krunkit` debug-log / Lima `krunkit` finding from `m2`, clearing [§4.4](macos-vm-runtime-comparison.md#44-still-owed)'s owed list, and update the VZ memory request clause in [`roadmap.md` item 66](../plans/roadmap.md#waiting-on-a-mac-ci-a-rootless-host-or-an-outside-account) (leaving item 66's other bundled upstream reports intact).
  - **c3:** Advance [`macos-vm-runtime-comparison.md`](macos-vm-runtime-comparison.md#which-macos-vm-runs-a-python-django-and-postgres-workload-best) and this plan to `stage: BUILT` (updating frontmatter `next:` accordingly) and confirm `scripts/vantage-check.sh` and `python3 scripts/check-answered-questions.py` pass with zero errors.
