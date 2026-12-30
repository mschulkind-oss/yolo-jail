package cli

// buildpool_test.go pins a jail launch's build pool (buildpool.go; docs/reference/pi-extension-store-builds.md
// XB-D10, XB-D56): the slot's keys build at once, up to the pool's bound and never past it, one at a
// time on Apple Container; each key's lines print in declaration order whichever ends first; one
// Ctrl-C ends every build and every wait for a slot, the launch going on without what nothing serves;
// and `yolo run` wires the slot as one act.

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/capture"
	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/hostfloor/floortest"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/progress"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
)

// treesFixture is the patched-fork fixture's upstream and series contributed by one pack as n
// patched extensions, ext-1 to ext-n, with a fake build jail that leaves each its tree.
type treesFixture struct {
	*patchedFixture
	trees []packload.Fork
}

func newTreesFixture(t *testing.T, n int) *treesFixture {
	t.Helper()
	fx := &treesFixture{patchedFixture: newPatchedFixture(t, "")}
	dir := filepath.Join(fx.packs, "treespack")
	series, _ := filepath.Glob(filepath.Join(fx.forkDir, "patches", "*.patch"))
	for _, p := range series {
		writeFile(t, filepath.Join(dir, "patches", filepath.Base(p)), mustRead(t, p))
	}
	var contribs []string
	for i := 1; i <= n; i++ {
		contribs = append(contribs, fmt.Sprintf(`{"kind":"files","into":".tool/ext/ext-%d","source":"git+file://%s",`+
			`"patches":"patches","build":"true","produces":["f.txt"]}`, i, fx.repo))
	}
	writeFile(t, filepath.Join(dir, "pack.json"), `{"name":"treespack","contributes":[`+strings.Join(contribs, ",")+`]}`)
	writeFile(t, filepath.Join(fx.home, ".config", "yolo-jail", "config.jsonc"),
		`{"packs":[{"source":"file://`+dir+`","name":"treespack"}]}`)
	asLinuxTreeHost(t)
	var mu sync.Mutex
	withFakeCaptureJail(t, func(o run.Options) int {
		mu.Lock()
		defer mu.Unlock()
		data, err := os.ReadFile(filepath.Join(o.Workspace, forkSourceLeaf, "f.txt"))
		if err != nil {
			t.Errorf("the patched source is not in the build's src/: %v", err)
			return 1
		}
		writeFile(t, filepath.Join(o.Workspace, forkToolchainLeaf), "image-identity\n")
		out := filepath.Join(o.Workspace, captureOutLeaf)
		reserved := packdecl.TreeReservedDir(o.SealedTree)
		writeFile(t, filepath.Join(capture.TreeDir(out), filepath.FromSlash(reserved), "f.txt"), string(data))
		m := &capture.Manifest{Schema: capture.ManifestSchema, Home: "/home/agent", Platform: patchedTestPlatform,
			Surfaces: []string{".local"}, Excluded: capture.DefaultExcludes(), RefScan: capture.RefScanFull, Relocatable: true,
			Entries: []capture.ManifestEntry{
				{Path: ".local", Kind: capture.KindDir, Mode: "0755"},
				{Path: ".local/share", Kind: capture.KindDir, Mode: "0755"},
				{Path: packdecl.TreeReservedRoot, Kind: capture.KindDir, Mode: "0755"},
				{Path: reserved, Kind: capture.KindDir, Mode: "0755"},
				{Path: reserved + "/f.txt", Kind: capture.KindFile, Mode: "0644", Size: int64(len(data))},
			}}
		slices.SortFunc(m.Entries, func(a, b capture.ManifestEntry) int { return strings.Compare(a.Path, b.Path) })
		if err := capture.WriteManifest(out, m); err != nil {
			t.Error(err)
		}
		return 0
	})
	fx.trees = packload.PatchedTrees(selectConfiguredHostPacks().packs)
	if len(fx.trees) != n {
		t.Fatalf("the selection carries %d trees, want %d", len(fx.trees), n)
	}
	return fx
}

// slot runs one launch's slot for every tree, on a stream, under act, with at most maxBuilds builds
// at once (0: the runtime's bound).
func (fx *treesFixture) slot(t *testing.T, rt string, maxBuilds int, act *run.ActInterrupt) (map[string]run.TreeDelivery,
	*launchStream) {
	t.Helper()
	stream := &launchStream{}
	req := run.TreeBuildRequest{Trees: fx.trees, Platform: patchedTestPlatform, Runtime: rt, Workspace: t.TempDir(),
		Build: true, CopyRoot: filepath.Join(t.TempDir(), "trees.patched"), Stderr: stream, Progress: progress.Config{},
		Interrupt: act}
	_, got := runBuildSlot(run.BuildSlotRequest{Trees: &req, MaxBuilds: maxBuilds}, stream, false)
	return got, stream
}

// concurrentChildren stands a build child in that counts the builds running at once, holds each
// until want of them run together (or hold passes, which releases them all), and then lets them
// end, the earliest declared last: what the pool must still print first.
func concurrentChildren(t *testing.T, want int, hold time.Duration) (most *int) {
	t.Helper()
	var mu sync.Mutex
	running, peak := 0, 0
	all := make(chan struct{})
	var closeOnce sync.Once
	prev := forkBuildChild
	forkBuildChild = func(_ context.Context, _ time.Duration, staging string, b forkBuild, s captureStreams, color bool) (int, bool) {
		mu.Lock()
		running++
		peak = max(peak, running)
		if running == want {
			closeOnce.Do(func() { close(all) })
		}
		mu.Unlock()
		// A hold that expires ends every other child's hold too: hold is a failure guard for a
		// pool that never reaches want, not a window a loaded machine must start want children in.
		select {
		case <-all:
		case <-time.After(hold):
			closeOnce.Do(func() { close(all) })
		}
		// The earliest declared ends last.
		var n int
		_, _ = fmt.Sscanf(b.Fork.Bin, "ext-%d", &n)
		time.Sleep(time.Duration(10-n) * 20 * time.Millisecond)
		rc := forkBuildRunJail(staging, b, s, color)
		mu.Lock()
		running--
		mu.Unlock()
		return rc, false
	}
	t.Cleanup(func() { forkBuildChild = prev })
	return &peak
}

// THE SLOT'S KEYS BUILD AT ONCE, up to the pool's bound and never past it, and their lines print in
// declaration order however they end: five extensions' first builds, at most four at a time, the
// earliest declared ending last among them. Red with the pool's keys run one after another, or its
// flush in the order keys end.
func TestTheSlotBuildsItsKeysAtOnceAndPrintsThemInOrder(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	t.Setenv("YOLO_MAX_HOST_BUILDS", "4") // lift the default host build slot cap (2) to exercise the pool's bound of 4
	standInCPUs(t, 8)                     // four builds at once, whatever the runner's CPU count (podman: K = 4)
	fx := newTreesFixture(t, 5)
	// The children wait for all four to be running, the event the bound asserts. The guard only
	// turns a pool that never runs four into a red test; a fixed five seconds failed a healthy
	// pool whose fourth build started late under load.
	peak := concurrentChildren(t, 4, preparationTestGuard)
	got, stream := fx.slot(t, "podman", 4, &run.ActInterrupt{})
	term := stream.terminal()
	if *peak != 4 {
		t.Errorf("the pool ran at most %d builds at once, want its bound of 4\n%s", *peak, term)
	}
	last := -1
	for _, f := range fx.trees {
		if got[f.Key()].Dir == "" {
			t.Errorf("%s was not delivered: %+v", f.Key(), got[f.Key()])
		}
		at := strings.Index(term, "built extension "+f.Key()+": ")
		if at < 0 || at < last {
			t.Errorf("%s's result line is missing or out of declaration order:\n%s", f.Key(), term)
		}
		last = at
	}
	// The four that ran at once each printed its start line at once, before any key's result.
	if first := strings.Index(term, "built extension "); strings.Count(term[:max(first, 0)], "build extension ") < 4 {
		t.Errorf("a running build's start line waited for another key's result:\n%s", term)
	}
}

// APPLE CONTAINER BUILDS ONE KEY AT A TIME (XB-D10): a capture jail cannot start beside a running
// jail there, so the pool's bound for it is one. Red with the pool's own bound not read from
// run.SlotBuildJails.
func TestAppleContainerBuildsOneKeyAtATime(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	allowAppleContainerBuild(t)
	fx := newTreesFixture(t, 3)
	// The required-build gate admits foreground builds only on positive absence proof;
	// an empty running-container table stands in for the idle Apple host here.
	fakeAppleListing(t, "ID IMAGE STATE\n", nil)
	peak := concurrentChildren(t, 2, 200*time.Millisecond)
	got, stream := fx.slot(t, "container", 0, &run.ActInterrupt{})
	if *peak != 1 {
		t.Errorf("on Apple Container the pool ran %d builds at once, want 1\n%s", *peak, stream.terminal())
	}
	for _, f := range fx.trees {
		if got[f.Key()].Dir == "" {
			t.Errorf("%s was not delivered: %+v", f.Key(), got[f.Key()])
		}
	}
}

// MACOS-USER BUILDS IN PARALLEL (YOLO-JAIL-72): independent fork/tree builds run concurrently up to
// the bounded slot count (min(4, max(1, CPUs/2))), keeping declaration-ordered progress and result
// lines. Red while SlotBuildJailsOn("macos-user", ...) is pinned to 1.
func TestMacosUserBuildsInParallelBoundedWithDeterministicOrder(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	t.Setenv("YOLO_MAX_HOST_BUILDS", "4") // lift the default host build slot cap (2) to exercise the pool's bound of 4
	prevCPUs := poolCPUs
	poolCPUs = func() int { return 8 }
	t.Cleanup(func() { poolCPUs = prevCPUs })

	fx := newTreesFixture(t, 5)
	peak := concurrentChildren(t, 4, preparationTestGuard)
	got, stream := fx.slot(t, "macos-user", 0, &run.ActInterrupt{})
	term := stream.terminal()
	if *peak != 4 {
		t.Errorf("on macos-user (8 CPUs) the pool ran at most %d builds at once, want 4\n%s", *peak, term)
	}
	last := -1
	for _, f := range fx.trees {
		if got[f.Key()].Dir == "" {
			t.Errorf("%s was not delivered: %+v", f.Key(), got[f.Key()])
		}
		at := strings.Index(term, "built extension "+f.Key()+": ")
		if at < 0 || at < last {
			t.Errorf("%s's result line is missing or out of declaration order:\n%s", f.Key(), term)
		}
		last = at
	}
	if first := strings.Index(term, "built extension "); strings.Count(term[:max(first, 0)], "build extension ") < 4 {
		t.Errorf("a running build's start line waited for another key's result:\n%s", term)
	}
}

// ONE CTRL-C ENDS EVERY BUILD AND EVERY WAIT OF THE POOL (PF-D57, PF-D80): three extensions' first
// builds, two at a time; the Ctrl-C lands while two build and the third waits for a slot. Both
// builds end, the third begins none, nothing is delivered, each says so and names the step that
// builds it, and the slot returns, so the launch goes on. Red if the pool stops running its keys
// under the act's one scope, or a key waiting for a slot ignores it.
func TestOneCtrlCEndsEveryBuildAndWaitOfThePool(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx := newTreesFixture(t, 3)
	calls := ctrlCOnceAllBuild(t, 2)
	act := &run.ActInterrupt{}
	done := make(chan struct{})
	var got map[string]run.TreeDelivery
	var stream *launchStream
	go func() {
		defer close(done)
		got, stream = fx.slot(t, "podman", 2, act)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Minute):
		t.Fatal("the pool did not return after the Ctrl-C")
	}
	term := stream.terminal()
	if *calls != 2 || !act.Interrupted() {
		t.Errorf("%d build jails began (want the two running) and the act reads interrupted %v\n%s", *calls,
			act.Interrupted(), term)
	}
	for _, f := range fx.trees {
		if d := got[f.Key()]; d.Dir != "" || d.Reason == "" {
			t.Errorf("%s was handed %+v after the Ctrl-C, want no build and a reason", f.Key(), d)
		}
		if want := "extension " + f.Key() + ": not built — a Ctrl-C ended this launch's wait for its patched builds, " +
			"and this jail has no extension " + f.Key() + "; the next fresh launch builds it, or `yolo capture " +
			f.Key() + "` now"; !strings.Contains(term, want) {
			t.Errorf("the launch lacks %q:\n%s", want, term)
		}
	}
}

// `yolo run` WIRES THE SLOT AS ONE ACT (TestALaunchWiresTheForkBuildTrigger's shape), by invoking
// the closure it wired. Red with `opts.BuildSlot = …` deleted.
func TestALaunchWiresTheBuildSlot(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx := newTreesFixture(t, 2)
	var seen run.Options
	prev := launchRunPipeline
	launchRunPipeline = func(o run.Options) int { seen = o; return 0 }
	t.Cleanup(func() { launchRunPipeline = prev })
	if rc := runRun([]string{"run", "--", "true"}); rc != 0 {
		t.Fatalf("runRun = %d with the pipeline stubbed", rc)
	}
	if seen.BuildSlot == nil {
		t.Fatal("`yolo run` did not wire Options.BuildSlot: the slot's keys run one after another")
	}
	stream := &launchStream{}
	var trees map[string]run.TreeDelivery
	quiet(t, func() {
		_, trees = seen.BuildSlot(run.BuildSlotRequest{Trees: &run.TreeBuildRequest{Trees: fx.trees,
			Platform: patchedTestPlatform, Runtime: "podman", Build: true, CopyRoot: filepath.Join(t.TempDir(), "p"),
			Stderr: stream, Interrupt: &run.ActInterrupt{}}})
	})
	for _, f := range fx.trees {
		if trees[f.Key()].Dir == "" {
			t.Errorf("the wired slot delivered %+v for %s\n%s", trees[f.Key()], f.Key(), stream.terminal())
		}
	}
}

// A KEY WAITING FOR ANOTHER LAUNCH'S BUILD says so on the pool's line, which can stand for that wait
// for up to forkBuildWaitBound; the act's other phases go to the build's log alone. Red with
// buildRun.phase's note deleted.
func TestThePoolsLineSaysWhatABuildWaitsFor(t *testing.T) {
	sink := &transientSink{}
	cfg := progress.Config{Live: true, Immediate: true, Plain: true, Width: func() int { return 120 }}
	pool := newBuildPool(sink, cfg, false, "", "podman", 0, 0, &run.ActInterrupt{})
	var replaying, waiting string
	pool.add("extension a/b", func(it *poolItem) {
		release, _ := it.build()
		defer release()
		r := pool.report.begin(buildStart{fork: packload.Fork{Pack: "a", Bin: "b", Into: ".x/b"}, what: "v1"}, it)
		r.phase("replaying the series")
		replaying, _ = sink.halves()
		r.phase("waiting for pid 7's build of it, at most 20m0s")
		waiting, _ = sink.halves()
		r.fail("done")
	})
	pool.run()
	if strings.Contains(replaying, "(replaying the series)") {
		t.Errorf("a replay's line leaked into the panel note: %q", replaying)
	}
	if !strings.Contains(waiting, "(waiting for pid 7's build of it, at most 20m0s)") {
		t.Errorf("a lock wait's note was not shown on the panel: %q", waiting)
	}
}

// A FIFO SEMAPHORE gives a freed slot to the waiter declared first, so with one slot the keys run in
// turn, and a waiter whose context ends leaves the queue.
func TestTheFIFOSemaphoreServesTheEarliestDeclaredFirst(t *testing.T) {
	s := newFIFOSem(1)
	ctx := context.Background()
	if !s.acquire(ctx, 9) {
		t.Fatal("a free slot was not taken")
	}
	var mu sync.Mutex
	var order []int
	var wg sync.WaitGroup
	for _, i := range []int{3, 1, 2} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if s.acquire(ctx, i) {
				mu.Lock()
				order = append(order, i)
				mu.Unlock()
				s.release()
			}
		}()
		time.Sleep(20 * time.Millisecond) // queued in this order: 3, then 1, then 2
	}
	cancelled, cancel := context.WithCancel(ctx)
	gone := make(chan bool)
	go func() { gone <- s.acquire(cancelled, 0) }()
	time.Sleep(20 * time.Millisecond)
	cancel()
	if <-gone {
		t.Error("a waiter whose context ended was handed the slot")
	}
	s.release()
	wg.Wait()
	if !slices.Equal(order, []int{1, 2, 3}) {
		t.Errorf("the slot went to %v, want the earliest declared first: [1 2 3]", order)
	}
}

// A POOL WHOSE CALLER NAMES NO BOUND TAKES THE MACHINE'S (buildSlots on poolCPUs, XB-D10): a launch
// pool's and a host act's alike, one build on a 3-CPU machine and four on eight. Red if either pool
// stops reading poolCPUs, which every pool test stands a machine in through.
func TestAPoolWithNoBoundNamedTakesTheMachines(t *testing.T) {
	for _, c := range []struct{ cpus, want int }{{3, 1}, {8, 4}} {
		standInCPUs(t, c.cpus)
		launch := newBuildPool(io.Discard, progress.Config{}, false, "", "podman", 0, 0, &run.ActInterrupt{})
		if launch.builds.free != c.want {
			t.Errorf("a launch's pool on %d CPUs builds %d at once, want %d", c.cpus, launch.builds.free, c.want)
		}
		if host := newAdvancePool("podman"); cap(host.builds) != c.want {
			t.Errorf("a host act's pool on %d CPUs builds %d at once, want %d", c.cpus, cap(host.builds), c.want)
		}
	}
}

// transientSink is a launch stream whose terminal half records every byte and whose log half only the
// persistent ones (run's teeLog shape).
type transientSink struct {
	mu          sync.Mutex
	term, log   strings.Builder
	onTransient func(term string)
}

func (s *transientSink) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.term.Write(p)
	return s.log.Write(p)
}

func (s *transientSink) WriteTransient(p []byte) (int, error) {
	s.mu.Lock()
	n, err := s.term.Write(p)
	cb := s.onTransient
	var snap string
	if cb != nil {
		snap = s.term.String()
	}
	s.mu.Unlock()
	if cb != nil {
		cb(snap)
	}
	return n, err
}

func (s *transientSink) halves() (term, log string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.term.String(), s.log.String()
}

// A BUILD'S OUTPUT REACHES THE POOL'S LIVE REGION: the latest lines its build jail prints are drawn
// under the pool's progress line while it runs, and gone, with no trace in the log half, once it ends.
// Red with the call that feeds the tail (buildRun.endLine's liveTail.Write) deleted.
func TestABuildsOutputIsTheLatestLinesUnderThePoolsLine(t *testing.T) {
	sink := &transientSink{}
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	cfg := progress.Config{
		Live:      true,
		Immediate: true,
		Plain:     true,
		Width:     func() int { return 80 },
		Now:       func() time.Time { mu.Lock(); defer mu.Unlock(); return now },
	}
	pool := newBuildPool(sink, cfg, false, "", "podman", 0, 0, &run.ActInterrupt{})
	var midTerm string
	pool.add("fork a", func(it *poolItem) {
		release, _ := it.build()
		defer release()
		r := pool.report.begin(buildStart{fork: packload.Fork{Pack: "a", Bin: "a", Into: ".x/a"}, what: "v1"}, it)
		s := r.streams()
		s.jailReady()
		mu.Lock()
		now = now.Add(time.Second)
		mu.Unlock()
		s.jailOut.Write([]byte("   Compiling yolo v0.1.0\n"))
		midTerm, _ = sink.halves()
		r.fail("done")
	})
	pool.run()
	if !strings.Contains(midTerm, "    Compiling yolo v0.1.0") {
		t.Errorf("the build's latest line was not drawn under its section: %q", midTerm)
	}
	if _, log := sink.halves(); strings.Contains(log, "Compiling") {
		t.Errorf("the tail's rows reached the log half: %q", log)
	}
}

func TestBuildPoolFirstSIGINTUpdatesLiveProgressLine(t *testing.T) {
	sawCancelling := make(chan struct{})
	var cancellingOnce sync.Once
	sink := &transientSink{
		onTransient: func(term string) {
			if strings.Contains(term, "Cancelling in-flight builds…") {
				cancellingOnce.Do(func() { close(sawCancelling) })
			}
		},
	}
	cfg := progress.Config{Live: true, Immediate: true, Plain: true, Width: func() int { return 80 }}
	act := &run.ActInterrupt{}
	pool := newBuildPool(sink, cfg, false, "", "podman", 0, 0, act)
	entered := make(chan struct{})
	unblock := make(chan struct{})
	var closeUnblock sync.Once
	t.Cleanup(func() { closeUnblock.Do(func() { close(unblock) }) })
	var cancelledTerm string
	pool.add("fork a", func(it *poolItem) {
		close(entered)
		<-it.context().Done()
		select {
		case <-sawCancelling:
		case <-unblock:
		}
		cancelledTerm, _ = sink.halves()
	})
	done := make(chan struct{})
	go func() {
		defer close(done)
		pool.run()
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("pool item did not start")
	}
	if err := syscall.Kill(os.Getpid(), syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	select {
	case <-sawCancelling:
	case <-time.After(5 * time.Second):
		t.Fatal("live progress line was not updated to cancelling message on first SIGINT")
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("pool.run did not return after SIGINT")
	}
	if !strings.Contains(cancelledTerm, "Cancelling in-flight builds…") {
		t.Errorf("live progress line was not updated to cancelling message on first SIGINT: %q", cancelledTerm)
	}
}

func TestRunBuildSlotSkipsPostPoolRegistrationWhenActInterrupted(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, ".local", "state"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	stubPreparationWorkerStart(t)

	act := &run.ActInterrupt{}
	act.Scope(func(ctx context.Context) {
		_ = syscall.Kill(os.Getpid(), syscall.SIGINT)
		<-ctx.Done()
	})
	if !act.Interrupted() {
		t.Fatal("act did not record SIGINT")
	}

	fork := packload.Fork{
		Pack:    "forkpack",
		Bin:     "tool",
		Source:  "git+https://example.invalid/fork?ref=main",
		Patches: "patches",
	}
	tree := packload.Fork{
		Pack:    "treepack",
		Bin:     "ext-1",
		Into:    ".pi/agent/extensions/ext-1",
		Source:  "git+https://example.invalid/tree?ref=main",
		Patches: "patches",
	}
	forkReq := run.ForkBuildRequest{
		Pins:      []packload.ForkPin{{Fork: fork, Commit: strings.Repeat("a", 40), Ref: "main"}},
		Platform:  patchedTestPlatform,
		Runtime:   "podman",
		Workspace: t.TempDir(),
		Interrupt: act,
	}
	treeReq := run.TreeBuildRequest{
		Trees:     []packload.Fork{tree},
		Platform:  patchedTestPlatform,
		Runtime:   "podman",
		Workspace: t.TempDir(),
		Build:     true,
		CopyRoot:  filepath.Join(t.TempDir(), "trees.patched"),
		Interrupt: act,
	}
	var out syncBuffer
	runBuildSlot(run.BuildSlotRequest{Forks: &forkReq, Trees: &treeReq, MaxBuilds: 1}, &out, false)
	if snap, err := readPreparationSnapshot(fork.Key()); err == nil && (snap.Key != "" || snap.Phase != "") {
		t.Errorf("registerForkPreparation ran despite interrupted act: %+v", snap)
	}
	if snap, err := readPreparationSnapshot(tree.Key()); err == nil && (snap.Key != "" || snap.Phase != "") {
		t.Errorf("registerTreePreparation ran despite interrupted act: %+v", snap)
	}
}

// A PATCH FAILURE FAILS THE LAUNCH FAST: once a key met a series that does not apply and the launch
// will refuse, a key waiting for a build slot is not given one and no later key starts a build, while
// a build already running ends as it would. Red with failFast's call deleted, or build() not honoring it.
func TestAPatchRefusalStartsNoUnrelatedBuild(t *testing.T) {
	t.Setenv("YOLO_ALLOW_PATCH_FAILURES", "")
	t.Setenv("YOLO_ALLOW_MISSING_PROGRAMS", "")
	pool := newBuildPool(io.Discard, progress.Config{}, false, "", "podman", 0, 1, &run.ActInterrupt{})
	holding, refused := make(chan struct{}), make(chan struct{})
	var started, unrelatedStarted int32
	var mu sync.Mutex
	pool.add("fork a", func(it *poolItem) { // holds the one build slot
		release, ok := it.build()
		if !ok {
			t.Error("the first build was refused a slot")
			return
		}
		defer release()
		close(holding)
		<-refused
		mu.Lock()
		started++
		mu.Unlock()
	})
	pool.add("fork b", func(it *poolItem) { // meets the failure
		<-holding
		pool.failFast()
		close(refused)
	})
	pool.add("fork c", func(it *poolItem) { // unrelated, waiting for the slot
		<-holding
		if release, ok := it.build(); ok {
			release()
			mu.Lock()
			unrelatedStarted++
			mu.Unlock()
		}
	})
	pool.run()
	if started != 1 {
		t.Errorf("the running build ended %d times, want it to finish once", started)
	}
	if unrelatedStarted != 0 {
		t.Error("an unrelated build started after a patch refusal")
	}
	late := newBuildPool(io.Discard, progress.Config{}, false, "", "podman", 0, 0, &run.ActInterrupt{})
	late.failFast()
	late.add("fork d", func(it *poolItem) {
		if _, ok := it.build(); ok {
			t.Error("a build started on a pool already refusing")
		}
	})
	late.run()
}

// With a hatch set the launch goes on past the failure, so the pool keeps building.
func TestAPatchRefusalHatchKeepsTheBuildsGoing(t *testing.T) {
	t.Setenv("YOLO_ALLOW_PATCH_FAILURES", "1")
	pool := newBuildPool(io.Discard, progress.Config{}, false, "", "podman", 0, 0, &run.ActInterrupt{})
	pool.failFast()
	built := false
	pool.add("fork a", func(it *poolItem) {
		if release, ok := it.build(); ok {
			release()
			built = true
		}
	})
	pool.run()
	if !built {
		t.Error("a hatch was set and the pool still refused to build")
	}
}

// The advance is the call site: a launch's patch failure (reported by the launch, not the advance)
// still makes its pool refuse. Red with the failFast call in reportPatchFailure deleted.
func TestAnAdvancesPatchFailureMakesItsPoolRefuse(t *testing.T) {
	t.Setenv("YOLO_ALLOW_PATCH_FAILURES", "")
	t.Setenv("YOLO_ALLOW_MISSING_PROGRAMS", "")
	pool := newBuildPool(io.Discard, progress.Config{}, false, "", "podman", 0, 0, &run.ActInterrupt{})
	it := &poolItem{pool: pool}
	a := &advance{o: advanceOptions{slot: it}}
	a.reportPatchFailure(&packsrc.PatchFailure{}, "text")
	if !pool.isRefusing() {
		t.Error("a patch failure at a launch did not stop the pool's unstarted builds")
	}
}

// A patched extension the launch does not refuse for leaves the pool building: one with a fallback
// gets it (XB-D7) and one no selected agent pack loads stops nothing; one a pack loads, with no
// fallback, refuses.
func TestAnExtensionPatchFailureTheLaunchSurvivesDoesNotStopBuilds(t *testing.T) {
	t.Setenv("YOLO_ALLOW_PATCH_FAILURES", "")
	t.Setenv("YOLO_ALLOW_MISSING_PROGRAMS", "")
	cases := []struct {
		name   string
		f      packload.Fork
		refuse bool
	}{
		{"fallback", packload.Fork{Into: "x", Fallback: "fb", Owner: "p", ListedInJail: true}, false},
		{"unneeded", packload.Fork{Into: "x", ListedInJail: false}, false},
		{"needed", packload.Fork{Into: "x", Owner: "p", ListedInJail: true}, true},
	}
	for _, c := range cases {
		pool := newBuildPool(io.Discard, progress.Config{}, false, "", "podman", 0, 0, &run.ActInterrupt{})
		a := &advance{f: c.f, o: advanceOptions{slot: &poolItem{pool: pool}}}
		a.reportPatchFailure(&packsrc.PatchFailure{}, "text")
		if got := pool.isRefusing(); got != c.refuse {
			t.Errorf("%s: pool refusing = %v, want %v", c.name, got, c.refuse)
		}
	}
}

// A key kept from building by a patch refusal is told so, not that a Ctrl-C happened: refused is true
// only for a refusing pool with no Ctrl-C, and the plain fork's delivery names the refusal.
func TestAPatchRefusalIsNotReportedAsACtrlC(t *testing.T) {
	t.Setenv("YOLO_ALLOW_PATCH_FAILURES", "")
	t.Setenv("YOLO_ALLOW_MISSING_PROGRAMS", "")
	pool := newBuildPool(io.Discard, progress.Config{}, false, "", "podman", 0, 1, &run.ActInterrupt{})
	it := &poolItem{pool: pool}
	if it.refused() {
		t.Fatal("a pool not refusing reported a refusal")
	}
	pool.failFast()
	if !it.refused() {
		t.Fatal("a refusing pool with no Ctrl-C did not report a refusal")
	}
	var out strings.Builder
	a := &advance{f: packload.Fork{Into: "x"}, o: advanceOptions{slot: it}}
	a.epr = richtext.Printer{W: &out}
	a.interruptedLine()
	if strings.Contains(out.String(), "Ctrl-C") {
		t.Errorf("a patch refusal was said as a Ctrl-C: %q", out.String())
	}
	if strings.Contains(out.String(), "not built") {
		t.Errorf("a patch refusal repeated a per-program warning the refusal block already gives: %q", out.String())
	}
}

// A patch failure the check record already holds stops the pool's unstarted builds BEFORE the key takes
// a slot, so an unrelated key ahead of its walk (one slot, FIFO) never builds first. Red with the
// failFastOnRecordedPatchFailure call before slot.build() deleted.
func TestARecordedPatchFailureStopsUnrelatedBuildsBeforeTheSlot(t *testing.T) {
	t.Setenv("YOLO_ALLOW_PATCH_FAILURES", "")
	t.Setenv("YOLO_ALLOW_MISSING_PROGRAMS", "")
	pool := newBuildPool(io.Discard, progress.Config{}, false, "", "podman", 0, 1, &run.ActInterrupt{})
	in := packsrc.CheckInputs{Base: "b1"}
	rec := &packsrc.CheckRecord{Owner: "o", PatchFailure: &packsrc.PatchFailure{
		Owner: "o", Inputs: in, Series: "s", Kind: "base", Target: packsrc.ListEntry{Commit: "b1"}}}
	a := &advance{f: packload.Fork{Into: ""}, rec: rec, in: in, series: &packsrc.Series{Digest: "s"},
		o: advanceOptions{slot: &poolItem{pool: pool}}}
	a.failFastOnRecordedPatchFailure()
	if !pool.isRefusing() {
		t.Error("a recorded patch failure did not stop the pool's unstarted builds")
	}
	other := newBuildPool(io.Discard, progress.Config{}, false, "", "podman", 0, 1, &run.ActInterrupt{})
	b := &advance{f: packload.Fork{Into: ""}, o: advanceOptions{slot: &poolItem{pool: other}}}
	b.failFastOnRecordedPatchFailure() // no record: nothing known, nothing stops
	if other.isRefusing() {
		t.Error("a key with no recorded failure stopped the pool")
	}
}

func TestBuildPoolShortNameCollisionDisambiguation(t *testing.T) {
	pool := newBuildPool(io.Discard, progress.Config{}, false, "", "podman", 0, 0, &run.ActInterrupt{})
	f1 := packload.Fork{Pack: "pack-a", Bin: "tool", Into: ".tool/a"}
	f2 := packload.Fork{Pack: "pack-b", Bin: "tool", Into: ".tool/b"}
	f3 := packload.Fork{Pack: "pack-c", Bin: "other", Into: ".tool/c"}
	pool.addFork(f1, func(*poolItem) {})
	pool.addFork(f2, func(*poolItem) {})
	pool.addFork(f3, func(*poolItem) {})
	pool.resolveShortNames()

	if got := pool.items[0].shortName; got != "pack-a/tool" {
		t.Errorf("colliding item 0 shortName = %q, want %q", got, "pack-a/tool")
	}
	if got := pool.items[1].shortName; got != "pack-b/tool" {
		t.Errorf("colliding item 1 shortName = %q, want %q", got, "pack-b/tool")
	}
	if got := pool.items[2].shortName; got != "other" {
		t.Errorf("non-colliding item 2 shortName = %q, want %q", got, "other")
	}
}

func TestBuildPoolZeroBuildWarmLaunchStaysSilent(t *testing.T) {
	sink := &transientSink{}
	cfg := progress.Config{Live: true, Immediate: true, Plain: true, Width: func() int { return 80 }}
	pool := newBuildPool(sink, cfg, false, "", "podman", 0, 0, &run.ActInterrupt{})
	pool.addReusedFork(packload.Fork{Pack: "pi-fork", Bin: "pi"})
	pool.addReusedFork(packload.Fork{Pack: "goldfish", Bin: "goldfish", Run: "./goldfish"})
	pool.run()
	term, log := sink.halves()
	if term != "" || log != "" {
		t.Errorf("zero-build warm pool printed output: term=%q log=%q", term, log)
	}
}

func TestBuildPoolCollapseAndFinalSummary(t *testing.T) {
	sink := &transientSink{}
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	cfg := progress.Config{
		Live:      true,
		Immediate: true,
		Plain:     true,
		Width:     func() int { return 100 },
		Height:    func() int { return 24 },
		Now:       func() time.Time { return now },
	}
	pool := newBuildPool(sink, cfg, false, "", "podman", 0, 2, &run.ActInterrupt{})
	f1 := packload.Fork{Pack: "pi-fork", Bin: "pi"}
	f2 := packload.Fork{Pack: "goldfish", Bin: "goldfish", Run: "./goldfish"}
	f3 := packload.Fork{Pack: "codex-auth", Bin: "codex"}

	firstDone := make(chan struct{})
	var midFrame string
	pool.addFork(f1, func(it *poolItem) {
		release, _ := it.build()
		defer release()
		r := pool.report.begin(buildStart{fork: f1, what: "v1", shortReason: "patch changed"}, it)
		r.done("[green]built[/green] pi-fork/pi")
		close(firstDone)
	})
	pool.addFork(f2, func(it *poolItem) {
		<-firstDone
		release, _ := it.build()
		defer release()
		r := pool.report.begin(buildStart{fork: f2, what: "v2", shortReason: "tree changed"}, it)
		s := r.streams()
		s.jailReady()
		s.jailOut.Write([]byte("go build ./...\n"))
		midFrame, _ = sink.halves()
		r.done("[green]built[/green] goldfish")
	})
	pool.addReusedFork(f3)
	pool.run()

	if !strings.Contains(midFrame, "✓ pi-fork/pi  built (patch changed)") {
		t.Errorf("mid-run frame missing collapsed first item:\n%s", midFrame)
	}
	if !strings.Contains(midFrame, "● goldfish  tree changed  building") {
		t.Errorf("mid-run frame missing active second item with short reason:\n%s", midFrame)
	}
	_, log := sink.halves()
	if !strings.Contains(log, "✓ codex-auth/codex  reused") {
		t.Errorf("final log missing reused item summary:\n%s", log)
	}
	if !strings.Contains(log, "Builds: 2 built, 1 reused") {
		t.Errorf("final log missing compact summary line:\n%s", log)
	}
}

func TestBuildPoolMultiBuildModeMatrix(t *testing.T) {
	runScenario := func(t *testing.T, live, plain bool, height int) (term, log, midFrame string) {
		t.Helper()
		sink := &transientSink{}
		ws := t.TempDir()
		now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
		var mu sync.Mutex
		advanceClock := func(d time.Duration) {
			mu.Lock()
			now = now.Add(d)
			mu.Unlock()
		}
		tick := make(chan time.Time)
		cfg := progress.Config{
			Live:      live,
			Plain:     plain,
			Immediate: true,
			Heartbeat: 15 * time.Second,
			Width:     func() int { return 100 },
			Height:    func() int { return height },
			Now:       func() time.Time { mu.Lock(); defer mu.Unlock(); return now },
			Tick:      tick,
		}
		pool := newBuildPool(sink, cfg, !plain, ws, "podman", 0, 4, &run.ActInterrupt{})

		f1 := packload.Fork{Pack: "pi-fork", Bin: "pi"}
		f2 := packload.Fork{Pack: "goldfish", Bin: "goldfish", Run: "./goldfish"}
		f3 := packload.Fork{Pack: "matt", Bin: "pi-ext", Into: ".pi/agent/extensions/pi-ext"}
		f4 := packload.Fork{Pack: "codex-auth", Bin: "codex"}

		ready1, ready2, done1 := make(chan struct{}), make(chan struct{}), make(chan struct{})
		pool.addFork(f1, func(it *poolItem) {
			release, _ := it.build()
			defer release()
			r := pool.report.begin(buildStart{fork: f1, what: "v1", shortReason: "patch changed", line: "npm run build"}, it)
			s := r.streams()
			s.jailReady()
			advanceClock(time.Second)
			fmt.Fprintln(s.out, "fork-pi-line-1")
			close(ready1)
			<-ready2
			r.done("[green]built[/green] " + f1.Label())
			close(done1)
		})
		pool.addFork(f2, func(it *poolItem) {
			<-ready1
			release, _ := it.build()
			defer release()
			r := pool.report.begin(buildStart{fork: f2, what: "v2", shortReason: "tree changed", line: "go build ./..."}, it)
			s := r.streams()
			fmt.Fprintln(s.errw, nestedFlakeLine)
			s.jailReady()
			advanceClock(time.Second)
			fmt.Fprintln(s.out, "goldfish-line-1")
			close(ready2)
			<-done1
			advanceClock(16 * time.Second)
			select {
			case tick <- now:
			default:
			}
			midFrame, _ = sink.halves()
			r.done("[green]built[/green] " + f2.Label())
		})
		pool.addFork(f3, func(it *poolItem) {
			<-done1
			release, _ := it.build()
			defer release()
			r := pool.report.begin(buildStart{fork: f3, what: "v3", shortReason: "first build", line: "npm test"}, it)
			s := r.streams()
			s.jailReady()
			advanceClock(time.Second)
			fmt.Fprintln(s.errw, "ext-fail-line")
			r.fail("failed")
		})
		pool.addReusedFork(f4)

		pool.run()
		term, log = sink.halves()
		return term, log, midFrame
	}

	t.Run("TTY_colored", func(t *testing.T) {
		term, log, mid := runScenario(t, true, false, 24)
		if !strings.Contains(term, "\x1b[") {
			t.Errorf("colored TTY output lacked ANSI escapes")
		}
		if strings.Contains(log, "\x1b[2K") || strings.Contains(log, "\x1b[1A") {
			t.Errorf("cursor control escapes leaked into persistent log:\n%s", log)
		}
		if !strings.Contains(mid, "goldfish-line-1") {
			t.Errorf("mid-run frame missing active goldfish tail:\n%s", mid)
		}
		if !strings.Contains(testANSI.ReplaceAllString(log, ""), "Builds: 2 built, 1 reused, 1 failed") {
			t.Errorf("missing final summary:\n%s", log)
		}
	})

	t.Run("TTY_NO_COLOR", func(t *testing.T) {
		term, log, _ := runScenario(t, true, true, 24)
		// Only cursor-control escapes allowed in transient output; zero SGR color escapes.
		if strings.Contains(term, "\x1b[32m") || strings.Contains(term, "\x1b[31m") || strings.Contains(term, "\x1b[1m") {
			t.Errorf("NO_COLOR TTY output contained SGR color escapes:\n%s", term)
		}
		if strings.Contains(log, "\x1b[") {
			t.Errorf("NO_COLOR persistent log contained ANSI escapes:\n%s", log)
		}
		if !strings.Contains(log, "Builds: 2 built, 1 reused, 1 failed") {
			t.Errorf("missing final summary:\n%s", log)
		}
	})

	t.Run("non_TTY", func(t *testing.T) {
		term, log, _ := runScenario(t, false, true, 24)
		if strings.Contains(term, "\x1b[") || strings.Contains(log, "\x1b[") {
			t.Errorf("non-TTY output contained ANSI escapes: term=%q log=%q", term, log)
		}
		if !strings.Contains(log, "Builds: 2 built, 1 reused, 1 failed") {
			t.Errorf("non-TTY missing final summary:\n%s", log)
		}
		if strings.Contains(term, nestedFlakeLine) {
			t.Errorf("non-TTY terminal leaked pre-boot boilerplate:\n%s", term)
		}
	})

	t.Run("tiny_height_overflow_guard", func(t *testing.T) {
		_, log, _ := runScenario(t, true, true, 5)
		if !strings.Contains(log, "Builds: 2 built, 1 reused, 1 failed") {
			t.Errorf("tiny-height run missing final summary:\n%s", log)
		}
	})
}

// A KEY WHOSE PATCH SERIES MAY REFUSE THE LAUNCH SETTLES BEFORE ANY OTHER KEY BUILDS (XB-D66): a
// settler discovering a fresh conflict slowly holds the one build slot while an independent key is
// ready. The independent key waits at the barrier, so when the conflict refuses, it never builds.
// Without the barrier the second slot is free, and the independent key builds during the walk.
func TestAnIndependentBuildWaitsForAFreshConflictToSettle(t *testing.T) {
	t.Setenv("YOLO_ALLOW_PATCH_FAILURES", "")
	t.Setenv("YOLO_ALLOW_MISSING_PROGRAMS", "")
	pool := newBuildPool(io.Discard, progress.Config{}, false, "", "podman", 0, 2, &run.ActInterrupt{})
	var independentBuilt bool
	var mu sync.Mutex
	pool.addSettlingFork(packload.Fork{Bin: "patched"}, func(it *poolItem) { // the slow walk, under the slot
		release, ok := it.build()
		if !ok {
			t.Error("the settler was refused its own slot")
			return
		}
		defer release()
		// Event-driven: the walk's conflict is found once the independent key has reached its build.
		for {
			pool.mu.Lock()
			reached := pool.items[1].note != "" || pool.items[1].phase == "building" || pool.items[1].ended
			pool.mu.Unlock()
			if reached {
				break
			}
			runtime.Gosched()
		}
		pool.failFast() // the fresh conflict refuses the launch
	})
	pool.add("independent", func(it *poolItem) { // ready, with a free slot
		if release, ok := it.build(); ok {
			release()
			mu.Lock()
			independentBuilt = true
			mu.Unlock()
		}
	})
	pool.run()
	mu.Lock()
	defer mu.Unlock()
	if independentBuilt {
		t.Error("an independent build started while another key's fresh patch conflict was still being discovered")
	}
}

// THE LAUNCH CALL SITE: addForkKeys must offer compatible pending pack-tree programs to the planner
// and hand the resulting unit to one pool slot and one sealed build jail. Deleting that dispatch
// leaves two independent jail invocations even though the planner and runner tests still pass.
func TestBuildPoolBatchesCompatibleGoPackProgramsInOneJail(t *testing.T) {
	home := floortest.ResolvedTemp(t)
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("YOLO_VERSION", "")
	root := floortest.ResolvedTemp(t)
	writeFile(t, filepath.Join(root, "src", "go.mod"), "module example.test/demo\n\ngo 1.24\n")
	for _, bin := range []string{"alpha", "beta"} {
		writeFile(t, filepath.Join(root, "src", "cmd", bin, "main.go"), "package main\nfunc main() {}\n")
	}
	p := &packload.Pack{Name: "demo", Root: root, Decl: &packdecl.Manifest{Contributes: []packdecl.Contribution{
		{Kind: packdecl.KindProgram, Bin: "alpha", Via: packdecl.ViaPack, From: "src", Build: "go build -o bin/alpha ./cmd/alpha", Run: "bin/alpha"},
		{Kind: packdecl.KindProgram, Bin: "beta", Via: packdecl.ViaPack, From: "src", Build: "go build -o bin/beta ./cmd/beta", Run: "bin/beta"},
	}}}
	forks := packload.PackTreePrograms([]*packload.Pack{p})
	pins := make([]packload.ForkPin, len(forks))
	for i, f := range forks {
		digest, err := f.Digest()
		if err != nil {
			t.Fatal(err)
		}
		pins[i] = packload.ForkPin{Fork: f, Commit: digest}
	}
	var runs atomic.Int32
	var command atomic.Value
	withFakeCaptureJail(t, fakeBatchCaptureJail(t, &runs, &command, []string{"alpha", "beta"}, captureJailPlatform()))
	stream := &launchStream{}
	act := &run.ActInterrupt{}
	forkReq := run.ForkBuildRequest{
		Pins: pins, Platform: captureJailPlatform(), Runtime: "podman", Workspace: floortest.ResolvedTemp(t),
		Stderr: stream, Progress: progress.Config{}, Interrupt: act,
	}
	got, _ := runBuildSlot(run.BuildSlotRequest{Forks: &forkReq}, stream, false)
	if runs.Load() != 1 {
		t.Fatalf("sealed build jail calls = %d, want one", runs.Load())
	}
	line, _ := command.Load().(string)
	if strings.Count(line, "go build") != 1 || !strings.Contains(line, "./cmd/alpha") || !strings.Contains(line, "./cmd/beta") {
		t.Errorf("batched build line = %q", line)
	}
	store := &capture.Store{Dir: paths.CapturesDir()}
	for i, pin := range pins {
		delivery := got[pin.Fork.Bin]
		if delivery.Key == "" || delivery.Reason != "" {
			t.Errorf("%s delivery = %+v", pin.Fork.Bin, delivery)
			continue
		}
		b := forkBuild{Fork: pin.Fork, Commit: pin.Commit, Platform: forkReq.Platform}
		entry, _, err := resolveForkBuild(store, pin.Fork.Bin, forkReq.Platform, b.selectSource(), pin.Commit, b.recipe())
		if err != nil {
			t.Errorf("resolve %s: %v", pin.Fork.Bin, err)
			continue
		}
		if _, err := os.Stat(filepath.Join(entry.Tree, ".local", "lib", "yolo-programs", pin.Fork.Bin, "bin", pin.Fork.Bin)); err != nil {
			t.Errorf("%s executable missing: %v", pin.Fork.Bin, err)
		}
		if _, err := os.Stat(capture.ReceiptsPath(entry.Root)); err != nil {
			t.Errorf("%s receipt missing: %v", pin.Fork.Bin, err)
		}
		if i > 0 && !strings.Contains(stream.terminal(), pin.Fork.Label()) {
			t.Errorf("batch disclosure omits %s:\n%s", pin.Fork.Label(), stream.terminal())
		}
	}
}

func fakeBatchCaptureJail(t *testing.T, runs *atomic.Int32, command *atomic.Value, bins []string, platform string) func(run.Options) int {
	t.Helper()
	return func(o run.Options) int {
		runs.Add(1)
		command.Store(strings.Join(o.Args, " "))
		writeFile(t, filepath.Join(o.Workspace, forkToolchainLeaf), "image-identity-abc\n")
		tree := capture.TreeDir(filepath.Join(o.Workspace, captureOutLeaf))
		for _, bin := range bins {
			file := filepath.Join(tree, ".local", "lib", "yolo-go-batch", bin)
			writeFile(t, file, "#!/bin/sh\necho "+bin+"\n")
			if err := os.Chmod(file, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		manifest, err := capture.ManifestForTree(tree, "/home/agent", platform)
		if err != nil {
			t.Fatal(err)
		}
		if err := capture.WriteManifest(filepath.Join(o.Workspace, captureOutLeaf), manifest); err != nil {
			t.Fatal(err)
		}
		return 0
	}
}

func TestBuildPoolBatchesCompatiblePlainGoForksAfterCheckout(t *testing.T) {
	home := floortest.ResolvedTemp(t)
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", "")
	source := floortest.ResolvedTemp(t)
	writeFile(t, filepath.Join(source, "go.mod"), "module example.test/plain\n\ngo 1.24\n")
	for _, bin := range []string{"alpha", "beta"} {
		writeFile(t, filepath.Join(source, "cmd", bin, "main.go"), "package main\nfunc main() {}\n")
	}
	previousCheckout := forkCheckout
	forkCheckout = func(_ *packsrc.Store, _ packsrc.Addr, _ string) (string, error) { return source, nil }
	t.Cleanup(func() { forkCheckout = previousCheckout })
	pins := make([]packload.ForkPin, 0, 2)
	for _, bin := range []string{"alpha", "beta"} {
		pins = append(pins, packload.ForkPin{Commit: forkTestCommit, Fork: packload.Fork{
			Pack: "plain", Base: "base", Bin: bin, Source: forkTestSource,
			Build:    "go build -o $HOME/.local/bin/" + bin + " ./cmd/" + bin,
			Produces: []string{".local/bin/" + bin},
		}})
	}
	var runs atomic.Int32
	var command atomic.Value
	withFakeCaptureJail(t, fakeBatchCaptureJail(t, &runs, &command, []string{"alpha", "beta"}, captureJailPlatform()))
	stream := &launchStream{}
	act := &run.ActInterrupt{}
	req := run.ForkBuildRequest{Pins: pins, Platform: captureJailPlatform(), Runtime: "podman",
		Workspace: floortest.ResolvedTemp(t), Stderr: stream, Interrupt: act}
	got, _ := runBuildSlot(run.BuildSlotRequest{Forks: &req}, stream, false)
	if runs.Load() != 1 {
		t.Fatalf("sealed build jail calls = %d, want one", runs.Load())
	}
	for _, pin := range pins {
		if got[pin.Fork.Bin].Key == "" || got[pin.Fork.Bin].Reason != "" {
			t.Errorf("%s delivery = %+v", pin.Fork.Bin, got[pin.Fork.Bin])
		}
	}
	if line, _ := command.Load().(string); strings.Count(line, "go build") != 1 {
		t.Errorf("plain-fork command = %q", line)
	}
}

func TestBuildPoolLeavesCustomAndDryRunBuildsOnThePerProgramPath(t *testing.T) {
	home := floortest.ResolvedTemp(t)
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", "")
	root := floortest.ResolvedTemp(t)
	writeFile(t, filepath.Join(root, "src", "go.mod"), "module example.test/mixed\n\ngo 1.24\n")
	for _, bin := range []string{"custom", "dryrun"} {
		writeFile(t, filepath.Join(root, "src", "cmd", bin, "main.go"), "package main\nfunc main() {}\n")
	}
	p := &packload.Pack{Name: "mixed", Root: root, Decl: &packdecl.Manifest{Contributes: []packdecl.Contribution{
		{Kind: packdecl.KindProgram, Bin: "custom", Via: packdecl.ViaPack, From: "src", Build: "make custom", Run: "custom"},
		{Kind: packdecl.KindProgram, Bin: "dryrun", Via: packdecl.ViaPack, From: "src", Build: "go build -n -o dryrun ./cmd/dryrun", Run: "dryrun"},
	}}}
	forks := packload.PackTreePrograms([]*packload.Pack{p})
	pins := make([]packload.ForkPin, len(forks))
	for i, f := range forks {
		digest, err := f.Digest()
		if err != nil {
			t.Fatal(err)
		}
		pins[i] = packload.ForkPin{Fork: f, Commit: digest}
	}
	var runs atomic.Int32
	withFakeCaptureJail(t, func(o run.Options) int {
		runs.Add(1)
		args := strings.Join(o.Args, " ")
		bin := "custom"
		if strings.Contains(args, "dryrun") {
			bin = "dryrun"
		}
		writeFile(t, filepath.Join(o.Workspace, forkToolchainLeaf), "image\n")
		tree := capture.TreeDir(filepath.Join(o.Workspace, captureOutLeaf))
		dir := filepath.Join(tree, ".local", "lib", "yolo-programs", bin)
		writeFile(t, filepath.Join(dir, bin), "#!/bin/sh\n")
		if err := os.MkdirAll(filepath.Join(tree, ".local", "bin"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("../lib/yolo-programs/"+bin+"/"+bin, filepath.Join(tree, ".local", "bin", bin)); err != nil {
			t.Fatal(err)
		}
		manifest, err := capture.ManifestForTree(tree, "/home/agent", captureJailPlatform())
		if err != nil {
			t.Fatal(err)
		}
		if err := capture.WriteManifest(filepath.Join(o.Workspace, captureOutLeaf), manifest); err != nil {
			t.Fatal(err)
		}
		return 0
	})
	stream := &launchStream{}
	req := run.ForkBuildRequest{Pins: pins, Platform: captureJailPlatform(), Runtime: "podman",
		Workspace: floortest.ResolvedTemp(t), Stderr: stream, Interrupt: &run.ActInterrupt{}}
	got, _ := runBuildSlot(run.BuildSlotRequest{Forks: &req}, stream, false)
	if runs.Load() != 2 {
		t.Fatalf("sealed build jail calls = %d, want one per incompatible program", runs.Load())
	}
	for _, pin := range pins {
		if got[pin.Fork.Bin].Key == "" {
			t.Errorf("%s was not delivered: %+v", pin.Fork.Bin, got[pin.Fork.Bin])
		}
	}
}

func TestBuildGoBatchForLaunchSurfacesCtrlCWithoutStartingAJail(t *testing.T) {
	pool := newBuildPool(io.Discard, progress.Config{}, false, "", "podman", 1, 1, &run.ActInterrupt{})
	pool.addFork(packload.Fork{Pack: "demo", Bin: "alpha"}, func(*poolItem) {})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	pool.ctx = ctx
	members := make([]goBatchMember, 0, 2)
	for _, bin := range []string{"alpha", "beta"} {
		members = append(members, goBatchMember{Build: forkBuild{Fork: packload.Fork{Pack: "demo", Bin: bin}}})
	}
	got := buildGoBatchForLaunch(members, "podman", &capture.Store{Dir: t.TempDir()}, pool.report, pool.items[0], false)
	for _, delivery := range got {
		if !strings.Contains(delivery.Delivery.Reason, "Ctrl-C") || delivery.Delivery.Key != "" {
			t.Errorf("cancelled delivery = %+v", delivery.Delivery)
		}
	}
	if !strings.Contains(pool.items[0].buf.String(), "Ctrl-C") {
		t.Errorf("cancelled batch omitted its warning:\n%s", pool.items[0].buf.String())
	}
}

// A build jail that cannot pin its host yolo (the flake-bundle changed under the launch) stops the
// pool: the keys waiting for a build slot start no build jail, and each says the host-pin reason,
// not the patch-series one. Red with the noteHostPin call in hostPinWatch.Write deleted.
func TestBuildPoolStopsBuildsAfterAHostPinRefusal(t *testing.T) {
	t.Setenv("YOLO_ALLOW_PATCH_FAILURES", "")
	pool := newBuildPool(io.Discard, progress.Config{}, false, "", "podman", 0, 1, &run.ActInterrupt{})
	holding := make(chan struct{})
	var runs int32
	var mu sync.Mutex
	var reasons []string
	pool.add("fork a", func(it *poolItem) { // the first build jail, which cannot pin its host yolo
		release, ok := it.build()
		if !ok {
			t.Error("the first build was refused a slot")
			return
		}
		defer release()
		runs++
		close(holding)
		fmt.Fprint(it.errStream(), "[bold red]"+run.HostPinRefusal+"[/bold red]\n")
	})
	for _, label := range []string{"fork b", "fork c", "fork d"} {
		pool.add(label, func(it *poolItem) {
			<-holding
			release, ok := it.build()
			if ok {
				release()
				mu.Lock()
				runs++
				mu.Unlock()
				return
			}
			mu.Lock()
			defer mu.Unlock()
			if it.hostPinned() {
				reasons = append(reasons, hostPinSkipReason)
			}
		})
	}
	pool.run()
	if runs != 1 {
		t.Errorf("%d build jails ran, want only the one that met the host-pin refusal", runs)
	}
	if len(reasons) != 3 {
		t.Fatalf("%d keys were skipped for the host pin, want all 3", len(reasons))
	}
	for _, reason := range reasons {
		if !strings.Contains(reason, "pin the host yolo") || strings.Contains(reason, "patch series") {
			t.Errorf("skip reason %q does not name the host-pin mismatch", reason)
		}
	}
}

// The refusal line can arrive split across the child's writes; the watch still sees it.
func TestHostPinRefusalSplitAcrossWritesIsSeen(t *testing.T) {
	pool := newBuildPool(io.Discard, progress.Config{}, false, "", "podman", 0, 1, &run.ActInterrupt{})
	it := &poolItem{pool: pool}
	w := it.errStream()
	fmt.Fprint(w, "Cannot pin this launch's ")
	if pool.isHostPinned() {
		t.Fatal("a partial refusal line marked the host pin lost")
	}
	fmt.Fprint(w, "host yolo.\n")
	if !pool.isHostPinned() {
		t.Error("the refusal line split across writes was not seen")
	}
}

func TestBuildPoolReusedBatchCollapsesToOneLineLikeBuild(t *testing.T) {
	home := floortest.ResolvedTemp(t)
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("YOLO_VERSION", "")
	root := floortest.ResolvedTemp(t)
	writeFile(t, filepath.Join(root, "src", "go.mod"), "module example.test/demo\n\ngo 1.24\n")
	for _, bin := range []string{"alpha", "beta"} {
		writeFile(t, filepath.Join(root, "src", "cmd", bin, "main.go"), "package main\nfunc main() {}\n")
	}
	writeFile(t, filepath.Join(root, "custom", "tool.sh"), "#!/bin/sh\necho hi\n")
	p := &packload.Pack{Name: "demo", Root: root, Decl: &packdecl.Manifest{Contributes: []packdecl.Contribution{
		{Kind: packdecl.KindProgram, Bin: "alpha", Via: packdecl.ViaPack, From: "src", Build: "go build -o bin/alpha ./cmd/alpha", Run: "bin/alpha"},
		{Kind: packdecl.KindProgram, Bin: "beta", Via: packdecl.ViaPack, From: "src", Build: "go build -o bin/beta ./cmd/beta", Run: "bin/beta"},
	}}}
	forks := packload.PackTreePrograms([]*packload.Pack{p})
	pins := make([]packload.ForkPin, len(forks))
	for i, f := range forks {
		digest, err := f.Digest()
		if err != nil {
			t.Fatal(err)
		}
		pins[i] = packload.ForkPin{Fork: f, Commit: digest}
	}

	var runs atomic.Int32
	var command atomic.Value
	withFakeCaptureJail(t, fakeBatchCaptureJail(t, &runs, &command, []string{"alpha", "beta"}, captureJailPlatform()))

	// First launch builds both in one batch jail.
	sink1 := &transientSink{}
	_, _ = runBuildSlot(run.BuildSlotRequest{Forks: &run.ForkBuildRequest{
		Pins: pins, Platform: captureJailPlatform(), Runtime: "podman", Workspace: floortest.ResolvedTemp(t),
		Stderr: sink1, Progress: progress.Config{}, Interrupt: &run.ActInterrupt{},
	}}, sink1, false)
	if runs.Load() != 1 {
		t.Fatalf("first launch runs = %d, want 1", runs.Load())
	}

	// Second launch adds an uncached custom program so the pool is non-silent, while alpha+beta are reused.
	p2 := &packload.Pack{Name: "demo", Root: root, Decl: &packdecl.Manifest{Contributes: []packdecl.Contribution{
		{Kind: packdecl.KindProgram, Bin: "alpha", Via: packdecl.ViaPack, From: "src", Build: "go build -o bin/alpha ./cmd/alpha", Run: "bin/alpha"},
		{Kind: packdecl.KindProgram, Bin: "beta", Via: packdecl.ViaPack, From: "src", Build: "go build -o bin/beta ./cmd/beta", Run: "bin/beta"},
		{Kind: packdecl.KindProgram, Bin: "gamma", Via: packdecl.ViaPack, From: "custom", Run: "tool.sh"},
	}}}
	forks2 := packload.PackTreePrograms([]*packload.Pack{p2})
	pins2 := make([]packload.ForkPin, len(forks2))
	for i, f := range forks2 {
		digest, err := f.Digest()
		if err != nil {
			t.Fatal(err)
		}
		pins2[i] = packload.ForkPin{Fork: f, Commit: digest}
	}
	sink2 := &transientSink{}
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	got, _ := runBuildSlot(run.BuildSlotRequest{Forks: &run.ForkBuildRequest{
		Pins: pins2, Platform: captureJailPlatform(), Runtime: "podman", Workspace: floortest.ResolvedTemp(t),
		Stderr: sink2, Progress: progress.Config{
			Live: true, Immediate: true, Plain: true,
			Width: func() int { return 100 }, Height: func() int { return 24 },
			Now: func() time.Time { return now },
		},
		Interrupt: &run.ActInterrupt{},
	}}, sink2, false)
	if runs.Load() != 1 {
		t.Fatalf("second launch started %d new build jails for reused batch", runs.Load()-1)
	}
	for _, bin := range []string{"alpha", "beta", "gamma"} {
		if got[bin].Key == "" {
			t.Fatalf("%s delivery missing key: %+v", bin, got[bin])
		}
	}
	_, log := sink2.halves()
	if !strings.Contains(log, "✓ alpha (+1)  reused") {
		t.Errorf("reused batch did not collapse to one line \"✓ alpha (+1)  reused\":\n%s", log)
	}
	if strings.Contains(log, "✓ beta") {
		t.Errorf("reused batch printed separate beta line:\n%s", log)
	}
	if !strings.Contains(log, "Builds: 2 reused") {
		t.Errorf("summary line = %q, want \"Builds: 2 reused\"", log)
	}
}
