package cli

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/capture"
	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/perf"
	"github.com/mschulkind-oss/yolo-jail/internal/treedigest"
)

// deliverReusing runs one macos-user launch's tree arm for the fixture's extension with root as
// the request's stable copy root (TreeBuildRequest.ReuseCopies).
func (fx *treeFixture) deliverReusing(t *testing.T, root string) (run.TreeDelivery, string) {
	t.Helper()
	var out, errw syncBuffer
	req := run.TreeBuildRequest{Trees: []packload.Fork{fx.tree(t)}, Platform: patchedTestPlatform, Runtime: "macos-user",
		Workspace: "/ws", Build: true, CopyRoot: root, ReuseCopies: true}
	got := deliverTreesForLaunch(req, &out, &errw, false)
	return got[treeKeyCLI], out.String() + errw.String()
}

// countTreeCopies counts the copies the tree arm makes from here on.
func countTreeCopies(t *testing.T) *int {
	t.Helper()
	n := 0
	prev := treeCopied
	treeCopied = func(key string) { n++; prev(key) }
	t.Cleanup(func() { treeCopied = prev })
	return &n
}

// AN UNCHANGED macos-user RELAUNCH COPIES NO TREE: the second launch is handed the copy the first
// made, the same directory and the same inodes, and it is still a copy — never the store's own
// inode. Red while every launch copied its tree out of the store again (preparation.copy_install).
func TestAMacosUserLaunchReusesItsTreeCopyWhileTheEntryIsUnchanged(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx := newTreeFixture(t, `"f.txt"`)
	copies := countTreeCopies(t)
	root := filepath.Join(t.TempDir(), "tree-copies")
	first, out := fx.deliverReusing(t, root)
	if first.Dir == "" {
		t.Fatalf("no copy was delivered: %+v\n%s", first, out)
	}
	second, out := fx.deliverReusing(t, root)
	if second.Dir != first.Dir || second.Entry != first.Entry {
		t.Fatalf("the relaunch was handed %+v, the first launch %+v\n%s", second, first, out)
	}
	if *copies != 1 {
		t.Errorf("two launches of one unchanged build made %d copies, want 1", *copies)
	}
	if ino(t, filepath.Join(first.Dir, "f.txt")) != ino(t, filepath.Join(second.Dir, "f.txt")) {
		t.Error("the relaunch's copy is not the first launch's")
	}
	entry, err := (&capture.Store{Dir: paths.CapturesDir()}).Resolve(first.Entry)
	if err != nil {
		t.Fatal(err)
	}
	stored := filepath.Join(entry.Tree, filepath.FromSlash(packdecl.TreeReservedDir("tool-ext")), "f.txt")
	if ino(t, stored) == ino(t, filepath.Join(second.Dir, "f.txt")) {
		t.Error("the reused copy is the store's own inode")
	}
	if got, err := os.ReadFile(filepath.Join(second.Dir, "f.txt")); err != nil ||
		string(got) != lines30(map[int]string{10: "ten", 12: "twelve"}) {
		t.Errorf("the reused copy's f.txt = %q (%v)", got, err)
	}
}

// A REUSABLE COPY WHOSE ENTRY IS REAPED WHILE IT RUNS is never put in place: the marker gone when
// the copy ends, it is removed and the record re-read once, and the copy handed is the second one,
// whole, with nothing left beside it. This matters more here than for a per-launch copy, which one
// launch reads: a partial copy at its final name would be handed to every later launch of the
// build. Red with the completion check after the copy deleted.
func TestAReusableTreeCopyWhoseEntryIsReapedIsNeverPutInPlace(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx := newTreeFixture(t, `"f.txt"`)
	reaped := 0
	prev := treeCopied
	treeCopied = func(key string) {
		if reaped == 0 {
			reaped++
			if err := (&capture.Store{Dir: paths.CapturesDir()}).ReapEntry(key); err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Cleanup(func() { treeCopied = prev })
	root := filepath.Join(t.TempDir(), "tree-copies")
	d, out := fx.deliverReusing(t, root)
	if d.Dir == "" || len(fx.builds) != 2 || !strings.Contains(out, "was reaped while this launch copied it") {
		t.Fatalf("delivered %+v after %d builds:\n%s", d, len(fx.builds), out)
	}
	if _, err := os.Stat(filepath.Join(d.Dir, "f.txt")); err != nil {
		t.Errorf("the second copy is not whole: %v", err)
	}
	slug := filepath.Dir(filepath.Dir(d.Dir))
	ents, err := os.ReadDir(slug)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range ents {
		if p := filepath.Join(slug, e.Name()); p != filepath.Dir(d.Dir) {
			t.Errorf("%s was left beside the copy", p)
		}
	}
}

// A COPY NO LAUNCH HOLDS IS REAPED, and one a launch holds is not: another entry's copy of the same
// extension, and a directory a crashed launch left with no lease, go when a launch settles its own;
// a copy whose lease another process holds stays. Red with every old copy kept forever, or with a
// held one removed under the launch about to deliver it.
func TestAMacosUserLaunchReapsOnlyTheTreeCopiesNoLaunchHolds(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx := newTreeFixture(t, `"f.txt"`)
	root := filepath.Join(t.TempDir(), "tree-copies")
	first, out := fx.deliverReusing(t, root)
	if first.Dir == "" {
		t.Fatalf("no copy was delivered: %+v\n%s", first, out)
	}
	slug := filepath.Dir(filepath.Dir(first.Dir))
	sibling := func(name string, leased bool) string {
		t.Helper()
		dir := filepath.Join(slug, name)
		if err := os.MkdirAll(filepath.Join(dir, treeCopyTreeLeaf), 0o755); err != nil {
			t.Fatal(err)
		}
		if leased {
			if err := os.WriteFile(filepath.Join(dir, treeCopyLeaseLeaf), nil, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return dir
	}
	stale := sibling("stale-entry", true)
	orphan := sibling(".tmp-crashed", false)
	held := sibling("held-entry", true)
	lease, err := os.Open(filepath.Join(held, treeCopyLeaseLeaf))
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()
	if err := syscall.Flock(int(lease.Fd()), syscall.LOCK_SH); err != nil {
		t.Fatal(err)
	}

	again, out := fx.deliverReusing(t, root)
	if again.Dir != first.Dir {
		t.Fatalf("the relaunch was handed %+v\n%s", again, out)
	}
	for _, gone := range []string{stale, orphan} {
		if _, err := os.Lstat(gone); !os.IsNotExist(err) {
			t.Errorf("%s survived the relaunch (%v)", gone, err)
		}
	}
	if _, err := os.Lstat(held); err != nil {
		t.Errorf("a copy another process holds was reaped: %v", err)
	}
	if _, err := os.Stat(filepath.Join(first.Dir, "f.txt")); err != nil {
		t.Errorf("the launch's own copy went: %v", err)
	}
}

func TestAPodmanLaunchReusesUnchangedPatchedExtensionCopy(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx := newTreeFixture(t, `"f.txt"`)
	copies := countTreeCopies(t)
	root := filepath.Join(t.TempDir(), "tree-copies")
	deliver := func() (run.TreeDelivery, []perf.Event) {
		var events []perf.Event
		log := perf.NewTraced(nil, perf.MintTrace(), func(e perf.Event) { events = append(events, e) })
		req := run.TreeBuildRequest{
			Trees:       []packload.Fork{fx.tree(t)},
			Platform:    patchedTestPlatform,
			Runtime:     "podman",
			Workspace:   "/ws",
			Build:       true,
			CopyRoot:    root,
			ReuseCopies: true,
		}
		_, got := runBuildSlot(run.BuildSlotRequest{Trees: &req, Perf: log}, io.Discard, false)
		return got[treeKeyCLI], events
	}

	first, _ := deliver()
	if first.Dir == "" {
		t.Fatal("first podman delivery returned empty dir")
	}
	second, events := deliver()
	if second.Dir != first.Dir || second.Entry != first.Entry {
		t.Fatalf("second delivery = %+v, want %+v", second, first)
	}
	if *copies != 1 {
		t.Errorf("two podman launches of unchanged build made %d copies, want 1", *copies)
	}
	var startAttrs, endAttrs = map[string]string{}, map[string]string{}
	for _, e := range events {
		if e.Name != "preparation.copy_install" {
			continue
		}
		for _, a := range e.Attrs {
			if e.Kind == perf.KindStart {
				startAttrs[a.Key] = a.Value
			} else if e.Kind == perf.KindEnd {
				endAttrs[a.Key] = a.Value
			}
		}
	}
	if startAttrs["reuse"] != "true" || endAttrs["mode"] != "reused" {
		t.Errorf("preparation.copy_install attrs start=%+v end=%+v, want reuse=true mode=reused", startAttrs, endAttrs)
	}
}

func TestReusableTreeCopyInvalidatesOnSourcePatchAndDestinationChanges(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx := newTreeFixture(t, `"f.txt"`)
	stubAtLaunchTiming(t)
	copies := countTreeCopies(t)
	root := filepath.Join(t.TempDir(), "tree-copies")

	deliverPodman := func() run.TreeDelivery {
		t.Helper()
		req := run.TreeBuildRequest{
			Trees:       []packload.Fork{fx.tree(t)},
			Platform:    patchedTestPlatform,
			Runtime:     "podman",
			Workspace:   "/ws",
			Build:       true,
			CopyRoot:    root,
			ReuseCopies: true,
		}
		_, got := runBuildSlot(run.BuildSlotRequest{Trees: &req}, io.Discard, false)
		return got[treeKeyCLI]
	}

	releaseLeases := func() {
		heldTreeCopiesMu.Lock()
		for _, l := range heldTreeCopies {
			_ = l.Close()
		}
		heldTreeCopies = nil
		heldTreeCopiesMu.Unlock()
	}

	// 1. Initial copy.
	first := deliverPodman()
	if first.Dir == "" || *copies != 1 {
		t.Fatalf("initial delivery = %+v, copies = %d", first, *copies)
	}
	copyRoot := filepath.Dir(first.Dir)
	releaseLeases()

	// 2. Tampering with destination tree forces invalidation and recopy.
	if err := os.WriteFile(filepath.Join(first.Dir, "f.txt"), []byte("tampered\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	afterTamper := deliverPodman()
	if afterTamper.Dir == "" || *copies != 2 {
		t.Fatalf("after destination tamper: delivery = %+v, copies = %d (want 2)", afterTamper, *copies)
	}
	if got, err := os.ReadFile(filepath.Join(afterTamper.Dir, "f.txt")); err != nil ||
		string(got) != lines30(map[int]string{10: "ten", 12: "twelve"}) {
		t.Errorf("recopied f.txt = %q (%v)", got, err)
	}
	releaseLeases()

	// 3. Corrupting or removing destination stamp forces invalidation and recopy.
	if err := os.WriteFile(filepath.Join(copyRoot, treeCopyStampLeaf), []byte(`{"format":"bad"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	afterBadStamp := deliverPodman()
	if afterBadStamp.Dir == "" || *copies != 3 {
		t.Fatalf("after bad stamp: delivery = %+v, copies = %d (want 3)", afterBadStamp, *copies)
	}
	releaseLeases()
	if err := os.Remove(filepath.Join(copyRoot, treeCopyStampLeaf)); err != nil {
		t.Fatal(err)
	}
	afterMissingStamp := deliverPodman()
	if afterMissingStamp.Dir == "" || *copies != 4 {
		t.Fatalf("after missing stamp: delivery = %+v, copies = %d (want 4)", afterMissingStamp, *copies)
	}
	releaseLeases()

	// 4. Patch change (even with the same store entry key) invalidates stamp and recopies.
	f := fx.tree(t)
	f.Root = t.TempDir()
	f.Patches = "patches"
	writeFile(t, filepath.Join(f.Root, f.Patches, "0001-alt.patch"),
		"From 0000000000000000000000000000000000000000 Mon Sep 17 00:00:00 2001\nSubject: [PATCH] alt\n\n---\n")
	_, stats, err := copyTreeForLaunchStats(f, afterMissingStamp.Entry, root, true, io.Discard)
	if err != nil {
		t.Fatalf("copyTreeForLaunchStats after patch change: %v", err)
	}
	if stats.mode == "reused" || *copies != 5 {
		t.Fatalf("after patch change: stats=%+v copies=%d, want recopy (copies=5)", stats, *copies)
	}

	// 5. Source tree change (new upstream commit + tag -> new build) invalidates and recopies.
	writeFile(t, filepath.Join(fx.repo, "f.txt"), lines30(map[int]string{10: "ten", 12: "twelve", 25: "twenty-five"}))
	upstreamGit(t, fx.repo, "add", "f.txt")
	upstreamGit(t, fx.repo, "commit", "-q", "-m", "upstream change")
	upstreamGit(t, fx.repo, "tag", "v1.1.0")
	fx.setNow(fx.now.Add(2 * time.Hour))
	afterSource := deliverPodman()
	if afterSource.Dir == "" || afterSource.Entry == afterMissingStamp.Entry || *copies != 6 {
		t.Fatalf("after source change: delivery=%+v (prev entry %s) copies=%d, want new entry and copies=6",
			afterSource, afterMissingStamp.Entry, *copies)
	}
}

func TestReusableTreeCopyWritesStatDigestAndFallsBackOnLegacyStamp(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx := newTreeFixture(t, `"f.txt"`)
	copies := countTreeCopies(t)
	root := filepath.Join(t.TempDir(), "tree-copies")
	deliver := func() run.TreeDelivery {
		t.Helper()
		req := run.TreeBuildRequest{
			Trees:       []packload.Fork{fx.tree(t)},
			Platform:    patchedTestPlatform,
			Runtime:     "podman",
			Workspace:   "/ws",
			Build:       true,
			CopyRoot:    root,
			ReuseCopies: true,
		}
		_, got := runBuildSlot(run.BuildSlotRequest{Trees: &req}, io.Discard, false)
		return got[treeKeyCLI]
	}

	first := deliver()
	if first.Dir == "" || *copies != 1 {
		t.Fatalf("initial delivery = %+v, copies = %d", first, *copies)
	}
	stampPath := filepath.Join(filepath.Dir(first.Dir), treeCopyStampLeaf)
	raw, err := os.ReadFile(stampPath)
	if err != nil {
		t.Fatalf("read stamp: %v", err)
	}
	var stamp treeCopyStamp
	if err := json.Unmarshal(raw, &stamp); err != nil {
		t.Fatalf("unmarshal stamp: %v", err)
	}
	if stamp.StatDigest == "" {
		t.Fatalf("expected non-empty StatDigest in stamp: %+v", stamp)
	}

	// Legacy stamp (no StatDigest) still verifies via treedigest.Of and reuses without recopying.
	stamp.StatDigest = ""
	legacyBytes, err := json.Marshal(stamp)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stampPath, legacyBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	reused := deliver()
	if reused.Dir != first.Dir || *copies != 1 {
		t.Fatalf("legacy stamp reuse: delivery=%+v copies=%d, want %s and copies=1", reused, *copies, first.Dir)
	}
}

func TestStatTreeDigestDetectsEditsChmodsAdditionsDeletionsAndSymlinks(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "node_modules", "pkg", "bin")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	fileA := filepath.Join(sub, "cli.js")
	if err := os.WriteFile(fileA, []byte("console.log('a');\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	linkA := filepath.Join(root, "node_modules", ".bin", "pkg")
	if err := os.MkdirAll(filepath.Dir(linkA), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../pkg/bin/cli.js", linkA); err != nil {
		t.Fatal(err)
	}

	base, err := statTreeDigest(root)
	if err != nil {
		t.Fatalf("statTreeDigest(base): %v", err)
	}
	again, err := statTreeDigest(root)
	if err != nil || again != base {
		t.Fatalf("statTreeDigest not deterministic: %q vs %q (%v)", again, base, err)
	}

	// 1. Exec bit change (chmod +x)
	if err := os.Chmod(fileA, 0o755); err != nil {
		t.Fatal(err)
	}
	afterChmod, err := statTreeDigest(root)
	if err != nil || afterChmod == base {
		t.Fatalf("chmod +x did not change statTreeDigest: %q (%v)", afterChmod, err)
	}

	// 2. File content edit (with explicit mtime bump to avoid coarse FS timestamp ties)
	if err := os.WriteFile(fileA, []byte("console.log('b');\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(fileA, future, future); err != nil {
		t.Fatal(err)
	}
	afterEdit, err := statTreeDigest(root)
	if err != nil || afterEdit == afterChmod {
		t.Fatalf("content edit did not change statTreeDigest: %q (%v)", afterEdit, err)
	}

	// 3. Symlink retarget
	if err := os.Remove(linkA); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../pkg/bin/other.js", linkA); err != nil {
		t.Fatal(err)
	}
	afterLink, err := statTreeDigest(root)
	if err != nil || afterLink == afterEdit {
		t.Fatalf("symlink retarget did not change statTreeDigest: %q (%v)", afterLink, err)
	}

	// 4. Addition
	extra := filepath.Join(sub, "extra.js")
	if err := os.WriteFile(extra, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	afterAdd, err := statTreeDigest(root)
	if err != nil || afterAdd == afterLink {
		t.Fatalf("addition did not change statTreeDigest: %q (%v)", afterAdd, err)
	}

	// 5. Deletion
	if err := os.Remove(extra); err != nil {
		t.Fatal(err)
	}
	afterDel, err := statTreeDigest(root)
	if err != nil || afterDel != afterLink {
		t.Fatalf("deletion did not restore statTreeDigest: got %q, want %q (%v)", afterDel, afterLink, err)
	}

	// 6. Symlink root is rejected
	symRoot := filepath.Join(t.TempDir(), "symroot")
	if err := os.Symlink(root, symRoot); err != nil {
		t.Fatal(err)
	}
	if _, err := statTreeDigest(symRoot); err == nil {
		t.Fatal("expected error for symlink root")
	}
}

func TestVerifyTreeCopyStampBackfillsStatDigestFromLegacyStamp(t *testing.T) {
	dir := t.TempDir()
	treeDir := filepath.Join(dir, treeCopyTreeLeaf)
	if err := os.MkdirAll(filepath.Join(treeDir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(treeDir, "sub", "index.js")
	if err := os.WriteFile(file, []byte("export const ok = true;\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	td, err := treedigest.Of(treeDir)
	if err != nil {
		t.Fatal(err)
	}
	want := treeCopyStamp{
		Format:      treeCopyFormat,
		Key:         "k1",
		Prefix:      "ext",
		Ext:         "pack/ext",
		PatchDigest: "pd1",
	}
	legacy := want
	legacy.TreeDigest = td
	raw, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	stampPath := filepath.Join(dir, treeCopyStampLeaf)
	if err := os.WriteFile(stampPath, raw, 0o644); err != nil {
		t.Fatal(err)
	}

	if !verifyTreeCopyStamp(dir, want) {
		t.Fatal("verifyTreeCopyStamp rejected valid legacy stamp")
	}

	updatedRaw, err := os.ReadFile(stampPath)
	if err != nil {
		t.Fatal(err)
	}
	var updated treeCopyStamp
	if err := json.Unmarshal(updatedRaw, &updated); err != nil {
		t.Fatal(err)
	}
	if updated.StatDigest == "" {
		t.Fatalf("expected StatDigest to be backfilled after legacy verification, got %+v", updated)
	}

	// Tamper with the tree; StatDigest-based verification must now catch it without treedigest.Of.
	if err := os.WriteFile(file, []byte("export const ok = false;\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if verifyTreeCopyStamp(dir, want) {
		t.Fatal("verifyTreeCopyStamp accepted tampered tree after StatDigest backfill")
	}
}
