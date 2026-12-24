---
title: "Mac runner: ac-volume-probe results for t3 (container 1.8.0)"
date: 2026-12-21
tags: [lab-report, macos, apple-container, vm-local-volumes, witnesses]
summary: "The ac-volume-probe artifact for item-research-apple-container-file-cost-t3, from run 50986068079 on container 1.8.0. A volume nested under a shared folder works, and the Mac can't see into it. One VM took 20 volumes. A volume can't attach to two running containers. VM-local volumes do small-file work 30 to 60 times as fast as the shared folder, and Postgres runs about 2.4 times as fast. git status in the container costs about 3.2 s against 0.17 s on the Mac."
---

# Mac runner: `ac-volume-probe` results (t3)

**Run on 2026-12-22 on the owner's Mac**, the self-hosted arm64 runner: Apple M1 Max, macOS 26.5 (25F71), Apple Container **1.8.0** (Homebrew). The run was `ac-volume-probe.yml` [run 50986068079](https://github.com/mschulkind-oss/yolo-jail/actions/runs/50986068079), at main `d1e07f3b7`.

[Task t3](../research/apple-container-file-cost-plan.md#task-t3-record-the-mac-runners-ac-volume-probe-results-in-5-and-hand-off-to-vm-local-volumes) records this artifact in [§5](../research/apple-container-file-cost.md#5-a-planned-probe-on-the-mac-runner). The artifact's TSV files are checked in beside this report, in [`2026-12-21-mac-ac-volume-probe/`](2026-12-21-mac-ac-volume-probe/). This report fulfills c1, the prerequisite. c2 and c3 (folding the results into §5 and handing off to VM-local volumes) belong to the docs seat.

## Getting it to run

The first report (2026-12-21) recorded the blocker: the runner had container 1.1.0 and the probe needs 1.5.0 or later. The owner approved upgrading to 1.8.0. Four fixes then landed on main before a run completed:

1. `container system status` falsely reports "not running" from Aqua (desktop) sessions on 1.8.0, and the runner is in one. Fixed in `ba33a21a6` (YOLO-JAIL-142-ac-180-status-gate-aqua): when that check fails, fall back to `container image ls`.
2. Apple Container containers on this Mac have **no outbound network**, because host `net.inet.ip.forwarding` is 0 and stays 0 by owner ruling. This was already true on 1.1.0. The image build's `apt-get` couldn't reach a mirror. Fixed in `8c592af13`: fall back to `podman build`, then `container image load`.
3. That fallback used Podman's default connection, which is stopped while forms uses `yolo-workloads` (one applehv VM at a time). Fixed in `b9cfe3f43`: build through a running machine's connection.
4. Step 6 reused one container name across variants, and 1.8.0 removes `--rm` containers asynchronously. Fixed in `d1e07f3b7`: unique names.

Every probe step passed. The job is still red, though, because the runner's after-job hook (`~/actions-runner/yolo-post-job-cleanup.sh`, from [`mac-actions-runner.md`](../reference/mac-actions-runner.md)) exits 1 after probe jobs. Its log stops after the header line. This is open below.

## Observed

### Volume behavior (`answers.tsv`)

| Question | Answer |
|---|---|
| A volume nested under a shared folder (`/workspace/.venv` on a volume, `/workspace` on virtiofs) | **Works**, in both mount orders (`nest_rc` and `nest_rev_rc` are 0). Inside the container, `/workspace` is `virtiofs` and `/workspace/.venv` is `ext4` on `/dev/vdc`. |
| Does the Mac see files written to the nested volume? | **No.** The Mac does see files written to the shared folder beside it. |
| How many volumes one VM takes | 20 attached. The next one failed with `VZErrorDomain Code=1 "The virtual machine failed to start."` |
| One volume in two running containers | **Refused.** The second container fails with `VZErrorDomain Code=2 "The storage device attachment is invalid."` |
| `git status` on 8,857 files | Mac 0.17 s (warm 0.17 s); container right after the Mac 3.25 s, and again 3.15 s; Mac after the container 0.92 s |

### File speed (`fsjs.tsv`)

| Operation | Nested volume | Shared folder | Shared ÷ volume |
|---|---|---|---|
| create 20k 4 KiB files | 164 ms | 9,284 ms | 57× |
| stat 20k | 29 ms | 1,851 ms | 64× |
| stat 20k missing | 344 ms | 1,580 ms | 4.6× |
| open+read 20k | 100 ms | 6,126 ms | 61× |
| unlink 20k | 46 ms | 4,175 ms | 91× |
| 1 GiB sequential write + fsync | 945 MB/s | 939 MB/s | 1× |
| 1 GiB sequential read | 2,032 MB/s | 1,312 MB/s | 1.5× |
| fdatasync, 2,000 × 8 KiB | 2,354/s | 4,916/s | 0.5× (the shared folder is faster here) |

### Python, Django and Postgres workload (`wl-*.tsv`)

The variants: **share** puts everything on the shared folder. **vol** puts everything on a volume. **mixed** keeps the shared folder and moves only the virtualenv and Postgres data to volumes. Where a step repeats, the times are the first run, then the later runs.

| Step | share | vol | mixed |
|---|---|---|---|
| `venv` create | 3.17 s | 1.63 s | 1.71 s |
| `pip install` | 7.25 s | 2.03 s | 2.02 s |
| `rg` over the venv | 1.38 s | 0.03, then 0.02 s | 0.02 s |
| Django setup | 0.28–0.32 s | 0.14–0.16 s | 0.14–0.15 s |
| `manage.py check` | 0.34–0.35 s | 0.14–0.16 s | 0.16–0.17 s |
| pytest, 2,000 tests | 2.25, then 1.2 s | 1.57, then 0.83–0.90 s | 2.01, then 0.95–0.97 s |
| Postgres `initdb` | 1.98 s | 0.40 s | 0.44 s |
| `pgbench -i -s 20` | 9.77 s | 1.61 s | 1.79 s |
| pgbench read-write TPS | 4,277 | 10,478 | 10,500 |
| pgbench read-only TPS | 68,106 | 103,575 | 94,450 |

The **mixed** layout, with only the virtualenv and Postgres on volumes, gets nearly all of the all-volume speedup while the source tree stays shared with the Mac.

## Open

1. **The runner's after-job hook exited 1 after probe jobs** (runs 50930504417, 50979722750 and 50986068079). Resolved 2026-12-22. The job log shows the runner invokes the hook as `/opt/homebrew/bin/bash --noprofile --norc -e -o pipefail`, which overrides the script's intent to always exit 0. Its in-use image query, `container list --all | awk … | grep '^yolo-jail:' | cut …`, makes `grep` exit 1 when no `yolo-jail` container exists, as on probe jobs. Under `-e` and `pipefail` that aborts the hook right after its header line, so no cleanup ran on those jobs. Reproduced on the Mac with the same flags (exit 1). The fix adds `set +e +o pipefail` before `set -u` in `~/actions-runner/yolo-post-job-cleanup.sh`; the same pipeline then survives with an empty in-use list. With cleanup running after every job, its dev-bundle step then deleted a bundle an agent was using between `just dev` calls, because it spared only bundles a running process names. The hook then kept any bundle touched within the last day, but CI builds many bundles a day, so that kept all 40 (12 GiB) and defeated the keep-3 cap. Since 2026-12-24 it keeps bundles touched within the last two hours instead.
2. **c2 and c3** (docs seat): fold these numbers into [§5](../research/apple-container-file-cost.md#5-a-planned-probe-on-the-mac-runner), and decide whether the mixed layout is the VM-local-volume design to hand off. Constraints the design has to respect: a volume can't be shared by two running containers, and one VM tops out near 20 volumes.
