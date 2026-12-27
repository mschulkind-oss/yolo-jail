---
title: "Plan: build the attach receipt"
date: 2026-12-25
status: accepted
stage: DECIDED
planning-actions: none
next: "Build r9: write the attach receipt"
depends-on:
  - attach-receipt.md
tags: [plan, performance, attach, packs, config, v0.25]
summary: "Ten serial tasks that build the attach receipt: measure, store, stamp, write, use it for packs, use it for the config check, cover every pack source, measure again, then store the loaded packs."
---

# Plan: build the attach receipt

**Status:** 2026-12-25. r1 is built. r2 is built as far as the file format, the reader and writer, the comparison, and removal with the tree (`4918170ff`). The rest of r2 moved on: gathering a stamp to [r8](#task-r8-gather-the-stamp) and [r6](#task-r6-stamp-every-pack-source), and storing packs to [r7](#task-r7-store-the-loaded-packs). Two builds of r3 stopped because it was too large. The second got through its first two steps, so r3 was narrowed to those and is built (`f93881caf`), and r8 is built (`2642cca76`). r9, r10, and r4 to r7 are not built.

**Written against:** `26d8bd076`, and r3 and r8 to r10 again against `8ec77f920`, 2026-12-25. **Design:** [`attach-receipt.md`](attach-receipt.md).

**Precedence:** the design wins on behavior, the tree wins on fact, and this file is advice. Never bend the code to match it. **Stop and report, without committing,** if a red test fails for another reason than the one given, a named symbol is gone, a named file holds someone else's changes, or the fix needs a file outside the task's scope.

**In one paragraph:** r1 names the costs inside the two slow spans. r2 adds the receipt file and the stamp comparison, used by nothing. r3 adds two helpers. r8 gathers the stamp, r9 writes the receipt, and r10 makes the pack check use it. Those three cover jails whose packs are simple to stamp, and still load the booted packs from disk. r4 adds the config verdict. r6 covers the remaining pack sources. r5 measures on a real jail. r7 stores the booted packs, so a match loads none. The tasks share files, so they land in this order: r1, r2, r3, r8, r9, r10, r4, r6, r5, r7. The numbers show when a task was added, not its place.

---

## Words used here

*Attach receipt*, *stamp*, *full path*, *verdict*, *config cache*, *launch record*, *repo-relative source*, *host fact*, *booted packs*, and *configured packs* are defined in the [design's word list](attach-receipt.md#1-words-used-here). A *seam* here is a package variable that a test replaces.

## Evidence

- The slow spans and the target gap are in the design's [measurement section](attach-receipt.md#8-what-this-will-and-will-not-reach). The recorded traces are in the [warm and attach plan](warm-and-attach-launch-speed-plan.md#evidence).
- The code named below was read at the commit above. An earlier review of this plan ran r1's test: it compiles and fails only because the four spans are missing. The Go blocks in r3 and r8 to r10 were type-checked against `8ec77f920` for Linux and macOS, with stubs for the functions those tasks only describe. None of them has been run, and the tests for r4, r6 and r7 have not been compiled, so each task starts by proving its own red.
- **Repo-relative sources:** `localCloneKey` and `localTreeFingerprint` stop at the pack's own directory. [`ResolvePack`](../../internal/config/packresolve.go) plans a clone's `//` sources from the manifest on disk, and [`planCommittedTree`](../../internal/packsrc/workingtree.go) then lists them at the branch tip.

**Read since the first version of this plan,** so a task can rely on it:

| Question | Answer | Used by |
| :--- | :--- | :--- |
| What `recordAndRetirePackLoopholes` ([`loopholeretire.go`](../../internal/cli/run/loopholeretire.go)) reads from the packs | Each pack's `Name`, and the last path element of `From` for each `loophole` contribution. It opens nothing in the pack's directory. It reads the config's `packs` list and the owners file itself, each time | r3, r10 |
| Which `YOLO_*` variables change on each launch | `WrapperStartNSEnv`, `jailtrace.Env`, `paths.LaunchInvocationEnv`, `paths.LaunchIDEnv` and `entrypoint.SessionIDEnv`. No read of them was found in `internal/config`, `internal/packload` or `internal/packsrc`. Hash every other one: a wrong guess there costs only a miss | r8 |
| Whether the launch lock is held when an attach calls `runningJailPackView` | Yes, for every container runtime. Its only caller is `attachExisting`, and all three calls to that come after `holdLaunchLock`. When the lock file cannot be opened, the launch goes on with `o.launchLock` nil | r9 |
| Whether `attachStagingFixture`'s config gets a config cache key | Yes, by reading. It selects two shipped packs and one `file://` pack, and `configCacheKey` can key all three | r9, r4 |
| Whether later steps need `o.shared` | No. Both readers fill it, or resolve their own, when it is nil | r4 |
| What `AllowPackSwitchErrors` reads | User config, the listed pack names, and what those packs declare. The body of `SelectedAllowPackFacts` was not read | r4 |

**Not read, so check before relying on it:** whether anything already serializes a loaded pack (r7).

If you find an input that the [stamp table](attach-receipt.md#41-the-rows) lacks, stop and report it. Adding a row changes the design.

## Map

| Path | Change | Task |
| :--- | :--- | :--- |
| `internal/cli/run/preflight.go` | Sub-spans, then the verdict lookup. TCB file | r1, r4 |
| `internal/cli/run/packtree.go` | Sub-spans, receipt removal in `discardPackTree`, then the lookup in `tryFastWarmAttachPacks` and the write in `runningJailPackView` | r1, r2, r9, r10, r6, r7 |
| `internal/cli/run/packs.go` | Sub-span around resolution in `configuredPacksForAttachDiff`. TCB file | r1 |
| `internal/cli/run/attachreceipt.go` | New: file format, stamp, comparison, read, write | r2, r8–r10, r4, r6, r7 |
| `internal/cli/run/attachreceipt_test.go` | New: every attach test below | r1, r2, r8–r10, r4, r6, r7 |
| `internal/cli/run/loopholeretire.go` | Let the loophole record be updated from stored names | r3 |
| `internal/cli/run/changetime_linux.go` and `changetime_darwin.go` | New: a file's change time, which each platform names differently | r8 |
| `internal/cli/run/scopedpackdiff_test.go`, `scopedpackgitrecord_test.go`, `scopedpackrecord_test.go`, `scopedpackrefresh_test.go` | Restore process-wide pack records with `t.Cleanup(packRecordScope())` in direct-staging tests | r8 |
| `internal/cli/run/packselection_test.go` | Snapshot and reset process-wide pack records in `packHome` so tests neither inherit nor leak staged records across shards | r9 |
| `internal/cli/run/run.go` | Two attributes on the `attach.fast_pack_path` span | r10 |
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

The traps about git, clones, fetched packs and `//` sources belong to r6. The two about plain JSON and `packdecl` types belong to r7. The rest apply from r8 on.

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

Suggested effort is medium for r1 to r3, r5 and r8 to r10, and high for r4, r6 and r7. Give r4 a separate review of the checks it skips.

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

If the fixture does not reach `outcome=fast`, stop and report: r9 and r10 depend on it.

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

**Built** (`4918170ff`): c1, c2 and c4, with the tests below. That commit adds no code that gathers a stamp or stores a pack. r8 and r6 gather the stamp, and r7 stores packs.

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
- **Scope:** `internal/config/sourcefiles.go`, `internal/config/sourcefiles_test.go`, `internal/cli/run/loopholeretire.go`, `internal/cli/run/loopholeretire_test.go`
- **Verify:** `go test -short ./internal/cli/run ./internal/config -run 'TestSourcesFiles|Loophole'`
- **Criteria:**
  - **c1:** a loaded config lists every file its load read, each with a hash of the bytes it read.
  - **c2:** the pack loophole record can be updated from names alone, with the same result as from the packs.
  - **c3:** no launch behaves differently.

**This task is now only the groundwork.** Two builders stopped on the whole reuse because it was too large, so it is four tasks: this one, [r8](#task-r8-gather-the-stamp) (gather the stamp), [r9](#task-r9-write-the-receipt) (write the receipt) and [r10](#task-r10-skip-pack-resolution-on-a-match) (use it). The heading keeps its old name because other records link to it. Build nothing from r8 to r10 here. The attach does not get faster until r10.

**1. The files a config load read.** All of `internal/config/sourcefiles.go`:

```go
package config

import (
	"crypto/sha256"
	"encoding/hex"
	"sort"
)

// SourceFile is one config file a load read: its path and the SHA-256 of the bytes it read.
type SourceFile struct{ Path, SHA256 string }

// Files lists every file s's load read, once each, sorted by path. A file that holds no keys is
// listed, because its root node names it. A nil Sources lists nothing.
func (s *Sources) Files() []SourceFile {
	if s == nil {
		return nil
	}
	nodes := map[*srcNode]bool{}
	files := map[SourceFile]bool{}
	var walk func(n *srcNode)
	walk = func(n *srcNode) {
		if n == nil || nodes[n] {
			return
		}
		nodes[n] = true
		for _, w := range n.writers {
			if w.file != nil {
				sum := sha256.Sum256(w.file.data)
				files[SourceFile{Path: w.file.path, SHA256: hex.EncodeToString(sum[:])}] = true
			}
		}
		for _, k := range n.keys {
			walk(k)
		}
		for _, e := range n.elems {
			walk(e)
		}
	}
	walk(s.root)
	out := make([]SourceFile, 0, len(files))
	for f := range files {
		out = append(out, f)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Path < out[j].Path || out[i].Path == out[j].Path && out[i].SHA256 < out[j].SHA256
	})
	return out
}
```

If hashing the same file at every node shows up as slow, keep the hash in a map keyed by `*srcFile`.

**2. The loophole record from names.** In `loopholeretire.go`:

```go
// packLoopholeNames is all the loophole record needs from one pack.
type packLoopholeNames struct {
	Pack      string
	Loopholes []string
}
```

- Add `loopholeNamesOf(packs []*packload.Pack) []packLoopholeNames`, built from `packLoopholes`. A pack that ships no loophole stays on the list, because retiring reads its name.
- Move the body of `recordAndRetirePackLoopholes` into `recordAndRetireLoopholeNames(names []packLoopholeNames)`, and have the old function call it with `loopholeNamesOf(packs)`. Its three callers do not change.
- Change `retireDepartedLoopholeState` and `recordPackLoopholeOwners` to take the names. Keep retiring before recording, and keep every comment that explains why.

**Tests first.** Red because `Files` and `recordAndRetireLoopholeNames` do not exist:

- `TestSourcesFilesListsEveryFileRead`: the user config, an include of it, the workspace config, the local config, and an include of each are listed with their hashes. So is a file that holds no keys, and a file whose every value a later file replaced. A missing include is not listed, and is once it exists.
- `TestLoopholeRecordFromNames`: the owners file ends the same from names as from packs, for a pack that ships a loophole, one that ships none, and one that left the config.

**Fence.** No change to how a config loads. Nothing in `packtree.go`, `run.go` or `attachreceipt.go`. No [`CODEOWNERS`](../../.github/CODEOWNERS) path, so no `TCB-Audit:` trailer.

**Commit.** `refactor(run): list the config files a load read and record loopholes by name`

### Task r8: Gather the stamp

- **After:** r3
- **Seat:** build
- **Waits on questions:** none
- **Scope:** `internal/cli/run/attachreceipt.go`, `internal/cli/run/changetime_linux.go`, `internal/cli/run/changetime_darwin.go`, `internal/cli/run/attachreceipt_test.go`, `internal/cli/run/scopedpackdiff_test.go`, `internal/cli/run/scopedpackgitrecord_test.go`, `internal/cli/run/scopedpackrecord_test.go`, `internal/cli/run/scopedpackrefresh_test.go`
- **Verify:** `go test -short ./internal/cli/run -run 'TestAttachReceipt|FuzzAttachReceiptRead|TestDirectScoped|TestPodmanMacHostModeDoesNotShareMacNetns|TestAPodmanClientFailureWhileTheJailRunsIsSaid' && GOOS=darwin go vet ./internal/cli/run`
- **Criteria:**
  - **c1:** changing any one input changes that input's row, and changes nothing when only a per-launch variable moves.
  - **c2:** a selection that this task cannot stamp exactly is reported as such.
  - **c3:** the four direct-staging scoped-pack tests restore process-wide pack records with `t.Cleanup(packRecordScope())`, so running them ahead of `TestPodmanMacHostModeDoesNotShareMacNetns` and `TestAPodmanClientFailureWhileTheJailRunsIsSaid` does not leak `corpus-chosen` skill registrations across tests.

Nothing calls the stamp code yet, so no launch changes. It runs no git and stores no pack; the [design](attach-receipt.md#31-built-in-steps) says why that is safe.

**Pre-existing test isolation leak in `internal/cli/run` (fix in scope here).** Four direct-staging scoped-pack tests call `o.stagePacks` and `o.prepareFreshSkillPayloads` without `Run`'s `packRecordScope()` bracket (`run.go`), leaving `corpus` skill sources (including duplicate `corpus-chosen` entries from `TestDirectScopedSameHandleRootsReplayAndCompareSeparately`) in process-wide `jailcontent`/`loopholes` state. When a leaking direct-staging test runs in the same test process ahead of `TestPodmanMacHostModeDoesNotShareMacNetns` (`sharednetwork_test.go`) or `TestAPodmanClientFailureWhileTheJailRunsIsSaid` (`stopreason_test.go`) without an intervening reset of `jailcontent.SetPackSkillDirs`, stale `corpus` skill registrations leak across tests (causing the `corpus-chosen` skill-name collision seen in prior runs):

- `TestDirectScopedSameHandleRootsReplayAndCompareSeparately` in `internal/cli/run/scopedpackdiff_test.go`
- `TestDirectScopedGitMixedRecordedRowsIgnoreDeletedSourceAndCache` in `internal/cli/run/scopedpackgitrecord_test.go`
- `TestDirectScopedPackRecordedAttachIgnoresDeletedSource` in `internal/cli/run/scopedpackrecord_test.go`
- `TestDirectScopedRefreshFailureKeepsAdvancedPinWithoutPublication` in `internal/cli/run/scopedpackrefresh_test.go`

Add `t.Cleanup(packRecordScope())` before `o.stagePacks` in each of those four tests (matching `packrecords.go` and existing direct-staging tests in `launchrecord_test.go`, `keeperhandoff_test.go`, and `keeperplancheck_test.go`). Do not raise a `trunk` obstacle for that `corpus-chosen` collision: gate replay on the base did not report `go-affected` red, and the four leaking test files are in scope here so the build fixes the leak directly.

**The two change-time files.** Copy [`internal/prune/changetime_linux.go`](../../internal/prune/changetime_linux.go) and its `_darwin` twin into `internal/cli/run`, and change only the package name and comment. The function is `statChangeTime(st *syscall.Stat_t) time.Time`.

**In `attachreceipt.go`:**

```go
// receiptLocalPack is what the local-packs row needs from one file:// entry.
type receiptLocalPack struct{ Name, Dir string }

// stampInputs is what gatherStamp cannot find by itself.
type stampInputs struct {
	CName, Tree string
	Files       []config.SourceFile // what the config load read
	Local       []receiptLocalPack
}

// stampablePacks keeps what the stamp needs of each entry, or returns false when one of them
// cannot be stamped by reading files alone.
func stampablePacks(entries []config.PackEntry) ([]receiptLocalPack, bool) {
	var out []receiptLocalPack
	for _, e := range entries {
		if e.Local != "" {
			return nil, false
		}
		if e.Embedded() {
			continue // the yolo row covers it
		}
		if !e.IsLocal() {
			return nil, false
		}
		dir := e.LocalPath
		if dir == "" {
			addr, err := packsrc.Parse(e.Source)
			if err != nil || addr.Path == "" {
				return nil, false
			}
			dir = addr.Path
		}
		dir = filepath.Join(dir, filepath.FromSlash(e.Subdir))
		if !isDir(dir) || len(packload.PlanRepoSourcesFromRoot(dir)) > 0 {
			return nil, false
		}
		out = append(out, receiptLocalPack{Name: e.Name, Dir: dir})
	}
	return out, true
}

// stampHash collects one row. bad is set by anything it could not read exactly.
type stampHash struct {
	h      hash.Hash
	newest *time.Time
	bad    *bool
}

func (s stampHash) text(parts ...string) {
	for _, p := range parts {
		fmt.Fprintf(s.h, "%d:%s|", len(p), p)
	}
}

// contents adds a file's path and bytes, or says it is absent.
func (s stampHash) contents(path string) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		s.text(path, "absent")
		return
	}
	fi, serr := os.Stat(path)
	if err != nil || serr != nil {
		*s.bad = true
		return
	}
	s.text(path, "present", string(b))
	s.seen(fi)
}

// identity adds a file's name, size, mode, times and inode.
func (s stampHash) identity(name string, fi os.FileInfo) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		*s.bad = true
		return
	}
	s.text(name, fmt.Sprint(fi.Size(), fi.Mode(), fi.ModTime().UnixNano(),
		statChangeTime(st).UnixNano(), st.Ino))
	s.seen(fi)
}

// seen keeps the newest change time, for the writer's rule about fresh files.
func (s stampHash) seen(fi os.FileInfo) {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		if c := statChangeTime(st); c.After(*s.newest) {
			*s.newest = c
		}
	}
}

// tree adds every file under dir, by fingerprintDir's rules: it follows links, skips .git and
// node_modules, and refuses a link cycle, a dangling link and more than 50,000 entries.
func (s stampHash) tree(dir, rel string, active map[string]bool, n *int) {
	real, err := filepath.EvalSymlinks(dir)
	if err != nil || active[real] {
		*s.bad = true
		return
	}
	active[real] = true
	defer delete(active, real)
	ents, err := os.ReadDir(dir)
	if err != nil {
		*s.bad = true
		return
	}
	for _, de := range ents {
		*n++
		p, r := filepath.Join(dir, de.Name()), path.Join(rel, de.Name())
		link := de.Type()&fs.ModeSymlink != 0
		fi, err := os.Stat(p)
		switch {
		case de.Name() == "node_modules" && (link || de.IsDir()), de.Name() == ".git" && de.IsDir():
			continue
		case err != nil || *n > 50000:
			*s.bad = true
			return
		}
		if link {
			target, err := os.Readlink(p)
			if err != nil {
				*s.bad = true
				return
			}
			s.text(r, "->", target)
		}
		if fi.IsDir() {
			s.text(r + "/")
			s.tree(p, r, active, n)
			continue
		}
		s.identity(r, fi)
	}
}

// gatherStamp reads every input of the pack check (design §4.1) and returns its rows, always the
// same nine in the same order, with the newest change time among the files it read. ok is false
// when an input could not be stamped exactly. A new input of the config check or the pack check
// must join it.
func (o *Options) gatherStamp(in stampInputs) (rows []receiptRow, newest time.Time, ok bool) {
	bad := config.InJail() && config.IsJailOwnWorkspace(o.Workspace)
	row := func(name string, fill func(s stampHash)) {
		s := stampHash{h: sha256.New(), newest: &newest, bad: &bad}
		fill(s)
		rows = append(rows, receiptRow{Name: name, Identity: hex.EncodeToString(s.h.Sum(nil))})
	}
	walk := func(s stampHash, dir string) {
		n := 0
		s.text(dir)
		s.tree(dir, "", map[string]bool{}, &n)
	}
	row("running-jail", func(s stampHash) {
		s.text(in.CName, o.Setup.Name, filepath.Base(in.Tree), readLiveLaunchID(in.CName))
	})
	row("booted-tree", func(s stampHash) {
		s.contents(filepath.Join(in.Tree, packload.PackTreeRecordName))
		s.contents(packTreeDigestsPath(in.Tree))
	})
	row("yolo", func(s stampHash) {
		embedded, ok := packload.EmbeddedHash()
		exe, err := version.ExecutablePath()
		if !ok || err != nil {
			bad = true
			return
		}
		fi, err := os.Stat(exe)
		if err != nil {
			bad = true
			return
		}
		s.text(version.CommitLabel(), version.StampLabel(), embedded)
		s.identity(exe, fi)
	})
	row("config", func(s stampHash) {
		merged, err := jsonx.DumpsCompact(o.stagingCfg)
		if err != nil {
			bad = true
			return
		}
		s.text(merged)
		for _, f := range in.Files {
			// Both what the load read and what is there now, so an edit in between shows.
			s.text(f.SHA256)
			s.contents(f.Path)
		}
		s.contents(config.WorkspaceFilePath(o.Workspace))
		s.contents(config.ImportedFilePath(o.Workspace))
	})
	row("locks", func(s stampHash) {
		s.contents(packsrc.LockPath(paths.UserConfigPath()))
		s.contents(packsrc.SkillsLockPath(paths.UserConfigPath()))
	})
	row("local-pack-dir", func(s stampHash) {
		if _, err := os.Lstat(paths.LocalPackDir()); errors.Is(err, fs.ErrNotExist) {
			s.text("absent")
			return
		}
		walk(s, paths.LocalPackDir())
	})
	row("local-packs", func(s stampHash) {
		for _, p := range in.Local {
			s.text(p.Name)
			walk(s, p.Dir)
		}
	})
	row("command-line", func(s stampHash) {
		profiles, err := json.Marshal(o.ProfileFlags()) // sorts its map's keys
		if err != nil {
			bad = true
			return
		}
		s.text(o.Workspace, string(profiles))
	})
	row("environment", func(s stampHash) {
		env := os.Environ()
		sort.Strings(env)
		for _, kv := range env {
			name, _, _ := strings.Cut(kv, "=")
			if stampedEnv(name) {
				s.text(kv)
			}
		}
	})
	return rows, newest, !bad
}

// stampedEnv reports whether the environment row covers name. The five it leaves out change on
// every launch, and neither check reads them.
func stampedEnv(name string) bool {
	switch name {
	case WrapperStartNSEnv, jailtrace.Env, paths.LaunchInvocationEnv, paths.LaunchIDEnv, entrypoint.SessionIDEnv:
		return false
	case "HOME":
		return true
	}
	return strings.HasPrefix(name, "YOLO_") ||
		strings.HasPrefix(name, "XDG_") && strings.HasSuffix(name, "_HOME")
}
```

Do not use `o.effectiveUseProfiles` for the command line. It needs the loaded packs and folds in the config's `profile` key, which the `config` row covers.

**Tests first.** Red because the package does not compile without `gatherStamp`:

```go
// receiptOptions is an attach's Options at the point where it checks its packs.
func receiptOptions(t *testing.T, ws string) (*Options, string) {
	t.Helper()
	var out bytes.Buffer
	o := dispatchOptions(t, ws, "podman", &out, &out, nil)
	cfg, ok := o.loadAndValidateConfig()
	if !ok {
		t.Fatalf("the config does not validate:\n%s", out.String())
	}
	o.stagingCfg = cfg
	o.Setup = setup.MustBuiltIn("podman-self")
	return o, yoloruntime.JailName(ws, "podman-self")
}

func stampNow(t *testing.T, o *Options, cname, tree string) []receiptRow {
	t.Helper()
	sp := o.loadSharedPacks()
	if sp == nil {
		t.Fatal("the pack entries did not load")
	}
	local, ok := stampablePacks(sp.entries)
	if !ok {
		t.Fatal("the fixture's packs are not stampable")
	}
	rows, _, ok := o.gatherStamp(stampInputs{CName: cname, Tree: tree, Files: o.configSources.Files(), Local: local})
	if !ok {
		t.Fatal("the fixture is not stampable")
	}
	return rows
}

func TestAttachReceiptStampSeesEachInput(t *testing.T) {
	appendTo := func(t *testing.T, p, s string) {
		t.Helper()
		b, err := os.ReadFile(p)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		overwrite(t, p, append(b, s...))
	}
	for _, tc := range []struct {
		row    string
		change func(t *testing.T, cname, tree, local string)
	}{
		{"", func(*testing.T, string, string, string) {}},
		{"", func(t *testing.T, _, _, _ string) { t.Setenv(paths.LaunchIDEnv, "another") }},
		{"running-jail", func(_ *testing.T, cname, _, _ string) { writeLiveLaunchID(cname, "another") }},
		{"booted-tree", func(t *testing.T, _, tree, _ string) { appendTo(t, packTreeDigestsPath(tree), "\n") }},
		{"config", func(t *testing.T, _, _, _ string) {
			p, _ := config.UserConfigFile()
			slurp(t, p)          // the fixture wrote it
			appendTo(t, p, "\n") // the merged value stays the same
		}},
		{"locks", func(t *testing.T, _, _, _ string) {
			appendTo(t, packsrc.SkillsLockPath(paths.UserConfigPath()), "\n")
		}},
		{"local-pack-dir", func(t *testing.T, _, _, _ string) {
			appendTo(t, filepath.Join(paths.LocalPackDir(), "notes.md"), "x")
		}},
		{"local-packs", func(t *testing.T, _, _, local string) {
			p := filepath.Join(local, "tree", "a.txt")
			fi, err := os.Stat(p)
			if err != nil {
				t.Fatal(err)
			}
			overwrite(t, p, []byte("b")) // same size
			if err := os.Chtimes(p, fi.ModTime(), fi.ModTime()); err != nil {
				t.Fatal(err)
			}
		}},
		{"environment", func(t *testing.T, _, _, _ string) { t.Setenv("YOLO_RECEIPT_TEST", "1") }},
	} {
		t.Run("changes "+tc.row, func(t *testing.T) {
			_, ws, tree, local := attachStagingFixture(t)
			o, cname := receiptOptions(t, ws)
			before := stampNow(t, o, cname, tree)
			tc.change(t, cname, tree, local)
			o, _ = receiptOptions(t, ws)
			if got := firstStampDifference(before, stampNow(t, o, cname, tree)); got != tc.row {
				t.Errorf("first difference = %q, want %q", got, tc.row)
			}
		})
	}
}
```

If a change above moves an earlier row too, or breaks the fixture, pick another change to the same input. Do not reorder the rows. Also required:

- `TestAttachReceiptStampSeesTheProfileFlag`: setting `o.ProfileName` changes `command-line`.
- `TestAttachReceiptStampSeesIncludes`: both a line moved in an included config file and a missing include that appears each change `config`.
- `TestAttachReceiptNeedsAStampableSelection`: `stampablePacks` refuses a fetched entry, an entry with `Local` set, a `file://` pack whose directory is missing, and one with a `//` source. `gatherStamp` refuses a dangling link in a pack.

The `yolo` row has no test here, because a test cannot change its own executable. Say so in the commit body.

**Fence.** Do not change `configCacheKey`, `fingerprintDir` or `localTreeFingerprint`. In the four `scopedpack*_test.go` files, add only `t.Cleanup(packRecordScope())`. Nothing outside the scope. No [`CODEOWNERS`](../../.github/CODEOWNERS) path, so no `TCB-Audit:` trailer.

**Commit.** `feat(run): gather the attach receipt's stamp`

### Task r9: Write the receipt

- **After:** r8
- **Seat:** build
- **Waits on questions:** none
- **Scope:** `internal/cli/run/attachreceipt.go`, `internal/cli/run/attachreceipt_test.go`, `internal/cli/run/packtree.go`, `internal/cli/run/packselection_test.go`, `internal/cli/run/testdata/fuzz/FuzzAttachReceiptRead/`
- **Verify:** `go test -short ./internal/cli/run -run 'TestAttachReceipt|FuzzAttachReceiptRead|TestAttachNamesReusableWork|PackTree|WarmAttach|EarlyAttach' && go test -short ./internal/cli/run -run '^Test(LaunchBannerQualifiesAGatedEnvVariable|AnApprovedLegacyWorkspaceLaunchesWithNoPrompt)$' -shuffle=2`
- **Criteria:**
  - **c1:** an attach that ran the full pack check leaves a receipt that reads back.
  - **c2:** it is written only under the launch lock, after the running tree is confirmed.
  - **c3:** a write that is skipped or fails changes nothing about the attach, and its reason is recorded.
  - **c4:** *(designer's decision [`AR-D14`](attach-receipt.md#decision-ledger), which the owner may overturn)* `packHome` in `internal/cli/run/packselection_test.go` restores process-wide pack records on cleanup via `t.Cleanup(packRecordScope())` and resets them on entry (`loopholes.ResetPackModules()`, `loopholes.ResetPackSupersessions()`, `jailcontent.SetPackSkillDirs(nil)`, `jailcontent.SetPackSkillTargets(nil)`, `jailcontent.SetLSPServers(nil)`), so `TestAnApprovedLegacyWorkspaceLaunchesWithNoPrompt` passes even after a test that leaves `loopholes.SetPackModules(...)` recorded (such as `TestLaunchBannerQualifiesAGatedEnvVariable`).

Nothing reads the receipt yet. Until r10 lands, each attach pays for two stamps and one more config load and gains nothing, so do not cut a release between the two.

**Pre-existing test isolation leak in `internal/cli/run` (fix in scope here; designer's decision [`AR-D14`](attach-receipt.md#decision-ledger), which the owner may overturn).** `tools/devgate` (`pkgshard.go` calling `partitionTests` in `shard.go` with `nil` weights) shards `./internal/cli/run` by lexicographically sorted round-robin, so adding r9's four tests to `attachreceipt_test.go` shifts shard membership and can place `TestAnApprovedLegacyWorkspaceLaunchesWithNoPrompt` (`legacyworkspacegrant_test.go`) after an existing test that either stages/adopts pack records without `packRecordScope()` or cleans up with `loopholes.SetPackModules(nil)` (which leaves `packModulesSet = true` in `internal/loopholes/discover.go`, suppressing the `HOME`-keyed lazy resolver `resolvePackLoopholeModules`). Because `packHome(t)` (`internal/cli/run/packselection_test.go`) only sets `HOME`, `TestAnApprovedLegacyWorkspaceLaunchesWithNoPrompt` inherits `packModulesSet = true` — and `Run`'s `packRecordScope()` (`run.go`) snapshots and preserves that polluted entry state — causing `loopholeScopeEnableProblems` (`internal/config/validate_loopholes.go`) to reject `host-processes` as `not installed on this machine`.

As the designer's chosen mechanism (which the owner may overturn) — rather than patching individual leaking tests across the package or raising a `trunk` obstacle — in `packHome(t)` (`internal/cli/run/packselection_test.go`), after `t.Setenv("HOME", home)`, add:

```go
t.Cleanup(packRecordScope())
loopholes.ResetPackModules()
loopholes.ResetPackSupersessions()
jailcontent.SetPackSkillDirs(nil)
jailcontent.SetPackSkillTargets(nil)
jailcontent.SetLSPServers(nil)
```

Import `github.com/mschulkind-oss/yolo-jail/internal/jailcontent` and `github.com/mschulkind-oss/yolo-jail/internal/loopholes`. `ResetPackModules()` and `ResetPackSupersessions()` clear the staged records, their `Set` flags, and their per-home caches while leaving the registered lazy resolvers intact; `t.Cleanup(packRecordScope())` restores the incoming snapshot on exit so `packHome` tests also stop leaking their own staged records to later tests. Verify the fix with the shuffled-pair command added to **Verify** above (also part of the designer's decision [`AR-D14`](attach-receipt.md#decision-ledger), owner-overridable). Do not raise a `trunk` obstacle for `TestAnApprovedLegacyWorkspaceLaunchesWithNoPrompt`: gate replay on the base did not report `go-affected` red under the base shard partition, and `internal/cli/run/packselection_test.go` is in scope here so the build fixes the isolation defect directly.

**1. What the receipt holds.** Add these fields to `attachReceipt`. The version stays 1, because no released yolo has written one.

```go
type attachReceipt struct {
	Stamp      []receiptRow
	Local      []receiptLocalPack
	Configured []packLoopholeNames    // each configured pack, for the loophole record
	Added      []string               // the difference, as packSetDiff
	Removed    []string
	Changed    []string
	Workspace  []receiptWorkspacePack // what noteWorkspacePacks prints
}

type receiptWorkspacePack struct {
	Name, File string
	Status     config.WorkspacePackStatus
}

// receiptUse is what one pack check did with the receipt. The zero value is "ineligible".
type receiptUse struct {
	Outcome string         // "hit" or "miss"
	Reason  string
	Owed    *attachReceipt // what a full check found and has not written yet
}
```

Give `packSetDiff` one unexported field, `receipt receiptUse`. `o.fastAttachDiff` then carries it to the write, and `fallbackFromFastAttach` already clears it. This avoids a new field on `Options` and a new return value.

**2. Three functions** in `attachreceipt.go`:

- `startReceipt(cname, tree string) (*attachReceipt, string)` takes the first stamp. It returns the reason `ineligible` when `o.EnvPacks != nil`, `o.OnlyPacks != nil`, `o.Sealed`, or `o.loadSharedPacks()` is nil, and `unstampable` when `stampablePacks` or `gatherStamp` refuses. Otherwise it returns a receipt holding `Stamp` and `Local`.
- `fill(configured []*packload.Pack, ws config.WorkspacePacksResult, diff packSetDiff) bool`, on `*attachReceipt`, adds the rest. It returns false when `diff.Unreadable` is not empty.
- `writeOwedReceipt(cname, tree string, owed *attachReceipt) string` returns `""`, or the first of these reasons that holds:

  | Reason | When |
  | :--- | :--- |
  | `unlocked` | `o.launchLock == nil`, or `o.launchLock.isClosed()` |
  | `config-cache` | `o.configCacheKey(o.stagingCfg, "")` returns false. Ignore the key |
  | `unstampable` | The second stamp fails, or its config load does |
  | the row's name | The second stamp differs from `owed.Stamp` |
  | `fresh` | The newest change time is less than 2 seconds before `receiptNow()` |
  | `too-large` | The encoded receipt is over `attachReceiptMaxBytes`. Check it in `writeAttachReceipt`, with an error of its own |
  | `write-failed` | `writeAttachReceipt` returned any other error |

  The second stamp uses `owed.Local`, and takes `Files` from a new load: `config.LoadConfigWithSourcesAndTrial(o.Workspace, true, func(string) {}, nil)`. Its merged value is still `o.stagingCfg`.

**3. In `tryFastWarmAttachPacks`,** call `startReceipt` just before the `load_booted` span. After the loophole record is updated, call `fill` with `configured.packs`, `wsRes` and `diff`, and set `diff.receipt`: `Outcome` is `miss`, `Reason` is what `startReceipt` returned, and `Owed` is set only when both succeeded.

**4. In `runningJailPackView`,** inside `if o.fastAttached && dir != "" && dir == fresh.root`, before the return:

```go
if owed := o.fastAttachDiff.receipt.Owed; owed != nil {
	o.fastAttachDiff.receipt.Owed = nil
	if reason := o.writeOwedReceipt(cname, dir, owed); reason != "" {
		o.Perf.Note("attach.receipt_write", reason)
	}
}
```

Every caller holds the launch lock here, on Podman and on Apple Container ([evidence](#evidence)).

**Tests first.** Red because no attach leaves a file:

```go
func laterReceiptClock(t *testing.T) {
	t.Helper()
	saved := receiptNow
	t.Cleanup(func() { receiptNow = saved })
	receiptNow = func() time.Time { return time.Now().Add(time.Hour) }
}

func TestAttachReceiptIsWrittenByAFullCheck(t *testing.T) {
	_, ws, tree, _ := attachStagingFixture(t)
	laterReceiptClock(t)
	traceOneAttach(t, ws, nil)
	got, reason := readAttachReceipt(tree)
	if reason != "" {
		t.Fatalf("the attach left no usable receipt: %s", reason)
	}
	if len(got.Stamp) != 9 || len(got.Local) != 1 || len(got.Configured) < 3 {
		t.Errorf("receipt = %+v, want nine rows, one local pack, and every configured pack", got)
	}
}

func TestAttachReceiptWriteRefusals(t *testing.T) {
	for _, tc := range []struct {
		want   string
		change func(t *testing.T, o *Options, tree, local string)
	}{
		{"", func(*testing.T, *Options, string, string) {}},
		{"unlocked", func(_ *testing.T, o *Options, _, _ string) { o.releaseLaunchLock() }},
		{"local-packs", func(t *testing.T, _ *Options, _, local string) {
			overwrite(t, filepath.Join(local, "tree", "a.txt"), []byte("changed"))
		}},
		{"fresh", func(_ *testing.T, _ *Options, _, _ string) { receiptNow = time.Now }},
	} {
		t.Run("reason "+tc.want, func(t *testing.T) {
			_, ws, tree, local := attachStagingFixture(t)
			laterReceiptClock(t)
			o, cname := receiptOptions(t, ws)
			o.holdLaunchLock(cname)
			t.Cleanup(o.releaseLaunchLock)
			owed, reason := o.startReceipt(cname, tree)
			if reason != "" {
				t.Fatal(reason)
			}
			tc.change(t, o, tree, local)
			if got := o.writeOwedReceipt(cname, tree, owed); got != tc.want {
				t.Errorf("reason = %q, want %q", got, tc.want)
			}
			if _, reason := readAttachReceipt(tree); (reason == "") != (tc.want == "") {
				t.Errorf("after %q the receipt reads %q", tc.want, reason)
			}
		})
	}
}
```

Also required:

- One more case in the table above: an include that appears after `startReceipt` gives `config`.
- `TestAttachReceiptNotStarted`: `startReceipt` says `ineligible` with `EnvPacks`, `OnlyPacks` or `Sealed` set.
- `TestAttachReceiptWriteFailureIsHarmless`: put a directory where the receipt belongs. `writeOwedReceipt` says `write-failed`, and an attach through `attachThroughRun` still succeeds. Do not test with an unwritable directory: a test running as root can write there.
- One more fuzz seed: a receipt with every field set.

**Fence.** In `packtree.go`, only the two places named and the new field. In `packselection_test.go`, only the `packHome` pack-record snapshot and reset (and its two imports). Nothing in `run.go`, `packs.go` or `preflight.go`. No change to `attach.check_contract`, `launch.prepare_pack_pins`, or any gate. No [`CODEOWNERS`](../../.github/CODEOWNERS) path, so no `TCB-Audit:` trailer.

**Commit.** `feat(run): write an attach receipt after a full pack check`

### Task r10: Skip pack resolution on a match

- **After:** r9
- **Seat:** build
- **Waits on questions:** none
- **Scope:** `internal/cli/run/attachreceipt.go`, `internal/cli/run/attachreceipt_test.go`, `internal/cli/run/packtree.go`, `internal/cli/run/run.go`
- **Verify:** `go test -short ./internal/cli/run -run 'TestAttachReceipt|FuzzAttachReceiptRead|TestAttachNamesReusableWork|Loophole|PackTree|WarmAttach|EarlyAttach'`
- **Criteria:**
  - **c1:** the second unchanged attach resolves no configured pack. It still loads the booted packs from the running jail's tree, once.
  - **c2:** a changed input or a damaged receipt gives a miss with its reason, and the full path runs.
  - **c3:** effects 1 to 4 of the [design's five](attach-receipt.md#52-the-pack-check) happen on a match, and the output equals the full path's.

**1. Look up.** Add to `attachreceipt.go`:

```go
// lookUpReceipt returns the receipt beside tree when every input it stamped is unchanged.
func (o *Options) lookUpReceipt(cname, tree string) (*attachReceipt, receiptUse) {
	if o.EnvPacks != nil || o.OnlyPacks != nil || o.Sealed {
		return nil, receiptUse{}
	}
	r, reason := readAttachReceipt(tree)
	if reason != "" {
		return nil, receiptUse{Outcome: "miss", Reason: reason}
	}
	now, _, ok := o.gatherStamp(stampInputs{CName: cname, Tree: tree, Files: o.configSources.Files(), Local: r.Local})
	if !ok {
		return nil, receiptUse{Outcome: "miss", Reason: "unstampable"}
	}
	if row := firstStampDifference(r.Stamp, now); row != "" {
		return nil, receiptUse{Outcome: "miss", Reason: row}
	}
	return &r, receiptUse{Outcome: "hit"}
}
```

**2. In `tryFastWarmAttachPacks`:**

- Call `lookUpReceipt` just before the `load_booted` span, and `startReceipt` only when it found nothing. When `startReceipt` says `ineligible` or `unstampable`, that replaces the lookup's reason. `ineligible` also clears the outcome.
- Load the booted packs in both cases, exactly as today.
- On a match, skip `configuredPacksForAttachDiff` and `diffPackSetsWithMeta`, then return early with the block below. `workspacePacks()` returns a `config.WorkspacePacksResult` whose `Outcomes` hold only the name, file and status, which is all `noteWorkspacePacks` reads. `diff(use)` returns a `packSetDiff` with the three stored lists and `receipt: use`. Its `Owed` is nil, so a match writes nothing.
- Every `return` after the lookup that carries a reason returns `packSetDiff{receipt: use}` instead of `packSetDiff{}`.

```go
if kept != nil {
	packload.MapSkillPayloadTargets(booted, skillPayloadReadingRoot(cname, rt, liveDir))
	adoptPackRecords(booted)
	o.noteWorkspacePacks(kept.workspacePacks())
	o.recordAndRetireLoopholeNames(kept.Configured)
	return stagedPacks{root: liveDir, packs: booted, briefings: quietPackBriefings(booted)}, kept.diff(use), ""
}
```

**3. In `run.go`,** add `receipt` and `receipt_reason` to both `fastSp.EndWith` calls, from `diff.receipt`. An empty outcome prints as `ineligible`. Leave `receipt_reason` out when it is empty.

**Tests first.** Red because there is no `receipt` attribute:

```go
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

func TestAttachReceiptMissTakesTheFullPath(t *testing.T) {
	for _, tc := range []struct {
		reason string
		change func(t *testing.T, tree, local string)
	}{
		{"unreadable", func(t *testing.T, tree, _ string) { overwrite(t, attachReceiptPath(tree), []byte("{")) }},
		{"local-packs", func(t *testing.T, _, local string) {
			overwrite(t, filepath.Join(local, "tree", "a.txt"), []byte("changed"))
		}},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			_, ws, tree, local := attachStagingFixture(t)
			laterReceiptClock(t)
			traceOneAttach(t, ws, nil)
			slurp(t, attachReceiptPath(tree)) // the first attach wrote it
			tc.change(t, tree, local)

			got := traceOneAttach(t, ws, nil)
			if a := got.attrs["attach.fast_pack_path"]; a["receipt"] != "miss" || a["receipt_reason"] != tc.reason {
				t.Fatalf("%v, want miss/%s", a, tc.reason)
			}
			if got.starts["attach.fast_pack_path.resolve_configured"] != 1 {
				t.Error("the miss did not take the full path")
			}
			if a := traceOneAttach(t, ws, nil).attrs["attach.fast_pack_path"]; a["receipt"] != "hit" {
				t.Errorf("the full path did not replace the receipt: %v", a)
			}
		})
	}
}
```

If the first attach reports another reason than `absent`, print it: it names the row or rule that got in the way. Also required:

- `TestAttachReceiptMatchesFullPathOutput`: with a workspace-selected pack and a config changed since the launch, attach twice and check that the second reports `hit`. Delete the receipt and attach again. Both print the same bytes, including the restart notice, and leave the same pack loophole record.
- `TestAttachReceiptIneligibleLaunch`: with `EnvPacks` set, the span says `ineligible` and no receipt is written.

If the attach never reports `hit` and you cannot see why, stop and report the reason the trace gives. Do not loosen a row.

**Integration.** `YOLO_NO_AUTO_IMAGE_REAP=1 go test ./integration -run 'TestAnAttachKeepsThePackTreeTheJailBootedWith|TestAttachDeliversTheSelectedProfile'` is worth running if this jail has a container runtime. It is not a condition for finishing: see [Gates](#gates).

**Fence.** No edits to `packs.go`, `preflight.go`, or any other [`CODEOWNERS`](../../.github/CODEOWNERS) path, so the commit needs no `TCB-Audit:` trailer. In `run.go`, only the two `EndWith` calls. No change to any gate.

**Commit.** `perf(run): skip pack resolution on an unchanged attach`

### Task r4: Reuse the config verdict

- **After:** r10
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

- **One merged value for both checks.** r8 reads it from `o.stagingCfg`, which is not set yet when the config check runs. Hash the value once, straight after the load, and use that hash in every stamp of this attach. Otherwise a step that changes the config map in between makes the two checks disagree.
- **Take the first stamp there too,** before either check, as the [design](attach-receipt.md#41-the-rows) asks. The pack check still gathers its own when it compares.
- **The write stays where r9 put it.** Write only when both checks ran in full, or one ran in full and the other matched. When the config check ran in full but the pack check matched, the pack results come from the receipt that was read.

**Fence.** Nothing in `internal/config`. The early config approval stays as it is.

**Commit.** `perf(run): reuse a clean config check when nothing changed`, with a `TCB-Audit:` trailer naming `TestAttachReceiptNeverStoresARefusal` and `TestAttachReceiptConfigEditIsRechecked`.

### Task r6: Stamp every pack source

- **After:** r4
- **Seat:** build
- **Waits on questions:** none
- **Scope:** `internal/packsrc/existingcommits.go`, `internal/packsrc/existingcommits_test.go`, `internal/cli/run/attachreceipt.go`, `internal/cli/run/attachreceipt_test.go`, `internal/cli/run/packtree.go`
- **Verify:** `go test -short ./internal/cli/run ./internal/packsrc -run 'TestAttachReceipt|FuzzAttachReceiptRead|TestExistingCommits|TestAttachNamesReusableWork|WarmAttach|EarlyAttach'`
- **Criteria:**
  - **c1:** a jail with a fetched pack, or with a `local` clone whose copy runs, matches on its second unchanged attach.
  - **c2:** the rows for local packs and clones change when a repo-relative source changes.
  - **c3:** a match runs no more than one git call per mirror and one per clone, and marks each fetched checkout as used.

**Build it in this order, as one commit.**

1. **The commits the mirrors name now.** In `internal/packsrc/existingcommits.go`, add two exported methods on `*Store`:
   - One takes a list of addresses and returns each one's commit, or empty when the mirror does not have it. It gives `storeCommit`'s answer: the commit this process already decided, else the ref as written, then as a branch, then as a tag. It runs one git call per mirror, through `revParseBatch`, and fetches and writes nothing.
   - One marks the checkout of a commit as used, through `touchTreeMeta`.
2. **Two more rows,** `clones` and `fetched`, after r8's nine. Always return both, even when empty. Follow the [stamp table](attach-receipt.md#41-the-rows) and the unstampable list under it. In the receipt, store what each entry's row needs, because `Local` and `LocalDirty` do not survive JSON.
3. **Repo-relative sources,** for `file://` packs with a `subdir` and for clones, by the [design's rules](attach-receipt.md#42-sources-outside-the-packs-directory). Work the paths out from the manifest when writing, and take them from the receipt when comparing. Remove r8's rule that such a pack is unstampable.
4. **On a match,** mark each fetched checkout as used, beside the other effects in `tryFastWarmAttachPacks`.

The receipt's version does not change. An older receipt has fewer rows, so it gives one miss and is replaced.

**Tests first.** Red because each of these packs is `unstampable` until now:

- `TestAttachReceiptMatchesEveryPackSource`: one subtest for a fetched pack and one for a clone whose copy runs. The first attach writes a receipt, the second reports a match, and the fetched checkout's last-used record moves.
- `TestExistingCommitsMatchesResolveExisting`: for a branch, a tag, a full commit id, and a missing ref, the answer is the commit `ResolveExisting` gives, or empty where it refuses. The call leaves the last-used record alone, and the marking method updates it.
- `TestAttachReceiptStampSeesEachInput`: add cases for the two new rows: a branch that moved in the mirror, and a commit in the clone.
- `TestAttachReceiptMissesOnRepoRelativeEdit`: after a match, commit an edit under a clone's `//` directory outside the pack's directory. The next attach reports a miss on `clones`, resolves the packs, and prints the same restart notice as an attach whose receipt was deleted. Do the same for a `file://` pack with a `subdir`, on `local-packs`.
- `TestAttachReceiptNeedsAStampableSelection`: replace r8's cases with a clone set to `dirty = true`, a fetched pack whose checkout is not complete, and the two removals in the table below.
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

**Change.** First run `YOLO_NO_AUTO_IMAGE_REAP=1 go test ./integration -run Attach`, and stop if it fails. Then run `just build-dev-bundle`, then call the launcher it prints by absolute path from a throwaway workspace. Launch once with trace recording on. From a second terminal attach four times: the first writes the receipt, the next three are the sample. Read them with `yolo trace list` and `yolo trace show`. Record the commit, trace ids, machine load, and `podman info --format '{{.Host.Security.Rootless}}'`. Label nested-jail times as nested.

**Fence.** No code. In the speed design, change only its *Measured attach* paragraph. In the attach receipt design, change only its status and ledger. A missed target is a result to record.

**Commit.** `docs(design): record attach receipt measurements`

#### Measured attach after r6

- **Prerequisite:** `YOLO_NO_AUTO_IMAGE_REAP=1 TMPDIR=/tmp go test -mod=vendor -count=1 -v ./integration -run Attach` passed (`ok github.com/mschulkind-oss/yolo-jail/integration 193.521s`, 7/7 attach integration tests green after fixing `openLiveBrokers` symlinked-store matching in `19d837fd4`).
- **Environment (nested jail):** commit `c0335f7a07b82cd94a431ee8d8bed65db176b6fb` (after `c0335f7a0` enabled attach receipts inside nested containers and stamped `inContainer`), `podman info --format '{{.Host.Security.Rootless}}'` = `false`, machine load `47.83, 65.51, 68.58`, isolated throwaway workspace and `HOME` with 7 shipped packs (`claude`, `pi`, `git`, `github`, `guardrails`, `aws`, `mcp-auth`; no explicit `setup` key, so `launch.probe.config` used `fastpath=hit` with `receipt=ineligible`). Because this ran in a nested Podman-in-Podman jail on a loaded host, every number below is a **nested-jail** measurement, not a host measurement.
- **Traces (1 write + 3 matching attaches):**
  - Attach #1 (writes receipt): `25ae09c9885e2eb7c481817d4eba7d8d` — `375.1 ms` to `child.spawned` (`attach.fast_pack_path` `12.3 ms`, `receipt=miss`, `receipt_reason=absent`; `load_booted` `8.4 ms`).
  - Attach #2 (match): `124a6f53e366152a264646febbaf21d9` — `295.8 ms` to `child.spawned` (`attach.fast_pack_path` `10.0 ms`, `receipt=hit`; `load_booted` `7.2 ms`).
  - Attach #3 (match): `b2689d27efbf5c5b7dd2a975b67fd7b5` — `264.3 ms` to `child.spawned` (`attach.fast_pack_path` `10.2 ms`, `receipt=hit`; `load_booted` `5.8 ms`).
  - Attach #4 (match, median): `252b71c7903a84ff9768c1187d2c11a8` — **`270.6 ms`** to `child.spawned` (`attach.fast_pack_path` `8.6 ms`, `receipt=hit`; `load_booted` `6.1 ms`).
- **Comparison against r1's baseline:** Median time to `child.spawned` across the three matching attaches is **270.6 ms** (nested) vs **624 ms** (nested, 13 packs) at `808a15efe` in [the speed plan's baseline](warm-and-attach-launch-speed-plan.md#measured-attach-after-s1s3). The **`< 500 ms` attach target is met** (with `229 ms` headroom even under nested Podman and load 48).
- **Remaining `load_booted` cost (what r7 can remove):** Median `attach.fast_pack_path.load_booted` across the three matching attaches is **`6.1 ms`** (`7.2 ms`, `5.8 ms`, `6.1 ms`).
- **Largest remaining spans before `child.spawned` (median trace `252b71c7903a84ff9768c1187d2c11a8`):** `launch.early_attach` (`55.1 ms`, including `launch.reap_orphaned_jails` `22.0 ms`), `launch.probe.ensure_storage` (`28.8 ms`), `launch.refresh_jail_briefings` (`25.9 ms`), `attach.check_contract` (`24.3 ms`), `launch.select_home` (`22.7 ms`), `process.pre_collector` (`20.4 ms`), `launch.channel` (`16.8 ms`), `launch.probe.config` (`14.6 ms`).

### Task r7: Store the loaded packs

- **After:** r5
- **Seat:** build
- **Waits on questions:** none
- **Scope:** `internal/packdecl/receiptcodec.go`, `internal/packdecl/receiptcodec_test.go`, `internal/packload/receiptcodec.go`, `internal/packload/receiptcodec_test.go`, `internal/cli/run/attachreceipt.go`, `internal/cli/run/attachreceipt_test.go`, `internal/cli/run/packtree.go`, `internal/cli/run/testdata/fuzz/FuzzAttachReceiptRead/`
- **Verify:** `go test -short ./internal/cli/run ./internal/packload ./internal/packdecl -run 'TestAttachReceipt|FuzzAttachReceiptRead|TestReceiptCodec|WarmAttach|EarlyAttach'`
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
- `TestAttachReceiptStampSeesEachInput`: add a case for `skill-payloads`.

**Fence.** No change to the authoring JSON of any manifest type. No edits to `packs.go`, `preflight.go`, or `loadPackTree`.

**Commit.** Step 3: `perf(run): load no pack on an unchanged attach`. Put `load_booted` before and `attach.fast_pack_path` before and after in the body, measured as in r5.

## Gates

- `TestLaunchPackCheckOfAnUnmovedPackIsSilent` fails in lanes whose git wrapper refuses `core.hooksPath`. That is the wrapper, not this work.
- Integration tests run serially, with `YOLO_NO_AUTO_IMAGE_REAP=1`. They need a container runtime, which a build jail may lack, so no build task has them in its **Verify**. After r10, r6 and r7, run `go test ./integration -run Attach` if `podman info` works, and say in the commit body whether it ran. [CI runs the whole suite](../../AGENTS.md#testing--workflow) on every push, and r5 runs these tests before it measures.
- No test passes or fails on elapsed time.

## Don't

- Don't seed a receipt at launch, add an expiry, or add a switch. The design [rejects each](attach-receipt.md#9-alternatives-considered).
- Don't put the receipt inside the pack tree or under `cache/`. Jails can see both.
- Don't widen the existing config-cache key to match the stamp, or to add host facts. It serves fresh launches too, and changing it is separate work.
- Don't touch the pack pin step. Its notices are [owed on every attach](../reference/report-tiers.md#why-its-this-way).

## Ships with

- **Trace attributes:** `receipt` and `receipt_reason` on both spans (r10 and r4).
- **Reference docs:** when this is built, the pack-tree and launch references gain the receipt's location and lifetime.
- **No** new config key, flag, CLI help, or migration.

## Blockers

None.
