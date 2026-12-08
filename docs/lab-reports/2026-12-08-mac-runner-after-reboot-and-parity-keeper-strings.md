---
title: "Mac at e8c275383: the self-hosted runner is healthy after the 2026-12-08 reboot; Apple Container parity has failed at every commit since 023708f2d reworded the keeper's lines, which three integration tests still match"
date: 2026-12-08
tags: [lab-report, macos, ci, apple-container, self-hosted-runner, keeper]
summary: "The macos-user nightly (hosted) has also been red since 2026-11-28, with 22 failures, at least one of them wording drift and one the guest merge count. After the owner's Mac rebooted, the runner service, the Apple Container services (in gui/501), the yolo-ac-builder, the dispatch agent and store-gc are all back and working; the runner picked up and ran jobs. The Podman machine did not restart, but no self-hosted CI job needs it. Apple Container parity's red is not the reboot. It last passed at 24ddd79ea (2026-12-05 11:22 UTC) and has failed since 4fbc1b080, the first run after 023708f2d ('rewrite launch and check messages in the plain-language style'). That commit replaced the keeper's 'keeper: … will hold', 'keeper: the last session of %s left; ending the jail' and 'keeper: joined …' lines. integration/applecontainerkeeper_test.go matches the old wording in 4 claims across TestAppleContainerKeeperFirstSessionQuitsAlone and TestAppleContainerKeeperMainClientDeath, and macosuserspawnlock_test.go:259 matches another."
---

# Mac at `e8c275383`: the runner after the reboot, and the parity keeper strings

**Checked 2026-12-08 on the owner's Mac** (macOS 26.5, darwin/arm64), at main `e8c275383`,
about 1h15m after the Mac rebooted (it came up near 16:20 EST, 21:20 UTC). Nothing in yolo
was changed, and nothing on the Mac was started or stopped.

## Observed

### 1. The self-hosted runner is healthy after the reboot

| Piece | State |
| :--- | :--- |
| `actions.runner.mschulkind-oss-yolo-jail.matt` (gui/501) | running, pid 2197, `runs = 1`, never exited; `Runner.Listener` up. A `Runner.Worker` from `bin.2.338.2` (an auto-updated runner) was busy on the parity run at `e8c275383` |
| Apple Container services | in **gui/501**, as they should be: `apiserver`, `machine-apiserver`, `container-core-images`, `container-network-vmnet.default`. `container system status` reads `running` |
| `local.container-system-start` | ran once at login, exit 0; its log ends `Verifying machine API server is running...` at 16:21 EST |
| `yolo-ac-builder` | running since 21:27 UTC, `192.168.64.2`, 8 CPUs, 12 GB |
| `com.yolo-jail.mac-runner-dispatch` | 15 runs (every 300 s, plus at load), last exit 0, empty log |
| `com.yolo-jail.store-gc` | 2 runs, last exit 0 |
| Podman machine | **not running**: its last start was 6 days ago, and nothing starts it at login |

Since the reboot, jobs went through this runner: parity runs at 21:21, 21:36, 22:01 and 22:06
UTC each ran their tests to the end, and "Re-run jobs no runner took" passed. So the runner
is serving.

**On the stopped Podman machine:** of the self-hosted workflows, only `orbstack.yml` uses
`podman`, and it is `workflow_dispatch`-only, against OrbStack's connection.
`apple-container.yml` and `ac-volume-probe.yml` need Apple Container alone. The nightly's
podman job runs on the hosted `macos-26-intel`. So no scheduled self-hosted job needs the
machine. I did not start it.

`gh api …/actions/runners` returns 403 for this token, so the runner's GitHub-side status was
not read directly.

### 2. Apple Container parity: red since `023708f2d`, not since the reboot

From `gh run list -w apple-container.yml -L 300` (`parity-history.txt`):

| Run | Commit | Time (UTC) | Result |
| :--- | :--- | :--- | :--- |
| `47514134669` | `24ddd79ea` | 2026-12-05 11:22 | **success, the last one** |
| `47514560640` | `023708f2d` | 11:27 | cancelled |
| `47514992227` | `4fbc1b080` (docs only) | 11:32 | **failure, the first one** |
| … every run since, 30 of them | | through 2026-12-08 22:06 | failure, apart from 2 cancelled |

The only code commit in the window is `023708f2d`, *"fix(run): rewrite launch and check
messages in the plain-language style"* (170 files). The first failing run and the latest one
(`48172751746` at `14db34c0a`) fail the same way (`parity-*.log`):

- `--- FAIL: TestAppleContainerKeeperFirstSessionQuitsAlone`, which misses 2 of 15 claims:
  - "the fresh launch discloses its keeper and names its pid (JL-D21)";
  - "the last quit streams the keeper's teardown (JL-D11)".
- `--- FAIL: TestAppleContainerKeeperMainClientDeath`. Its killed-keeper part misses "the last
  session says it reaps the unkept jail (JL-D30)", and its main-client part misses "the last
  quit streams the keeper's teardown".
- `AC-PARITY #2 VERDICT: DOES NOT HOLD`. It is printed as a verdict, not a `FAIL`, and I did
  not trace it.

**The cause.** Each missed claim is a `strings.Contains` (or a regexp) on a keeper line that
`023708f2d` rewrote, for example:

| The test matches (`integration/applecontainerkeeper_test.go`) | The code now prints |
| :--- | :--- |
| `keeper: yolo internal daemon jail-keeper will hold` and `keeper: started, pid \d+` (:755–756) | no longer present in non-test code |
| `keeper: the last session of <cname> left; ending the jail` (:788, :932) | `The last session of %s quit. Ending the jail.` |
| `This jail's keeper is gone, and this was its last session` (:880) | no longer present in non-test code |

The other side of the same diff includes `keeper: pid %d holds %s until its last session
leaves` → `The background yolo process (pid %d) keeps %s running until its last session
quits.` `check-ci` never runs these tests, which are the integration suite's, so the rewrite
landed green locally.

**One more test with old strings.** `hd10KeeperRole` in `integration/macosuserspawnlock_test.go`
(lines 256–259) classifies a launch as `spawned` on `keeper: yolo internal daemon jail-keeper
will hold this workspace's …` and as `joined` on `keeper: joined yolo internal daemon
jail-keeper (pid `. Neither has a live use any more (`old-strings-still-live.txt`), so every
launch now classifies as `none`. The macos-user job runs it (`-run '^TestMacosUser'`).

### 3. The macos-user nightly has been red since 2026-11-28, partly for the same reason

`macos-user.yml` runs on GitHub's hosted `macos-latest`, not on this runner. It last passed on
2026-11-27 at `0abbfaec1` and has failed every night since, starting at `b546619a5`. The latest
run, `48006007221` at `1fbc1e48e`, fails 22 tests (`macos-user-48006007221.log`). I sampled four
and ran two of them here at `e8c275383` (`macos-user-local.txt`):

| Test | What it wants | What happens |
| :--- | :--- | :--- |
| `TestMacosUserAutopruneRemovesAnOrphan` (run here) | `boot autoprune: removing yolo-it-orphan` | the orphan is removed (`GONE`). The launch says `Note: yolo is removing yolo-it-orphan (3 B): …`, so this is **wording drift** |
| `TestMacosUserGuestSessionsReachTheUnifiedHome` (run here) | `Merged 1 files` | `Merged 2 files from 1 homes into this workspace's shared home.`: the guest's `jail-history/<hash>.jsonl` moves as well. This is the W-UH7 count my [2026-12-02 report](2026-12-02-mac-unified-home-witnesses.md) recorded, so it is **behavior**, not wording |
| `TestMacosUserOpensTheAWSDoorwayOutsideTheSandbox` (CI log) | a line saying it opened the AWS doorway | `the launch did not say it opened the AWS doorway`, probably wording, not checked |
| `TestMacosUserHostFloorBuildsAForkFixtureForTheMac` (CI log) | a capture manifest | `open …/captures/entries/c2e630b4507c7c0c/capture-manifest.json: no such file or directory`, not checked |

The window `0abbfaec1..b546619a5` holds 109 commits, several of which reword launch lines. It
was not bisected.

### 4. Also seen

CI (main) at `14db34c0a` fails `check-go` on `TestEveryGoFileIsAnalyzedBySomeLintPass`,
`TestEveryBackendBranchIsClassified` and `TestSelectedCallBrokerScopeUsesPrivateLaunchInputCarrier`.
Those are Linux jobs, recorded here only so they are not mistaken for runner trouble.

## Fixed and committed

Nothing. This report only.

## Open

1. **The parity keeper tests.** *Decision needed:* update the claims in
   `applecontainerkeeper_test.go`, and `hd10KeeperRole` in `macosuserspawnlock_test.go`, to the
   new wording.
   Better, match on something that does not move when prose is rewritten, such as a stable
   token or the event record. The two `FAIL`s should then clear. `AC-PARITY #2`'s verdict may
   be a separate matter.
2. **The macos-user nightly's 22 failures.** *Decision needed:* who triages them. At least one
   is wording drift and one is the guest merge count, and the other 20 are unread.
3. **The Podman machine after a reboot.** *Decision needed:* whether it should start at login,
   like `local.container-system-start` does for Apple Container. Today nothing scheduled needs
   it, so it is left stopped.

## Evidence

All of it is under `/Users/Shared/yolo/evidence/2026-12-08a/`:

| File | Contents |
| :--- | :--- |
| `parity-history.txt` | the last 300 `apple-container.yml` runs |
| `parity-47514992227.log`, `parity-48172751746.log` | the first and the latest failing parity runs' failed-job logs |
| `ci-48172034283.log` | CI (main)'s failed-job log at `14db34c0a` |
| `macos-user-48006007221.log`, `macos-user-local.txt` | the macos-user nightly's failed-job log, and two of its tests run here at `e8c275383` (`HEAD.txt`) |
| `old-strings.txt`, `old-strings-in-integration.txt`, `old-strings-still-live.txt` | the strings `023708f2d` removed, the integration tests that still contain them, and the count of their live uses |
