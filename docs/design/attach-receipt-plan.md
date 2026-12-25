---
title: "Plan: build the attach receipt"
date: 2026-12-25
status: accepted
stage: DECIDED
planning-actions: none
next: "Build r3: finish the stamp and the pack codec, then reuse the packs on a match"
depends-on:
  - attach-receipt.md
tags: [plan, performance, attach, packs, config, v0.25]
summary: "Five serial tasks that build the attach receipt: measure, store, use it for packs, use it for the config check, then measure again."
---

# Plan: build the attach receipt

**Status:** 2026-12-25. r1 is built. r2 is built as far as the file format, the reader and writer, the comparison, and removal with the tree (`4918170ff`). The rest of r2, which is gathering a stamp and storing packs, moved into [r3](#task-r3-reuse-the-packs-on-an-exact-match). r3 to r5 are not built.

**Written against:** `26d8bd076`, and r3 again against `4918170ff`, 2026-12-25. **Design:** [`attach-receipt.md`](attach-receipt.md).

**Precedence:** the design wins on behavior, the tree wins on fact, and this file is advice. Never bend the code to match it. **Stop and report, without committing,** if a red test fails for another reason than the one given, a named symbol is gone, a named file holds someone else's changes, or the fix needs a file outside the task's scope.

**In one paragraph:** r1 names the costs inside the two slow spans. r2 adds the receipt file and the stamp comparison, used by nothing. r3 gathers the stamp, stores packs, and makes the pack check write and reuse the receipt. r4 adds the config verdict. r5 measures on a real jail. The tasks share files, so they land in this order.

---

## Words used here

*Attach receipt*, *stamp*, *full path*, *verdict*, *config cache*, *launch record*, *repo-relative source*, *host fact*, *booted packs*, and *configured packs* are defined in the [design's word list](attach-receipt.md#1-words-used-here). A *seam* here is a package variable that a test replaces.

## Evidence

- The slow spans and the target gap are in the design's [measurement section](attach-receipt.md#8-what-this-will-and-will-not-reach). The recorded traces are in the [warm and attach plan](warm-and-attach-launch-speed-plan.md#evidence).
- The code named below was read at the commit above. An earlier review of this plan ran r1's test: it compiles and fails only because the four spans are missing. The tests for r2 to r4 have not been compiled or run, so each task starts by proving its own red.
- **Repo-relative sources:** `localCloneKey` and `localTreeFingerprint` stop at the pack's own directory. [`ResolvePack`](../../internal/config/packresolve.go) plans a clone's `//` sources from the manifest on disk, and [`planCommittedTree`](../../internal/packsrc/workingtree.go) then lists them at the branch tip.

**Not read, so check before relying on it:**

| Fact | Needed by |
| :--- | :--- |
| What `recordAndRetirePackLoopholes` ([`loopholeretire.go`](../../internal/cli/run/loopholeretire.go)) reads from the packs it is given. A configured clone's pack directory is a temporary copy that is already gone when it runs today | r3 |
| Whether anything already serializes a loaded pack | r3 |
| Which `YOLO_*` variables carry per-launch timing or trace ids, beyond `WrapperStartNSEnv`. Start with `paths.LaunchInvocationEnv` and `jailtrace.Env`, both listed in [`unknownlaunchenv.go`](../../internal/cli/run/unknownlaunchenv.go) | r3 |
| Whether the launch lock is held when each container runtime's attach calls `runningJailPackView` | r3 |
| What `AllowPackSwitchErrors` reads. If it reads anything but config files and the packs, keep running it on a match and report that | r4 |
| Whether `attachStagingFixture`'s config gets a config cache key, so a second attach there reads the cache | r3, r4 |
| Whether later steps need `o.shared`, which `loadSharedPacks` fills while the cache key is built and a match leaves empty | r4 |

If one of these turns out to be an input that the [stamp table](attach-receipt.md#41-the-rows) lacks, stop and report it. Adding a row changes the design.

## Map

| Path | Change | Task |
| :--- | :--- | :--- |
| `internal/cli/run/preflight.go` | Sub-spans, then the verdict lookup. TCB file | r1, r4 |
| `internal/cli/run/packtree.go` | Sub-spans, receipt removal in `discardPackTree`, pack reuse in `tryFastWarmAttachPacks` | r1–r3 |
| `internal/cli/run/packs.go` | Sub-span around resolution in `configuredPacksForAttachDiff`. TCB file | r1 |
| `internal/cli/run/attachreceipt.go` | New: file format, stamp, comparison, read, write | r2–r4 |
| `internal/cli/run/attachreceipt_test.go` | New: every test below | r1–r4 |
| `internal/packdecl/receiptcodec.go` and its test | New: lossless wire codec for `Manifest` and `Contribution` (`json:"-"` fields, `AutonomyPosture` unexported fields, `OptionDefault`) | r3 |
| `internal/packload/receiptcodec.go` and its test | New: encode and decode one loaded pack, unexported fields included | r3 |
| `internal/config/sourcefiles.go` and its test | New: the files a config load read | r3 |
| `internal/packsrc/existingcommits.go` and its test | New: the commits the mirrors name now, and marking a checkout used | r3 |
| `internal/cli/run/run.go` | Write the receipt under the launch lock | r3 |
| [`warm-and-attach-launch-speed.md`](warm-and-attach-launch-speed.md) | Its *Measured attach* paragraph | r5 |

## Reuse

- **Span helpers and trace reading:** `o.withPhase`, `recordingOn`, and `readLaunchTrace`, as [`hostgapspans_test.go`](../../internal/cli/run/hostgapspans_test.go) uses them.
- **Attach fixtures:** `attachStagingFixture(t)` and `attachThroughRun(t, ws, func(o *Options){…})`.
- **Fingerprints:** `fingerprintDir` in [`packfastpath.go`](../../internal/cli/run/packfastpath.go) has the entry limit, link-cycle and dangling-link refusals the design wants. Add change time and inode for the receipt without altering the existing cache key.
- **Not enough on their own:** `localTreeFingerprint` and `localCloneKey`, same file. Both stop at the pack's own directory. Take the record checks from `localCloneKey`, then add the [repo-relative sources](attach-receipt.md#42-sources-outside-the-packs-directory).
- **Repo-relative paths:** `packload.PlanRepoSourcesFromRoot(root)` lists them, sorted, from the manifest alone. Call it when gathering a stamp to write, on the directory `ResolvePack` uses. When comparing, use the stored list.
- **Atomic write:** the temporary-file-then-rename shape in `writeConfigCache`, same file.
- **Batched git reads:** `revParseBatch` in [`store.go`](../../internal/packsrc/store.go) answers many refs in one git call. It is unexported, so r3's `packsrc` helper wraps it. Use one call per mirror.
- **Checkout check:** `TreeComplete` in the same file is exported and reads no git.
- **Effective pack list:** `o.loadSharedPacks()` in `packfastpath.go` returns the entries and keeps them for the launch. `configuredPacksForAttachDiff` does not return them.
- **Whether the config cache can key a config:** the second result of `o.configCacheKey`, same file.
- **A clone's launch record:** `LoadLocalCopyRecord`, exported from `packsrc`. `gitReadOnly` in `packfastpath.go` runs the read-only git calls a clone needs.

## Traps

- **`git rev-parse <ref>:<path>` hides a mode change.** For a single file it gives only the content's id, so a commit that makes the file executable looks equal. Use one `git ls-tree` call, run from the clone's top as `planCommittedTree` does, for the pack's directory and every repo-relative path, and keep mode, type and id. For the whole repository, use the root tree's id.
- **`ls-tree` says nothing about a missing path.** Compare the paths it returned with the paths asked for. A missing one is `unstampable`.
- **A clone's manifest is read from disk even when its committed copy runs.** Stamp the file on disk as well as the tree at the branch tip.
- **Plain JSON loses pack data without an error.** `packdecl.Manifest`, `packdecl.Contribution`, and nested types have `json:"-"` fields, `packdecl.AutonomyPosture` has unexported `configLocations`/`configReplaces` slices, `packdecl.OptionDefault` has custom `UnmarshalJSON` without `MarshalJSON`, and `packload.Pack` has four unexported fields (`projectionSource`, `sourcedSkills`, `origDecl`, `embeddedMetadata`). Split the codec across `internal/packdecl` (lossless `Manifest`/`Contribution` wire structs) and `internal/packload` (`Pack` and its unexported fields), and avoid `omitempty` on slice/map wire fields so `nil` vs empty stays `reflect.DeepEqual`.
- **Some `packdecl` types change their own value in JSON.** Without `omitempty`, a nil `NameList` or `SlotTargets` is written as `null` and read back as a list holding one empty string. `EnvNames` refuses an empty list, `ContributionReads` turns an empty list into nil, and `DirectoryEntry` drops `UnknownFields`. Give the wire structs plain slices and fields instead of these types. Store `json.RawMessage` fields such as `AutonomyPosture.Config` and `PostureList.Add` as `[]byte`, because `encoding/json` compacts a raw message and turns a nil one into `null`.
- **Test fixtures are seconds old.** The design's 2-second rule would refuse every receipt in a test. The clock is a seam, `receiptNow`; set it forward and never sleep.
- **A hash of every environment variable never matches.** The wrapper's start time changes on each launch.
- **`launch.probe.config` ends before the launch lock is taken.** Do not carry its match into the pack check. Compare again.
- **Both pack sets are needed on a match.** The loophole record takes the configured packs, the rest takes the booted ones. The packs are the same, but their paths differ.
- **The live record holds a bare tree name.** Join it to `paths.PackTreeRoot(cname)`.
- **Resolving a fetched pack also marks its checkout as used.** `ResolveExisting` writes the last-used record, so a match that skips it must write that record itself. The function that writes it, `touchTreeMeta`, is unexported.
- **A pack entry loses its clone in JSON.** `config.PackEntry`'s `Local` and `LocalDirty` are `json:"-"`. Store what the stamp needs from each entry in a struct of the receipt's own.
- **A pack with no ref follows its lock pin, not the mirror.** The lock row covers its commit. Check only that its checkout is complete.
- **`discardPackTree` removes each sidecar by name.** A new sidecar it does not know about is left behind.
- **`runningJailPackView` can compute the comparison again.** It skips that only when the attach took the fast path with the same tree. A match must keep that true.

## Tasks

Every code task runs its **Verify** command, then `gofmt -l internal/cli/run internal/packload internal/packdecl internal/packsrc internal/config`, commits, and runs `just done` once.

Suggested effort is medium for r1 and r2, and high for r3 to r5. Give r4 a separate review of the checks it skips.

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
  - **c3:** moved to [r3](#task-r3-reuse-the-packs-on-an-exact-match), as its c5.
  - **c4:** `discardPackTree` removes the receipt.
  - **c5:** moved to r3, as its c6.

**Built** (`4918170ff`): c1, c2 and c4, with the tests below. That commit adds no code that gathers a stamp or stores a pack, so both are part of r3.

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
- **Scope:** `internal/cli/run/packtree.go`, `internal/cli/run/run.go`, `internal/cli/run/attachreceipt.go`, `internal/cli/run/attachreceipt_test.go`, `internal/cli/run/testdata/fuzz/FuzzAttachReceiptRead/`, `internal/packdecl/receiptcodec.go`, `internal/packdecl/receiptcodec_test.go`, `internal/packload/receiptcodec.go`, `internal/packload/receiptcodec_test.go`, `internal/config/sourcefiles.go`, `internal/config/sourcefiles_test.go`, `internal/packsrc/existingcommits.go`, `internal/packsrc/existingcommits_test.go`
- **Verify:** `go test -short ./internal/cli/run ./internal/packload ./internal/packdecl ./internal/config ./internal/packsrc -run 'TestAttachReceipt|FuzzAttachReceiptRead|TestReceiptCodec|TestSourcesFiles|TestExistingCommits|TestAttachNamesReusableWork|WarmAttach|EarlyAttach' && YOLO_NO_AUTO_IMAGE_REAP=1 go test ./integration -run Attach`
- **Criteria:**
  - **c1:** the second unchanged attach loads no booted manifest and resolves no pack.
  - **c2:** changing any stamp row gives a miss naming that row, and the full path runs.
  - **c3:** the five effects in the [design](attach-receipt.md#52-the-pack-check) happen on a match, and the output equals the full path's.
  - **c4:** the receipt is written only under the launch lock, after the running tree is confirmed.
  - **c5:** a pack that does not decode to an equal value is refused at write time.
  - **c6:** the rows for local packs and clones change when a repo-relative source changes.

**What is on the tree at the start.** [`attachreceipt.go`](../../internal/cli/run/attachreceipt.go) holds `attachReceipt` with only a `Stamp`, the reader and writer, `firstStampDifference`, and the `receiptNow` clock, which nothing reads yet. Nothing gathers a stamp, nothing stores a pack, and nothing calls the reader or writer. That is the expected start and not a reason to stop: this task builds all of it.

**Build it in this order, as one commit.** Parts 1 to 3 do not depend on each other. Do not land a part alone: c1 to c4 need all five.

1. **The pack codec.** Put lossless `Manifest` and `Contribution` wire encoding in `internal/packdecl/receiptcodec.go`. It keeps every `json:"-"` field, `AutonomyPosture`'s unexported `configLocations` and `configReplaces`, and `OptionDefault`, without changing the authoring JSON tags. Put `Pack` encoding in `internal/packload/receiptcodec.go`. For `Pack`'s four unexported fields, follow the [design](attach-receipt.md#3-what-the-receipt-holds-and-where-it-lives):
   - `origDecl` and `sourcedSkills`: encode in full.
   - `projectionSource`: store only when it is nil or `reflect.DeepEqual` to `os.DirFS(p.Root)`, and reopen it with `os.DirFS`. Refuse any other `fs.FS`.
   - `embeddedMetadata`: store only when it is nil or a path-backed `ReadSelectedPackPath` binding: `selectedRoot != ""`, `fsys` equals `os.DirFS(selectedRoot)`, `selectedFS` is `*selectedPathFS`, and `loadedDecl == p.Decl`. Refuse any other binding, including the `embed.FS` one from `ReadSelectedPackFS`.
2. **The files a config load read.** In `internal/config/sourcefiles.go`, add a method on `*Sources` that returns each file's path and a SHA-256 of its bytes, once each and in a stable order. `FileLabels` in [`sources.go`](../../internal/config/sources.go) walks the same record, but returns display labels in map order. A nil `Sources` returns an empty list. The attach's own record is `o.configSources`, set before the pack check runs.
3. **The commits the mirrors name now.** In `internal/packsrc/existingcommits.go`, add two exported methods on `*Store`:
   - One takes a list of addresses and returns each one's commit, or empty when the mirror does not have it. It gives `storeCommit`'s answer: the commit this process already decided, else the ref as written, then as a branch, then as a tag. It runs one git call per mirror, through `revParseBatch`, and fetches and writes nothing.
   - One marks the checkout of a commit as used, through `touchTreeMeta`.
4. **Gathering the stamp.** In `attachreceipt.go`, keep gathering (reads files, runs git) apart from comparing (pure). It covers every row in the [stamp table](attach-receipt.md#41-the-rows) and returns `unstampable` for every case listed under it. When comparing, take the pack list and the repo-relative paths from the stored receipt. When writing, take them from `o.loadSharedPacks()` and the manifests. The [config row](attach-receipt.md#44-how-the-config-row-is-gathered) has its own rules.
5. **Reading and writing the receipt.** See **Change** below.

These helper names, and the two new file names in parts 2 and 3, are the designer's suggestions. If you rename a file, keep it in the same package.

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
	for _, name := range []string{
		"attach.fast_pack_path.load_booted",
		"attach.fast_pack_path.resolve_configured",
	} {
		if second.starts[name] != 0 {
			t.Errorf("%s ran %d times on a match", name, second.starts[name])
		}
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

Also required for parts 1 to 4, using each package's own fixtures:

- `TestReceiptCodecKeepsEveryEmbeddedPack`: every pack from `packload.Embedded()` decodes to a `reflect.DeepEqual` value. Add cases for `origDecl`, `sourcedSkills`, a path-backed `projectionSource` (`os.DirFS(p.Root)`), and a path-backed `embeddedMetadata` (`ReadSelectedPackPath`).
- `TestReceiptCodecRefusesWhatItCannotKeep`: three packs are refused: an `embed.FS`-backed one from `ReadSelectedPackFS`, one whose `projectionSource` comes from `os.OpenRoot` (as a fetched pack selected with `skills` has), and one with an `fstest.MapFS` `projectionSource`.
- `TestSourcesFilesListsEveryFileRead`: the user config, an include of it, the workspace config, the local config, and an include of each are listed with their hashes. So is a file that holds no keys, and a file whose every value a later file replaced. A missing include is not listed, and is once it exists.
- `TestExistingCommitsMatchesResolveExisting`: for a branch, a tag, a full commit id, and a missing ref, the answer is the commit `ResolveExisting` gives, or empty where it refuses. The call leaves the last-used record alone, and the marking method updates it.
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

Also required for part 5:

- `TestAttachReceiptMissesOnEachStampRow`: one subtest per row of the design's stamp table. Each changes only that input after a match and expects its row name. Include an edit that keeps the size and restores the modification time, a line moved in an included config file, and a missing include that appears.
- `TestAttachReceiptMissesOnRepoRelativeEdit`: after a match, commit an edit under a clone's `//` directory outside the pack's directory. The next attach reports a miss on the clone row, resolves the packs, and prints the same restart notice as an attach whose receipt was deleted. Do the same for a `file://` pack with a `subdir`.
- `TestAttachReceiptMatchesFullPathOutput`: with a workspace-selected pack and a config changed since the launch, output is the same with and without a receipt.
- `TestAttachReceiptNotWritten`: one subtest for each ineligible launch in the [design](attach-receipt.md#54-launches-that-neither-read-nor-write-one), plus a file changed between the two stamps, an include that appeared between them, a fresh file, and a different running tree under the lock.
- `TestAttachReceiptWriteFailureIsHarmless`: an unwritable directory still attaches, and the trace names the reason.

**Change.** In `tryFastWarmAttachPacks`, look up the receipt after the running tree is known and before `loadPackTree`. On a match, enter the existing sequence at the point after the comparison, and mark each fetched checkout used. On a miss, take the first stamp before `loadPackTree` and keep the full path's result in memory.

Write it once the launch lock is held and the running tree is confirmed, for both Podman and Apple Container. `runningJailPackView` confirms the tree where it returns the fast path's packs unchanged (`o.fastAttached` and `dir == fresh.root`). Write there if every caller holds the lock. If one does not, write from `run.go` after it takes the lock.

- **The receipt's version stays 1.** No released yolo has written one.
- **Add the pack results to `attachReceipt`:** the stamp inputs of each effective pack, the booted and configured packs, the difference, and each workspace pack's name, file and status.
- **A config the cache cannot key** gets no receipt. Before writing, ask `o.configCacheKey` and use only its second result.
- **A receipt over the reader's 8 MiB limit** is not written.
- **A skipped or failed write** happens after the span has ended, so record its reason with `o.Perf.Note("attach.receipt_write", reason)`.

**Fence.** No edits to `packs.go`, `preflight.go`, or any other [`CODEOWNERS`](../../.github/CODEOWNERS) path, so the commit needs no `TCB-Audit:` trailer. In `internal/config` and `internal/packsrc`, only the new files: no change to how a config loads or a pack resolves. Do not change `configCacheKey` or `fingerprintDir`'s output for it. No change to `attach.check_contract`, `launch.prepare_pack_pins`, or any gate.

**Commit.** `perf(run): reuse a running jail's packs when nothing changed`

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
		if got.starts[name] != 0 {
			t.Errorf("%s ran %d times on a match", name, got.starts[name])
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
- `TestAttachReceiptNotWrittenForAnUncacheableConfig`: a fetched pack with no lock file leaves no receipt.
- `TestAttachReceiptHostFactOutputIsUnchanged`: delete a mount's source after a match. The next attach prints the same bytes as one whose receipt was deleted first. This pins the [inherited gap](attach-receipt.md#43-host-facts-are-left-out): the receipt neither fixes nor widens it.

**Change.** Add the verdict, with the key `configCacheKey` returned, and raise `attachReceiptVersion` to 2. `TestAttachReceiptVersionMismatch` rewrites a literal `"version":1`, so change it to rewrite the current version. On a match, call `readConfigCache` with the stored key and treat a failure as `config-cache`. Collect notices where they are printed. Look up the receipt after `loadConfigFileStage` and before the capability goroutine starts. The setup lookup must have no side effects, so do not call `resolveSetup` if it can prompt or refuse.

**Fence.** Nothing in `internal/config`. The early config approval stays as it is.

**Commit.** `perf(run): reuse a clean config check when nothing changed`, with a `TCB-Audit:` trailer naming `TestAttachReceiptNeverStoresARefusal` and `TestAttachReceiptConfigEditIsRechecked`.

### Task r5: Measure on a real jail

- **After:** r4
- **Seat:** verify
- **Waits on questions:** none
- **Scope:** `docs/design/warm-and-attach-launch-speed.md`, `docs/design/attach-receipt.md`, `docs/design/attach-receipt-plan.md`
- **Verify:** `uvx vantage-check docs/design/warm-and-attach-launch-speed.md docs/design/attach-receipt.md docs/design/attach-receipt-plan.md`
- **Criteria:**
  - **c1:** the record gives the median of three matching attaches beside r1's baseline, and says `< 500 ms` was met or not met.
  - **c2:** if not met, it names the largest remaining spans.

**Change.** Run `just build-dev-bundle`, then call the launcher it prints by absolute path from a throwaway workspace. Launch once with trace recording on. From a second terminal attach four times: the first writes the receipt, the next three are the sample. Read them with `yolo trace list` and `yolo trace show`. Record the commit, trace ids, machine load, and `podman info --format '{{.Host.Security.Rootless}}'`. Label nested-jail times as nested.

**Fence.** No code. In the speed design, change only its *Measured attach* paragraph. In the attach receipt design, change only its status and ledger. A missed target is a result to record.

**Commit.** `docs(design): record attach receipt measurements`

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
