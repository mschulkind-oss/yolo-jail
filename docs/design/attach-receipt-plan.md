---
title: "Plan: build the attach receipt"
date: 2026-12-25
status: accepted
stage: DECIDED
planning-actions: none
next: "Build r3: stamp shipped and simple local packs, and skip resolving the configured packs on a match"
depends-on:
  - attach-receipt.md
tags: [plan, performance, attach, packs, config, v0.25]
summary: "Seven serial tasks that build the attach receipt: measure, store, use it for packs, use it for the config check, cover every pack source, measure again, then store the loaded packs."
---

# Plan: build the attach receipt

**Status:** 2026-12-25. r1 is built. r2 is built as far as the file format, the reader and writer, the comparison, and removal with the tree (`4918170ff`). The rest of r2 moved on: gathering a stamp to [r3](#task-r3-reuse-the-packs-on-an-exact-match) and [r6](#task-r6-stamp-every-pack-source), and storing packs to [r7](#task-r7-store-the-loaded-packs). A build of r3 as one piece stopped because it was too large, so r3 is now the smallest part that saves time, and r6 and r7 hold the rest. r3 to r7 are not built.

**Written against:** `26d8bd076`, and r3 again against `4918170ff`, 2026-12-25. **Design:** [`attach-receipt.md`](attach-receipt.md).

**Precedence:** the design wins on behavior, the tree wins on fact, and this file is advice. Never bend the code to match it. **Stop and report, without committing,** if a red test fails for another reason than the one given, a named symbol is gone, a named file holds someone else's changes, or the fix needs a file outside the task's scope.

**In one paragraph:** r1 names the costs inside the two slow spans. r2 adds the receipt file and the stamp comparison, used by nothing. r3 makes the pack check write and reuse the receipt, for jails whose packs are simple to stamp, and still loads the booted packs from disk. r4 adds the config verdict. r6 covers the remaining pack sources. r5 measures on a real jail. r7 stores the booted packs, so a match loads none. The tasks share files, so they land in this order: r1, r2, r3, r4, r6, r5, r7.

---

## Words used here

*Attach receipt*, *stamp*, *full path*, *verdict*, *config cache*, *launch record*, *repo-relative source*, *host fact*, *booted packs*, and *configured packs* are defined in the [design's word list](attach-receipt.md#1-words-used-here). A *seam* here is a package variable that a test replaces.

## Evidence

- The slow spans and the target gap are in the design's [measurement section](attach-receipt.md#8-what-this-will-and-will-not-reach). The recorded traces are in the [warm and attach plan](warm-and-attach-launch-speed-plan.md#evidence).
- The code named below was read at the commit above. An earlier review of this plan ran r1's test: it compiles and fails only because the four spans are missing. The tests for r3 to r7 have not been compiled or run, so each task starts by proving its own red.
- **Repo-relative sources:** `localCloneKey` and `localTreeFingerprint` stop at the pack's own directory. [`ResolvePack`](../../internal/config/packresolve.go) plans a clone's `//` sources from the manifest on disk, and [`planCommittedTree`](../../internal/packsrc/workingtree.go) then lists them at the branch tip.

**Read since the first version of this plan,** so a task can rely on it:

| Question | Answer | Used by |
| :--- | :--- | :--- |
| What `recordAndRetirePackLoopholes` ([`loopholeretire.go`](../../internal/cli/run/loopholeretire.go)) reads from the packs | Each pack's `Name`, and the last path element of `From` for each `loophole` contribution. It opens nothing in the pack's directory. It reads the config's `packs` list and the owners file itself, each time | r3 |
| Which `YOLO_*` variables change on each launch | `WrapperStartNSEnv`, `jailtrace.Env`, `paths.LaunchInvocationEnv`, `paths.LaunchIDEnv` and `entrypoint.SessionIDEnv`. No read of them was found in `internal/config`, `internal/packload` or `internal/packsrc`. Hash every other one: a wrong guess there costs only a miss | r3 |
| Whether the launch lock is held when an attach calls `runningJailPackView` | Yes, for every container runtime. Its only caller is `attachExisting`, and all three calls to that come after `holdLaunchLock`. When the lock file cannot be opened, the launch goes on with `o.launchLock` nil | r3 |
| Whether `attachStagingFixture`'s config gets a config cache key | Yes, by reading. It selects two shipped packs and one `file://` pack, and `configCacheKey` can key all three | r3, r4 |
| Whether later steps need `o.shared` | No. Both readers fill it, or resolve their own, when it is nil | r4 |
| What `AllowPackSwitchErrors` reads | User config, the listed pack names, and what those packs declare. The body of `SelectedAllowPackFacts` was not read | r4 |

**Not read, so check before relying on it:** whether anything already serializes a loaded pack (r7).

If you find an input that the [stamp table](attach-receipt.md#41-the-rows) lacks, stop and report it. Adding a row changes the design.

## Map

| Path | Change | Task |
| :--- | :--- | :--- |
| `internal/cli/run/preflight.go` | Sub-spans, then the verdict lookup. TCB file | r1, r4 |
| `internal/cli/run/packtree.go` | Sub-spans, receipt removal in `discardPackTree`, then the lookup in `tryFastWarmAttachPacks` and the write in `runningJailPackView` | r1–r3, r6, r7 |
| `internal/cli/run/packs.go` | Sub-span around resolution in `configuredPacksForAttachDiff`. TCB file | r1 |
| `internal/cli/run/attachreceipt.go` | New: file format, stamp, comparison, read, write | r2–r4, r6, r7 |
| `internal/cli/run/attachreceipt_test.go` | New: every attach test below | r1–r4, r6, r7 |
| `internal/cli/run/loopholeretire.go` | Let the loophole record be updated from stored names | r3 |
| `internal/cli/run/run.go` | Two attributes on the `attach.fast_pack_path` span | r3 |
| `internal/config/sourcefiles.go` and its test | New: the files a config load read | r3 |
| `internal/packsrc/existingcommits.go` and its test | New: the commits the mirrors name now, and marking a checkout used | r6 |
| `internal/packdecl/receiptcodec.go` and its test | New: lossless wire codec for `Manifest` and `Contribution` (`json:"-"` fields, `AutonomyPosture` unexported fields, `OptionDefault`) | r7 |
| `internal/packload/receiptcodec.go` and its test | New: encode and decode one loaded pack, unexported fields included | r7 |
| [`warm-and-attach-launch-speed.md`](warm-and-attach-launch-speed.md) | Its *Measured attach* paragraph | r5 |

## Reuse

- **Span helpers and trace reading:** `o.withPhase`, `recordingOn`, and `readLaunchTrace`, as [`hostgapspans_test.go`](../../internal/cli/run/hostgapspans_test.go) uses them.
- **Attach fixtures:** `attachStagingFixture(t)` and `attachThroughRun(t, ws, func(o *Options){…})`.
- **Fingerprints:** `fingerprintDir` in [`packfastpath.go`](../../internal/cli/run/packfastpath.go) has the entry limit, link-cycle and dangling-link refusals the design wants. Add change time and inode for the receipt without altering the existing cache key.
- **Not enough on their own:** `localTreeFingerprint` and `localCloneKey`, same file. Both stop at the pack's own directory. Take the record checks from `localCloneKey`, then add the [repo-relative sources](attach-receipt.md#42-sources-outside-the-packs-directory).
- **Repo-relative paths:** `packload.PlanRepoSourcesFromRoot(root)` lists them, sorted, from the manifest alone. Call it when gathering a stamp to write, on the directory `ResolvePack` uses. When comparing, use the stored list.
- **Atomic write:** the temporary-file-then-rename shape in `writeConfigCache`, same file.
- **Batched git reads:** `revParseBatch` in [`store.go`](../../internal/packsrc/store.go) answers many refs in one git call. It is unexported, so r6's `packsrc` helper wraps it. Use one call per mirror.
- **Checkout check:** `TreeComplete` in the same file is exported and reads no git.
- **Effective pack list:** `o.loadSharedPacks()` in `packfastpath.go` returns the entries and keeps them for the launch. `configuredPacksForAttachDiff` does not return them.
- **Whether the config cache can key a config:** the second result of `o.configCacheKey`, same file.
- **A clone's launch record:** `LoadLocalCopyRecord`, exported from `packsrc`. `gitReadOnly` in `packfastpath.go` runs the read-only git calls a clone needs.

## Traps

The traps about git, clones, fetched packs and `//` sources belong to r6. The two about plain JSON and `packdecl` types belong to r7. The rest apply from r3 on.

- **`git rev-parse <ref>:<path>` hides a mode change.** For a single file it gives only the content's id, so a commit that makes the file executable looks equal. Use one `git ls-tree` call, run from the clone's top as `planCommittedTree` does, for the pack's directory and every repo-relative path, and keep mode, type and id. For the whole repository, use the root tree's id.
- **`ls-tree` says nothing about a missing path.** Compare the paths it returned with the paths asked for. A missing one is `unstampable`.
- **A clone's manifest is read from disk even when its committed copy runs.** Stamp the file on disk as well as the tree at the branch tip.
- **Plain JSON loses pack data without an error.** `packdecl.Manifest`, `packdecl.Contribution`, and nested types have `json:"-"` fields, `packdecl.AutonomyPosture` has unexported `configLocations`/`configReplaces` slices, `packdecl.OptionDefault` has custom `UnmarshalJSON` without `MarshalJSON`, and `packload.Pack` has four unexported fields (`projectionSource`, `sourcedSkills`, `origDecl`, `embeddedMetadata`). Split the codec across `internal/packdecl` (lossless `Manifest`/`Contribution` wire structs) and `internal/packload` (`Pack` and its unexported fields), and avoid `omitempty` on slice/map wire fields so `nil` vs empty stays `reflect.DeepEqual`.
- **Some `packdecl` types change their own value in JSON.** Without `omitempty`, a nil `NameList` or `SlotTargets` is written as `null` and read back as a list holding one empty string. `EnvNames` refuses an empty list, `ContributionReads` turns an empty list into nil, and `DirectoryEntry` drops `UnknownFields`. Give the wire structs plain slices and fields instead of these types. Store `json.RawMessage` fields such as `AutonomyPosture.Config` and `PostureList.Add` as `[]byte`, because `encoding/json` compacts a raw message and turns a nil one into `null`.
- **Test fixtures are seconds old.** The design's 2-second rule would refuse every receipt in a test. The clock is a seam, `receiptNow`; set it forward and never sleep.
- **A hash of every environment variable never matches.** The wrapper's start time changes on each launch.
- **`launch.probe.config` ends before the launch lock is taken.** Do not carry its match into the pack check. Compare again.
- **The loophole record takes the configured packs, and the rest takes the booted ones.** When the config changed since the launch, the two sets differ. Never pass the booted packs to the loophole record.
- **The live record holds a bare tree name.** Join it to `paths.PackTreeRoot(cname)`.
- **Resolving a fetched pack also marks its checkout as used.** `ResolveExisting` writes the last-used record, so a match that skips it must write that record itself. The function that writes it, `touchTreeMeta`, is unexported.
- **A pack entry loses its clone in JSON.** `config.PackEntry`'s `Local` and `LocalDirty` are `json:"-"`. Store what the stamp needs from each entry in a struct of the receipt's own.
- **A pack with no ref follows its lock pin, not the mirror.** The lock row covers its commit. Check only that its checkout is complete.
- **`discardPackTree` removes each sidecar by name.** A new sidecar it does not know about is left behind.
- **`runningJailPackView` can compute the comparison again.** It skips that only when the attach took the fast path with the same tree. A match must keep that true.

## Tasks

Every code task runs its **Verify** command, then `gofmt -l internal/cli/run internal/packload internal/packdecl internal/packsrc internal/config`, commits, and runs `just done` once.

Suggested effort is medium for r1 to r3 and r5, and high for r4, r6 and r7. Give r4 a separate review of the checks it skips.

### Task r1: Name the costs inside the two slow spans

- **After:** none
- **Seat:** build
- **Waits on questions:** none
- **Scope:** `internal/cli/run/preflight.go`, `internal/cli/run/packtree.go`, `internal/cli/run/packs.go`, `internal/cli/run/attachreceipt_test.go`
- **Verify:** `go test -short ./internal/cli/run -run 'TestAttachNamesReusableWork|TestAttachHostGapSpans|TestRunPhase1AndPreLockSpansWithoutDuplicates'`
- **Criteria:**
  - **c1:** a warm attach records each new span exactly once, balanced.
  - **c2:** behavior and output are unchanged.

**Tests first.** Red because none of the four spans exists:

```go
package run

import (
	"os"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// attachTrace is one traced attach: how often each span started, and its end attributes.
type attachTrace struct {
	starts map[string]int
	attrs  map[string]map[string]any
}

func traceOneAttach(t *testing.T, ws string, configure func(*Options)) attachTrace {
	t.Helper()
	if err := os.RemoveAll(paths.TracesDir()); err != nil {
		t.Fatal(err)
	}
	scope := NewInvocationScope()
	t.Cleanup(scope.Finalize)
	attachThroughRun(t, ws, func(o *Options) {
		recordingOn(o)
		o.InvocationScope = scope
		if configure != nil {
			configure(o)
		}
	})
	got := attachTrace{starts: map[string]int{}, attrs: map[string]map[string]any{}}
	for _, m := range readLaunchTrace(t).lane {
		name, _ := m["name"].(string)
		switch m["k"] {
		case "start":
			got.starts[name]++
		case "end":
			got.attrs[name], _ = m["attrs"].(map[string]any)
		}
	}
	return got
}

var reusableAttachWork = []string{
	"launch.probe.config.capabilities",
	"launch.probe.config.cache_key",
	"attach.fast_pack_path.load_booted",
	"attach.fast_pack_path.resolve_configured",
}

func TestAttachNamesReusableWork(t *testing.T) {
	_, ws, _, _ := attachStagingFixture(t)
	got := traceOneAttach(t, ws, nil)
	if got.attrs["attach.fast_pack_path"]["outcome"] != "fast" {
		t.Fatalf("fixture did not take the fast path: %v", got.attrs["attach.fast_pack_path"])
	}
	for _, name := range reusableAttachWork {
		if got.starts[name] != 1 {
			t.Errorf("span %s started %d times, want 1", name, got.starts[name])
		}
	}
}
```

If the fixture does not reach `outcome=fast`, stop and report: r3 depends on it.

**Change.** Wrap `UnmetCapabilities`, `configCacheKey`, `loadPackTree` in the fast path, and pack resolution in spans of those names. The capability check runs in its own goroutine, so start and end its span there. Then record a baseline as in [r5](#task-r5-measure-on-a-real-jail) and put the numbers in the commit body.

**Fence.** No caching. No change to what runs.

**Commit.** `perf(run): name the repeated work inside warm attach`, with a `TCB-Audit:` trailer saying that only spans were added to `preflight.go` and `packs.go`.

### Task r2: Add the receipt file and its stamp

- **After:** r1
- **Seat:** build
- **Waits on questions:** none
- **Scope:** `internal/cli/run/attachreceipt.go`, `internal/cli/run/attachreceipt_test.go`, `internal/cli/run/packtree.go`, `internal/cli/run/testdata/fuzz/FuzzAttachReceiptRead/`
- **Verify:** `go test -short ./internal/cli/run -run 'TestAttachReceipt|FuzzAttachReceiptRead'`
- **Criteria:**
  - **c1:** a written receipt reads back equal, and any damage gives a named reason and no receipt.
  - **c2:** comparing two stamps returns the first differing row's name, and is a pure function.
  - **c3:** moved to [r7](#task-r7-store-the-loaded-packs), as its c2.
  - **c4:** `discardPackTree` removes the receipt.
  - **c5:** moved to [r6](#task-r6-stamp-every-pack-source), as its c2.

**Built** (`4918170ff`): c1, c2 and c4, with the tests below. That commit adds no code that gathers a stamp or stores a pack. r3 and r6 gather the stamp, and r7 stores packs.

**Contract the tests fix.** The file is JSON and stores row names as written. Other names are the implementer's choice:

```go
const attachReceiptVersion = 1

type receiptRow struct{ Name, Identity string } // Identity is a hash, never a raw value

type attachReceipt struct {
	Stamp []receiptRow
	// pack results and, from r4, the verdict
}

func attachReceiptPath(tree string) string                    // tree + ".attach-receipt.json"
func firstStampDifference(stored, now []receiptRow) string    // "" means equal
func writeAttachReceipt(tree string, r attachReceipt) error
func readAttachReceipt(tree string) (r attachReceipt, reason string) // "" means usable

var receiptNow = time.Now // seam
```

**Tests first.** Red because the package does not compile without these names. Add the imports `bytes` and `path/filepath`:

```go
func TestAttachReceiptFailsClosedOnDamage(t *testing.T) {
	stamp := []receiptRow{{Name: "config", Identity: "a"}, {Name: "locks", Identity: "b"}}
	cases := []struct {
		name, reason string
		damage       func(t *testing.T, path string)
	}{
		{"intact", "", func(*testing.T, string) {}},
		{"missing", "absent", func(t *testing.T, p string) {
			if err := os.Remove(p); err != nil {
				t.Fatal(err)
			}
		}},
		{"empty", "unreadable", func(t *testing.T, p string) { overwrite(t, p, nil) }},
		{"cut short", "unreadable", func(t *testing.T, p string) {
			b := slurp(t, p)
			overwrite(t, p, b[:len(b)/2])
		}},
		{"one value changed", "checksum", func(t *testing.T, p string) {
			b := slurp(t, p)
			changed := bytes.Replace(b, []byte(`"locks"`), []byte(`"lockz"`), 1)
			if bytes.Equal(b, changed) {
				t.Fatal("fixture: nothing was changed")
			}
			overwrite(t, p, changed)
		}},
		{"symlink", "unreadable", func(t *testing.T, p string) {
			if err := os.Rename(p, p+".real"); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(p+".real", p); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tree := filepath.Join(t.TempDir(), "tree")
			if err := writeAttachReceipt(tree, attachReceipt{Stamp: stamp}); err != nil {
				t.Fatal(err)
			}
			tc.damage(t, attachReceiptPath(tree))
			got, reason := readAttachReceipt(tree)
			if reason != tc.reason {
				t.Fatalf("reason = %q, want %q", reason, tc.reason)
			}
			if reason != "" && len(got.Stamp) != 0 {
				t.Errorf("a refused receipt returned contents: %v", got)
			}
			if reason == "" && firstStampDifference(got.Stamp, stamp) != "" {
				t.Errorf("stamp changed in storage: %v", got.Stamp)
			}
		})
	}
}

func TestAttachReceiptNamesTheFirstDifference(t *testing.T) {
	a := []receiptRow{{"config", "1"}, {"locks", "1"}}
	for _, tc := range []struct {
		name, want string
		now        []receiptRow
	}{
		{"equal", "", []receiptRow{{"config", "1"}, {"locks", "1"}}},
		{"value", "locks", []receiptRow{{"config", "1"}, {"locks", "2"}}},
		{"row gone", "locks", []receiptRow{{"config", "1"}}},
		{"row added", "env", []receiptRow{{"config", "1"}, {"locks", "1"}, {"env", "1"}}},
	} {
		if got := firstStampDifference(a, tc.now); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

func overwrite(t *testing.T, p string, b []byte) {
	t.Helper()
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func slurp(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
```

Also required:

- `TestAttachReceiptVersionMismatch`: a well-formed receipt of another version gives `version`.
- `TestAttachReceiptGoesWithItsTree`: `discardPackTree` leaves no receipt.
- `FuzzAttachReceiptRead`: never panics and never accepts a changed body. Commit seeds under `testdata/fuzz/`.

**Fence.** Nothing calls the reader or writer yet. In `packtree.go`, change only `discardPackTree`. Do not change `configCacheKey`.

**Commit.** `feat(run): add the attach receipt file and stamp`

### Task r3: Reuse the packs on an exact match

- **After:** r2
- **Seat:** build
- **Waits on questions:** none
- **Scope:** `internal/cli/run/packtree.go`, `internal/cli/run/run.go`, `internal/cli/run/loopholeretire.go`, `internal/cli/run/loopholeretire_test.go`, `internal/cli/run/attachreceipt.go`, `internal/cli/run/attachreceipt_linux.go`, `internal/cli/run/attachreceipt_darwin.go`, `internal/cli/run/attachreceipt_test.go`, `internal/cli/run/testdata/fuzz/FuzzAttachReceiptRead/`, `internal/config/sourcefiles.go`, `internal/config/sourcefiles_test.go`
- **Verify:** `go test -short ./internal/cli/run ./internal/config -run 'TestAttachReceipt|FuzzAttachReceiptRead|TestSourcesFiles|TestAttachNamesReusableWork|Loophole|WarmAttach|EarlyAttach' && YOLO_NO_AUTO_IMAGE_REAP=1 go test ./integration -run Attach`
- **Criteria:**
  - **c1:** the second unchanged attach resolves no configured pack. It still loads the booted packs from the running jail's tree, once.
  - **c2:** changing any stamp row that this task builds gives a miss naming that row, and the full path runs.
  - **c3:** effects 1 to 4 of the [design's five](attach-receipt.md#52-the-pack-check) happen on a match, and the output equals the full path's.
  - **c4:** the receipt is written only under the launch lock, after the running tree is confirmed.
  - **c5:** moved to [r7](#task-r7-store-the-loaded-packs), as its c2.
  - **c6:** moved to [r6](#task-r6-stamp-every-pack-source), as its c2.

**What this task leaves out.** It stores no pack, so it needs no pack codec. It runs no git, so a selection it cannot stamp by reading files gets no receipt and behaves as it does today. The [design](attach-receipt.md#31-built-in-steps) explains why both are safe. Do not add either one here.

**What is on the tree at the start.** [`attachreceipt.go`](../../internal/cli/run/attachreceipt.go) holds `attachReceipt` with only a `Stamp`, the reader and writer, `firstStampDifference`, and the `receiptNow` clock, which nothing reads yet. Nothing gathers a stamp and nothing calls the reader or writer. That is the expected start and not a reason to stop.

**Build it in this order, as one commit.** Steps 1 to 3 each compile and pass their own tests before the next begins. All names below are suggestions.

1. **The files a config load read.** In `internal/config/sourcefiles.go`, add a method on `*Sources` that returns each file's path and a SHA-256 of its bytes, once each and in a stable order. Walk every node's `writers`. Even an empty file has a root node that names it. `FileLabels` in [`sources.go`](../../internal/config/sources.go) walks the same record, but returns display labels in map order. A nil `Sources` returns an empty list.
2. **The loophole record from names.** In `loopholeretire.go`, move the body of `recordAndRetirePackLoopholes` into a function that takes a list of pack names, each with its loophole names. The existing function builds that list with `packLoopholes` and calls it. Keep retiring before recording. A pack that ships no loophole stays on the list, because retiring reads its name.
3. **Gathering the stamp.** In `attachreceipt.go`, write one function that reads files and returns the rows, the newest change time it saw, and whether every input could be stamped. Comparing stays in `firstStampDifference`. Always return all nine rows, in this order:

   | Row name | What to hash |
   | :--- | :--- |
   | `running-jail` | `cname`, `o.Setup.Name`, the live tree's base name, `readLiveLaunchID(cname)` |
   | `booted-tree` | Bytes of the tree's `packload.PackTreeRecordName` file and of `packTreeDigestsPath(tree)` |
   | `yolo` | `version.CommitLabel()`, `version.StampLabel()`, `packload.EmbeddedHash()`, and the file identity of `version.ExecutablePath()` |
   | `config` | The merged value (`o.stagingCfg`, through `jsonx.DumpsCompact`), then path and bytes of each listed config file, then of `config.WorkspaceFilePath(o.Workspace)` and `config.ImportedFilePath(o.Workspace)`, or absent |
   | `locks` | Bytes of `packsrc.LockPath(paths.UserConfigPath())` and `packsrc.SkillsLockPath(paths.UserConfigPath())`, or absent |
   | `local-packs` | For each `file://` pack: its name, its directory, and the file identity of every file under it |
   | `local-pack-dir` | The same for `paths.LocalPackDir()`, or absent |
   | `command-line` | `o.Workspace`, and the parsed `-p` selection, `o.ProfileFlags()`. Hash it as JSON, which sorts its map's keys. Do not use `o.effectiveUseProfiles`: it needs the loaded packs, and it folds in the config's `profile` key, which the `config` row covers |
   | `environment` | `HOME`, the `XDG_*_HOME` variables, and every `YOLO_*` variable but the five in the [table above](#evidence), sorted |

   - **File identity** is path, size, mode, modification time, change time and inode. Change time has a different field name on Linux and macOS, so read it in the two platform files in this task's scope.
   - **Walking a pack directory:** follow `fingerprintDir`'s rules, including what it skips and refuses, in a function of your own. Its output keys the config cache, so do not change it.
   - **Unstampable:** a pack entry that is neither `Embedded()` nor `IsLocal()`; an entry with `Local` set; a local pack for which `packload.PlanRepoSourcesFromRoot` returns anything; a local pack whose directory is missing; `config.InJail() && config.IsJailOwnWorkspace(o.Workspace)`; and any read error on a file that exists.
4. **Reading and writing the receipt.** See **Change** below.

**Tests first.** Red because there is no `receipt` attribute:

```go
func laterReceiptClock(t *testing.T) {
	t.Helper()
	saved := receiptNow
	t.Cleanup(func() { receiptNow = saved })
	receiptNow = func() time.Time { return time.Now().Add(time.Hour) }
}

func TestAttachReceiptSkipsPackWorkOnSecondAttach(t *testing.T) {
	_, ws, _, _ := attachStagingFixture(t)
	laterReceiptClock(t)

	first := traceOneAttach(t, ws, nil).attrs["attach.fast_pack_path"]
	if first["receipt"] != "miss" || first["receipt_reason"] != "absent" {
		t.Fatalf("first attach: %v, want miss/absent", first)
	}
	second := traceOneAttach(t, ws, nil)
	if got := second.attrs["attach.fast_pack_path"]; got["receipt"] != "hit" || got["outcome"] != "fast" {
		t.Fatalf("second attach: %v, want hit/fast", got)
	}
	if n := second.starts["attach.fast_pack_path.resolve_configured"]; n != 0 {
		t.Errorf("the configured packs were resolved %d times on a match", n)
	}
	if n := second.starts["attach.fast_pack_path.load_booted"]; n != 1 {
		t.Errorf("the booted packs were loaded %d times on a match, want 1", n)
	}
}

func TestAttachReceiptDamageTakesTheFullPath(t *testing.T) {
	_, ws, _, _ := attachStagingFixture(t)
	laterReceiptClock(t)
	traceOneAttach(t, ws, nil)

	cname := yoloruntime.JailName(ws, "podman-self")
	name := strings.TrimSpace(string(slurp(t, paths.LivePackTreeRecord(cname))))
	receipt := attachReceiptPath(filepath.Join(paths.PackTreeRoot(cname), name))
	slurp(t, receipt) // the first attach wrote it
	overwrite(t, receipt, []byte("{"))

	got := traceOneAttach(t, ws, nil)
	if a := got.attrs["attach.fast_pack_path"]; a["receipt"] != "miss" || a["receipt_reason"] != "unreadable" {
		t.Fatalf("damaged receipt: %v, want miss/unreadable", a)
	}
	if got.starts["attach.fast_pack_path.resolve_configured"] != 1 {
		t.Error("a damaged receipt did not take the full path")
	}
	if a := traceOneAttach(t, ws, nil).attrs["attach.fast_pack_path"]; a["receipt"] != "hit" {
		t.Errorf("the full path did not replace the damaged receipt: %v", a)
	}
}
```

Also required:

- `TestSourcesFilesListsEveryFileRead`: the user config, an include of it, the workspace config, the local config, and an include of each are listed with their hashes. So is a file that holds no keys, and a file whose every value a later file replaced. A missing include is not listed, and is once it exists.
- `TestAttachReceiptMissesOnEachStampRow`: one subtest per row of step 3's table. Each changes only that input after a match and expects its row name. Include an edit that keeps the size and restores the modification time, a line moved in an included config file, and a missing include that appears.
- `TestAttachReceiptMatchesFullPathOutput`: with a workspace-selected pack and a config changed since the launch, output is the same with and without a receipt, and so is the pack loophole record.
- `TestAttachReceiptNotWritten`: one subtest for each ineligible launch in the [design](attach-receipt.md#54-launches-that-neither-read-nor-write-one) that reaches the pack check, plus a file changed between the two stamps, an include that appeared between them, a fresh file, a different running tree under the lock, and a nil `o.launchLock`.
- `TestAttachReceiptNeedsAStampableSelection`: call the gathering function with a fetched entry, an entry with a `local` clone, and a `file://` pack that has a `//` source. Each is unstampable.
- `TestAttachReceiptWriteFailureIsHarmless`: an unwritable directory still attaches, and the trace names the reason.

**Change.**

1. **What the receipt holds.** Add to `attachReceipt`: each `file://` pack's name and directory; each configured pack's name and loophole names; the four lists of `packSetDiff`; and each workspace pack's name, file and status. `noteWorkspacePacks` reads only those three. Leave the version at 1, because no released yolo has written a receipt.
2. **How it travels.** Give `packSetDiff` one unexported field holding the outcome, the reason, and the receipt waiting to be written. `o.fastAttachDiff` then carries it to the write, and `fallbackFromFastAttach` already clears it. The zero value means `ineligible`. This avoids a new field on `Options` and a new return value.
3. **Look up,** in `tryFastWarmAttachPacks`, after the check for the shared legacy tree. Skip the lookup, and leave the outcome `ineligible`, when `o.EnvPacks` or `o.OnlyPacks` is set, or when `o.Sealed`. Read the receipt, then gather a stamp using the pack list **in the receipt** and the files in `o.configSources`. When nothing usable was read, the outcome is `miss` with the reader's reason.
4. **On a match,** run `loadPackTree` in its span as today, skip `configuredPacksForAttachDiff` and `diffPackSetsWithMeta`, and take the difference from the receipt. Then run the same lines as the full path, from `MapSkillPayloadTargets` on, with the loophole record updated from the stored names. If `loadPackTree` fails, return the reason it returns today.
5. **On a miss,** gather the first stamp before `loadPackTree`, using the entries from `o.loadSharedPacks()`. Run the full path. If the input could not be stamped, or `diff.Unreadable` is not empty, keep nothing to write. A selection that is unstampable reports that word as its reason, even when no receipt exists.
6. **Write,** in `runningJailPackView`, just before it returns the fast path's packs unchanged (`o.fastAttached`, and `dir == fresh.root`). Write only if all of these hold; otherwise record why and go on:
   - `o.launchLock != nil && !o.launchLock.isClosed()`
   - `o.configCacheKey` returns true as its second result. Ignore the key, so its mode argument does not matter here.
   - A second stamp equals the first. It takes its file list from a fresh `config.LoadConfigWithSourcesAndTrial(o.Workspace, true, …, nil)` that prints nothing, and its merged value from `o.stagingCfg` as before.
   - The newest change time is at least 2 seconds before `receiptNow()`.
   - The encoded receipt fits the reader's 8 MiB limit.
7. **Record a skipped or failed write** with `o.Perf.Note("attach.receipt_write", reason)`, because the span has ended by then.
8. **In `run.go`,** add `receipt` and `receipt_reason` to both `fastSp.EndWith` calls, from the field in point 2. Omit the reason when it is empty.

**Fence.** No edits to `packs.go`, `preflight.go`, or any other [`CODEOWNERS`](../../.github/CODEOWNERS) path, so the commit needs no `TCB-Audit:` trailer. In `internal/config`, only the new files: no change to how a config loads. Nothing in `internal/packsrc`, `internal/packload` or `internal/packdecl`. Do not change `configCacheKey` or `fingerprintDir`. No change to `attach.check_contract`, `launch.prepare_pack_pins`, or any gate.

**Commit.** `perf(run): skip pack resolution on an unchanged attach`

### Task r4: Reuse the config verdict

- **After:** r3
- **Seat:** build
- **Waits on questions:** none
- **Scope:** `internal/cli/run/preflight.go`, `internal/cli/run/attachreceipt.go`, `internal/cli/run/attachreceipt_test.go`
- **Verify:** `go test -short ./internal/cli/run -run 'TestAttachReceipt|TestAttachNamesReusableWork|Config|Capabilit'`
- **Criteria:**
  - **c1:** on a match, no capability check, cache key, schema validation, or repeated config load runs.
  - **c2:** the config is still loaded, and its notices print in the same order and to the same stream.
  - **c3:** an invalid config or unmet capability is refused exactly as today, and never stored.
  - **c4:** a match skips full validation only while the config cache would skip it too.

**Tests first.** Red because the second attach still runs both spans:

```go
func TestAttachReceiptSkipsConfigChecksOnSecondAttach(t *testing.T) {
	_, ws, _, _ := attachStagingFixture(t)
	laterReceiptClock(t)
	traceOneAttach(t, ws, nil)

	got := traceOneAttach(t, ws, nil)
	if a := got.attrs["launch.probe.config"]; a["receipt"] != "hit" {
		t.Fatalf("launch.probe.config: %v, want a match", a)
	}
	for _, name := range reusableAttachWork {
		want := 0
		if name == "attach.fast_pack_path.load_booted" {
			want = 1 // until r7 stores the booted packs
		}
		if got.starts[name] != want {
			t.Errorf("%s ran %d times on a match, want %d", name, got.starts[name], want)
		}
	}
}
```

Also required:

- `TestAttachReceiptReprintsNotices`: a config with a warning and an emptied list prints the same bytes on both attaches.
- `TestAttachReceiptNeverStoresARefusal`: an unmet capability, also with its override set, leaves no receipt.
- `TestAttachReceiptConfigEditIsRechecked`: a config made invalid after a match is refused.
- `TestAttachReceiptWithoutASetupName`: no setup in flag or config means no lookup and no prompt.
- `TestAttachReceiptNeedsTheConfigCacheEntry`: with the cache entry deleted after a match, the config check reports `miss` with reason `config-cache` and validates in full.
- `TestAttachReceiptNotWrittenForAnUncacheableConfig`: when `configCacheKey` returns false, no receipt is left. A fetched pack with no lock file does that, but until r6 it is also unstampable, so name the reason the test expects.
- `TestAttachReceiptHostFactOutputIsUnchanged`: delete a mount's source after a match. The next attach prints the same bytes as one whose receipt was deleted first. This pins the [inherited gap](attach-receipt.md#43-host-facts-are-left-out): the receipt neither fixes nor widens it.

**Change.** Add the verdict, with the key `configCacheKey` returned, and raise `attachReceiptVersion` to 2. `TestAttachReceiptVersionMismatch` rewrites a literal `"version":1`, so change it to rewrite the current version. On a match, call `readConfigCache` with the stored key and treat a failure as `config-cache`. Collect notices where they are printed. Look up the receipt after `loadConfigFileStage` and before the capability goroutine starts. The setup lookup must have no side effects, so do not call `resolveSetup` if it can prompt or refuse.

- **One merged value for both checks.** r3 reads it from `o.stagingCfg`, which is not set yet when the config check runs. Hash the value once, straight after the load, and use that hash in every stamp of this attach. Otherwise a step that changes the config map in between makes the two checks disagree.
- **Take the first stamp there too,** before either check, as the [design](attach-receipt.md#41-the-rows) asks. The pack check still gathers its own when it compares.
- **The write stays where r3 put it.** Write only when both checks ran in full, or one ran in full and the other matched. When the config check ran in full but the pack check matched, the pack results come from the receipt that was read.

**Fence.** Nothing in `internal/config`. The early config approval stays as it is.

**Commit.** `perf(run): reuse a clean config check when nothing changed`, with a `TCB-Audit:` trailer naming `TestAttachReceiptNeverStoresARefusal` and `TestAttachReceiptConfigEditIsRechecked`.

### Task r6: Stamp every pack source

- **After:** r4
- **Seat:** build
- **Waits on questions:** none
- **Scope:** `internal/packsrc/existingcommits.go`, `internal/packsrc/existingcommits_test.go`, `internal/cli/run/attachreceipt.go`, `internal/cli/run/attachreceipt_test.go`, `internal/cli/run/packtree.go`
- **Verify:** `go test -short ./internal/cli/run ./internal/packsrc -run 'TestAttachReceipt|FuzzAttachReceiptRead|TestExistingCommits|TestAttachNamesReusableWork|WarmAttach|EarlyAttach' && YOLO_NO_AUTO_IMAGE_REAP=1 go test ./integration -run Attach`
- **Criteria:**
  - **c1:** a jail with a fetched pack, or with a `local` clone whose copy runs, matches on its second unchanged attach.
  - **c2:** the rows for local packs and clones change when a repo-relative source changes.
  - **c3:** a match runs no more than one git call per mirror and one per clone, and marks each fetched checkout as used.

**Build it in this order, as one commit.**

1. **The commits the mirrors name now.** In `internal/packsrc/existingcommits.go`, add two exported methods on `*Store`:
   - One takes a list of addresses and returns each one's commit, or empty when the mirror does not have it. It gives `storeCommit`'s answer: the commit this process already decided, else the ref as written, then as a branch, then as a tag. It runs one git call per mirror, through `revParseBatch`, and fetches and writes nothing.
   - One marks the checkout of a commit as used, through `touchTreeMeta`.
2. **Two more rows,** `clones` and `fetched`, after r3's nine. Always return both, even when empty. Follow the [stamp table](attach-receipt.md#41-the-rows) and the unstampable list under it. In the receipt, store what each entry's row needs, because `Local` and `LocalDirty` do not survive JSON.
3. **Repo-relative sources,** for `file://` packs with a `subdir` and for clones, by the [design's rules](attach-receipt.md#42-sources-outside-the-packs-directory). Work the paths out from the manifest when writing, and take them from the receipt when comparing. Remove r3's rule that such a pack is unstampable.
4. **On a match,** mark each fetched checkout as used, beside the other effects in `tryFastWarmAttachPacks`.

The receipt's version does not change. An older receipt has fewer rows, so it gives one miss and is replaced.

**Tests first.** Red because each of these packs is `unstampable` until now:

- `TestAttachReceiptMatchesEveryPackSource`: one subtest for a fetched pack and one for a clone whose copy runs. The first attach writes a receipt, the second reports a match, and the fetched checkout's last-used record moves.
- `TestExistingCommitsMatchesResolveExisting`: for a branch, a tag, a full commit id, and a missing ref, the answer is the commit `ResolveExisting` gives, or empty where it refuses. The call leaves the last-used record alone, and the marking method updates it.
- `TestAttachReceiptMissesOnEachStampRow`: add subtests for the two new rows: a branch that moved in the mirror, and a commit in the clone.
- `TestAttachReceiptMissesOnRepoRelativeEdit`: after a match, commit an edit under a clone's `//` directory outside the pack's directory. The next attach reports a miss on `clones`, resolves the packs, and prints the same restart notice as an attach whose receipt was deleted. Do the same for a `file://` pack with a `subdir`, on `local-packs`.
- `TestAttachReceiptNeedsAStampableSelection`: replace r3's cases with a clone set to `dirty = true`, a fetched pack whose checkout is not complete, and the two removals in the table below.
- `TestAttachReceiptStampCoversRepoRelativeSources`: gather a stamp, make one change, gather again. [`packresolverepo_test.go`](../../internal/config/packresolverepo_test.go) shows how to build both kinds of pack, but its helpers are private to `internal/config`, so write small ones here with `testsupport.HermeticGitEnv`. The cases:

  | Pack | Change | Row |
  | :--- | :--- | :--- |
  | `local` clone | Commit an edit under a `//` directory outside the pack's directory | differs |
  | `local` clone | Commit only an executable bit on a single-file `//` source | differs |
  | `local` clone | Add a `//` source to the manifest on disk, uncommitted | differs |
  | `local` clone | Commit an edit outside the pack and all its `//` sources | equal |
  | `local` clone | Commit the removal of a `//` source | `unstampable` |
  | `file://` with `subdir` | Edit a file in a `//` source outside `subdir` | differs |
  | `file://` with `subdir` | Delete a `//` source | `unstampable` |

**Fence.** In `internal/packsrc`, only the new files: no change to how a pack resolves. Nothing in `internal/config`. No edits to `packs.go` or `preflight.go`. Do not change `localCloneKey` or `localTreeFingerprint`.

**Commit.** `perf(run): let attach receipts cover fetched packs and clones`

### Task r5: Measure on a real jail

- **After:** r6
- **Seat:** verify
- **Waits on questions:** none
- **Scope:** `docs/design/warm-and-attach-launch-speed.md`, `docs/design/attach-receipt.md`, `docs/design/attach-receipt-plan.md`
- **Verify:** `uvx vantage-check docs/design/warm-and-attach-launch-speed.md docs/design/attach-receipt.md docs/design/attach-receipt-plan.md`
- **Criteria:**
  - **c1:** the record gives the median of three matching attaches beside r1's baseline, and says `< 500 ms` was met or not met.
  - **c2:** if not met, it names the largest remaining spans.
  - **c3:** the record gives the median time a match still spends in `attach.fast_pack_path.load_booted`, which is what r7 can remove.

**Change.** Run `just build-dev-bundle`, then call the launcher it prints by absolute path from a throwaway workspace. Launch once with trace recording on. From a second terminal attach four times: the first writes the receipt, the next three are the sample. Read them with `yolo trace list` and `yolo trace show`. Record the commit, trace ids, machine load, and `podman info --format '{{.Host.Security.Rootless}}'`. Label nested-jail times as nested.

**Fence.** No code. In the speed design, change only its *Measured attach* paragraph. In the attach receipt design, change only its status and ledger. A missed target is a result to record.

**Commit.** `docs(design): record attach receipt measurements`

### Task r7: Store the loaded packs

- **After:** r5
- **Seat:** build
- **Waits on questions:** none
- **Scope:** `internal/packdecl/receiptcodec.go`, `internal/packdecl/receiptcodec_test.go`, `internal/packload/receiptcodec.go`, `internal/packload/receiptcodec_test.go`, `internal/cli/run/attachreceipt.go`, `internal/cli/run/attachreceipt_test.go`, `internal/cli/run/packtree.go`, `internal/cli/run/testdata/fuzz/FuzzAttachReceiptRead/`
- **Verify:** `go test -short ./internal/cli/run ./internal/packload ./internal/packdecl -run 'TestAttachReceipt|FuzzAttachReceiptRead|TestReceiptCodec|WarmAttach|EarlyAttach' && YOLO_NO_AUTO_IMAGE_REAP=1 go test ./integration -run Attach`
- **Criteria:**
  - **c1:** the second unchanged attach loads no booted manifest.
  - **c2:** a pack that does not decode to an equal value is refused at write time.

**Build it in this order.** Steps 1 and 2 are additions that nothing calls, so each may be its own commit. Step 3 is one commit.

1. **Manifests.** Put lossless `Manifest` and `Contribution` wire encoding in `internal/packdecl/receiptcodec.go`. It keeps every `json:"-"` field, `AutonomyPosture`'s unexported `configLocations` and `configReplaces`, and `OptionDefault`, without changing the authoring JSON tags. One wire struct per type is the plain way. A single walk over the types with `reflect` would also do, but has not been tried, and it needs its own handling for unexported fields. The test decides, not the method.
2. **Packs.** Put `Pack` encoding in `internal/packload/receiptcodec.go`. For its four unexported fields, follow the [design](attach-receipt.md#3-what-the-receipt-holds-and-where-it-lives):
   - `origDecl` and `sourcedSkills`: encode in full.
   - `projectionSource`: store only when it is nil or `reflect.DeepEqual` to `os.DirFS(p.Root)`, and reopen it with `os.DirFS`. Refuse any other `fs.FS`.
   - `embeddedMetadata`: store only when it is nil or a path-backed `ReadSelectedPackPath` binding: `selectedRoot != ""`, `fsys` equals `os.DirFS(selectedRoot)`, `selectedFS` is `*selectedPathFS`, and `loadedDecl == p.Decl`. Refuse any other binding, including the `embed.FS` one from `ReadSelectedPackFS`.
3. **Use them.** Store the booted packs as `loadPackTree` returned them, before `MapSkillPayloadTargets` changes them, and only if they decode to a `reflect.DeepEqual` value. Add the row `skill-payloads`, from the [stamp table](attach-receipt.md#41-the-rows). On a match, use the stored packs in place of `loadPackTree`. Raise `attachReceiptVersion` by one, so an older receipt is a `version` miss.

**Tests first.** Red because a match still loads the tree: in `TestAttachReceiptSkipsPackWorkOnSecondAttach` and `TestAttachReceiptSkipsConfigChecksOnSecondAttach`, expect `load_booted` 0 times. Also required:

- `TestReceiptCodecKeepsEveryEmbeddedPack`: every pack from `packload.Embedded()` decodes to a `reflect.DeepEqual` value. Add cases for `origDecl`, `sourcedSkills`, a path-backed `projectionSource` (`os.DirFS(p.Root)`), and a path-backed `embeddedMetadata` (`ReadSelectedPackPath`).
- `TestReceiptCodecRefusesWhatItCannotKeep`: three packs are refused: an `embed.FS`-backed one from `ReadSelectedPackFS`, one whose `projectionSource` comes from `os.OpenRoot`, and one with an `fstest.MapFS` `projectionSource`.
- `TestAttachReceiptMissesOnEachStampRow`: add a subtest for `skill-payloads`.

**Fence.** No change to the authoring JSON of any manifest type. No edits to `packs.go`, `preflight.go`, or `loadPackTree`.

**Commit.** Step 3: `perf(run): load no pack on an unchanged attach`. Put `load_booted` before and `attach.fast_pack_path` before and after in the body, measured as in r5.

## Gates

- `TestLaunchPackCheckOfAnUnmovedPackIsSilent` fails in lanes whose git wrapper refuses `core.hooksPath`. That is the wrapper, not this work.
- Integration tests run serially, with `YOLO_NO_AUTO_IMAGE_REAP=1`.
- No test passes or fails on elapsed time.

## Don't

- Don't seed a receipt at launch, add an expiry, or add a switch. The design [rejects each](attach-receipt.md#9-alternatives-considered).
- Don't put the receipt inside the pack tree or under `cache/`. Jails can see both.
- Don't widen the existing config-cache key to match the stamp, or to add host facts. It serves fresh launches too, and changing it is separate work.
- Don't touch the pack pin step. Its notices are [owed on every attach](../reference/report-tiers.md#why-its-this-way).

## Ships with

- **Trace attributes:** `receipt` and `receipt_reason` on both spans (r3 and r4).
- **Reference docs:** when this is built, the pack-tree and launch references gain the receipt's location and lifetime.
- **No** new config key, flag, CLI help, or migration.

## Blockers

None.
