---
title: "Implementation plan: warm and attach launch speed"
status: accepted
stage: DECIDED
planning-actions: none
next: "s1–s4 are done; the measured attach missed < 500 ms, so the design's author decides what to do about the remaining spans and the Blockers"
depends-on:
  - warm-and-attach-launch-speed.md
tags: [performance, startup, attach, locks, plan]
summary: "What is left of the warm and attach speed design: repair the landed early attach gate, stop fresh launches taking the attach pack path, read recorded digests, then measure a real attach."
---

# Implementation plan: warm and attach launch speed

**Written against:** `cb2e6a4e474ad8c8ae06d73e51bd38c102ce42fa`, 2026-12-24

**Design:** [Warm and attach launch speed](warm-and-attach-launch-speed.md), as it stands at that commit. Item names below (`A1`, `P5`, …) are the design's.

**Precedence:** the design wins on behavior; the tree wins on cosmetic fact (a moved line, a renamed helper); this plan is advice and the first thing to be wrong. Stop and report without committing if a named symbol is gone, a predicted red does not reproduce, a change crosses a task's fence, or a gate fails outside the task's scope. Do not twist code to match this plan.

**In one paragraph:** nearly everything in the design has landed. What remains is a repair. The early attach gate (`A1`, commits `d8a38ad9b` and `554629744`) landed with a lock-order inversion and with answers that outlive the lock they were read under, and `A2`'s diff never reads the digests it was given. Four short tasks fix those, then measure an attach. They run in order, because they share files and each builds on the last.

## Words used here

- **Launch lock:** the per-jail lock file a launch holds while it decides and starts or joins a jail (`holdLaunchLock`).
- **Project lock:** the same kind of lock under the workspace's legacy jail name, shared by every setup of one workspace (`holdHomeLock`). The documented order is project lock first, then launch lock ([`SUP-D36`](../reference/named-setups.md#SUP-D36)).
- **Early gate:** coined here for `tryEarlyAttach`, the check near the top of `Run` that asks whether this workspace's jail is already running. A **hit** means it is; a **miss** means the launch carries on as before.
- **Sweep:** the orphaned-jail check (`reapOrphanedJailsSnapshot`), which lists containers and removes those with a dead owner.
- **Live record:** the `.live` file naming the pack tree a jail booted from. It stays behind after the jail stops.
- **Fast pack path:** `tryFastWarmAttachPacks`, which reuses the running jail's pack tree instead of refreshing and staging packs.

## Where each design item stands

| Item | State in this tree | Task |
| :--- | :--- | :--- |
| `W1`, `W3`, `W4`, `A3`, `A4`, `P1`–`P6` | Landed or already satisfied; commits in [design §6](warm-and-attach-launch-speed.md#6-implementation-status) | none |
| `A5` | Dropped by the design | none |
| `A1` | Landed after the design's table was written (`d8a38ad9b`, `554629744`), with the defects below | s1, s2 |
| `A2` | Fallthrough reasons and digest metadata landed (`b6884d01c`); the caller passes an empty booted root, so the recorded digests are not read | s3 |
| `W2` | Owned by [`concurrent-startup-dag.md`](concurrent-startup-dag.md) | none here |
| `W5` | Owned by [`container-boot-and-teardown-perf.md`](container-boot-and-teardown-perf.md) | none here |

`W2` and `W5` have their own work items. Building them from this plan would do the work twice. The design's labels for the parts of `W5` do not match the sibling's decision ids; use the sibling's.

## Evidence

The five tests in the tasks below were run on 2026-12-24. All five fail on the unmodified base for the reason stated, and all five pass with a throwaway prototype of s1–s3, which was then reverted.

| Defect | Shown by | Why it matters |
| :--- | :--- | :--- |
| The gate takes the launch lock, then `selectHome` takes the project lock | s1 test 1 | `--update` launches and `reholdLocksAfterPrompt` take them in the documented order, so two launches of one workspace can each hold the lock the other needs. The order is reproduced; an actual deadlock was not. |
| The sweep and the hit survive `releaseLaunchLock` | s1 test 2 | The early config approval and the config prompt release the lock, and the launch loop then reuses answers another launch may have made false. |
| A hit still runs the early config approval | s2 test 1 | It cost 598 ms in the trace below, for an approval the attach path asks again itself. |
| A fresh launch with a leftover live record takes the fast pack path | s2 test 2 | It does the attach pack work, then refreshes and stages anyway (`materializeFreshPacksAfterFastAttach`). |
| `tryFastWarmAttachPacks` passes `""` as the booted root | s3 test | Every booted pack is hashed again instead of read from its record, which is the work `A2` set out to remove. |

**Tests already red on the base**, before any change (selected runs of `./internal/cli/run`, not the whole suite):

| Test | Cause | Repaired in |
| :--- | :--- | :--- |
| `TestAttachHostGapSpans` | The gate's sweep has no `launch.reap_orphaned_jails` span | s1, test unmodified |
| `TestConcurrentLaunchWaitsBeforeStagingAndTakesWarmAttachFastPath` | The gate blocks on the launch lock without the `launch.wait_concurrent_launch` span | s1, test unmodified |
| `TestStagingFailureStopsBeforeAnyContainerWork` | The gate lists containers before staging | s1, assertion updated |
| `TestRunPhase1AndPreLockSpansWithoutDuplicates` | A hit skips `launch.probe.runtime` by design | s1, assertion updated |
| `TestRunningJailPackViewEmitsSubSpans` | `P5`'s identical-root shortcut: the fixture drops a pack but keeps the root | s1, one fixture line |

**Where attach time goes.** One recorded attach (trace `832d0d2aaaeadf8a8b5f302e7faa2941`, 2026-12-24, yolo commit `fcf0334c7ad2`, which predates `A1` and `c804d9704`) took 2,530 ms to `child.spawned`:

| Span | ms |
| :--- | ---: |
| `attach.fast_pack_path` | 650 |
| `launch.early_config_approval` | 598 |
| `launch.probe.config` | 326 |
| `launch.prepare_pack_pins` | 302 |
| `launch.probe.runtime` | 207 |
| `attach.check_contract` | 65 |
| `attach.live_apply` | 54 |
| `launch.channel` | 50 |

Removing the runtime probe and the early approval leaves about 1.7 s. **The design's `< 500 ms` is therefore not shown to be reachable by this plan.** No trace of an early-gate hit existed when this was written; s4 recorded the ones below.

### Measured attach after s1–s3

**Result: `< 500 ms` to `child.spawned` is not met.** The median of three attaches took **624 ms** (the others took 569 ms and 646 ms). The largest remaining spans are `attach.fast_pack_path` (212 ms), `launch.early_attach` (93 ms, of which the orphan sweep is 36 ms), `attach.check_contract` (45 ms), `launch.select_home` (39 ms), `process.pre_collector` (38 ms) and `launch.probe.ensure_storage` (38 ms).

| Fact | Value |
| :--- | :--- |
| Date | 2026-12-25 |
| Commit | `808a15efe23bb6390320179a9532095f4b51f92d`, from `just build-dev-bundle` |
| Median trace | `7fcdc6f41d06b93e847554ea48158680` |
| Other two traces | `8ee42db07ae70fd089e23baf9254afd1` (569 ms), `3d41418c93cd727c6807653182252ef6` (646 ms) |
| `podman info --format '{{.Host.Security.Rootless}}'` | `false` |
| Where | Podman inside a yolo jail. **These are nested times, not the host's.** |
| Load | 1-minute load average 57 on 30 CPUs, from other work on the machine |
| Packs | 13: eight shipped with yolo and five from git |

Total and offsets count from the start of the process, so they include `process.pre_collector`, the time before the recorder starts. In all three traces `launch.early_attach` ended with `early_attach=hit` and `attach.fast_pack_path` with `outcome=fast`, and neither `launch.early_config_approval` nor `launch.probe.runtime` ran. The table lists every span of 3 ms or more that started before `child.spawned` in the median trace, except the enclosing `invocation` and `attach.exec`, which run past it.

| Span | Start (ms) | Duration (ms) |
| :--- | ---: | ---: |
| `process.pre_collector` | 0 | 38 |
| `process.wire_pipeline` | 32 | 8 |
| `launch.probe.ensure_storage` | 41 | 38 |
| `launch.probe.config` | 80 | 20 |
| `launch.early_attach` | 103 | 93 |
| `launch.reap_orphaned_jails` (inside `launch.early_attach`) | 104 | 36 |
| `launch.source_skew` | 197 | 12 |
| `launch.select_home` | 209 | 39 |
| `attach.fast_pack_path` | 249 | 212 |
| `launch.prepare_pack_pins` | 461 | 6 |
| `launch.channel` | 467 | 27 |
| `launch.note_network` | 498 | 12 |
| `launch.jail_daemons` | 510 | 20 |
| `attach.check_contract` | 535 | 45 |
| `attach.live_apply` | 581 | 4 |
| `launch.refresh_jail_briefings` | 591 | 20 |
| `launch.refresh_jail_briefings.inputs` (inside `launch.refresh_jail_briefings`) | 592 | 15 |
| **`child.spawned`** | **624** | |

**What this does not show.**

- It is not a before-and-after comparison with the 2,530 ms trace above, which came from another place and another pack set.
- The pack set is smaller than the 29 this jail's config selects. With all 29, the nested jail refused to start or to be attached to: the wire bridge's port was already taken on the shared network, and the patched `pi` fork is built only on the host. The packs for agents and model providers, and the local-path packs, were therefore left out. A larger set may cost more in `attach.fast_pack_path`.
- An attach that misses the fast pack path is much slower. Three earlier hits, with one more pack that had no pin in the lock file, fell through to staging and took 1,374 to 1,539 ms (median trace `ad63e0871b40454c280a6d26b06a5730`, 1,452 ms). The recorded reason was `default-ref pack has no installed lock pin`.
- A host measurement is still open: attach three times with `perf_logging` on, then read `yolo trace show`.

## Map

| File | Change | Task |
| :--- | :--- | :--- |
| [`internal/cli/run/earlyattach.go`](../../internal/cli/run/earlyattach.go) | `tryEarlyAttach`: wait, project lock, launch lock, sweep inside its span | s1 |
| [`internal/cli/run/flock.go`](../../internal/cli/run/flock.go) | `releaseLaunchLock` also clears `earlyReap` and `earlyAttach` | s1 |
| [`internal/cli/run/earlyconfigapproval.go`](../../internal/cli/run/earlyconfigapproval.go) | `beginEarlyConfigApproval` returns at once on a hit | s2 |
| [`internal/cli/run/packtree.go`](../../internal/cli/run/packtree.go) | `tryFastWarmAttachPacks`: two new fallthroughs (s2); booted root passed to the diff (s3) | s2, s3 |
| `internal/cli/run/*_test.go` | Tests named in each task | s1–s3 |
| [`warm-and-attach-launch-speed.md`, implementation status](warm-and-attach-launch-speed.md#6-implementation-status) | Status rows for `A1` and `A2` | s4 |

## Reuse

Do not write new versions of these; all are in `internal/cli/run`.

| Need | Use |
| :--- | :--- |
| Wait for another launch, with its span and progress line | `waitForConcurrentLaunch(cname)` |
| Whether this setup shares the workspace home | `joinsUnifiedHome(o.Setup)` |
| A span plus a progress line | `o.withPhase(name, label, func() bool)` |
| Test a lock without waiting | `tryWorkspaceLock(name)` |
| An attach driven through `Run` in a test | `attachStagingFixture`, `attachThroughRun` |
| Reading the recorded trace in a test | `recordingOn`, `readLaunchTrace` |

## Traps

- **Constraint:** the project lock is released together with the launch lock, whichever was taken first (`workspaceLock.ride`). Do not add a second release.
- **Constraint:** the gate must keep holding its lock on a miss. The launch that follows reads the same container name and staging state.
- **Constraint:** an unknown runtime listing is never "not running". `earlyReap.known == false` must leave the fast pack path as it is today.
- **Constraint:** `earlyApproval` set means a person approved a change for a fresh jail. The fast pack path must not serve that launch the old jail's packs.
- **Advice:** `launch.reap_orphaned_jails` must appear once per launch. The loop already skips its own sweep when the gate handed one over; `TestAttachHostGapSpans` checks the count.

## Tasks

### Task s1: Give the early attach gate the documented lock order

- **After:** none
- **Seat:** build
- **Waits on questions:** none
- **Scope:** `internal/cli/run/earlyattach.go`, `internal/cli/run/flock.go`, `internal/cli/run/earlyattach_test.go`, `internal/cli/run/hostgapspans_test.go`, `internal/cli/run/packstagedispatch_test.go`, `internal/cli/run/packtree_test.go`
- **Verify:** `go test -short ./internal/cli/run -run 'EarlyAttach|EarlyAnswers|HostGap|Phase1|Concurrent|StagingFailure|RunningJailPackView|Lock'`
- **Criteria:**
  - **c1:** On a setup that shares the workspace home, every runtime listing the gate makes under the launch lock also runs under the project lock, taken first; `TestTheEarlyAttachGateTakesTheProjectLockFirst` proves it through `Run`.
  - **c2:** `releaseLaunchLock` clears both the gate's sweep and its attach answer, on a hit and on a miss.
  - **c3:** The gate's sweep is recorded once as `launch.reap_orphaned_jails`, and a launch that waits for another records `launch.wait_concurrent_launch`; `TestAttachHostGapSpans` and `TestConcurrentLaunchWaitsBeforeStagingAndTakesWarmAttachFastPath` pass unmodified.
  - **c4:** The other three base-red tests listed under Evidence pass, with only the assertion and fixture changes this task names.

**Tests first.** Add both to `earlyattach_test.go`. Expect the first to report `ran under the launch lock without the project lock`, and the second to report `a released launch lock kept answers read under it`.

```go
func TestTheEarlyAttachGateTakesTheProjectLockFirst(t *testing.T) {
	_, ws, _, _ := attachStagingFixture(t)
	cname := yoloruntime.JailName(ws, "podman-self")
	free := func(name string) bool {
		l, ok := tryWorkspaceLock(name)
		if ok {
			l.Close()
		}
		return ok
	}
	probes := 0
	attachThroughRun(t, ws, func(o *Options) {
		inner := o.Exec
		o.Exec = func(argv []string, dir string, env []string, d time.Duration) ExecResult {
			if slices.Contains(argv, "ps") && !free(cname) {
				probes++
				if free(yoloruntime.FromWorkspace(ws)) {
					t.Errorf("%s ran under the launch lock without the project lock", strings.Join(argv, " "))
				}
			}
			return inner(argv, dir, env, d)
		}
	})
	if probes == 0 {
		t.Fatal("no runtime listing ran under the launch lock, so this test says nothing")
	}
}

func TestReleasingTheLaunchLockDropsTheEarlyAnswers(t *testing.T) {
	for name, running := range map[string]string{"hit": "abc123\n", "miss": ""} {
		t.Run(name, func(t *testing.T) {
			o, _ := earlyAttachOptions(t, running)
			o.tryEarlyAttach()
			if o.earlyReap == nil {
				t.Fatal("the gate left no sweep to hand over")
			}
			o.releaseLaunchLock()
			if o.earlyReap != nil || o.earlyAttach != nil {
				t.Fatalf("a released launch lock kept answers read under it: reap=%v attach=%v", o.earlyReap, o.earlyAttach)
			}
		})
	}
}
```

**Change.** In `tryEarlyAttach`, where it now calls `holdLaunchLock`, do these in order: wait for a concurrent launch; take the project lock when the setup shares the workspace home; take the launch lock; run the sweep inside a `launch.reap_orphaned_jails` phase labelled `Checking for orphaned jails`. In `releaseLaunchLock`, clear `earlyReap` and `earlyAttach`. With them cleared, the launch loop asks the runtime again after any release, which is the wanted behavior.

**Existing tests to update.**

- `TestRunPhase1AndPreLockSpansWithoutDuplicates`: both subtests are early hits. Remove `launch.probe.runtime` from the wanted spans, add `launch.early_attach` at 1/1, and assert `launch.probe.runtime` is absent.
- `TestStagingFailureStopsBeforeAnyContainerWork`: allow the sweep's listing by its exact arguments, `ps -a --format "{{.Names}} {{.State}}"`, beside the legacy-name probe already allowed. Every other `ps`, and all `inspect`, `rm`, `exec` and `run`, stay forbidden. Update the comment that says staging is preceded by one question.
- `TestRunningJailPackViewEmitsSubSpans`: beside `drifted.packs = fresh.packs[:len(fresh.packs)-1]`, set `drifted.root = ""`. A different pack set has a different root; this one-line change was run on the base and passes.

**Fence.** No change to what counts as a hit, to `run.go`, or to `workspaceLock.ride`.

**Commit:** `fix(run): take the project lock first in the early attach gate`

### Task s2: Keep attach work and fresh work apart

- **After:** s1
- **Seat:** build
- **Waits on questions:** none
- **Scope:** `internal/cli/run/earlyconfigapproval.go`, `internal/cli/run/packtree.go`, `internal/cli/run/earlyattach_test.go`, `internal/cli/run/warmattachpacks_test.go`
- **Verify:** `go test -short ./internal/cli/run -run 'Approval|Attach|Early|Drift|Prompt|Fresh|Concurrent|Pack'`
- **Criteria:**
  - **c1:** A launch the early gate decided is an attach records neither `launch.early_config_approval` nor `launch.probe.runtime`, and still runs the attach path's own config check.
  - **c2:** A launch whose sweep shows no running jail for this workspace records `attach.fast_pack_path` with outcome `fallthrough` and a reason, even with a live record on disk.
  - **c3:** A launch holding an early config approval falls through the fast pack path.
  - **c4:** An unknown runtime listing does not by itself close the fast pack path.

**Tests first.** Add these to `earlyattach_test.go`. Expect the first to report `still ran launch.early_config_approval`, and the second to report outcome `"fast"`.

```go
func TestAnEarlyAttachSkipsTheEarlyConfigApproval(t *testing.T) {
	_, ws, _, _ := attachStagingFixture(t)
	scope := NewInvocationScope()
	t.Cleanup(scope.Finalize)
	attachThroughRun(t, ws, func(o *Options) {
		recordingOn(o)
		o.InvocationScope = scope
	})
	for _, m := range readLaunchTrace(t).lane {
		if name, _ := m["name"].(string); m["k"] == "start" && (name == "launch.early_config_approval" || name == "launch.probe.runtime") {
			t.Errorf("an attach the early gate decided still ran %s", name)
		}
	}
}

func TestAFreshLaunchIgnoresAStoppedJailsLiveTree(t *testing.T) {
	_, ws, _, _ := attachStagingFixture(t)
	t.Setenv("PATH", t.TempDir())
	var out, errOut bytes.Buffer
	o := dispatchOptions(t, ws, "podman", &out, &errOut, nil)
	recordingOn(o)
	scope := NewInvocationScope()
	t.Cleanup(scope.Finalize)
	o.InvocationScope = scope
	o.Exec = func([]string, string, []string, time.Duration) ExecResult {
		return ExecResult{Ran: true, RC: 0} // the listing answers: no container
	}
	_ = Run(*o)

	outcome := ""
	for _, m := range readLaunchTrace(t).lane {
		if m["name"] == "attach.fast_pack_path" && m["k"] == "end" {
			attrs, _ := m["attrs"].(map[string]any)
			outcome, _ = attrs["outcome"].(string)
		}
	}
	if outcome != "fallthrough" {
		t.Errorf("attach.fast_pack_path outcome = %q, want fallthrough: no jail is running\n%s", outcome, errOut.String())
	}
}
```

Add two table cases in `warmattachpacks_test.go` that call `tryFastWarmAttachPacks` directly: `earlyApproval` set (c3, must fall through), and `earlyReap` with `known` false (c4, must stay on the fast path). These two were not prototyped.

**Change.** `beginEarlyConfigApproval` returns `true, true` before opening its span when `earlyAttach` is set. `tryFastWarmAttachPacks` gains two fallthroughs after its existing flag check, each with its own reason: an early approval is held; or the gate's sweep is known, there was no hit, and this jail is not live or was just reaped. Leave the existing checks alone.

**Fence.** The attach path's own config check and its prompts do not change. `materializeFreshPacksAfterFastAttach` stays: a jail can still stop between the decision and the attach.

**Commit:** `fix(run): use the attach pack path only for a running jail`

### Task s3: Read the booted tree's recorded digests on a warm attach

- **After:** s2
- **Seat:** build
- **Waits on questions:** none
- **Scope:** `internal/cli/run/packtree.go`, `internal/cli/run/warmattachpacks_test.go`
- **Verify:** `go test -short ./internal/cli/run -run 'WarmAttach|FastWarm|PackSet|PackTree|RunningJailPackView'`
- **Criteria:**
  - **c1:** `tryFastWarmAttachPacks` passes the running jail's pack tree to `diffPackSetsWithMeta`, and `TestTheWarmAttachDiffReadsTheBootedTreesRecordedDigests` passes.
  - **c2:** A pack whose content changed since the jail booted is still reported as changed.
  - **c3:** A booted tree with no readable digest record is still compared by hashing, and never treated as unchanged.

**Test first.** Add to `warmattachpacks_test.go`. Expect `the booted tree was hashed again instead of read from its record`.

```go
func TestTheWarmAttachDiffReadsTheBootedTreesRecordedDigests(t *testing.T) {
	home := packHome(t)
	writeUserPacks(t, home, `["claude"]`)
	ws := t.TempDir()
	cname := yoloruntime.JailName(ws, "podman-self")
	tree := setupLivePackTree(t, ws, cname)
	victim := ""
	err := filepath.WalkDir(filepath.Join(tree, "_official", "claude"), func(p string, d fs.DirEntry, err error) error {
		if err == nil && victim == "" && d.Type().IsRegular() && strings.HasSuffix(p, ".md") {
			victim = p
		}
		return err
	})
	if err != nil || victim == "" {
		t.Fatalf("no Markdown file in the booted claude pack to change: %v", err)
	}
	// Removed first: the staged file may share its inode with a cache.
	if err := os.Remove(victim); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(victim, []byte("changed after the record\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	o := dispatchOptions(t, ws, "podman", &stdout, &stderr, nil)
	o.Setup = setup.MustBuiltIn("podman-self")
	_, diff, reason := o.tryFastWarmAttachPacks(cname, "podman")
	if reason != "" {
		t.Fatalf("the fast path fell through: %s", reason)
	}
	if !diff.empty() {
		t.Errorf("diff = %+v, want empty: the booted tree was hashed again instead of read from its record", diff)
	}
}
```

The test changes a booted file only to tell a read record from a fresh hash. Jails mount the tree read-only, so the record is the truth about what booted.

**Change.** Pass `liveDir` where `""` is passed now. The three calls in `warmattachpacks_test.go` that copy the old `""` argument pass the live tree too, so they exercise the production call's shape. Add the missing-record case (c3) if no existing test covers it.

**Fence.** `diffPackSets` and `packworkingtree_test.go` keep their empty root: they have no booted tree on disk. No change inside `diffPackSetsWithMeta`.

**Commit:** `perf(run): read recorded pack digests on a warm attach`

### Task s4: Measure a real attach and correct the design's status table

- **After:** s3
- **Seat:** verify
- **Waits on questions:** none
- **Scope:** `docs/design/warm-and-attach-launch-speed.md`, `docs/design/warm-and-attach-launch-speed-plan.md`
- **Verify:** `tillr-item sync --check-plan docs/design/warm-and-attach-launch-speed-plan.md --root . --json`
- **Criteria:**
  - **c1:** This plan's Evidence section holds a per-span table from a real Podman attach whose `launch.early_attach` span reports a hit, with the commit, the trace id and the value of `podman info --format '{{.Host.Security.Rootless}}'`.
  - **c2:** The measured total to `child.spawned` is stated against `< 500 ms` as met or not met; when not met, the largest remaining spans are named.
  - **c3:** The design's [implementation status](warm-and-attach-launch-speed.md#6-implementation-status) shows `A1` landed with its commits and s1–s2 repairs, and `A2` with s3's commit and the parts listed under Blockers as not built.

**Steps.**

1. Run `just build-dev-bundle` and call the launcher it prints by absolute path, from a throwaway workspace. Never use bare `yolo`.
2. Launch once with trace recording on and leave that session open. Attach from a second terminal three times.
3. Read the three attach traces with `yolo trace list` and `yolo trace show`. Record the median run. Report the machine's load beside it.
4. Stop the throwaway jail and delete the workspace.

A nested Podman run inside a jail proves the path taken and the span list. Its times are not the host's; label them.

If the total misses the target, record it and finish. A miss is a finding for the design, not a reason to widen this task.

**Fence.** Leave every `tillr: item` comment in the design as it is. No code changes.

**Commit:** `docs(design): record the measured attach and landed state`

## Gates

Each code task runs its own Verify command, `gofmt -l internal/cli/run`, then `just done` once on the committed work. s2 also runs `go test ./integration -run Attach` with `YOLO_NO_AUTO_IMAGE_REAP=1` set, serially, because it changes which path a launch takes. That suite was not run while writing this plan.

`TestLaunchPackCheckOfAnUnmovedPackIsSilent` fails inside an agent lane whose `git` wrapper refuses a `core.hooksPath` override. That failure comes from the wrapper, not from this work; report it and do not change the test.

None of the four source files above is listed in [`.github/CODEOWNERS`](../../.github/CODEOWNERS), so no `TCB-Audit:` trailer is expected. A change that spreads to `packs.go` or `preflight.go` needs one, and is outside these tasks.

## Don't

- Don't skip `launch.prepare_pack_pins` on an attach. See Blockers.
- Don't treat the early gate's miss as proof that no jail runs. Only a known listing says that.
- Don't bring back the per-boot fork verification cache (`84133a6c9`); `dd65855d3` reverted it.
- Don't add a timing threshold to a test. Assert spans, outcomes and order.
- Don't fix the lock order by moving the project lock after the launch lock elsewhere. `SUP-D36` settles the order.

## Ships with

s1–s3 each land with their tests in one commit. No config key, flag or user-facing text changes, so the user guide needs no edit. The changelog is written at release time.

## Blockers

Nothing blocks s1–s4. Three parts of the design's wording do not match what can be built from it as written. They are for the design's author, and no task here acts on them.

1. **`A1` says to bypass `launch.prepare_pack_pins` completely.** That step also prints the fork-pin and patched-tree notices, which [`OQ-RO3`](../reference/report-tiers.md#why-its-this-way) owes on every launch, attach included, and prepares repository instructions, the MCP selection and the cached-good choice that the attach uses. This plan keeps it. It cost 302 ms in the trace above.
2. **`A2` asks for a persisted digest of the running jail's contract.** What landed is fallthrough reasons and digest metadata. The design does not define the digest's contents or when it becomes invalid, so there is nothing to build yet. `attach.check_contract` cost 65 ms.
3. **`A1` names Apple Container's `container inspect`.** The gate answers `not-podman` there and the launch takes the ordinary path: slower, but correct. Extending it needs a design for what stands in for the sweep's full listing, which `container ls` does not give.
