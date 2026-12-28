package stores

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/hostcas"
	"github.com/mschulkind-oss/yolo-jail/internal/macosuser"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packworktree"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/prune"
	"github.com/mschulkind-oss/yolo-jail/internal/runtime"
	"github.com/mschulkind-oss/yolo-jail/internal/setup"
	"github.com/mschulkind-oss/yolo-jail/internal/stateguard"
)

// testOptions builds an Options pointed entirely at temp roots, so no test in
// this package can read or write the developer's real stores.
func testOptions(t *testing.T) (Options, string) {
	t.Helper()
	root := t.TempDir()
	state := filepath.Join(root, "state")
	o := Options{
		Out:             new(strings.Builder),
		Errs:            new(strings.Builder),
		Now:             func() time.Time { return time.Date(2026, 3, 11, 12, 0, 0, 0, time.UTC) },
		InJail:          func() bool { return false },
		SelectedRuntime: func() string { return "podman" },
		// No test reads the developer's podman: an empty state is a machine with no yolo-workloads VM.
		PodmanWorkloads: func() macosuser.PodmanWorkloadsState { return macosuser.PodmanWorkloadsState{} },
		Sources:         []Source{podmanListed()},
		GlobalStorage:   func() string { return state },
		GlobalCache:     func() string { return filepath.Join(state, "cache") },
		SamplesDir:      func() string { return filepath.Join(state, "stores") },
		// Pinned like the samples dir: no test reads the developer's own build ledger.
		BuildLedger: func() string { return filepath.Join(state, "build-ledger.jsonl") },
		NixStore:    filepath.Join(root, "nix-store"),
		Exec: func([]string, time.Duration) prune.ProbeResult {
			return prune.ProbeResult{Ran: false}
		},
		// L9's host-CAS alias (OQ-BF10) reads the DEVELOPER's real ~/.cache
		// unless pinned, so a maintainer with a pants store would have every
		// fixture in this package walk 27 G of somebody's build cache and report
		// it as an inventory row — failing the absent-machine assertions on their
		// machine and nowhere else. MEASURED: it did, before this line existed.
		// Pinned for the same reason the runtime probe and the roots are.
		HostCAS: func() []hostcas.Disposition { return nil },
		// The shipped packs' worktree roots would scan the same fixture trees; pinned to none so a
		// test's workspace holds only what that test wrote.
		PackWorktreeRoots: func(string) []packworktree.PackRoots { return nil },
	}
	// Filled here so a test may call one collector directly (they are the units
	// worth testing) without every one of them having to defend against a nil seam.
	fillDefaults(&o)
	return o, state
}

// podmanListed is a Podman source that listed no jail, the source a Linux host with Podman has.
func podmanListed(jails ...SourceJail) Source {
	return Source{Confinement: "podman", Display: "Podman", Setup: "podman-self",
		State: runtime.SourceListed, Jails: jails}
}

// appleContainerListed is the same for Apple Container.
func appleContainerListed(jails ...SourceJail) Source {
	return Source{Confinement: "apple-container", Display: "Apple Container",
		Setup: "apple-container-self", State: runtime.SourceListed, Jails: jails}
}

func storeByKey(t *testing.T, rep Report, key string) Store {
	t.Helper()
	for _, s := range rep.Stores {
		if s.Key == key {
			return s
		}
	}
	t.Fatalf("no store %q in the inventory (have %v)", key, keysOf(rep))
	return Store{}
}

func keysOf(rep Report) []string {
	var out []string
	for _, s := range rep.Stores {
		out = append(out, s.Key)
	}
	return out
}

// TestInventoryOnAnEmptyMachineIsAllAbsent covers §5.5's other degenerate input:
// a store that does not exist prints absent with size 0, "not an error, because
// a fresh machine has almost none of them".
func TestInventoryOnAnEmptyMachineIsAllAbsent(t *testing.T) {
	o, _ := testOptions(t)
	rep := Inventory(o)
	for _, s := range rep.Stores {
		if s.Sizing != SizingAbsent && s.Sizing != SizingUnknown {
			t.Errorf("store %s on an empty machine reported %q (%d bytes); want absent",
				s.Key, s.Sizing, s.Bytes)
		}
	}
	if len(rep.Stores) == 0 {
		t.Fatal("an empty machine produced no rows at all; the store TABLE is the inventory, " +
			"and a store that is absent is still a store the user asked about")
	}
}

// TestCacheCoverageComesFromPrunesOwnLists: whether a cache subdir has a
// reclaimer is not a claim this package makes — it is read off the list the
// purge itself iterates, so the two cannot disagree.
//
// MUTATION: hardcode the covered list here and this test still passes, but the
// day prune adds a subdir the table goes stale silently. The assertion below is
// what makes the derivation load-bearing: an uncovered subdir must report none.
func TestCacheCoverageComesFromPrunesOwnLists(t *testing.T) {
	o, state := testOptions(t)
	covered := prune.CachePurgeDefaultSubdirs[0]
	for _, sub := range []string{covered, "nce-not-covered"} {
		writeFile(t, filepath.Join(state, "cache", sub, "f"), 10)
	}
	rows := cacheStores(o)

	got := map[string]Store{}
	for _, r := range rows {
		got[r.Key] = r
	}
	if r := got["cache."+covered]; r.Reclaimer.Func != "PurgeCacheByAge" || r.Verdict != VerdictYolo {
		t.Errorf("%s is in prune.CachePurgeDefaultSubdirs but reported reclaimer %q / verdict %q",
			covered, r.Reclaimer.Func, r.Verdict)
	}
	if r := got["cache.nce-not-covered"]; r.Reclaimer.Func != "" || r.Verdict != VerdictHuman {
		t.Errorf("an uncovered cache subdir reported reclaimer %q / verdict %q; the whole point of "+
			"this command is that a store nothing sweeps says so", r.Reclaimer.Func, r.Verdict)
	}
}

// TestTheCopilotRowsNameTheirOwnReclaimers: the shared cache's copilot row is podman's to reclaim,
// and on macos-user names podman's prune as its trigger; macos-user's own store, in the state
// dir's macos-user/ row, names that backend's prune and slot.
func TestTheCopilotRowsNameTheirOwnReclaimers(t *testing.T) {
	o, state := testOptions(t)
	writeFile(t, filepath.Join(state, "cache", "copilot", "pkg", "f"), 4)
	writeFile(t, filepath.Join(state, "macos-user", ".cache", "copilot", "pkg", "f"), 4)
	for _, rt := range []string{"podman", "macos-user"} {
		o.SelectedRuntime = func() string { return rt }
		rows := map[string]Store{}
		for _, r := range cacheStores(o) {
			rows[r.Key] = r
		}
		for _, r := range stateStores(o, nil) {
			rows[r.Key] = r
		}
		shared, own := rows["cache.copilot"], rows["state.macos-user"]
		if shared.Reclaimer.Func != "PruneCopilotPkgStore" || own.Reclaimer.Func != "PruneCopilotPkgStore" {
			t.Fatalf("%s: shared %+v, own %+v: want both reclaimed by PruneCopilotPkgStore", rt, shared.Reclaimer, own.Reclaimer)
		}
		if podmanTrigger := strings.Contains(shared.Reclaimer.Trigger, "YOLO_SETUP=podman-self"); podmanTrigger != (rt == "macos-user") {
			t.Errorf("%s: the shared copilot row's trigger is %q", rt, shared.Reclaimer.Trigger)
		}
		if !strings.Contains(own.Reclaimer.Detail, "Library/Caches/copilot/pkg") || strings.Contains(own.Reclaimer.Detail, ".cache/copilot/pkg only") {
			t.Errorf("%s: macos-user's row detail is %q, want it to name Library/Caches/copilot/pkg", rt, own.Reclaimer.Detail)
		}
		if !strings.Contains(own.Reclaimer.Trigger, "macos-user") {
			t.Errorf("%s: macos-user's store names the trigger %q", rt, own.Reclaimer.Trigger)
		}
	}
}

// TestImageCacheKeepIsAskedNotAssumed: the tar retention default moved with
// OQ-BF6 (0 on podman, 3 on Apple Container), and this row must ask
// prune.ResolveImageCacheKeep rather than carry a number of its own.
func TestImageCacheKeepIsAskedNotAssumed(t *testing.T) {
	o, state := testOptions(t)
	writeFile(t, filepath.Join(state, "cache", "images", "x.tar"), 4)
	for _, rt := range []string{"podman", "container"} {
		o.SelectedRuntime = func() string { return rt }
		var row Store
		for _, r := range cacheStores(o) {
			if r.Key == "cache.images" {
				row = r
			}
		}
		want := prune.ResolveImageCacheKeep(prune.ImageCacheKeepUnset, rt)
		if !strings.Contains(row.Reclaimer.Detail, "keep "+itoa(want)) {
			t.Errorf("on %s the tar row says %q, want the runtime-resolved keep %d",
				rt, row.Reclaimer.Detail, want)
		}
	}
}

func itoa(n int) string { return fmtCount(n) }

// podmanListing is a fake `podman images -a --format json` payload.
const podmanListing = `[
 {"Id":"aaa","Names":["localhost/yolo-jail:8245a04218e9aabb"],"Size":3000000000},
 {"Id":"aaa","Names":["localhost/yolo-jail:latest"],"Size":3000000000},
 {"Id":"bbb","Names":null,"Size":2000000000},
 {"Id":"ccc","Names":null,"Size":1000000000},
 {"Id":"ddd","Names":["docker.io/library/postgres:16"],"Size":500000000}
]`

// TestUntaggedRowsAreSurfacedAsAClassNothingReclaims is the OQ-DF3 REACH half of
// this command's job: rows that predate the provenance label are left alone
// PERMANENTLY and surfaced HERE — one row naming the count and the bytes, why
// yolo declines (no ownership evidence), and that podman image prune is the
// user's to run. Explicitly not on the launch path.
func TestUntaggedRowsAreSurfacedAsAClassNothingReclaims(t *testing.T) {
	o, _ := testOptions(t)
	o.Exec = func(argv []string, _ time.Duration) prune.ProbeResult {
		if len(argv) > 1 && argv[1] == "images" {
			return prune.ProbeResult{Ran: true, RC: 0, Stdout: podmanListing}
		}
		return prune.ProbeResult{Ran: false}
	}
	rep := Inventory(o)

	untagged := storeByKey(t, rep, "images.untagged")
	if untagged.Count != 2 {
		t.Errorf("untagged rows counted %d, want 2", untagged.Count)
	}
	if untagged.Bytes != 3000000000 {
		t.Errorf("untagged bytes = %d, want 3000000000 — the row must name the BYTES, not just the count",
			untagged.Bytes)
	}
	if untagged.Reclaimer.Func != "" || untagged.Reclaimer.Trigger != "" {
		t.Errorf("the untagged class named a reclaimer (%+v); OQ-DF3 REACH left these alone permanently",
			untagged.Reclaimer)
	}
	if untagged.Verdict != VerdictHuman {
		t.Errorf("untagged verdict = %q, want %q", untagged.Verdict, VerdictHuman)
	}
	for _, want := range []string{"evidence", "podman image prune"} {
		if !strings.Contains(untagged.Note, want) {
			t.Errorf("the untagged row's note does not mention %q; the ruling requires it to say why "+
				"yolo declines and what is the user's to run:\n%s", want, untagged.Note)
		}
	}

	ours := storeByKey(t, rep, "images.yolo")
	if ours.Count != 1 || ours.Bytes != 3000000000 {
		t.Errorf("yolo-jail images = %d rows / %d bytes, want 1 / 3000000000 (one image, two tags)",
			ours.Count, ours.Bytes)
	}
	if ours.Reclaimer.Func != "PruneOldImages" {
		t.Errorf("tagged images report reclaimer %q, want PruneOldImages", ours.Reclaimer.Func)
	}
	other := storeByKey(t, rep, "images.other")
	if other.Count != 1 || other.Verdict != VerdictNotOurs {
		t.Errorf("a non-yolo image reported %d rows / verdict %q, want 1 / %q",
			other.Count, other.Verdict, VerdictNotOurs)
	}
}

// TestAnUnreachableRuntimeIsUnknownNotEmpty: "podman is down" and "you have no
// images" are different facts. Reporting the second for the first would tell a
// user their image store is empty while it holds 50 GB.
func TestAnUnreachableRuntimeIsUnknownNotEmpty(t *testing.T) {
	o, _ := testOptions(t) // the default Exec fake never runs
	rep := Inventory(o)
	for _, key := range []string{"images.yolo", "images.untagged", "images.other"} {
		s := storeByKey(t, rep, key)
		if s.Sizing != SizingUnknown {
			t.Errorf("%s reported %q with an unreachable runtime, want %q", key, s.Sizing, SizingUnknown)
		}
		if s.Reason == "" {
			t.Errorf("%s reported unknown with no reason", key)
		}
	}
}

// TestNixOutputClassesAreCountedAndSized covers the largest class the design
// found with no reclaimer and no trigger.
func TestNixOutputClassesAreCountedAndSized(t *testing.T) {
	o, _ := testOptions(t)
	for _, name := range []string{
		"aaa-yolo-jail-install-prefix", "bbb-yolo-jail-install-prefix",
		"ccc-yolo-jail-go-0-dev", "ddd-something-else",
	} {
		writeFile(t, filepath.Join(o.NixStore, name, "bin", "yolo"), 100)
	}
	writeFile(t, filepath.Join(o.NixStore, "eee-stream-yolo-jail"), 50)

	rep := Inventory(o)
	prefixes := storeByKey(t, rep, "nix.install-prefix")
	if prefixes.Count != 2 || prefixes.Bytes != 200 {
		t.Errorf("install prefixes = %d paths / %d bytes, want 2 / 200", prefixes.Count, prefixes.Bytes)
	}
	if prefixes.Reclaimer.Func != "SupersededStoreOutputs" || prefixes.Verdict != VerdictYolo {
		t.Errorf("install prefixes report reclaimer %+v / verdict %q; OQ-BF3 shipped the named "+
			"store delete and this row has to follow the tree", prefixes.Reclaimer, prefixes.Verdict)
	}
	streams := storeByKey(t, rep, "nix.stream")
	if streams.Count != 1 || streams.Sizing != SizingMeasured || streams.Bytes != 50 {
		t.Errorf("stream scripts = %d paths / %q / %d bytes, want 1 / measured / 50 "+
			"(a single-file store path is not an unreadable one)",
			streams.Count, streams.Sizing, streams.Bytes)
	}
	goBuilds := storeByKey(t, rep, "nix.go-build")
	if goBuilds.Count != 1 {
		t.Errorf("go builds = %d paths, want 1", goBuilds.Count)
	}
}

// TestTheFrameIsStatedAndFollowsInJail. §5.5 puts this in an IMPORTANT callout:
// paths.GlobalCache() resolves to the host's tree for a host yolo and a jail's
// own for an in-jail one, and a report that does not say whose disk it walked
// invites the exact misreading that produced a wrong retraction in the design.
func TestTheFrameIsStatedAndFollowsInJail(t *testing.T) {
	o, _ := testOptions(t)
	if rep := Inventory(o); rep.Frame != "host" || rep.FrameNote == "" {
		t.Errorf("frame = %q / note %q, want host with a note", rep.Frame, rep.FrameNote)
	}
	o.InJail = func() bool { return true }
	rep := Inventory(o)
	if rep.Frame != "in-jail" {
		t.Fatalf("frame = %q inside a jail, want in-jail", rep.Frame)
	}
	out := new(strings.Builder)
	o.Out = out
	renderText(rep, o)
	if !strings.Contains(out.String(), "in-jail") {
		t.Error("the rendered header does not state the frame; it is part of the output, not a footnote")
	}
}

// TestEveryNamedReclaimerExists parses internal/prune and internal/capture and
// requires every reclaimer this package NAMES to be a real exported function
// there.
//
// It is what keeps the reclaimer column from becoming prose: a symbol that was
// renamed or deleted fails here instead of being printed to users for months as
// the thing that looks after their gigabytes.
func TestEveryNamedReclaimerExists(t *testing.T) {
	exported := map[string]bool{}
	for _, pkg := range []string{"../../prune", "../../capture", "../../tapprograms"} {
		short := filepath.Base(pkg)
		for _, f := range parsePackageFiles(t, pkg) {
			for _, decl := range f.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || !fn.Name.IsExported() || fn.Recv != nil {
					continue
				}
				exported[fn.Name.Name] = true
				exported[short+"."+fn.Name.Name] = true
			}
		}
	}

	named := map[string]string{}
	for name, r := range stateReclaimers {
		named[r.Func] = "stateReclaimers[" + name + "]"
	}
	// The rows built inline, which the table above does not cover.
	named["PurgeCacheByAge"] = "cacheStores"
	named["PruneCopilotPkgVersions"] = "cacheStores (the copilot row)"
	named["PruneImageCache"] = "cacheStores (the tar row)"
	named["PruneOldImages"] = "imageStores (the tagged row)"
	named["RemoveScratchVolume"] = "scratchStores (the live row)"
	named["PruneScratchVolumes"] = "scratchStores (the gone row)"
	named["PruneUnusedMiseVersions"] = "stateStores (the mise row, miseRow)"
	named["PruneMiseVolumes"] = "toolDiskStores"

	for fn, where := range named {
		if fn == "" {
			continue
		}
		if !exported[fn] {
			t.Errorf("%s names reclaimer %q, which is not an exported function of internal/prune "+
				"or internal/capture any more", where, fn)
		}
	}
}

// TestNixClassCoverageMatchesTheReclaimer derives what this package CLAIMS about
// OQ-BF3's reach from what internal/prune actually selects.
//
// The suffix list lives unexported in internal/prune, so the table here cannot
// read it — but it can run the reclaimer against a temp store holding one path
// of every class and compare. A suffix added there and not here (or removed
// there and still claimed here) fails, instead of being printed to users as the
// thing looking after their gigabytes.
func TestNixClassCoverageMatchesTheReclaimer(t *testing.T) {
	store := t.TempDir()
	roots := t.TempDir() // no roots at all: everything is unrooted
	bySuffix := map[string]string{}
	for i, c := range nixOutputClasses {
		p := filepath.Join(store, string(rune('a'+i))+c.suffix)
		writeFile(t, filepath.Join(p, "f"), 1)
		bySuffix[c.suffix] = p
	}
	// Observed from past the grace floor, which exists for a launch whose rooting has
	// not happened yet — not a retention policy. The reclaimer ages a store path by
	// its change time, which no fixture can set back, so the clock moves instead.
	pastGrace := time.Now().Add(2 * prune.StoreOutputGrace)

	selected := map[string]bool{}
	for _, p := range prune.SupersededStoreOutputs(store, []string{roots}, nil /* nothing running in this fixture */, prune.StoreOutputGrace, pastGrace) {
		for suffix, path := range bySuffix {
			if p == path {
				selected[suffix] = true
			}
		}
	}
	for _, c := range nixOutputClasses {
		if selected[c.suffix] != c.reaped {
			t.Errorf("class %s: this package says reaped=%v, prune.SupersededStoreOutputs says %v",
				c.key, c.reaped, selected[c.suffix])
		}
	}
}

// TestInJailTheStoreOutputReclaimerIsNotClaimed: OQ-BF3's pass refuses in-jail,
// where /nix/store is a read-only bind of the host's and the gcroots dir is
// unmounted. A row promising a sweep that will never run there is the kind of
// unchecked claim this whole command replaces.
func TestInJailTheStoreOutputReclaimerIsNotClaimed(t *testing.T) {
	o, _ := testOptions(t)
	writeFile(t, filepath.Join(o.NixStore, "aaa-yolo-jail-install-prefix", "bin", "yolo"), 10)
	o.InJail = func() bool { return true }

	s := storeByKey(t, Inventory(o), "nix.install-prefix")
	if s.Reclaimer.Func != "" || s.Verdict != VerdictHuman {
		t.Errorf("in-jail the install-prefix row claims %+v / %q; the pass is host-only",
			s.Reclaimer, s.Verdict)
	}
	if !strings.Contains(s.Note, "HOST") {
		t.Errorf("the in-jail row does not say a host yolo is what reclaims these: %q", s.Note)
	}
}

// The built-in pack copies are YOLO'S OWN store: listed with the reclaimer that sweeps
// them, under the name packload actually writes (a table key that drifted from
// paths.EmbeddedPacksDir's leaf would quietly report the real directory as "none").
func TestEmbeddedPacksRowIsYolosOwn(t *testing.T) {
	leaf := filepath.Base(paths.EmbeddedPacksDirUnder("/h"))
	if _, ok := stateReclaimers[leaf]; !ok {
		t.Fatalf("stateReclaimers has no %q row — the directory paths.EmbeddedPacksDir names", leaf)
	}
	o, state := testOptions(t)
	writeFile(t, filepath.Join(state, leaf, "0123456789abcdef0123456789abcdef", "pack", "pack.json"), 10)
	rows := stateStores(o, nil)
	var row *Store
	for i := range rows {
		if rows[i].Key == "state."+leaf {
			row = &rows[i]
		}
	}
	if row == nil {
		t.Fatalf("no state.%s row in %v", leaf, rows)
	}
	if row.Verdict != VerdictYolo || row.Reclaimer.Func != "PruneEmbeddedPackTrees" || row.Bytes != 10 {
		t.Errorf("embedded-packs row = verdict %q, reclaimer %q, %d bytes; want yolo's own, "+
			"PruneEmbeddedPackTrees, 10", row.Verdict, row.Reclaimer.Func, row.Bytes)
	}
}

// THE HOST'S MODEL MENUS ARE YOLO'S OWN (docs/design/model-lists-and-pickers.md MM-D27): the row
// for paths.HostModelMenusDir's leaf says what bounds it, and offers the user nothing to delete.
func TestHostModelMenusRowIsYolosOwn(t *testing.T) {
	leaf := filepath.Base(paths.HostModelMenusDirUnder("/h"))
	o, state := testOptions(t)
	writeFile(t, filepath.Join(state, leaf, "codex", "codex", "0123abcd.json"), 12)
	rows := stateStores(o, nil)
	var row *Store
	for i := range rows {
		if rows[i].Key == "state."+leaf {
			row = &rows[i]
		}
	}
	if row == nil {
		t.Fatalf("no state.%s row in %v", leaf, rows)
	}
	if row.Verdict != VerdictYolo || !strings.Contains(row.Reclaimer.Detail, "self-bounded") || row.Bytes != 12 {
		t.Errorf("model-menus row = verdict %q, reclaimer %+v, %d bytes; want yolo's own, self-bounded, 12",
			row.Verdict, row.Reclaimer, row.Bytes)
	}
}

// THE HOST'S PATCHED-EXTENSION TREES ARE YOLO'S OWN (docs/reference/pi-extensions.md §8.3): the
// row for paths.HostTreesDir's leaf says what bounds it, and offers the user nothing to delete —
// the host agent loads these trees through the links `yolo host apply` owns, so a deletion the
// listing invited would leave those links dangling.
func TestHostTreesRowIsYolosOwn(t *testing.T) {
	leaf := filepath.Base(paths.HostTreesDirUnder("/h"))
	o, state := testOptions(t)
	writeFile(t, filepath.Join(state, leaf, "matt--x-12345678", "entrykey", "index.js"), 12)
	rows := stateStores(o, nil)
	var row *Store
	for i := range rows {
		if rows[i].Key == "state."+leaf {
			row = &rows[i]
		}
	}
	if row == nil {
		t.Fatalf("no state.%s row in %v", leaf, rows)
	}
	if row.Verdict != VerdictYolo || row.Reclaimer.Func != "PruneHostTreesLeased" ||
		!strings.Contains(row.Reclaimer.Detail, "lease-gated") || row.Bytes != 12 {
		t.Errorf("host-trees row = verdict %q, reclaimer %+v, %d bytes; want the lease-gated "+
			"PruneHostTreesLeased reclaimer, 12", row.Verdict, row.Reclaimer, row.Bytes)
	}
}

// The host's per-launch session homes are named with their reaper, so `yolo stores` never reports
// the folder as something nothing cleans (docs/reference/per-session-profiles.md, Host launches).
func TestHostSessionHomesHaveAReclaimer(t *testing.T) {
	r, ok := stateReclaimers[prune.HostSessionHomesLeaf]
	if !ok || r.Func != "ReapHostSessionHomes" {
		t.Errorf("stateReclaimers[%q] = %+v, %v; want the ReapHostSessionHomes row", prune.HostSessionHomesLeaf, r, ok)
	}
}

// The packs/trees reclaimer is wired into every path that reclaims it (BGC-D1), so `yolo stores`
// names the same triggers the code runs from.
func TestPackTreesReclaimerTriggerNamesEveryWiredPath(t *testing.T) {
	r, ok := stateReclaimers["packs"]
	if !ok || r.Func != "PrunePackTrees" {
		t.Fatalf("stateReclaimers[packs] = %+v, %v; want the PrunePackTrees row", r, ok)
	}
	if want := "yolo prune --apply; post-launch slot; hourly store-gc"; r.Trigger != want {
		t.Errorf("packs Trigger = %q, want %q", r.Trigger, want)
	}
}

// The sealed build cache (paths.SealedBuildCacheLeaf) is YOLO'S OWN store: inventoried as
// state.build-cache with VerdictYolo and reclaimer PurgeSealedBuildCache (SBC-D5).
func TestSealedBuildCacheRowIsYolosOwn(t *testing.T) {
	leaf := paths.SealedBuildCacheLeaf
	r, ok := stateReclaimers[leaf]
	if !ok || r.Func != "PurgeSealedBuildCache" {
		t.Fatalf("stateReclaimers[%q] = %+v, %v; want PurgeSealedBuildCache", leaf, r, ok)
	}
	o, state := testOptions(t)
	writeFile(t, filepath.Join(state, leaf, "go-build", "00", "artifact"), 42)
	rows := stateStores(o, nil)
	var row *Store
	for i := range rows {
		if rows[i].Key == "state."+leaf {
			row = &rows[i]
		}
	}
	if row == nil {
		t.Fatalf("no state.%s row in %v", leaf, rows)
	}
	if row.Verdict != VerdictYolo || row.Reclaimer.Func != "PurgeSealedBuildCache" || row.Bytes != 42 {
		t.Errorf("build-cache row = verdict %q, reclaimer %q, %d bytes; want VerdictYolo, "+
			"PurgeSealedBuildCache, 42", row.Verdict, row.Reclaimer.Func, row.Bytes)
	}
	wantDetail := "go-build, go-mod, npm, pnpm-store, uv, and cargo caches older than --cache-age"
	if row.Reclaimer.Detail != wantDetail {
		t.Errorf("build-cache row Reclaimer.Detail = %q, want %q", row.Reclaimer.Detail, wantDetail)
	}
}

// The keyed build cache ("build-cache-keyed") is YOLO'S OWN store: inventoried as
// state.build-cache-keyed with VerdictYolo and reclaimer PurgeSealedKeyedCache (CBC-D6).
func TestSealedKeyedCacheRowIsYolosOwn(t *testing.T) {
	leaf := "build-cache-keyed"
	r, ok := stateReclaimers[leaf]
	if !ok || r.Func != "PurgeSealedKeyedCache" {
		t.Fatalf("stateReclaimers[%q] = %+v, %v; want PurgeSealedKeyedCache", leaf, r, ok)
	}
	o, state := testOptions(t)
	writeFile(t, filepath.Join(state, leaf, "scope-1234", "entry.tar.gz"), 84)
	rows := stateStores(o, nil)
	var row *Store
	for i := range rows {
		if rows[i].Key == "state."+leaf {
			row = &rows[i]
		}
	}
	if row == nil {
		t.Fatalf("no state.%s row in %v", leaf, rows)
	}
	if row.Verdict != VerdictYolo || row.Reclaimer.Func != "PurgeSealedKeyedCache" || row.Bytes != 84 {
		t.Errorf("build-cache-keyed row = verdict %q, reclaimer %q, %d bytes; want VerdictYolo, "+
			"PurgeSealedKeyedCache, 84", row.Verdict, row.Reclaimer.Func, row.Bytes)
	}
	wantDetail := "keyed build cache snapshots older than --cache-age"
	if row.Reclaimer.Detail != wantDetail {
		t.Errorf("build-cache-keyed row Reclaimer.Detail = %q, want %q", row.Reclaimer.Detail, wantDetail)
	}
	wantTrigger := "yolo prune --apply"
	if row.Reclaimer.Trigger != wantTrigger {
		t.Errorf("build-cache-keyed row Reclaimer.Trigger = %q, want %q", row.Reclaimer.Trigger, wantTrigger)
	}
}

// An empty podman-workloads state must not reach the developer's real podman: testOptions
// stubs it, so the inventory's absent-machine view is the test's own.
func TestTestOptionsStubsPodmanWorkloads(t *testing.T) {
	o, _ := testOptions(t)
	if got := o.PodmanWorkloads(); got.Conflict != nil || got.Missing || got.Err != nil {
		t.Fatalf("testOptions PodmanWorkloads() = %+v; want the empty state", got)
	}
}

// THE SHARED TREE COPIES ARE YOLO'S OWN, AND THEIR RECLAIMER IS CALLED (stc4). The row for
// paths.SharedTreeCopyRoot's leaf names PruneSharedTreeCopies, and that symbol is invoked from
// the production store passes, not just defined. A reaper that stops being called would keep
// its table row and silently stop reclaiming.
func TestTreeCopiesRowIsYolosOwn(t *testing.T) {
	leaf := filepath.Base(paths.SharedTreeCopyRootUnder("/h"))
	r, ok := stateReclaimers[leaf]
	if !ok {
		t.Fatalf("stateReclaimers has no %q row for the shared tree-copy root", leaf)
	}
	if r.Func != "PruneSharedTreeCopies" {
		t.Errorf("tree-copies reclaimer = %q, want PruneSharedTreeCopies", r.Func)
	}
	if !strings.Contains(r.Detail, "fail-closed") {
		t.Errorf("tree-copies detail = %q: want the fail-closed wording", r.Detail)
	}
	if want := "yolo prune --apply; post-launch slot; hourly store-gc"; r.Trigger != want {
		t.Errorf("tree-copies trigger = %q, want exactly %q", r.Trigger, want)
	}

	o, state := testOptions(t)
	writeFile(t, filepath.Join(state, leaf, "slug", "v1", "tree", "f"), 10)
	var row *Store
	rows := stateStores(o, nil)
	for i := range rows {
		if rows[i].Key == "state."+leaf {
			row = &rows[i]
		}
	}
	if row == nil || row.Verdict != VerdictYolo || row.Reclaimer.Func != "PruneSharedTreeCopies" {
		t.Errorf("tree-copies row = %+v, want a yolo-owned row reclaimed by PruneSharedTreeCopies", row)
	}
}

// The agents row names the shared tree-copies' .discard leftovers, which the stale sweep reaps.
func TestAgentsRowNamesTreeCopyDiscards(t *testing.T) {
	if d := stateReclaimers["agents"].Detail; !strings.Contains(d, "pack-trees/home/tree-copies/.discard") {
		t.Errorf("agents detail %q does not name pack-trees/home/tree-copies/.discard", d)
	}
}

// prunecallsite: every production store pass that wires the tree-copy reaper calls it, and the
// reaper calls PruneSharedTreeCopies. This pins the call sites, so deleting the wiring fails here.
func TestTreeCopyReaperIsCalledFromEverySlot(t *testing.T) {
	runDir := filepath.Join("..", "run")
	want := map[string]bool{"runStoreGCPassWithRuntime": false, "runStorePass": false, "runMacosUserHousekeeping": false}
	for _, f := range parsePackageFiles(t, runDir) {
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok {
				continue
			}
			if _, tracked := want[fn.Name.Name]; !tracked {
				continue
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				if call, ok := n.(*ast.SelectorExpr); ok && call.Sel.Name == "reapSharedTreeCopies" {
					want[fn.Name.Name] = true
				}
				return true
			})
		}
	}
	for name, called := range want {
		if !called {
			t.Errorf("%s does not call reapSharedTreeCopies: the tree-copy reclaimer is not wired into that slot", name)
		}
	}
}

// PruneSharedTreeCopies is CALLED by the manual prune path itself: the call sits inside prune.Run
// in prunecmd.go, not merely somewhere else in internal/prune. A call moved to another file, or
// deleted, fails here.
func TestPruneSharedTreeCopiesIsCalledInProduction(t *testing.T) {
	path := filepath.Join("..", "..", "prune", "prunecmd.go")
	f, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	inRun := false
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "Run" || fn.Recv != nil {
			continue
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			if call, ok := n.(*ast.CallExpr); ok {
				if id, ok := call.Fun.(*ast.Ident); ok && id.Name == "PruneSharedTreeCopies" {
					inRun = true
				}
			}
			return true
		})
	}
	if !inRun {
		t.Error("prune.Run (internal/prune/prunecmd.go) does not call PruneSharedTreeCopies")
	}
}

// ownershipFixture populates every section Inventory can fill: each state child a
// reclaimer names, the broker and stores rows that must never name a prune, a
// heavy and a default cache subdir, and one host-aliased tool cache. A constructor
// that drops its Owner or reclaim command shows up in the rows it returns.
func ownershipFixture(t *testing.T) (Options, Report) {
	t.Helper()
	o, state := testOptions(t)
	root := filepath.Dir(state)
	for name := range stateReclaimers {
		writeFile(t, filepath.Join(state, name, "f"), 10)
	}
	writeFile(t, filepath.Join(state, "broker", "audit.log"), 10)
	writeFile(t, filepath.Join(state, "stores", "x.samples"), 10)
	writeFile(t, filepath.Join(state, "model-menus", "m"), 10)
	writeFile(t, filepath.Join(state, "tap-programs", "f"), 10)
	writeFile(t, filepath.Join(state, "cache", "copilot", "pkg", "f"), 10)
	writeFile(t, filepath.Join(state, "mise", "f"), 10)
	for _, sub := range prune.CachePurgeDefaultSubdirs {
		writeFile(t, filepath.Join(state, "cache", sub, "f"), 10)
	}
	for _, sub := range prune.CachePurgeHeavySubdirs {
		writeFile(t, filepath.Join(state, "cache", sub, "f"), 10)
	}
	hostSrc := filepath.Join(t.TempDir(), "host-cache", "pants", "lmdb_store")
	writeFile(t, filepath.Join(hostSrc, "data.mdb"), 10)
	o.HostCAS = func() []hostcas.Disposition {
		return []hostcas.Disposition{aliasDisposition(hostSrc, filepath.Join(state, "cache", "pants", "lmdb_store"), true)}
	}

	// The configured mise store and the run-as-you tier (the external-mise and run-as-you rows).
	miseDir := filepath.Join(root, "mise-store")
	writeFile(t, filepath.Join(miseDir, "installs", "f"), 10)
	o.MiseStoreExternal = true
	o.MiseStore = func() string { return miseDir }
	runAsYou := filepath.Join(root, "run-as-you-mise")
	writeFile(t, filepath.Join(runAsYou, "installs", "f"), 10)
	o.RunAsYouMiseStore = func() string { return runAsYou }

	// One known workspace: its durable dir, setup dirs, unified home, a rescue, a fresh home,
	// and a pack-declared worktree root.
	ws := filepath.Join(root, "proj")
	o.Workspace = ws
	writeFile(t, filepath.Join(ws, ".yolo", "durable", "f"), 10)
	writeFile(t, filepath.Join(ws, ".yolo", "setups", "f"), 10)
	writeFile(t, filepath.Join(ws, ".yolo", "unified-home", "f"), 10)
	writeFile(t, filepath.Join(paths.SetupStateDir(ws, "podman-self"), paths.FreshHomePrefix+"20260101T000000Z", "f"), 10)
	writeFile(t, filepath.Join(paths.WorkspaceStateDir(ws), stateguard.RescueDirName, "rescued-a", "f"), 10)
	writeFile(t, filepath.Join(ws, "wt", "pkg", "f"), 10)
	o.PackWorktreeRoots = func(string) []packworktree.PackRoots {
		return []packworktree.PackRoots{{Pack: "fixture-pack", Roots: []packdecl.WorktreeRoot{{Path: "wt", Pattern: "pkg"}}}}
	}

	// Apple Container and its tool disks, scratch volumes, and image store: the container
	// sources, whose listing is unanswered here so each section's unknown-state row is what
	// the constructors return.
	o.Sources = []Source{podmanListed(), appleContainerListed()}

	// The yolo-workloads podman machine, which exists only on darwin.
	o.hostPlatform = "darwin/arm64"
	o.PodmanWorkloads = func() macosuser.PodmanWorkloadsState {
		return macosuser.PodmanWorkloadsState{Present: true, State: "running"}
	}

	// The macos-user sandbox account's state dir and home, and its legacy root-owned dir.
	mo, _, _ := macosUserFixture(t)
	legacyFixture(t, &mo)
	o.MacosUser = mo.MacosUser

	return o, Inventory(o)
}

// SB-D7: every row Inventory returns names its owner, and the owner agrees with the row's verdict:
// a yolo row is "yolo", a user row is "user", and another program's row is "host (<tool>)" or a
// bare "host". The fixture populates every section, so a constructor missed here leaves its section
// without a row and fails the section check below.
func TestEveryRowHasAnOwner(t *testing.T) {
	_, rep := ownershipFixture(t)
	if len(rep.Stores) == 0 {
		t.Fatal("fixture produced no rows")
	}
	sections := map[string]bool{}
	for _, s := range rep.Stores {
		sections[s.Section] = true
		if s.Owner == "" {
			t.Errorf("row %q has no owner", s.Key)
			continue
		}
		var wantOwner string
		switch s.Verdict {
		case VerdictYolo:
			wantOwner = "yolo"
		case VerdictHuman:
			wantOwner = "user"
		default:
			if !strings.HasPrefix(s.Owner, "host") {
				t.Errorf("row %q is another program's (verdict %v) but owner is %q", s.Key, s.Verdict, s.Owner)
			}
			continue
		}
		if s.Owner != wantOwner {
			t.Errorf("row %q has verdict %v but owner %q, want %q", s.Key, s.Verdict, s.Owner, wantOwner)
		}
	}
	for _, want := range []string{
		SectionState, SectionMiseStore, SectionCache, SectionAlias, SectionImages, SectionVolumes,
		SectionToolDisks, SectionNix, SectionDurable, SectionSetups, SectionUnifiedHome, SectionRescue,
		SectionFreshHome, SectionPackWorktrees, SectionMacosUser, SectionMacosUserLegacy, SectionPodmanWorkloads,
	} {
		if !sections[want] {
			t.Errorf("the fixture produced no row in %q, so that section's constructor owners are untested", want)
		}
	}
}

// A row whose trigger says `yolo prune` runs its reclaimer must name a reclaim command: a
// missing command on a prune-wired row fails here, not only a wrong one.
func TestPruneWiredRowsNameTheirReclaimCommand(t *testing.T) {
	_, rep := ownershipFixture(t)
	for _, s := range rep.Stores {
		if s.Verdict != VerdictYolo || !strings.Contains(s.Reclaimer.Trigger, "yolo prune") {
			continue
		}
		if s.ReclaimCommand == "" {
			t.Errorf("row %q is wired into yolo prune (trigger %q) but names no reclaim command", s.Key, s.Reclaimer.Trigger)
		}
	}
}

// Every `YOLO_SETUP=<name>` a reclaim command names must be a built-in setup, or `yolo prune`
// silently falls back to a container runtime (selectedSetupBackend drops the lookup error).
func TestReclaimCommandsNameOnlyBuiltInSetups(t *testing.T) {
	_, rep := ownershipFixture(t)
	for _, s := range rep.Stores {
		for _, field := range []string{s.ReclaimCommand, s.Reclaimer.Command} {
			for _, word := range strings.Fields(field) {
				name, ok := strings.CutPrefix(word, "YOLO_SETUP=")
				if !ok {
					continue
				}
				if !setup.IsBuiltIn(name) {
					t.Errorf("row %q names setup %q in %q, which is not a built-in setup", s.Key, name, field)
				}
			}
		}
	}
}

// The mise, copilot, and macos-user rows name the exact command the prune path runs for them,
// including the setup form the same row takes on macos-user.
func TestMiseCopilotAndMacosUserRowsNameTheirPruneCommand(t *testing.T) {
	o, rep := ownershipFixture(t)
	want := map[string]string{
		"mise_store.run-as-you": pruneApply,
		"cache.copilot":         pruneApply,
		"state.macos-user":      "YOLO_SETUP=seatbelt-self " + pruneApply,
	}
	// A Mac has no external mise_store row (externalMiseStores is Linux-only).
	if !o.IsMacOS() {
		want["mise_store"] = pruneApply
	}
	for key, cmd := range want {
		if got := storeByKey(t, rep, key).ReclaimCommand; got != cmd {
			t.Errorf("row %q reclaim_command = %q, want %q", key, got, cmd)
		}
	}
}

// With the mise store configured elsewhere (the fixture's external mise), state/mise is inactive
// legacy data that yolo does not reclaim, so its row names no command.
func TestInactiveStateMiseRowNamesNoCommand(t *testing.T) {
	_, rep := ownershipFixture(t)
	if got := storeByKey(t, rep, "state.mise").ReclaimCommand; got != "" {
		t.Errorf("state.mise on an external mise store reclaim_command = %q, want none (it is inactive legacy data)", got)
	}
}

// With the shared mise store selected, `yolo prune --apply` version-prunes state/mise, so its row
// names that command (the state dir's mise/ row is filled by miseRow).
func TestTheSharedMiseRowNamesItsPruneCommand(t *testing.T) {
	o, state := testOptions(t)
	o.IsMacOS = func() bool { return false }
	writeFile(t, filepath.Join(state, "mise", "installs", "f"), 10)
	if got := storeByKey(t, Inventory(o), "state.mise").ReclaimCommand; got != pruneApply {
		t.Errorf("state.mise reclaim_command = %q, want %q", got, pruneApply)
	}
}

// On macos-user the shared cache's copilot row is judged by the podman setup, so its command names it.
func TestCopilotRowOnMacosUserNamesThePodmanSetup(t *testing.T) {
	o, state := testOptions(t)
	o.SelectedRuntime = func() string { return macosUserRuntime }
	writeFile(t, filepath.Join(state, "cache", "copilot", "pkg", "f"), 10)
	rep := Inventory(o)
	if got := storeByKey(t, rep, "cache.copilot").ReclaimCommand; got != "YOLO_SETUP=podman-self "+pruneApply {
		t.Errorf("cache.copilot on macos-user reclaim_command = %q, want the podman-self form", got)
	}
}

// callNames is every function and method name the non-test files of dirs reference outside
// its own declaration, so a reclaimer's Func can be checked against the code that runs
// `yolo prune`. A reference counts whether it is called or passed as a value: the guest sweeps
// reach macosuser.PruneStagedCtx through a package variable (commands.go's pruneStagedCtx), not
// a direct call. A declaration's own name does not count, or a deleted caller would still pass.
func callNames(t *testing.T, dirs ...string) map[string]bool {
	t.Helper()
	names := map[string]bool{}
	collect := func(n ast.Node) {
		switch x := n.(type) {
		case *ast.Ident:
			names[x.Name] = true
		case *ast.SelectorExpr:
			names[x.Sel.Name] = true
		}
	}
	for _, dir := range dirs {
		for _, f := range parsePackageFiles(t, dir) {
			for _, decl := range f.Decls {
				if fn, ok := decl.(*ast.FuncDecl); ok {
					if fn.Body != nil {
						ast.Inspect(fn.Body, func(n ast.Node) bool { collect(n); return true })
					}
					continue
				}
				ast.Inspect(decl, func(n ast.Node) bool { collect(n); return true })
			}
		}
	}
	return names
}

// calledOrFamily reports whether fn is called by name, or is one member of a family
// of reclaimers the prune path calls (see below).
func calledOrFamily(called map[string]bool, fn string) bool {
	if called[fn] {
		return true
	}
	// A family entry runs as one of its members (PurgeCacheByAge as PurgeCacheByAgeFrom), and
	// an automatic lease-gated reclaimer runs as the prune's own member (PruneHostFloorLeased
	// is run by prune as PruneHostFloor and PruneHostFloorRetained).
	for name := range called {
		if len(name) >= 8 && (strings.HasPrefix(name, fn) || strings.HasPrefix(fn, name)) {
			return true
		}
	}
	return false
}

// A row whose reclaim command is `yolo prune` must have its reclaimer invoked on the
// `yolo prune` path: internal/prune and the internal/cli front door, not only some
// other package that never runs for a prune.
func TestYoloPruneRowsHaveTheirReclaimerInvokedByPrune(t *testing.T) {
	_, rep := ownershipFixture(t)
	called := callNames(t, filepath.Join("..", "..", "prune"), filepath.Join("..", "..", "cli"))
	for _, s := range rep.Stores {
		if !strings.Contains(s.ReclaimCommand, "yolo prune") {
			continue
		}
		fn := s.Reclaimer.Func
		if i := strings.LastIndex(fn, "."); i >= 0 {
			fn = fn[i+1:]
		}
		if fn == "" {
			t.Errorf("row %q emits %q but names no reclaimer", s.Key, s.ReclaimCommand)
			continue
		}
		if !calledOrFamily(called, fn) {
			t.Errorf("row %q emits %q, but its reclaimer %q is never referenced on the yolo prune path",
				s.Key, s.ReclaimCommand, s.Reclaimer.Func)
		}
	}
}

// The rows that must never tell the user to run `yolo prune`: each is self-bounded,
// live-lifecycle, or reclaimed by something other than prune.
func TestRowsThatPruneDoesNotRunEmitNoPruneCommand(t *testing.T) {
	_, rep := ownershipFixture(t)
	for _, key := range []string{"state.tap-programs", "state.broker", "state.stores", "state.model-menus", "volumes.scratch.live"} {
		// storeByKey fails the test when the key is absent, so a renamed row cannot pass by vanishing.
		s := storeByKey(t, rep, key)
		if s.ReclaimCommand != "" {
			t.Errorf("row %q emits reclaim command %q; yolo prune never runs its reclaimer", key, s.ReclaimCommand)
		}
	}
}

// Rows the user, or no one, decides about never get a yolo prune command. The rescue and fresh-home
// rows come from the fixture's own workspace, and their commands are checked on the rows Inventory
// returns, after finishOwnership has copied any reclaim command across.
func TestImagesOtherAndWorkspaceCopiesHaveNoReclaimCommand(t *testing.T) {
	_, rep := ownershipFixture(t)
	seen := map[string]bool{}
	for _, s := range rep.Stores {
		if s.Key == "images.other" || strings.HasPrefix(s.Key, "rescue.") || strings.HasPrefix(s.Key, "freshhome.") {
			seen[strings.SplitN(s.Key, ".", 2)[0]] = true
			if s.ReclaimCommand != "" {
				t.Errorf("row %q emits %q; no single safe command exists, and a rescue or fresh home's bytes may be a session's only copy", s.Key, s.ReclaimCommand)
			}
		}
	}
	for _, prefix := range []string{"rescue", "freshhome"} {
		if !seen[prefix] {
			t.Errorf("the fixture produced no %s.* row, so its empty command is untested", prefix)
		}
	}
}

// Every heavy cache subdir is opt-in, so its reclaim command must carry the flag.
func TestEveryHeavyCacheSubdirEmitsPurgeHeavyCaches(t *testing.T) {
	_, rep := ownershipFixture(t)
	for _, sub := range prune.CachePurgeHeavySubdirs {
		s := storeByKey(t, rep, "cache."+sub)
		if !strings.Contains(s.ReclaimCommand, "--purge-heavy-caches") {
			t.Errorf("cache.%s emits %q, want --purge-heavy-caches", sub, s.ReclaimCommand)
		}
	}
}

// state.cache sums cache/*, so it is the one row marked aggregate.
func TestStateCacheIsMarkedAggregate(t *testing.T) {
	_, rep := ownershipFixture(t)
	if !storeByKey(t, rep, "state.cache").Aggregate {
		t.Error("state.cache is not marked Aggregate; budget ranking would count cache/ twice")
	}
	if storeByKey(t, rep, "cache.pants").Aggregate {
		t.Error("a leaf cache row is marked Aggregate")
	}
}
