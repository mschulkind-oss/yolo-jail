package run

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/cli/stores"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/storegc"
)

// headroomFixedNow is the clock every headroom test runs on, so freshness and the 24 h rate limit
// are exact rather than timing-dependent.
var headroomFixedNow = time.Date(2026, 12, 27, 9, 0, 0, 0, time.UTC)

// headroomOptions is a host launch whose home is a fresh temp dir, with the free-space seam set to
// the given reading. Its Stdout and Stderr are captured so a test can prove the slot wrote nothing.
func headroomOptions(t *testing.T, free storegc.FreeSpace) (*Options, *bytes.Buffer, *bytes.Buffer) {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	o := goldenOptions(t.TempDir(), home)
	o.Now = func() time.Time { return headroomFixedNow }
	o.captureFreeSpace = func(string) storegc.FreeSpace { return free }
	var out, errOut bytes.Buffer
	o.Stdout, o.Stderr = &out, &errOut
	return o, &out, &errOut
}

// lowSpace is 1 GiB free of 500 GiB: under the default 10 GiB floor.
var lowSpace = storegc.FreeSpace{Known: true, Available: 1 << 30, Capacity: 500 << 30}

// ampleSpace is 200 GiB free of 500 GiB: over the floor.
var ampleSpace = storegc.FreeSpace{Known: true, Available: 200 << 30, Capacity: 500 << 30}

// runHeadroomPass runs the headroom authority once, through a real pass, as the slot would.
func runHeadroomPass(o *Options) storegc.Result {
	coord := storegc.New(o.Now)
	return o.headroomAuthority("podman").Run(coord.NewPass())
}

// writeSizedDir puts a file of the given size directly in dir.
func writeSizedDir(t *testing.T, dir string, size int) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "blob"), make([]byte, size), 0o644); err != nil {
		t.Fatal(err)
	}
}

// writeStateDir puts a file of the given size under state/<name>, so the probe has bytes to find.
func writeStateDir(t *testing.T, name string, size int) {
	t.Helper()
	dir := filepath.Join(paths.GlobalStorage(), name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "blob"), make([]byte, size), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestHeadroomProbeIsSkippedInAJail: a launch inside a jail sees the jail's own state dir, not the
// host's stores, so it neither probes nor writes a warning file.
func TestHeadroomProbeIsSkippedInAJail(t *testing.T) {
	o, _, _ := headroomOptions(t, lowSpace)
	writeStateDir(t, "broker", 3<<20)
	inner := o.Getenv
	o.Getenv = func(k string) string {
		if k == "YOLO_VERSION" {
			return "1"
		}
		return inner(k)
	}
	runHeadroomPass(o)
	if _, err := os.Stat(headroomWarningPath()); !os.IsNotExist(err) {
		t.Errorf("a jail wrote a headroom warning: %v", err)
	}
}

// TestHeadroomProbeWarnsOnLowHeadroomAndSilentlyClearsOnRecovery: under the floor the slot records
// the largest stores by owner, writes nothing to the terminal, and removes the file once space
// recovers.
func TestHeadroomProbeWarnsOnLowHeadroomAndSilentlyClearsOnRecovery(t *testing.T) {
	o, out, errOut := headroomOptions(t, lowSpace)
	writeStateDir(t, "broker", 3<<20)
	writeStateDir(t, "model-menus", 1<<20)

	runHeadroomPass(o)
	plan := readHeadroomPlanFile(t)
	if !plan.Active || len(plan.Filesystems) != 1 {
		t.Fatalf("want one active low filesystem, got %+v", plan)
	}
	// build/ (the warning file's own dir) may rank too; the two real stores must lead by size.
	ranked := plan.Filesystems[0].Stores
	if len(ranked) < 2 || ranked[0].Name != "broker" || ranked[1].Name != "model-menus" {
		t.Errorf("stores = %+v, want broker (largest) then model-menus first", ranked)
	}
	if out.Len() != 0 || errOut.Len() != 0 {
		t.Errorf("the slot wrote to the terminal: stdout=%q stderr=%q", out, errOut)
	}

	o.captureFreeSpace = func(string) storegc.FreeSpace { return ampleSpace }
	runHeadroomPass(o)
	if _, err := os.Stat(headroomWarningPath()); !os.IsNotExist(err) {
		t.Errorf("a recovered filesystem kept its warning: %v", err)
	}
}

// TestHeadroomProbeUsesAFreshSnapshotWithoutWalking: a snapshot younger than 7 days is the ranking,
// so a store whose bytes changed since is reported as the snapshot measured it, labeled cached.
func TestHeadroomProbeUsesAFreshSnapshotWithoutWalking(t *testing.T) {
	o, _, _ := headroomOptions(t, lowSpace)
	writeStateDir(t, "broker", 3<<20)
	writeSnapshotFile(t, headroomFixedNow.Add(-24*time.Hour), 42)

	runHeadroomPass(o)
	s := onlyStore(t, readHeadroomPlanFile(t))
	if s.Bytes != 42 || !strings.HasPrefix(s.Sizing, "cached ") {
		t.Errorf("store = %+v, want the snapshot's 42 bytes labeled cached", s)
	}
}

// TestHeadroomProbeWalksWhenTheSnapshotIsStale: a snapshot older than 7 days is not trusted; the
// slot measures the store itself.
func TestHeadroomProbeWalksWhenTheSnapshotIsStale(t *testing.T) {
	o, _, _ := headroomOptions(t, lowSpace)
	writeStateDir(t, "broker", 3<<20)
	writeSnapshotFile(t, headroomFixedNow.Add(-8*24*time.Hour), 42)

	runHeadroomPass(o)
	s := onlyStore(t, readHeadroomPlanFile(t))
	if s.Bytes < 3<<20 || s.Sizing != string(stores.SizingMeasured) {
		t.Errorf("store = %+v, want a measured probe of the real 3 MiB", s)
	}
}

// TestHeadroomProbeWritesNoSampleLedgerOrSnapshot: only `yolo stores` writes <state>/stores/; the
// slot writes the warning file and nothing beside the ledgers.
func TestHeadroomProbeWritesNoSampleLedgerOrSnapshot(t *testing.T) {
	o, _, _ := headroomOptions(t, lowSpace)
	writeStateDir(t, "broker", 1<<20)
	runHeadroomPass(o)
	if _, err := os.Stat(stores.SnapshotPath(paths.StoreSamplesDir())); !os.IsNotExist(err) {
		t.Errorf("the slot wrote latest.json: %v", err)
	}
	if _, err := os.Stat(paths.StoreSamplesDir()); !os.IsNotExist(err) {
		t.Errorf("the slot created <state>/stores/: %v", err)
	}
}

// TestMaybeWarnLowHeadroomRateLimitsPerFilesystem: a warning prints once per 24 hours per
// filesystem, and prints again early only when free space has fallen by a quarter.
func TestMaybeWarnLowHeadroomRateLimitsPerFilesystem(t *testing.T) {
	o, _, errOut := headroomOptions(t, lowSpace)
	writeStateDir(t, "broker", 3<<20)
	runHeadroomPass(o)

	o.maybeWarnLowHeadroom()
	first := errOut.String()
	if !strings.Contains(first, "broker") || !strings.Contains(first, "reclaim: none") {
		t.Fatalf("first warning = %q, want the store named with its reclaim command or none", first)
	}

	errOut.Reset()
	o.maybeWarnLowHeadroom()
	if errOut.Len() != 0 {
		t.Errorf("a repeat within 24 h printed again: %q", errOut)
	}

	// A quarter gone (1 GiB -> 0.75 GiB) re-warns the same hour.
	o.captureFreeSpace = func(string) storegc.FreeSpace {
		return storegc.FreeSpace{Known: true, Available: 768 << 20, Capacity: 500 << 30}
	}
	runHeadroomPass(o)
	o.maybeWarnLowHeadroom()
	if errOut.Len() == 0 {
		t.Error("a 25% drop did not re-warn within 24 h")
	}

	errOut.Reset()
	o.Now = func() time.Time { return headroomFixedNow.Add(25 * time.Hour) }
	o.maybeWarnLowHeadroom()
	if errOut.Len() == 0 {
		t.Error("a warning did not repeat after 24 h")
	}
}

// TestMaybeWarnLowHeadroomIsSilentWithoutAWarning: no file, or an inactive plan, prints nothing.
func TestMaybeWarnLowHeadroomIsSilentWithoutAWarning(t *testing.T) {
	o, _, errOut := headroomOptions(t, ampleSpace)
	o.maybeWarnLowHeadroom()
	if errOut.Len() != 0 {
		t.Errorf("no warning file printed %q", errOut)
	}
}

// TestHeadroomStoreWarningsAreFirstInBothSlotPasses pins the call sites: the headroom probe is the
// first authority in both slot passes, and RunStoreGCPass (the background pass) never runs it.
func TestHeadroomStoreWarningsAreFirstInBothSlotPasses(t *testing.T) {
	hk := readSourceFile(t, "housekeeping.go")
	container := funcBody(t, hk, "func (o *Options) runStorePass(")
	macos := funcBody(t, hk, "func (o *Options) runMacosUserHousekeeping(")
	for name, body := range map[string]string{"runStorePass": container, "runMacosUserHousekeeping": macos} {
		probe := strings.Index(body, "o.headroomAuthority(")
		if probe < 0 {
			t.Fatalf("%s does not wire the headroom probe", name)
		}
		if first := firstAuthorityOffset(body); probe != first {
			t.Errorf("%s: headroom probe at %d is not the first authority (first is at %d)", name, probe, first)
		}
	}
	sg := readSourceFile(t, "storefamilies.go")
	if strings.Contains(funcBody(t, sg, "func RunStoreGCPass("), "headroomAuthority") ||
		strings.Contains(funcBody(t, sg, "func (o *Options) runStoreGCPassWithRuntime("), "headroomAuthority") {
		t.Error("the background store-gc pass runs the headroom probe; SB-D5 keeps it to the post-attach slot")
	}
}

// runHeadroomPassWithin runs the headroom authority through a pass whose slot budget is d.
func runHeadroomPassWithin(o *Options, d time.Duration) {
	coord := storegc.New(o.Now)
	coord.Policy.Budget.Runtime = d
	o.headroomAuthority("podman").Run(coord.NewPass())
}

// recordWalks replaces the leaf walk with one that records each budget it is given and answers
// with res, restoring the real walk when the test ends.
func recordWalks(t *testing.T, res stores.WalkResult) *[]time.Duration {
	t.Helper()
	var budgets []time.Duration
	prev := headroomWalk
	headroomWalk = func(root string, budget time.Duration, now func() time.Time) (stores.WalkResult, error) {
		budgets = append(budgets, budget)
		return res, nil
	}
	t.Cleanup(func() { headroomWalk = prev })
	return &budgets
}

// TestHeadroomProbeCapsEachWalkToTheSlotDeadline pins the slot cap through the probe itself: with
// 100 ms left on the pass, every leaf walk the probe starts gets at most those 100 ms, not the full
// 1.5 s the probe is allowed standalone.
func TestHeadroomProbeCapsEachWalkToTheSlotDeadline(t *testing.T) {
	o, _, _ := headroomOptions(t, lowSpace)
	writeStateDir(t, "broker", 1<<20)
	budgets := recordWalks(t, stores.WalkResult{Bytes: 1, Files: 1})
	runHeadroomPassWithin(o, 100*time.Millisecond)
	if len(*budgets) == 0 {
		t.Fatal("the probe started no leaf walk on a low filesystem")
	}
	for _, b := range *budgets {
		if b <= 0 || b > 100*time.Millisecond {
			t.Errorf("leaf walk budget = %v, want at most the 100 ms left on the slot", b)
		}
	}
}

// TestHeadroomProbeNamesPartialWalksWithTheirLowerBound: a walk that runs out of its slice reports
// its bytes as a lower bound, labeled partial, and the warning says so.
func TestHeadroomProbeNamesPartialWalksWithTheirLowerBound(t *testing.T) {
	o, _, _ := headroomOptions(t, lowSpace)
	writeStateDir(t, "broker", 1<<20)
	recordWalks(t, stores.WalkResult{Bytes: 5, Files: 1, Partial: true})
	runHeadroomPass(o)
	plan := readHeadroomPlanFile(t)
	s := onlyStore(t, plan)
	if s.Sizing != string(stores.SizingPartial) || s.Bytes != 5 {
		t.Errorf("store = %+v, want the partial lower bound of 5 bytes", s)
	}
	if !containsNote(plan.Filesystems[0].Notes, stores.NotePartialProbe) {
		t.Errorf("notes = %v, want the partial-probe note", plan.Filesystems[0].Notes)
	}
}

// TestHeadroomProbeTreatsAnUnreadableSubtreeAsPartial: a walk that skipped an unreadable subtree
// is not a complete measurement, so it is labeled partial, never measured.
func TestHeadroomProbeTreatsAnUnreadableSubtreeAsPartial(t *testing.T) {
	o, _, _ := headroomOptions(t, lowSpace)
	writeStateDir(t, "broker", 1<<20)
	recordWalks(t, stores.WalkResult{Bytes: 7, Files: 1, Unreadable: 1})
	runHeadroomPass(o)
	s := onlyStore(t, readHeadroomPlanFile(t))
	if s.Sizing != string(stores.SizingPartial) {
		t.Errorf("sizing = %q, want partial for a walk with an unreadable subtree", s.Sizing)
	}
}

// TestHeadroomProbeSizesEveryCacheSubdirAndTheMiseStore: the probe names each cache/<name> as
// cache.<name>, and the mise store as mise_store, the same rows `yolo stores` ranks.
func TestHeadroomProbeSizesEveryCacheSubdirAndTheMiseStore(t *testing.T) {
	o, _, _ := headroomOptions(t, lowSpace)
	writeSizedDir(t, filepath.Join(paths.GlobalCache(), "huge"), 8<<20)
	mise := filepath.Join(t.TempDir(), "mise-store")
	writeSizedDir(t, mise, 9<<20)
	o.resolvedMiseStore = mise
	writeStateDir(t, "broker", 1<<20)

	runHeadroomPass(o)
	ranked := readHeadroomPlanFile(t).Filesystems[0].Stores
	if len(ranked) < 3 || ranked[0].Key != "mise_store" || ranked[1].Key != "cache.huge" {
		t.Errorf("stores = %+v, want mise_store (9 MiB) then cache.huge (8 MiB) ahead of broker", ranked)
	}
}

// TestHeadroomProbeSizesARelocatedCache: a cache_relocations target is a candidate under its own
// subdir key, so a full disk holding a relocated cache is named.
func TestHeadroomProbeSizesARelocatedCache(t *testing.T) {
	o, _, _ := headroomOptions(t, lowSpace)
	target := filepath.Join(t.TempDir(), "hf")
	writeSizedDir(t, target, 6<<20)
	prev := headroomRelocations
	headroomRelocations = func() []config.CacheRelocation {
		return []config.CacheRelocation{{Subdir: "huggingface", Target: target}}
	}
	t.Cleanup(func() { headroomRelocations = prev })

	runHeadroomPass(o)
	found := false
	for _, s := range readHeadroomPlanFile(t).Filesystems[0].Stores {
		if s.Key == "cache.huggingface" && s.Bytes >= 6<<20 {
			found = true
		}
	}
	if !found {
		t.Error("the relocated huggingface cache was not sized on its own device")
	}
}

// TestHeadroomProbeNamesStateStoresWithTheInventoryReclaim: a state directory is named with the
// owner and reclaim command `yolo stores` gives it, not "none".
func TestHeadroomProbeNamesStateStoresWithTheInventoryReclaim(t *testing.T) {
	o, _, _ := headroomOptions(t, lowSpace)
	writeStateDir(t, "captures", 3<<20)
	runHeadroomPass(o)
	s := onlyStore(t, readHeadroomPlanFile(t))
	if s.Owner != "yolo" || s.ReclaimCommand != "yolo prune --apply" {
		t.Errorf("captures = owner %q reclaim %q, want yolo / yolo prune --apply", s.Owner, s.ReclaimCommand)
	}
}

// TestHeadroomProbeDisclosesTheImageAndNixExclusion: the probe never sizes container images or Nix
// outputs, so every probe-sized warning says so.
func TestHeadroomProbeDisclosesTheImageAndNixExclusion(t *testing.T) {
	o, _, _ := headroomOptions(t, lowSpace)
	writeStateDir(t, "broker", 1<<20)
	runHeadroomPass(o)
	plan := readHeadroomPlanFile(t)
	if !plan.ExcludedUnattributed || plan.Disclosure != stores.NoteUnattributed {
		t.Errorf("plan = %+v, want the image and Nix exclusion disclosed", plan)
	}
}

// TestHeadroomProbeKeepsUnknownAndPartialSnapshotSizes: a snapshot's unknown and absent stores stay
// unranked, and its partial sizes stay partial; only a measured size is relabeled cached.
func TestHeadroomProbeKeepsUnknownAndPartialSnapshotSizes(t *testing.T) {
	o, _, _ := headroomOptions(t, lowSpace)
	dev := stores.DeviceIDOf(paths.GlobalStorage())
	at := headroomFixedNow.Add(-time.Hour)
	entry := func(key string, sz stores.Sizing, bytes int64) stores.SnapshotEntry {
		return stores.SnapshotEntry{Key: key, Name: key, Section: "state", Path: filepath.Join(paths.GlobalStorage(), key),
			DeviceID: dev, Sizing: sz, Bytes: bytes, MeasuredAt: at, Owner: "yolo"}
	}
	snap := stores.Snapshot{Schema: stores.SnapshotSchema, MeasuredAt: at, Entries: []stores.SnapshotEntry{
		entry("state.unknownone", stores.SizingUnknown, 0),
		entry("state.absentone", stores.SizingAbsent, 0),
		entry("state.partialone", stores.SizingPartial, 50),
		entry("state.measuredone", stores.SizingMeasured, 42),
	}}
	if err := stores.WriteSnapshot(stores.SnapshotPath(paths.StoreSamplesDir()), snap); err != nil {
		t.Fatal(err)
	}
	runHeadroomPass(o)
	byName := map[string]stores.HeadroomStore{}
	for _, s := range readHeadroomPlanFile(t).Filesystems[0].Stores {
		byName[s.Key] = s
	}
	if _, ok := byName["state.unknownone"]; ok {
		t.Error("an unknown store was ranked")
	}
	if _, ok := byName["state.absentone"]; ok {
		t.Error("an absent store was ranked")
	}
	if p := byName["state.partialone"]; p.Sizing != string(stores.SizingPartial) {
		t.Errorf("partial snapshot entry sizing = %q, want partial", p.Sizing)
	}
	if m := byName["state.measuredone"]; !strings.HasPrefix(m.Sizing, "cached ") {
		t.Errorf("measured snapshot entry sizing = %q, want cached <date>", m.Sizing)
	}
}

// TestHeadroomCallSitesWarnBeforeAttach: both pre-attach launch sites print the warning beside
// maybeOfferReclaim, and no other site does.
func TestHeadroomCallSitesWarnBeforeAttach(t *testing.T) {
	src := readSourceFile(t, "run.go")
	offers := strings.Count(src, "o.maybeOfferReclaim()")
	if offers != 2 {
		t.Fatalf("found %d maybeOfferReclaim sites, want the 2 pre-attach launch sites", offers)
	}
	for i := 0; ; {
		j := strings.Index(src[i:], "o.maybeOfferReclaim()")
		if j < 0 {
			break
		}
		at := i + j
		window := src[at : at+200]
		if !strings.Contains(window, "o.maybeWarnLowHeadroom()") {
			t.Errorf("the maybeOfferReclaim site at byte %d does not warn about low headroom", at)
		}
		i = at + len("o.maybeOfferReclaim()")
	}
	if n := strings.Count(src, "o.maybeWarnLowHeadroom()"); n != 2 {
		t.Errorf("found %d maybeWarnLowHeadroom calls in run.go, want 2", n)
	}
}

// readHeadroomPlanFile decodes the warning file the slot wrote.
func readHeadroomPlanFile(t *testing.T) stores.HeadroomWarningPlan {
	t.Helper()
	data, err := os.ReadFile(headroomWarningPath())
	if err != nil {
		t.Fatalf("no warning file: %v", err)
	}
	var plan stores.HeadroomWarningPlan
	if err := json.Unmarshal(data, &plan); err != nil {
		t.Fatal(err)
	}
	return plan
}

// onlyStore returns the single named store of the single low filesystem.
func onlyStore(t *testing.T, plan stores.HeadroomWarningPlan) stores.HeadroomStore {
	t.Helper()
	if len(plan.Filesystems) != 1 || len(plan.Filesystems[0].Stores) == 0 {
		t.Fatalf("want one low filesystem with stores, got %+v", plan)
	}
	return plan.Filesystems[0].Stores[0]
}

// writeSnapshotFile writes <state>/stores/latest.json with one store of the given bytes on the
// state dir's own device, measured at at.
func writeSnapshotFile(t *testing.T, at time.Time, bytes int64) {
	t.Helper()
	snap := stores.Snapshot{Schema: stores.SnapshotSchema, MeasuredAt: at, Entries: []stores.SnapshotEntry{{
		Key: "state.broker", Name: "broker", Section: "state", Path: filepath.Join(paths.GlobalStorage(), "broker"),
		DeviceID: stores.DeviceIDOf(paths.GlobalStorage()), Sizing: stores.SizingMeasured, Bytes: bytes,
		MeasuredAt: at, Owner: "yolo",
	}}}
	if err := stores.WriteSnapshot(stores.SnapshotPath(paths.StoreSamplesDir()), snap); err != nil {
		t.Fatal(err)
	}
}

// containsNote reports whether one of a filesystem's notes is the given text.
func containsNote(notes []string, want string) bool {
	for _, n := range notes {
		if n == want {
			return true
		}
	}
	return false
}

// readSourceFile reads a file of this package's source, for a call-site pin.
func readSourceFile(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// funcBody is the text of one top-level function, from its signature to the next top-level func.
func funcBody(t *testing.T, src, sig string) string {
	t.Helper()
	i := strings.Index(src, sig)
	if i < 0 {
		t.Fatalf("no %q in source", sig)
	}
	rest := src[i+len(sig):]
	if j := strings.Index(rest, "\nfunc "); j >= 0 {
		return rest[:j]
	}
	return rest
}

// firstAuthorityOffset is where the slot's first authority call starts in a pass body.
func firstAuthorityOffset(body string) int {
	best := -1
	for _, call := range []string{"o.runtimeFamily(", "o.runtimePassFamily(", "plainFamily(", "passFamily(", "storegc.FuncAuthority{", "o.capturesAuthority()", "o.headroomAuthority("} {
		if i := strings.Index(body, call); i >= 0 && (best < 0 || i < best) {
			best = i
		}
	}
	return best
}

// TestHeadroomProbeIsNotSkippedWhenLaterWalksExhaustTheSlot runs the real container slot pass twice
// on a low filesystem. In the first run the clock stays inside the budget; in the second it jumps
// past the deadline the moment the probe has written its warning, so every class after the probe
// finds the slot spent. The probe must still have written the warning, and the spent slot must run
// fewer runtime calls than the open one, which shows later classes were deferred rather than run.
func TestHeadroomProbeIsNotSkippedWhenLaterWalksExhaustTheSlot(t *testing.T) {
	run := func(spend bool) (calls int, warned bool) {
		o, _, _ := headroomOptions(t, lowSpace)
		base := o.Now()
		o.HousekeepingBudget = time.Second
		o.Exec = func(argv []string, _ string, _ []string, _ time.Duration) ExecResult {
			calls++
			return ExecResult{Ran: false}
		}
		o.Now = func() time.Time {
			if spend {
				if _, err := os.Stat(headroomWarningPath()); err == nil {
					return base.Add(time.Hour)
				}
			}
			return base
		}
		o.runStorePass("podman", reclaimConsent{}, "yolo-test")
		_, err := os.Stat(headroomWarningPath())
		return calls, err == nil
	}
	openCalls, openWarned := run(false)
	spentCalls, spentWarned := run(true)
	if !openWarned || !spentWarned {
		t.Fatalf("warning written: open=%v spent=%v, want both", openWarned, spentWarned)
	}
	if openCalls == 0 {
		t.Fatal("the open pass made no runtime calls, so the deferral cannot be seen")
	}
	if spentCalls >= openCalls {
		t.Errorf("exhausted slot made %d calls, open slot %d: later classes were not deferred", spentCalls, openCalls)
	}
}
