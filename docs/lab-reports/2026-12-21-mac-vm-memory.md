---
title: "Mac at ff86372d6: no VM on this Mac attaches a balloon, so bit 5 can't be read here; m2 can't run yet"
date: 2026-12-21
tags: [lab-report, macos, virtualization, apple-container, podman, memory, witnesses]
summary: "Ran item-research-macos-vm-runtime-comparison-m1 and m2 on the owner's Mac for FORMS-MAC-5. m1 c1: neither Apple Container's VM nor Podman's applehv VM attaches a virtio-balloon device, so VIRTIO_BALLOON_F_REPORTING can't be read on this Mac. A public report on macOS 27.2.1 says the VZ balloon still offers bits 0 and 2 only. m1 c2: lima #4220's newest comment (2026-12-02, macOS 27.2.1) contradicts the 26.5 finding the §4.3 draft quotes: a driven traditional balloon did return memory, judged by system free memory and the compressor rather than per-process footprint. m1 c3 and all of m2 can't run yet; each needs the owner."
---

# Mac at `ff86372d6`: VM memory witnesses (m1, m2)

**Checked 2026-12-21 on the owner's Mac.** Apple M1 Max, 32 GiB, macOS 26.5 (25F71), darwin/arm64.

| Item | Version |
|---|---|
| yolo-jail main | `ff86372d6` (installed `yolo` 0.22.0+307) |
| Apple Container | container CLI 1.1.0, guest kernel 6.18.15 |
| Podman | 6.1.4, machine `yolo-workloads` (applehv, Fedora kernel 7.2.7-200.fc44.aarch64) |
| krunkit, Lima | not installed |

The witness steps are the plan's tasks
[m1](../research/macos-vm-runtime-comparison-plan.md#task-m1-verify-vz-pre-filing-facts-on-macos-and-file-the-feedback-assistant-request)
and
[m2](../research/macos-vm-runtime-comparison-plan.md#task-m2-diagnose-why-libkrun-1190-free-page-reporting-returned-no-memory-on-macos).
Evidence is in [`2026-12-21-mac-vm-memory/`](2026-12-21-mac-vm-memory/).

## Observed

| Criterion | Result |
|---|---|
| m1 c1: VZ still omits `VIRTIO_BALLOON_F_REPORTING` (bit 5) | **Can't be read on this Mac.** No VM here attaches a balloon device, so there is no balloon feature word. A public report says bit 5 is still absent on macOS 27.2.1 (SOURCED, below). |
| m1 c2: lima #4220's traditional-balloon finding still stands | **Contradicted by newer public data** (SOURCED). Not re-measured here: Lima isn't installed. |
| m1 c3: memsess.sh output, sysdiagnose, FB filing | **Can't run yet**: needs the owner (below). Nothing was filed. |
| m2 c1–c3: krunkit debug log and the Lima krunkit fallback | **Can't run yet**: needs the owner (below). |

### m1 c1: virtio devices on this Mac's VZ guests

In an Apple Container guest (`container run --rm yolo-jail:latest`), the virtio devices are ids 1 (net), 3 (console), 2 and 2 (block), 26 (virtiofs), 19 (vsock) and 4 (rng). There's no device 5, the balloon. The guest kernel does load the `virtio_balloon` driver. This matches [§4.1](../research/macos-vm-runtime-comparison.md#41-why-virtualizationframework-keeps-the-pages)'s "Apple Container attaches no balloon". See [`apple-container-virtio-features.txt`](2026-12-21-mac-vm-memory/apple-container-virtio-features.txt).

The running `yolo-workloads` Podman machine is the other VZ VM on this Mac (applehv; I read it with `podman machine ssh`, read-only). It shows devices 1, 3, 2, 26, 19 and 4 and also has no balloon. `page_reporting_order` there is `-1`. See [`applehv-virtio-features.txt`](2026-12-21-mac-vm-memory/applehv-virtio-features.txt).

So on this Mac, only a VZ VM that attaches `VZVirtioTraditionalMemoryBalloonDevice` could show the bit: Lima `vz` or UTM's Apple backend, neither of them installed. The newest comment on
[lima-vm/lima #4220](https://github.com/lima-vm/lima/issues/4220) (2026-12-02, Apple M5 Max, macOS 27.2.1, Lima 2.0.3 `vmType: vz`) reports that the VZ balloon "negotiates feature bits 0 (`MUST_TELL_HOST`) and 2 (`DEFLATE_ON_OOM`) only; no bit 5 (`REPORTING`) on macOS 27.2.1 either". That is SOURCED, from one person's run.

### m1 c2: lima #4220's traditional-balloon finding

The [§4.3](../research/macos-vm-runtime-comparison.md#43-draft-feedback-assistant-request) draft quotes the 26.5.2 report: lowering the target from 8 to 1 GiB didn't reduce the host footprint. The same issue's newest comment (2026-12-02) reports the opposite on macOS 27.2.1, using a patched `limactl` 2.0.3 that calls `SetTargetVirtualMachineMemorySize`:
- With a 16 GiB VM inflated to a 2048 MiB target, Mac free memory went from 41% to 57% and the compressor from 23.6 to 15.2 GiB.
- With incompressible data, free went from 38% to 58% and the compressor from 22.7 to 13.6 GiB.
- `footprint` stayed at 16 GB throughout. The commenter's reading: the returned pages become zero pages that cost the host nothing, so footprint is the wrong metric. That's the same trap [§4](../research/macos-vm-runtime-comparison.md#4-memory-does-a-vm-give-a-freed-2-gib-back) already names for krunkit.

The commenter repeated the effect in three runs on one machine. It's SOURCED, and I didn't measure it here: this Mac is on 26.5 and has no Lima. Lima's balloon controller, [#4828](https://github.com/lima-vm/lima/pull/4828), is still open and unmerged (checked 2026-12-21).

**What this means for the draft:** its "What we tried" paragraph rests on the 26.5.2 footprint reading, which this newer report says misreads the result. Before filing, the draft should stop claiming the traditional balloon returns nothing. Two ways to ask instead:
- For free page reporting so no host policy loop is needed, citing bits 0 and 2 only on 27.2.1.
- For documentation of the driven balloon's host-side effect.

Redrafting is the owner's call, which is why I've only described it here.

### m1 c3: attachments and filing — what's needed from the owner

- **`sysdiagnose` needs `sudo`.** That's the owner's to run.
- **Filing is owner-only** (the plan's own constraint). I filed nothing.
- **`memsess.sh container` wasn't re-run.** Its results are attachments for the filing, and the script builds a `localhost/vmbench:1` image from a postgres base image. Run it when the owner is ready to file, so the TSV and the sysdiagnose come from the same session.

### m2: libkrun free page reporting — what's needed from the owner

The criteria need `krunkit` 1.3.2 with libkrun 1.19.0 and a `bench-krun` Podman machine ([Appendix B](../research/macos-vm-runtime-comparison.md#appendix-b-setting-up-the-libkrun-machine)), with Lima's krunkit driver as the fallback. None of this is installed on this Mac now: `krunkit` and `limactl` aren't on PATH, and Podman has no `bench-krun` machine. Three further blockers:
- **Podman runs one VM at a time.** `yolo-workloads` was running, and starting another machine fails with "only one VM can be active at a time", as YOLO-JAIL-140-podman-workloads-one-vm-limit records. The run needs a window with no jail using podman-workloads.
- **`pressure.py` needs an idle Mac.** The load average was 5.5–6.4 during this session.
- **Disk:** the owner is reclaiming space, and a new machine and image cost several GiB.

The decision it needs: whether the owner OKs installing krunkit (and Lima for the fallback) and a quiet window to run it.

## Evidence

- [`apple-container-virtio-features.txt`](2026-12-21-mac-vm-memory/apple-container-virtio-features.txt): `uname -r`, then each `/sys/bus/virtio/devices/*` device id and feature word, the driver list and `/proc/meminfo` head, inside `container run --rm yolo-jail:latest`.
- [`applehv-virtio-features.txt`](2026-12-21-mac-vm-memory/applehv-virtio-features.txt): the same, read with `podman machine ssh yolo-workloads`.
- lima #4220 comment history: `gh api repos/lima-vm/lima/issues/4220/comments`, read 2026-12-21. Five comments; the newest is 2026-12-02.
