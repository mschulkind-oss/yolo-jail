package cli

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/capture"
	"github.com/mschulkind-oss/yolo-jail/internal/capturerecords"
	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/hostfloor"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

func admitBuildFixture(t *testing.T, store *capture.Store, id, bin, source, fork, rev, recipe, content string, when time.Time) *capture.Entry {
	t.Helper()
	staged, err := store.Stage(id)
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(staged, "out")
	if err := os.MkdirAll(filepath.Join(out, "tree", "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(out, "tree", "bin", bin), []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
	m := &capture.Manifest{
		Schema:   1,
		Home:     "/home/agent",
		Platform: "linux/amd64",
		RefScan:  capture.RefScanFull,
		Entries:  []capture.ManifestEntry{{Path: "bin/" + bin, Kind: capture.KindFile, Size: int64(len(content))}},
	}
	if err := capture.WriteManifest(out, m); err != nil {
		t.Fatal(err)
	}
	entry, pub, err := store.AdmitEntryWithPublication(context.Background(), out, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	line := entrypoint.BuildReceipt{
		Bin: bin, Source: source, Key: entry.Key, Digest: capture.DigestHash(entry.Digest),
		Bytes: int64(len(content)), Path: entry.Root, Platform: "linux/amd64",
		Revision: rev, Recipe: recipe, Fork: fork, Series: "series1", Tree: "tree1",
		Tag: "v1.0.0", Version: "1.0.0", Act: entrypoint.ReceiptActRecord, Time: when,
	}.Line()
	if err := entrypoint.AppendReceiptLine(capture.ReceiptsPath(entry.Root), line); err != nil {
		t.Fatal(err)
	}
	if err := pub.Release(); err != nil {
		t.Fatal(err)
	}
	return entry
}

func TestCLIPausedProgramAdmissionBeforeAttributionSurvivesRetirement(t *testing.T) {
	store, inputs, artifacts, produce := programAdmissionFixture(t)
	paused := make(chan struct{})
	resume := make(chan struct{})
	var pauseOnce sync.Once
	done := make(chan error, 1)

	go func() {
		_, err := prepareProgramCapture(context.Background(), store, inputs, artifacts, produce, func(commit func() error) error {
			if err := commit(); err != nil {
				return err
			}
			// Pause AFTER commit (completion marker is on disk) and BEFORE AppendReceiptLine!
			pauseOnce.Do(func() {
				close(paused)
				<-resume
			})
			return nil
		})
		done <- err
	}()

	<-paused
	reap, err := capture.PruneSupersededCaptures(store.Dir, capturerecords.Read, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(reap.Entries) != 0 {
		t.Fatalf("paused admission before attribution was reaped: %+v", reap.Entries)
	}
	close(resume)
	if err := <-done; err != nil {
		t.Fatalf("prepareProgramCapture failed: %v", err)
	}
	selected, err := capture.Select(store, capturerecords.Read)
	if err != nil || len(selected) != 1 {
		t.Fatalf("expected admitted program to be selectable, got (%v, %v)", selected, err)
	}
}

func TestCLIGoodBuildRecoverySurvivesConcurrentRetirement(t *testing.T) {
	store := &capture.Store{Dir: t.TempDir()}
	t1 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Hour)

	// Older good build under recipe-old, superseded by a newer build under recipe-new.
	oldGood := admitBuildFixture(t, store, "good-old", "pi", "git+https://example.com/pi", "f/pi", "rev1", "recipe-old", "old-bin", t1)
	_ = admitBuildFixture(t, store, "good-new", "pi", "git+https://example.com/pi", "f/pi", "rev2", "recipe-new", "new-bin", t2)

	// Recover the good build under recipe-old; hold the cooperative reader obligation while
	// concurrent retirement runs (simulating recovery before good-build persistence).
	good, ob := recoverGoodBuildGuarded(store, "f/pi", "linux/amd64", "recipe-old", 1)
	if good == nil || good.Entry != oldGood.Key || ob == nil {
		t.Fatalf("recoverGoodBuildGuarded = (%+v, %v), want entry %s", good, ob, oldGood.Key)
	}

	reap, err := capture.PruneSupersededCaptures(store.Dir, capturerecords.Read, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(reap.Entries) != 0 {
		t.Fatalf("recovered good build was reaped while obligation held: %+v", reap.Entries)
	}
	if _, err := store.Resolve(oldGood.Key); err != nil {
		t.Fatalf("good build entry missing: %v", err)
	}
	if err := ob.Release(); err != nil {
		t.Fatal(err)
	}
}

func TestCLILazyHandedReadersSurviveConcurrentRetirement(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	store := &capture.Store{Dir: paths.CapturesDirUnder(home)}

	t1 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Hour)
	handedEntry := admitBuildFixture(t, store, "fork-old", "pi", "git+https://example.com/pi", "", "rev-old", "recipe1", "old-fork", t1)

	// Phase 1: Resolve exact key with reader obligation held BEFORE handed-fork record is written,
	// then a newer build supersedes it.
	entry, _, ob, err := resolveForkBuildGuarded(store, "pi", "linux/amd64", "git+https://example.com/pi", "rev-old", "recipe1")
	if err != nil {
		t.Fatalf("resolveForkBuildGuarded: %v", err)
	}
	if entry.Key != handedEntry.Key {
		t.Fatalf("resolved %s, want %s", entry.Key, handedEntry.Key)
	}
	_ = admitBuildFixture(t, store, "fork-new", "pi", "git+https://example.com/pi", "", "rev-new", "recipe1", "new-fork", t2)

	reap, err := capture.PruneSupersededCapturesWithOptions(context.Background(), store.Dir, capturerecords.Read, true, capture.RetireOptions{
		ProtectedKeys: run.HandedForkKeys,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(reap.Entries) != 0 {
		t.Fatalf("exact-resolved entry reaped before handoff: %+v", reap.Entries)
	}

	// Phase 2: Establish lazy handed-fork record on disk, then release the resolution obligation.
	if err := os.MkdirAll(filepath.Join(paths.AgentsDir(), "jail-1"), 0o755); err != nil {
		t.Fatal(err)
	}
	packTree := paths.PackTreeRoot("jail-1")
	if err := os.MkdirAll(packTree, 0o755); err != nil {
		t.Fatal(err)
	}
	handedJSON := `{"schema":1,"forks":{"pi":{"key":"` + handedEntry.Key + `","reason":"pinned"}}}`
	if err := os.WriteFile(filepath.Join(packTree, "pi.forks.json"), []byte(handedJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ob.Release(); err != nil {
		t.Fatal(err)
	}

	// Concurrent retirement with HandedForkKeys must still retain handedEntry!
	reap, err = capture.PruneSupersededCapturesWithOptions(context.Background(), store.Dir, capturerecords.Read, true, capture.RetireOptions{
		ProtectedKeys: run.HandedForkKeys,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(reap.Entries) != 0 {
		t.Fatalf("lazy handed entry reaped while jail still handed it: %+v", reap.Entries)
	}
	if _, err := store.Resolve(handedEntry.Key); err != nil {
		t.Fatalf("handed entry missing: %v", err)
	}
}

func clearUseRecord(t *testing.T, store *capture.Store, key string) {
	t.Helper()
	p := filepath.Join(store.AutoDir(), "gc", "use", key+".json")
	if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if store.ReadVerifiedUse(key).Known {
		t.Fatalf("expected %s verified use to be cleared", key)
	}
}

func TestCLIResolutionAndReusePathsRecordVerifiedUse(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	store := &capture.Store{Dir: paths.CapturesDir()}
	t1 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

	// 1. resolveProgramCaptureFor & resolveFloorCapture & prepareProgramCapture hit path
	progInputs := capture.ProgramInputs{
		Owner: "mypack", Bin: "tool", Declared: "https://example.com/tool",
		Resolver: "native", Release: "1.0.0", Recipe: "default",
		Runtime: "podman", Platform: "linux/amd64",
	}
	progIdentity, err := progInputs.Identity()
	if err != nil {
		t.Fatal(err)
	}
	staged, err := store.Stage("prog-hit")
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(staged, "out")
	if err := os.MkdirAll(filepath.Join(out, "tree", ".local", "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(out, "tree", ".local", "bin", "tool"), []byte("prog"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := capture.WriteManifest(out, &capture.Manifest{
		Schema:   1,
		Home:     "/home/agent",
		Platform: "linux/amd64",
		RefScan:  capture.RefScanFull,
		Surfaces: []string{".local/bin/tool"},
		Entries:  []capture.ManifestEntry{{Path: ".local/bin/tool", Kind: capture.KindFile, Size: 4, Mode: "0755"}},
	}); err != nil {
		t.Fatal(err)
	}
	progEntry, pub, err := store.AdmitEntryWithPublication(context.Background(), out, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	progLine := entrypoint.CaptureReceipt{
		Bin: "tool", Declared: "https://example.com/tool", Key: progEntry.Key,
		Digest: capture.DigestHash(progEntry.Digest), Bytes: 4, Path: progEntry.Root,
		Platform: "linux/amd64", Compatibility: progIdentity, Time: t1,
	}.Line()
	if err := entrypoint.AppendReceiptLine(capture.ReceiptsPath(progEntry.Root), progLine); err != nil {
		t.Fatal(err)
	}
	if err := pub.Release(); err != nil {
		t.Fatal(err)
	}

	clearUseRecord(t, store, progEntry.Key)
	if _, _, err := resolveProgramCaptureFor(store, "tool", "linux/amd64", progIdentity); err != nil {
		t.Fatalf("resolveProgramCaptureFor: %v", err)
	}
	if !store.ReadVerifiedUse(progEntry.Key).Known {
		t.Fatal("resolveProgramCaptureFor did not record verified use")
	}

	clearUseRecord(t, store, progEntry.Key)
	gotProg, err := prepareProgramCapture(context.Background(), store, progInputs, []string{".local/bin/tool"}, func(context.Context, string) error {
		t.Fatal("prepareProgramCapture hit path must not run produce")
		return nil
	}, func(commit func() error) error { return commit() })
	if err != nil || gotProg.Key != progEntry.Key {
		t.Fatalf("prepareProgramCapture hit = (%v, %v), want %s", gotProg, err, progEntry.Key)
	}
	if !store.ReadVerifiedUse(progEntry.Key).Known {
		t.Fatal("prepareProgramCapture hit path did not record verified use")
	}

	// Floor capture (without compatibility)
	stagedFloor, err := store.Stage("floor-hit")
	if err != nil {
		t.Fatal(err)
	}
	outFloor := filepath.Join(stagedFloor, "out")
	if err := os.MkdirAll(filepath.Join(outFloor, "tree", "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outFloor, "tree", "bin", "floortool"), []byte("floor"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := capture.WriteManifest(outFloor, &capture.Manifest{
		Schema: 1, Home: "/home/agent", Platform: "linux/amd64", RefScan: capture.RefScanFull,
		Entries: []capture.ManifestEntry{{Path: "bin/floortool", Kind: capture.KindFile, Size: 5}},
	}); err != nil {
		t.Fatal(err)
	}
	floorEntry, pubFloor, err := store.AdmitEntryWithPublication(context.Background(), outFloor, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	floorLine := entrypoint.CaptureReceipt{
		Bin: "floortool", Declared: "https://example.com/floortool", Key: floorEntry.Key,
		Digest: capture.DigestHash(floorEntry.Digest), Bytes: 5, Path: floorEntry.Root,
		Platform: "linux/amd64", Time: t1,
	}.Line()
	if err := entrypoint.AppendReceiptLine(capture.ReceiptsPath(floorEntry.Root), floorLine); err != nil {
		t.Fatal(err)
	}
	if err := pubFloor.Release(); err != nil {
		t.Fatal(err)
	}
	clearUseRecord(t, store, floorEntry.Key)
	if _, _, err := resolveFloorCapture(store, "floortool", "linux/amd64"); err != nil {
		t.Fatalf("resolveFloorCapture: %v", err)
	}
	if !store.ReadVerifiedUse(floorEntry.Key).Known {
		t.Fatal("resolveFloorCapture did not record verified use")
	}

	// 2. resolveForkBuild
	forkEntry := admitBuildFixture(t, store, "fork-use", "pi", "git+https://example.com/pi", "", "rev1", "recipe1", "fork-bytes", t1)
	clearUseRecord(t, store, forkEntry.Key)
	if _, _, err := resolveForkBuild(store, "pi", "linux/amd64", "git+https://example.com/pi", "rev1", "recipe1"); err != nil {
		t.Fatalf("resolveForkBuild: %v", err)
	}
	if !store.ReadVerifiedUse(forkEntry.Key).Known {
		t.Fatal("resolveForkBuild did not record verified use")
	}

	// 3. resolvePatchedBuild & recoverGoodBuild & floorPatchedBuild
	patchedEntry := admitBuildFixture(t, store, "patched-use", "pi", "git+https://example.com/pi", "fork-pi", "rev2", "recipe2", "patched-bytes", t1)
	clearUseRecord(t, store, patchedEntry.Key)
	if _, _, err := resolvePatchedBuild(store, "fork-pi", "pi", "linux/amd64", "git+https://example.com/pi", "rev2", "recipe2"); err != nil {
		t.Fatalf("resolvePatchedBuild: %v", err)
	}
	if !store.ReadVerifiedUse(patchedEntry.Key).Known {
		t.Fatal("resolvePatchedBuild did not record verified use")
	}

	clearUseRecord(t, store, patchedEntry.Key)
	if g := recoverGoodBuild(store, "fork-pi", "linux/amd64", "recipe2", 1); g == nil || g.Entry != patchedEntry.Key {
		t.Fatalf("recoverGoodBuild = %+v, want %s", g, patchedEntry.Key)
	}
	if !store.ReadVerifiedUse(patchedEntry.Key).Known {
		t.Fatal("recoverGoodBuild did not record verified use")
	}

	// floorPatchedBuild uses floorPatchedPlatform() and patchedBuildSource(fork.Source)
	fpPlatform := floorPatchedPlatform()
	stagedFP, err := store.Stage("floor-patched-use")
	if err != nil {
		t.Fatal(err)
	}
	outFP := filepath.Join(stagedFP, "out")
	if err := os.MkdirAll(filepath.Join(outFP, "tree", "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outFP, "tree", "bin", "pi"), []byte("fp-bytes"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := capture.WriteManifest(outFP, &capture.Manifest{
		Schema: 1, Home: "/home/agent", Platform: fpPlatform, RefScan: capture.RefScanFull,
		Entries: []capture.ManifestEntry{{Path: "bin/pi", Kind: capture.KindFile, Size: 8}},
	}); err != nil {
		t.Fatal(err)
	}
	fpEntry, pubFP, err := store.AdmitEntryWithPublication(context.Background(), outFP, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	fpFork := packload.Fork{Pack: "mypack", Bin: "pi", Source: "git+https://example.com/pi"}
	fpLine := entrypoint.BuildReceipt{
		Bin: "pi", Source: patchedBuildSource(fpFork.Source), Key: fpEntry.Key,
		Digest: capture.DigestHash(fpEntry.Digest), Bytes: 8, Path: fpEntry.Root,
		Platform: fpPlatform, Revision: "rev3", Recipe: "recipe3", Fork: fpFork.Key(),
		Act: entrypoint.ReceiptActRecord, Time: t1,
	}.Line()
	if err := entrypoint.AppendReceiptLine(capture.ReceiptsPath(fpEntry.Root), fpLine); err != nil {
		t.Fatal(err)
	}
	if err := pubFP.Release(); err != nil {
		t.Fatal(err)
	}
	clearUseRecord(t, store, fpEntry.Key)
	prog := hostfloor.Program{
		Pack:    "base",
		Install: packdecl.Install{Kind: "source", Bin: "pi", Source: fpFork.Source, ForkedBy: fpFork.Pack},
	}
	pb, err := floorPatchedBuild(prog, &packsrc.GoodBuild{Commit: "rev3", Recipe: "recipe3", Entry: fpEntry.Key}, "recipe3")
	if err != nil || pb == nil || pb.Entry == nil || pb.Entry.Key != fpEntry.Key {
		t.Fatalf("floorPatchedBuild = (%+v, %v), want %s", pb, err, fpEntry.Key)
	}
	if !store.ReadVerifiedUse(fpEntry.Key).Known {
		t.Fatal("floorPatchedBuild did not record verified use")
	}
}
