package cli

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/capture"
	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/perf"
	"github.com/mschulkind-oss/yolo-jail/internal/testtmp"
	"github.com/mschulkind-oss/yolo-jail/internal/treedigest"
)

// deliverReusing runs one macos-user launch's tree arm for the fixture's extension with root as
// the request's stable copy root (TreeBuildRequest.ReuseCopies).
func (fx *treeFixture) deliverReusing(t *testing.T, root string) (run.TreeDelivery, string) {
	t.Helper()
	return fx.deliverReusingIn(t, root, "macos-user", "/ws")
}

// deliverReusingIn is deliverReusing for a runtime and a workspace path.
func (fx *treeFixture) deliverReusingIn(t *testing.T, root, rt, workspace string) (run.TreeDelivery, string) {
	t.Helper()
	var out, errw syncBuffer
	req := run.TreeBuildRequest{Trees: []packload.Fork{fx.tree(t)}, Platform: patchedTestPlatform, Runtime: rt,
		Workspace: workspace, Build: true, CopyRoot: root, ReuseCopies: true}
	got := deliverTreesForLaunch(req, &out, &errw, false)
	return got[treeKeyCLI], out.String() + errw.String()
}

// deliverReusingInPerf is deliverReusingIn with the launch's perf events captured: the
// preparation.copy_install span the delivery itself emits is what a launch reports about its copy.
func (fx *treeFixture) deliverReusingInPerf(t *testing.T, root, rt, workspace string) (run.TreeDelivery, []perf.Event, string) {
	t.Helper()
	var out syncBuffer
	var events []perf.Event
	log := perf.NewTraced(nil, perf.MintTrace(), func(e perf.Event) { events = append(events, e) })
	req := run.TreeBuildRequest{Trees: []packload.Fork{fx.tree(t)}, Platform: patchedTestPlatform, Runtime: rt,
		Workspace: workspace, Build: true, CopyRoot: root, ReuseCopies: true}
	_, got := runBuildSlot(run.BuildSlotRequest{Trees: &req, Perf: log}, &out, false)
	return got[treeKeyCLI], events, out.String()
}

// copyInstallEnd is the end attributes of the preparation.copy_install span in events.
func copyInstallEnd(events []perf.Event) map[string]string {
	end := map[string]string{}
	for _, e := range events {
		if e.Name == "preparation.copy_install" && e.Kind == perf.KindEnd {
			for _, a := range e.Attrs {
				end[a.Key] = a.Value
			}
		}
	}
	return end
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

// A LAUNCH REAPS ONLY THE LEFTOVERS NO COPY CAN BE HANDED FROM: an unstamped `.tmp-` no launch
// holds (a copy a crashed launch never finished) and a `.reap-` an interrupted removal left. A
// superseded copy of another entry stays even though no launch holds it: its reclaiming is
// PruneSharedTreeCopies', under the live-mount evidence. So do a stamped `.tmp-` a container may
// still mount after its launch exits, and a `.tmp-` another launch holds; the lock file keeps its
// inode. Red with the old reaping every unheld sibling copy.
func TestAMacosUserLaunchReapsOnlyTheLeftoversNoLaunchCanBeHanded(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx := newTreeFixture(t, `"f.txt"`)
	root := filepath.Join(symlinkFreeTempDir(t), "tree-copies")
	first, out := fx.deliverReusing(t, root)
	if first.Dir == "" {
		t.Fatalf("no copy was delivered: %+v\n%s", first, out)
	}
	slug := filepath.Dir(filepath.Dir(first.Dir))
	superseded := makeCopyDir(t, slug, "stale-entry", true, true)
	orphan := makeCopyDir(t, slug, ".tmp-crashed", true, false)
	leaseless := makeCopyDir(t, slug, ".tmp-leaseless", false, false)
	fallback := makeCopyDir(t, slug, ".tmp-fallback", true, true)
	held := makeCopyDir(t, slug, ".tmp-held", true, false)
	aside := makeCopyDir(t, slug, ".reap-interrupted", false, false)
	lease, err := os.Open(filepath.Join(held, treeCopyLeaseLeaf))
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()
	if err := syscall.Flock(int(lease.Fd()), syscall.LOCK_SH); err != nil {
		t.Fatal(err)
	}
	lockBefore := ino(t, slug+".lock")

	again, out := fx.deliverReusing(t, root)
	if again.Dir != first.Dir {
		t.Fatalf("the relaunch was handed %+v\n%s", again, out)
	}
	for _, gone := range []string{orphan, leaseless, aside} {
		if _, err := os.Lstat(gone); !os.IsNotExist(err) {
			t.Errorf("%s survived the relaunch (%v)", gone, err)
		}
	}
	for _, kept := range []string{superseded, fallback, held} {
		if _, err := os.Lstat(kept); err != nil {
			t.Errorf("%s was reaped on the launch path: %v", kept, err)
		}
	}
	if got := ino(t, slug+".lock"); got != lockBefore {
		t.Errorf("the lock file's inode changed: %d -> %d", lockBefore, got)
	}
	if _, err := os.Stat(filepath.Join(first.Dir, "f.txt")); err != nil {
		t.Errorf("the launch's own copy went: %v", err)
	}
}

// makeCopyDir makes a copy directory named name under slug: its tree, a lease file when lease is
// set, and a stamp file when stamped. Its contents are not a real copy; only its shape matters to
// the reaper.
func makeCopyDir(t *testing.T, slug, name string, lease, stamped bool) string {
	t.Helper()
	dir := filepath.Join(slug, name)
	if err := os.MkdirAll(filepath.Join(dir, treeCopyTreeLeaf), 0o755); err != nil {
		t.Fatal(err)
	}
	if lease {
		if err := os.WriteFile(filepath.Join(dir, treeCopyLeaseLeaf), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if stamped {
		if err := os.WriteFile(filepath.Join(dir, treeCopyStampLeaf), []byte("{}"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// symlinkFreeTempDir is a test's own temporary directory with every symlink in its path resolved,
// so a path the code under test computes compares equal to the one the test made (Darwin's /var is
// a link to /private/var).
func symlinkFreeTempDir(t *testing.T) string {
	t.Helper()
	d, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// reapTreeCopyLeftovers takes exactly the directories its doc names and nothing else: an unleased
// or leaseless `.tmp-` with no stamp, and a `.reap-` as it is. Red with the old reaper's sibling
// deletion, which took the superseded copy and the stamped fallback too.
func TestReapTreeCopyLeftoversTakesOnlyUnleasedUnstampedTmpAndReapLeftovers(t *testing.T) {
	slug := filepath.Join(symlinkFreeTempDir(t), "slug")
	if err := os.MkdirAll(slug, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(slug+".lock", nil, 0o644); err != nil {
		t.Fatal(err)
	}
	lockBefore := ino(t, slug+".lock")
	superseded := makeCopyDir(t, slug, "aaaa", true, true)
	unstampedFinal := makeCopyDir(t, slug, "bbbb", true, false)
	stampedTmp := makeCopyDir(t, slug, ".tmp-stamped", true, true)
	stampedLeaseless := makeCopyDir(t, slug, ".tmp-stamped-leaseless", false, true)
	heldTmp := makeCopyDir(t, slug, ".tmp-held", true, false)
	own := makeCopyDir(t, slug, ".tmp-own", true, false)
	makeCopyDir(t, slug, ".tmp-unleased", true, false)
	makeCopyDir(t, slug, ".tmp-leaseless", false, false)
	makeCopyDir(t, slug, ".reap-old", false, false)
	lease, err := os.Open(filepath.Join(heldTmp, treeCopyLeaseLeaf))
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()
	if err := syscall.Flock(int(lease.Fd()), syscall.LOCK_SH); err != nil {
		t.Fatal(err)
	}

	aside := reapTreeCopyLeftovers(slug, own)
	if len(aside) != 3 {
		t.Fatalf("reaped %d directories aside (%v), want the 2 unleased .tmp- and the .reap- leftover", len(aside), aside)
	}
	for _, p := range aside {
		if !strings.HasPrefix(filepath.Base(p), treeCopyReapLeaf) {
			t.Errorf("%s was returned for removal without being renamed to a %s directory", p, treeCopyReapLeaf)
		}
	}
	ents, err := os.ReadDir(slug)
	if err != nil {
		t.Fatal(err)
	}
	var left []string
	for _, e := range ents {
		if !strings.HasPrefix(e.Name(), treeCopyReapLeaf) {
			left = append(left, e.Name())
		}
	}
	want := []string{"aaaa", "bbbb", ".tmp-held", ".tmp-own", ".tmp-stamped", ".tmp-stamped-leaseless"}
	if strings.Join(left, " ") != strings.Join(sortedCopy(want), " ") {
		t.Errorf("left beside the lock = %v, want %v", sortedCopy(left), sortedCopy(want))
	}
	for _, kept := range []string{superseded, unstampedFinal, stampedTmp, stampedLeaseless, heldTmp, own} {
		if _, err := os.Lstat(kept); err != nil {
			t.Errorf("%s was reaped: %v", kept, err)
		}
	}
	if got := ino(t, slug+".lock"); got != lockBefore {
		t.Errorf("the lock file's inode changed: %d -> %d", lockBefore, got)
	}
}

// treeCopyHoldEnv names the slug directory TestHelperHoldsLeasedTmp leases a `.tmp-` in.
const treeCopyHoldEnv = "YOLO_TEST_TREECOPY_HOLD_SLUG"

// TestHelperHoldsLeasedTmp is the child process startLeaseHolder starts, not a test of its own: it
// makes a `.tmp-` in the slug named by treeCopyHoldEnv exactly as a launch does, under the slug's
// lock, reports its name on stdout, and holds the lease until its stdin closes.
func TestHelperHoldsLeasedTmp(t *testing.T) {
	slug := os.Getenv(treeCopyHoldEnv)
	if slug == "" {
		t.Skip("a helper process, started by a race test")
	}
	var dir string
	var lease *os.File
	err := withTreeCopyLock(slug, func() error {
		d, err := os.MkdirTemp(slug, treeCopyTmpPrefix)
		if err != nil {
			return err
		}
		l, err := createTreeCopyLease(d)
		if err != nil {
			return err
		}
		dir, lease = d, l
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintf(os.Stdout, "held %s\n", filepath.Base(dir))
	_, _ = io.Copy(io.Discard, os.Stdin)
	_ = lease.Close()
}

// leaseHolder is a child process holding a leased `.tmp-` in a slug while a test runs.
type leaseHolder struct {
	cmd   *exec.Cmd
	stdin io.WriteCloser
	out   *bufio.Reader
	name  string
	dir   string
}

// startLeaseHolder starts the child and returns once it has reported its lease is held.
func startLeaseHolder(t *testing.T, slug string) *leaseHolder {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestHelperHoldsLeasedTmp$")
	cmd.Env = testtmp.ChildEnv(append(os.Environ(), treeCopyHoldEnv+"="+slug, "TMPDIR="+t.TempDir()))
	cmd.Stderr = os.Stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	h := &leaseHolder{cmd: cmd, stdin: stdin, out: bufio.NewReader(stdout)}
	line, err := h.out.ReadString('\n')
	if err != nil || !strings.HasPrefix(line, "held ") {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatalf("the lease holder did not report its lease: %q (%v)", line, err)
	}
	h.name = strings.TrimSpace(strings.TrimPrefix(line, "held "))
	h.dir = filepath.Join(slug, h.name)
	return h
}

// release lets the child drop its lease and exit, and fails the test if it exits badly.
func (h *leaseHolder) release(t *testing.T) {
	t.Helper()
	_ = h.stdin.Close()
	_, _ = io.Copy(io.Discard, h.out)
	if err := h.cmd.Wait(); err != nil {
		t.Fatalf("the lease holder exited badly: %v", err)
	}
}

// leaseHeldElsewhere is whether another open file holds dir's lease, so a nonblocking exclusive
// flock on it fails.
func leaseHeldElsewhere(dir string) bool {
	l, err := os.Open(filepath.Join(dir, treeCopyLeaseLeaf))
	if err != nil {
		return false
	}
	defer l.Close()
	if syscall.Flock(int(l.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil {
		_ = syscall.Flock(int(l.Fd()), syscall.LOCK_UN)
		return false
	}
	return true
}

// sortedCopy is a sorted copy of names, so two name lists compare as sets.
func sortedCopy(names []string) []string {
	out := append([]string(nil), names...)
	sort.Strings(out)
	return out
}

// A WARM COPY IS SHARED ACROSS WORKSPACES: a second workspace's launch with the same copy root is
// handed the first workspace's copy, the same directory, and makes no copy. Red with the copy root
// scoped per workspace.
func TestAWarmTreeCopyIsReusedByAnotherWorkspaceOnEachCopyingRuntime(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	for _, rt := range []string{"macos-user", "podman"} {
		t.Run(rt, func(t *testing.T) {
			fx := newTreeFixture(t, `"f.txt"`)
			copies := countTreeCopies(t)
			root := filepath.Join(symlinkFreeTempDir(t), "tree-copies")
			first, out := fx.deliverReusingIn(t, root, rt, "/ws-a")
			if first.Dir == "" {
				t.Fatalf("no copy was delivered: %+v\n%s", first, out)
			}
			second, events, out := fx.deliverReusingInPerf(t, root, rt, "/ws-b")
			if second.Dir != first.Dir || second.Entry != first.Entry {
				t.Fatalf("workspace B was handed %+v, workspace A %+v\n%s", second, first, out)
			}
			if *copies != 1 {
				t.Errorf("two workspaces' launches of one build made %d copies, want 1", *copies)
			}
			// The reuse is what workspace B's own delivery reports: its preparation.copy_install span ends
			// mode=reused with no file copied.
			if end := copyInstallEnd(events); end["mode"] != "reused" || end["files"] != "0" {
				t.Errorf("workspace B's copy_install ended %+v, want mode=reused files=0\n%s", end, out)
			}
		})
	}
}

// CONCURRENT COLD MISSES PUBLISH ONE WHOLE COPY: launches racing on a copy no launch has made all
// get a whole, verified copy, exactly one copy is left at the final name, and no loser's `.tmp-`
// survives beside it. The goroutines start on one channel close, so they race in the copy's
// rename, and nothing waits on a clock. Red with a publication that serves or keeps a partial copy.
func TestConcurrentColdMissesPublishOneWholeTreeCopy(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx := newTreeFixture(t, `"f.txt"`)
	warm, out := fx.deliverReusing(t, filepath.Join(symlinkFreeTempDir(t), "warm"))
	if warm.Dir == "" {
		t.Fatalf("no copy was delivered: %+v\n%s", warm, out)
	}
	f := fx.tree(t)
	root := filepath.Join(symlinkFreeTempDir(t), "cold")
	slug := filepath.Join(root, run.PatchedCopySlug(f.Key()))
	if err := os.MkdirAll(slug, 0o755); err != nil {
		t.Fatal(err)
	}
	// A separate process holds a leased `.tmp-` in the slug for the whole race: the reaper in every
	// racer must leave it, and the racers' cold misses must still publish one copy beside it.
	holder := startLeaseHolder(t, slug)
	const racers = 8
	type result struct {
		dir string
		err error
	}
	start := make(chan struct{})
	results := make(chan result, racers)
	var wg sync.WaitGroup
	for i := 0; i < racers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			dir, _, err := reusableTreeCopy(f, warm.Entry, root, io.Discard)
			results <- result{dir, err}
		}()
	}
	close(start)
	wg.Wait()
	close(results)
	ents, err := os.ReadDir(slug)
	if err != nil {
		t.Fatal(err)
	}
	var copies []string
	for _, e := range ents {
		if e.Name() != holder.name {
			copies = append(copies, e.Name())
		}
	}
	if len(copies) != 1 {
		t.Fatalf("the racers left %d copies beside the lock and the held lease, want one: %v", len(copies), copies)
	}
	if !leaseHeldElsewhere(holder.dir) {
		t.Errorf("the lease holder's %s was not held after the race", holder.dir)
	}
	holder.release(t)
	final := filepath.Join(slug, copies[0])
	want := lines30(map[int]string{10: "ten", 12: "twelve"})
	for r := range results {
		if r.err != nil {
			t.Errorf("a racer failed: %v", r.err)
			continue
		}
		if r.dir != filepath.Join(final, treeCopyTreeLeaf) {
			t.Errorf("a racer was handed %s, the one copy is %s", r.dir, final)
		}
		if got, err := os.ReadFile(filepath.Join(r.dir, "f.txt")); err != nil || string(got) != want {
			t.Errorf("a racer's copy = %q (%v)", got, err)
		}
	}
}

// A TAMPERED FINAL COPY IS NOT SERVED OR REMOVED: when the copy at the final name fails
// verification, a launch is handed its own stamped `.tmp-` copy, and both the final copy and that
// fallback survive the launches after it. Red with a launch that unlinks the final copy it cannot
// verify.
func TestATamperedFinalTreeCopyFallsBackToAStampedTmpAndIsKept(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx := newTreeFixture(t, `"f.txt"`)
	root := filepath.Join(symlinkFreeTempDir(t), "tree-copies")
	first, out := fx.deliverReusing(t, root)
	if first.Dir == "" {
		t.Fatalf("no copy was delivered: %+v\n%s", first, out)
	}
	final := filepath.Dir(first.Dir)
	writeFile(t, filepath.Join(first.Dir, "tampered.txt"), "not the copy's")

	second, out := fx.deliverReusing(t, root)
	if second.Dir == "" || second.Dir == first.Dir {
		t.Fatalf("the tampered copy was handed again or nothing was: %+v\n%s", second, out)
	}
	if !strings.HasPrefix(filepath.Base(filepath.Dir(second.Dir)), treeCopyTmpPrefix) {
		t.Errorf("the fallback copy is %s, want a %s directory", second.Dir, treeCopyTmpPrefix)
	}
	if _, err := os.Stat(filepath.Join(first.Dir, "tampered.txt")); err != nil {
		t.Errorf("the tampered final copy was unlinked: %v", err)
	}
	if got, err := os.ReadFile(filepath.Join(second.Dir, "f.txt")); err != nil || string(got) != lines30(map[int]string{10: "ten", 12: "twelve"}) {
		t.Errorf("the fallback copy's f.txt = %q (%v)", got, err)
	}

	third, out := fx.deliverReusing(t, root)
	if third.Dir == "" {
		t.Fatalf("the third launch was handed nothing\n%s", out)
	}
	for _, kept := range []string{final, filepath.Dir(second.Dir)} {
		if _, err := os.Lstat(kept); err != nil {
			t.Errorf("%s was reaped by a later launch: %v", kept, err)
		}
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
