package cli

// treepool_test.go pins THE PARALLEL ADVANCE (treepool.go; docs/reference/pi-extension-store-builds.md
// §5.2, §5.4, XB-D10): a launch's extensions build at once, each under its own locks; at most one
// build jail at a time on a backend that cannot start two side by side; the lines of each key print
// in declaration order whichever ends first; a held key's build says at once that it started; and
// one Ctrl-C ends every key's wait, each handed the good build it has.

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/capture"
	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
)

const (
	poolKeyA = "treepool/ext-a"
	poolKeyB = "treepool/ext-b"
)

// poolFixture is the tree fixture's upstream contributed twice, as two unmodified extensions of one
// pack, with a fake build jail that leaves each one's tree and a build child the test controls.
type poolFixture struct {
	*treeFixture
	mu      sync.Mutex
	running int
	peak    int
	child   func(ctx context.Context, b forkBuild) int // the test's stand-in for the child's wait
}

func newPoolFixture(t *testing.T) *poolFixture {
	t.Helper()
	standInCPUs(t, 8)
	pf := &poolFixture{treeFixture: newTreeFixture(t, "")}
	dir := filepath.Join(pf.packs, "treepool")
	writeFile(t, filepath.Join(dir, "pack.json"), `{"name":"treepool","contributes":[`+
		`{"kind":"files","into":".tool/ext/ext-a","source":"git+file://`+pf.repo+`?ref=main"},`+
		`{"kind":"files","into":".tool/ext/ext-b","source":"git+file://`+pf.repo+`?ref=main"}]}`)
	writeFile(t, filepath.Join(pf.home, ".config", "yolo-jail", "config.jsonc"), `{"packs":[`+
		`{"source":"file://`+dir+`","name":"treepool"}]}`)
	withFakeCaptureJail(t, func(o run.Options) int {
		out := filepath.Join(o.Workspace, captureOutLeaf)
		writeFile(t, filepath.Join(o.Workspace, forkToolchainLeaf), "image node npm\n")
		reserved := packdecl.TreeReservedDir(o.SealedTree)
		body := o.SealedTree + " " + pf.clock().String()
		writeFile(t, filepath.Join(capture.TreeDir(out), filepath.FromSlash(reserved), "name"), body)
		m := &capture.Manifest{Schema: capture.ManifestSchema, Home: "/home/agent", Platform: patchedTestPlatform,
			Surfaces: []string{".local"}, Excluded: capture.DefaultExcludes(), RefScan: capture.RefScanFull, Relocatable: true,
			Entries: []capture.ManifestEntry{
				{Path: ".local", Kind: capture.KindDir, Mode: "0755"},
				{Path: ".local/share", Kind: capture.KindDir, Mode: "0755"},
				{Path: packdecl.TreeReservedRoot, Kind: capture.KindDir, Mode: "0755"},
				{Path: reserved, Kind: capture.KindDir, Mode: "0755"},
				{Path: reserved + "/name", Kind: capture.KindFile, Mode: "0644", Size: int64(len(body))},
			}}
		slices.SortFunc(m.Entries, func(a, b capture.ManifestEntry) int { return strings.Compare(a.Path, b.Path) })
		if err := capture.WriteManifest(out, m); err != nil {
			t.Error(err)
			return 1
		}
		return 0
	})
	prev := forkBuildChild
	forkBuildChild = func(ctx context.Context, _ time.Duration, staging string, b forkBuild, s captureStreams,
		color bool) (int, bool) {
		pf.mu.Lock()
		pf.running++
		pf.peak = max(pf.peak, pf.running)
		pf.mu.Unlock()
		defer func() {
			pf.mu.Lock()
			pf.running--
			pf.mu.Unlock()
		}()
		if pf.child != nil {
			if rc := pf.child(ctx, b); rc != 0 {
				return rc, false
			}
		}
		return forkBuildRunJail(staging, b, s, color), false
	}
	t.Cleanup(func() { forkBuildChild = prev })
	stubSharedPreparationWorker(t)
	return pf
}

func (pf *poolFixture) launch(t *testing.T, runtime string, act *run.ActInterrupt) (map[string]run.TreeDelivery, string) {
	t.Helper()
	trees := packload.PatchedTrees(selectConfiguredHostPacks().packs)
	if len(trees) != 2 {
		t.Fatalf("the selection carries %d trees", len(trees))
	}
	var out syncBuffer
	got := deliverTreesForLaunch(run.TreeBuildRequest{Trees: trees, Platform: patchedTestPlatform, Runtime: runtime,
		Workspace: "/ws", Build: true, CopyRoot: filepath.Join(t.TempDir(), "tree.patched"), Interrupt: act}, &out, &out, false)
	return got, out.String()
}

// standInCPUs stands a machine of n CPUs in for the pools' build bound (poolCPUs) for the test's life.
// A test that needs builds at once must, since the bound is the runner's: one build on a machine of
// fewer than four CPUs, which GitHub's 3-CPU macOS runners are.
func standInCPUs(t *testing.T, n int) {
	t.Helper()
	prev := poolCPUs
	poolCPUs = func() int { return n }
	t.Cleanup(func() { poolCPUs = prev })
}

// arrivedWithin waits for every party of wg, or for d, and reports whether they all arrived: a
// build waiting for another that the pool never starts fails with a message rather than hanging.
func arrivedWithin(wg *sync.WaitGroup, d time.Duration) bool {
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
		return true
	case <-time.After(d):
		return false
	}
}

// bothRunning blocks a build until both are in their builds at once, or fails after a bound: the
// proof that the two keys' builds overlap.
func (pf *poolFixture) bothRunning(t *testing.T) func(context.Context, forkBuild) int {
	var arrived sync.WaitGroup
	arrived.Add(2)
	return func(ctx context.Context, _ forkBuild) int {
		arrived.Done()
		if !arrivedWithin(&arrived, 20*time.Second) {
			t.Error("the second build never started while the first ran: the builds ran one after another")
		}
		return 0
	}
}

// THE TWO BUILDS OVERLAP, and the lines print in declaration order: each build's start line at
// once, and every result line of the first key before the second's, though the second's build ran
// at the same time (the launch's build pool, buildpool.go, XB-D56). Red if the tree arm stops running
// its keys in the pool.
func TestALaunchsExtensionsBuildAtOnceAndPrintInOrder(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	pf := newPoolFixture(t)
	pf.child = pf.bothRunning(t)
	got, out := pf.launch(t, "podman", &run.ActInterrupt{})
	if got[poolKeyA].Dir == "" || got[poolKeyB].Dir == "" {
		t.Fatalf("delivered %+v\n%s", got, out)
	}
	if pf.peak != 2 {
		t.Errorf("at most %d builds ran at once, want both", pf.peak)
	}
	resultA, resultB := strings.Index(out, "built extension "+poolKeyA), strings.Index(out, "built extension "+poolKeyB)
	startB := strings.Index(out, "build extension "+poolKeyB+": ")
	if resultA < 0 || resultB < 0 || resultA > resultB || startB < 0 || startB > resultA {
		t.Errorf("the start lines are not said at once, or the second key's result is not after the first's:\n%s", out)
	}
}

// ON A BACKEND THAT CANNOT START TWO BUILD JAILS SIDE BY SIDE (Apple Container), one at a time.
func TestOnAppleContainerOneBuildRunsAtATime(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	allowAppleContainerBuild(t)
	pf := newPoolFixture(t)
	got, out := pf.launch(t, "container", &run.ActInterrupt{})
	if got[poolKeyA].Dir == "" || got[poolKeyB].Dir == "" {
		t.Fatalf("delivered %+v\n%s", got, out)
	}
	if pf.peak != 1 {
		t.Errorf("%d builds ran at once on Apple Container, want one", pf.peak)
	}
	if buildSlots("container") != 1 || buildSlots("podman") < 1 {
		t.Error("the build bound does not read the backend")
	}
}

// ONE CTRL-C ENDS EVERY KEY'S WAIT (XB-D10, PF-D57): with both keys building a newer upstream, the
// signal ends both builds — not only the innermost of two scopes — and each key is handed its good
// build. Red if the pool stops running its keys under one interrupt scope.
func TestOneCtrlCEndsEveryExtensionsBuildInThePool(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	pf := newPoolFixture(t)
	pf.agentUpdates(t, `"launch"`)
	first, out := pf.launch(t, "podman", &run.ActInterrupt{})
	if first[poolKeyA].Dir == "" || first[poolKeyB].Dir == "" {
		t.Fatalf("the first launch delivered %+v\n%s", first, out)
	}
	pf.commit(t, "", map[int]string{5: "five"})
	pf.setNow(pf.now.Add(2 * time.Hour))
	var arrived sync.WaitGroup
	arrived.Add(2)
	var once sync.Once
	ended := make(chan string, 2)
	pf.child = func(ctx context.Context, b forkBuild) int {
		arrived.Done()
		if !arrivedWithin(&arrived, 20*time.Second) {
			t.Errorf("%s's build waited for the other key's, which never started: the pool ran one build at a time",
				b.Fork.Key())
		}
		once.Do(func() { _ = syscall.Kill(os.Getpid(), syscall.SIGINT) })
		select {
		case <-ctx.Done():
			ended <- b.Fork.Key()
		case <-time.After(eventGuard):
			t.Errorf("the Ctrl-C did not reach %s's build", b.Fork.Key())
		}
		return 130
	}
	act := &run.ActInterrupt{}
	got, out := pf.launch(t, "podman", act)
	close(ended)
	var keys []string
	for k := range ended {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	if !slices.Equal(keys, []string{poolKeyA, poolKeyB}) {
		t.Errorf("the Ctrl-C ended the builds of %v, want both", keys)
	}
	if got[poolKeyA].Entry != first[poolKeyA].Entry || got[poolKeyB].Entry != first[poolKeyB].Entry {
		t.Errorf("after the Ctrl-C the jail is handed %+v, want both good builds\n%s", got, out)
	}
	if !act.Interrupted() || strings.Count(out, ": the update was interrupted — this jail starts on the good build") != 2 {
		t.Errorf("the act or the lines do not record the interrupt:\n%s", out)
	}
}

// The production runTreesUnder lane sends detached typed errors to the real stream immediately,
// while a recovered foreground report still waits behind earlier host-tree output.
func TestBackgroundTreeFailureIsImmediateAndRecoveredHostReportIsOrdered(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx := newTreeFixture(t, `"f.txt"`)
	f := fx.tree(t)
	var firstOut bytes.Buffer
	first := treeAdvance(f, advanceOptions{platform: patchedTestPlatform, runtime: "podman", launch: true,
		out: &firstOut, errw: &firstOut})
	if first.delivery.Key == "" {
		t.Fatalf("clean Good was not admitted: %+v\n%s", first, firstOut.String())
	}
	fx.commit(t, "v1.2.0", map[int]string{14: "fourteen", 11: "eleven"})
	fx.setNow(fx.now.Add(2 * time.Hour))
	var conflictOut bytes.Buffer
	conflict := treeAdvance(f, advanceOptions{platform: patchedTestPlatform, runtime: "podman", launch: true,
		out: &conflictOut, errw: &conflictOut})
	if conflict.patchFailure == nil {
		t.Fatalf("fixture did not produce a typed failure: %+v\n%s", conflict, conflictOut.String())
	}
	store := patchedAdvanceStore(true)
	if err := store.WithCheckRecord(f.Key(), nil, func(r *packsrc.CheckRecord, readErr error, _ func() error) (bool, error) {
		if readErr != nil {
			return false, readErr
		}
		r.PatchFailure, r.Outcomes = nil, nil
		return true, nil
	}); err != nil {
		t.Fatal(err)
	}
	o := backgroundOutcome{Key: f.Key(), Label: f.Label(), State: bgFailed, At: fx.now.Unix(), Generation: 1,
		Log: backgroundAdvanceLog(), PatchFailure: conflict.patchFailure}
	if err := writeBackgroundOutcome(o); err != nil {
		t.Fatal(err)
	}
	noteBackgroundOutcome(f, richtext.Printer{W: io.Discard})

	var hostOut, hostErr bytes.Buffer
	firstBlocked, releaseFirst := make(chan struct{}), make(chan struct{})
	immediateWritten, foregroundWritten := make(chan struct{}), make(chan struct{})
	runDone := make(chan struct{})
	go func() {
		runTreesUnder(context.Background(), []packload.Fork{f, f}, "podman", &hostOut, &hostErr,
			func(i int, tree packload.Fork, lane treeLane) {
				if i == 0 {
					close(firstBlocked)
					<-releaseFirst
					_, _ = io.WriteString(lane.errw, "first host tree\n")
					return
				}
				background := &advance{f: tree, o: lane.options(advanceOptions{background: true})}
				background.reportPatchFailure(conflict.patchFailure, "immediate background failure\n")
				close(immediateWritten)
				recovered, _ := servingTreeOf(tree, lane.options(advanceOptions{platform: patchedTestPlatform,
					runtime: "podman", launch: true, errw: lane.errw}), "", false)
				if recovered.patchFailure == nil || recovered.delivery.PatchFailure == nil {
					t.Errorf("foreground pool lane did not recover the actual typed outcome: %+v", recovered)
				}
				close(foregroundWritten)
			})
		close(runDone)
	}()
	select {
	case <-firstBlocked:
	case <-time.After(eventGuard):
		close(releaseFirst)
		t.Fatal("the earlier production pool lane did not block")
	}
	select {
	case <-immediateWritten:
	case <-time.After(eventGuard):
		close(releaseFirst)
		t.Fatal("the later production pool lane did not report its detached failure")
	}
	select {
	case <-foregroundWritten:
	case <-time.After(eventGuard):
		close(releaseFirst)
		t.Fatal("the later production pool lane did not report foreground recovery")
	}
	if hostErr.String() != "immediate background failure\n" {
		close(releaseFirst)
		t.Fatalf("detached error did not bypass the production ordered lane, or foreground report escaped early: %q",
			hostErr.String())
	}
	close(releaseFirst)
	select {
	case <-runDone:
	case <-time.After(eventGuard):
		t.Fatal("the production pool lanes did not finish")
	}
	if got, want := hostErr.String(), "immediate background failure\nfirst host tree\n"+
		"ERROR: "+f.Key()+": patch series does not apply to upstream v1.2.0"; !strings.HasPrefix(got, want) {
		t.Fatalf("foreground recovery report did not remain ordered after the earlier lane: got %q want prefix %q", got, want)
	}
}

// THE ORDERED OUTPUT, alone: a later key's writes are held until every earlier key ends, the head's
// pass straight through, across both streams in the order they came.
func TestOrderedOutputHoldsALaterKeyUntilTheEarlierEnd(t *testing.T) {
	var out, errw bytes.Buffer
	o := newOrderedOutput(&out, &errw, 3)
	a, ae := o.writers(0)
	b, be := o.writers(1)
	c, _ := o.writers(2)
	_, _ = io.WriteString(c, "c1\n")
	_, _ = io.WriteString(b, "b1\n")
	_, _ = io.WriteString(be, "b2\n")
	_, _ = io.WriteString(a, "a1\n")
	o.startLine(2, "c started")
	if out.String() != "a1\n" || errw.String() != "c started\n" {
		t.Fatalf("before any end: out %q err %q", out.String(), errw.String())
	}
	o.end(2) // a later key ending first releases nothing
	if out.String() != "a1\n" {
		t.Errorf("a later key's end flushed: %q", out.String())
	}
	_, _ = io.WriteString(ae, "a2\n")
	o.end(0)
	if out.String() != "a1\nb1\n" || errw.String() != "c started\na2\nb2\n" {
		t.Errorf("after the head ended: out %q err %q", out.String(), errw.String())
	}
	_, _ = io.WriteString(b, "b3\n") // b is the head now: straight through
	o.end(1)                         // and c, already ended, flushes behind it
	if out.String() != "a1\nb1\nb3\nc1\n" {
		t.Errorf("at the end: out %q", out.String())
	}
}

// THE BACKGROUND MODE (XB-D28, XB-D19): a key that `agent_updates` sets to update for the next launch
// is handed the good build it has with no check and no build, and recorded for periodic preparation.
// Red if the tree arm stops reading the timing or recording either key for the preparation worker.
func TestAKeyThatUpdatesForTheNextLaunchIsHandedWhatItHas(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	pf := newPoolFixture(t)
	first, out := pf.launch(t, "podman", &run.ActInterrupt{})
	if first[poolKeyA].Dir == "" || first[poolKeyB].Dir == "" {
		t.Fatalf("the first launch delivered %+v\n%s", first, out)
	}
	pf.commit(t, "", map[int]string{5: "five"})
	pf.setNow(pf.now.Add(2 * time.Hour))
	var builds sync.Map
	pf.child = func(_ context.Context, b forkBuild) int { builds.Store(b.Fork.Key(), true); return 0 }
	prevBackground := backgroundTreeAdvance
	t.Cleanup(func() { backgroundTreeAdvance = prevBackground })
	pf.agentUpdates(t, `{"*":true,"treepool":"next-launch"}`)
	stubPreparationWorkerStart(t)
	var queued []string
	backgroundTreeAdvance = func(trees []packload.Fork, _, _ string, _ io.Writer, _ bool) {
		for _, f := range trees {
			queued = append(queued, f.Key())
		}
	}
	got, out := pf.launch(t, "podman", &run.ActInterrupt{})
	n := 0
	builds.Range(func(any, any) bool { n++; return true })
	if n != 0 || strings.Contains(out, "checking extension") {
		t.Errorf("a next-launch key was checked or built in front (%d builds):\n%s", n, out)
	}
	if got[poolKeyA].Entry != first[poolKeyA].Entry || got[poolKeyB].Entry != first[poolKeyB].Entry {
		t.Errorf("the next-launch keys were not handed their good builds: %+v", got)
	}
	if len(queued) != 0 {
		t.Errorf("tree keys reached the one-shot fork advance: %v", queued)
	}
	state, err := preparationSubscriptions()
	if err != nil {
		t.Fatal(err)
	}
	var registered []string
	for _, record := range state {
		registered = append(registered, record.Key)
		if !record.Active || record.Generation == 0 {
			t.Errorf("next-launch tree was not recorded for preparation: %+v", record)
		}
	}
	slices.Sort(registered)
	if !slices.Equal(registered, []string{poolKeyA, poolKeyB}) {
		t.Errorf("preparation worker was handed %v, want both keys", registered)
	}
}

// A HELD KEY'S BUILD LOG, the file its start line names, receives the key's lines as its build
// runs; it is opened only once the key's build starts and appended to, so an act that builds
// nothing of the key never touches it, and another act's build of it is never truncated. A host
// act's pool (a jail launch's builds each write the launch's own .yolo/build-<slug>.log, XB-D56). Red
// if the pool stops teeing a lane into its log, or opens it truncating, or before the build.
func TestAHeldKeysBuildLogHoldsItsLinesAndNoOtherLaunchTruncatesIt(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	pf := newPoolFixture(t)
	trees := packload.PatchedTrees(selectConfiguredHostPacks().packs)
	var logB string
	for _, f := range trees {
		if f.Key() == poolKeyB {
			logB = treeBuildLog(f)
		}
	}
	if logB == "" {
		t.Fatal("the selection carries no " + poolKeyB)
	}
	// What another launch's build of the key has written so far, while it still runs.
	const other = "ANOTHER LAUNCH'S BUILD OF THIS KEY, STILL RUNNING\n"
	writeFile(t, logB, other)
	pf.child = pf.bothRunning(t)
	var host syncBuffer
	advanceHostTrees(&host, false, "", &run.ActInterrupt{})
	out := host.String()
	if !strings.Contains(out, "its output is in "+logB) {
		t.Fatalf("the held key's start line does not name %s:\n%s", logB, out)
	}
	data, err := os.ReadFile(logB)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(data), other) {
		t.Errorf("the build truncated another launch's log of the key:\n%s", data)
	}
	if !strings.Contains(string(data), "built extension "+poolKeyB) || strings.Contains(string(data), poolKeyA+":") {
		t.Errorf("the held key's log does not hold its own lines alone:\n%s", data)
	}
	// An act inside the hour checks and builds nothing, and leaves the log as it is.
	pf.child = nil
	writeFile(t, logB, other)
	var again syncBuffer
	advanceHostTrees(&again, false, "", &run.ActInterrupt{})
	if strings.Contains(again.String(), "built extension "+poolKeyB) {
		t.Fatalf("the second act built again:\n%s", again.String())
	}
	if data, _ := os.ReadFile(logB); string(data) != other {
		t.Errorf("a launch that built nothing of the key rewrote its log:\n%s", data)
	}
}

// THE HOST'S ADVANCE IS THE SAME POOL (XB-D39): `yolo host apply --assert` and `yolo host -- <bin>`
// build their extensions side by side too. Red if advanceHostTrees stops running its keys through
// runTreesInParallel.
func TestTheHostsExtensionsBuildAtOnce(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	pf := newPoolFixture(t)
	pf.child = pf.bothRunning(t)
	var errw syncBuffer
	advanceHostTrees(&errw, false, "", &run.ActInterrupt{})
	if pf.peak != 2 {
		t.Errorf("at most %d host builds ran at once, want both:\n%s", pf.peak, errw.String())
	}
	for _, k := range []string{poolKeyA, poolKeyB} {
		if !strings.Contains(errw.String(), "built extension "+k) {
			t.Errorf("the host did not build %s:\n%s", k, errw.String())
		}
	}
}

// AT MOST treeCheckSlots CHECKS AT ONCE (XB-D10): ten npm extensions, a registry that holds every
// request until eight are in flight and then a little longer, and never more than eight at once.
// Red if the advance stops running its check under the pool's check slot.
func TestAPoolRunsAtMostEightChecksAtOnce(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	pf := newPoolFixture(t)
	const keys = 10
	var mu sync.Mutex
	inflight, peak := 0, 0
	release := make(chan struct{})
	var once sync.Once
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		inflight++
		peak = max(peak, inflight)
		if inflight == treeCheckSlots {
			once.Do(func() { close(release) })
		}
		mu.Unlock()
		select {
		case <-release:
		case <-time.After(10 * time.Second):
		}
		time.Sleep(200 * time.Millisecond) // long enough for any unbounded check to arrive meanwhile
		mu.Lock()
		inflight--
		mu.Unlock()
		name := strings.TrimPrefix(r.URL.Path, "/")
		_, _ = w.Write([]byte(`{"name":"` + name + `","dist-tags":{"latest":"1.0.0"},"versions":{"1.0.0":{}}}`))
	}))
	t.Cleanup(srv.Close)
	prev := packsrc.NpmRegistry
	packsrc.NpmRegistry = srv.URL
	t.Cleanup(func() { packsrc.NpmRegistry = prev })
	var contribs []string
	for i := range keys {
		contribs = append(contribs, fmt.Sprintf(`{"kind":"files","into":".tool/ext/ext-%d","source":"npm:ext-%d"}`, i, i))
	}
	writeFile(t, filepath.Join(pf.packs, "treepool", "pack.json"), `{"name":"treepool","contributes":[`+
		strings.Join(contribs, ",")+`]}`)
	pf.child = func(context.Context, forkBuild) int { return 1 } // no build: the checks are the measure
	trees := packload.PatchedTrees(selectConfiguredHostPacks().packs)
	if len(trees) != keys {
		t.Fatalf("the selection carries %d trees, want %d", len(trees), keys)
	}
	var out syncBuffer
	deliverTreesForLaunch(run.TreeBuildRequest{Trees: trees, Platform: patchedTestPlatform, Runtime: "podman",
		Workspace: "/ws", Build: true, CopyRoot: filepath.Join(t.TempDir(), "tree.patched"), Interrupt: &run.ActInterrupt{}},
		&out, &out, false)
	mu.Lock()
	defer mu.Unlock()
	if peak != treeCheckSlots {
		t.Errorf("%d checks ran at once, want exactly %d (the bound, reached):\n%s", peak, treeCheckSlots, out.String())
	}
}

// A POOLED BUILD THAT FAILS AND LEAVES NOTHING TO DELIVER, beside one that builds: the pool prints
// its one result line and its last lines, says its cause nowhere, and hands the launch the reason,
// marked unsaid, which the launch's refusal of a missing build says once (run's missingbuilds.go,
// PPX-D40). The other key is delivered. Red if the pooled act says the failure's cause itself, or
// stops leaving it to the launch.
func TestAPooledBuildThatFailsLeavesItsCauseToTheLaunch(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	pf := newPoolFixture(t)
	prev := forkBuildChild
	forkBuildChild = func(ctx context.Context, d time.Duration, staging string, b forkBuild, s captureStreams,
		color bool) (int, bool) {
		if b.Fork.Key() == poolKeyB {
			s.jailReady()
			writeFile(t, filepath.Join(staging, forkToolchainLeaf), "image-identity\n")
			fmt.Fprintln(s.errw, "npm ERR! the build line of ext-b failed")
			return 2, false
		}
		return prev(ctx, d, staging, b, s, color)
	}
	t.Cleanup(func() { forkBuildChild = prev })
	got, out := pf.launch(t, "podman", &run.ActInterrupt{})
	if got[poolKeyA].Dir == "" {
		t.Fatalf("the key that builds was not delivered: %+v\n%s", got[poolKeyA], out)
	}
	d := got[poolKeyB]
	if d.Dir != "" || !d.Unsaid || !strings.Contains(d.Reason, "failed on the host") {
		t.Errorf("the failed key is handed %+v, want no build and its reason left to the launch", d)
	}
	if n := strings.Count(out, "Building extension "+poolKeyB+": failed ("); n != 1 {
		t.Errorf("the failed build has %d result lines, want one:\n%s", n, out)
	}
	if !strings.Contains(out, "npm ERR! the build line of ext-b failed") {
		t.Errorf("the failed build's last lines are not under its result:\n%s", out)
	}
	if strings.Contains(out, ": the build of ") || strings.Contains(out, "failed on the host") {
		t.Errorf("the pooled act said the failure's cause, which the launch says once:\n%s", out)
	}
}

func TestFreshTreeBuildFailureRefusesServingCopyAndFallback(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	pf := newPoolFixture(t)
	initial, output := pf.launch(t, "podman", &run.ActInterrupt{})
	if initial[poolKeyA].Dir == "" {
		t.Fatalf("seed tree: %+v\n%s", initial, output)
	}
	// A new source revision requires a build, but both keys still have serving copies.
	writeFile(t, filepath.Join(pf.repo, "new-input"), "new upstream bytes")
	gitCmd(t, pf.repo, "add", "new-input")
	gitCmd(t, pf.repo, "commit", "-qm", "new input")
	pf.child = func(context.Context, forkBuild) int { return 7 }
	trees := packload.PatchedTrees(selectConfiguredHostPacks().packs)
	for i := range trees {
		trees[i].Fallback = t.TempDir()
	}
	var out syncBuffer
	got := deliverTreesForLaunch(run.TreeBuildRequest{FreshUpdate: true, Trees: trees, Platform: patchedTestPlatform, Runtime: "podman", Build: true,
		CopyRoot: filepath.Join(t.TempDir(), "copies"), Interrupt: &run.ActInterrupt{}}, &out, &out, false)
	for _, key := range []string{poolKeyA, poolKeyB} {
		if got[key].FreshFailure == "" || got[key].Dir != "" {
			t.Fatalf("fresh tree failure used old bytes: %s %+v\n%s", key, got[key], out.String())
		}
	}
}

func TestRunTreesInParallelPreparedCoalescesSharedPatchRepoFetches(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	pf := newPoolFixture(t)

	// Create two additional distinct upstream repos alongside pf.repo, all sharing one bare patch repo.
	makeUpstream := func(name string) (string, string) {
		repo := filepath.Join(t.TempDir(), name+".git")
		work := filepath.Join(t.TempDir(), name+"-work")
		gitCmd(t, filepath.Dir(repo), "init", "-q", "--bare", repo)
		gitCmd(t, filepath.Dir(work), "init", "-q", "-b", "main", work)
		gitCmd(t, work, "config", "user.email", "test@example.com")
		gitCmd(t, work, "config", "user.name", "Test")
		writeFile(t, filepath.Join(work, "f.txt"), "base "+name+"\n")
		gitCmd(t, work, "add", "f.txt")
		gitCmd(t, work, "commit", "-qm", "base "+name)
		base := strings.TrimSpace(gitCmd(t, work, "rev-parse", "HEAD"))
		gitCmd(t, work, "remote", "add", "origin", repo)
		gitCmd(t, work, "push", "-q", "origin", "main")
		return repo, base
	}
	upA := pf.repo
	baseA := strings.TrimSpace(gitCmd(t, pf.repo, "rev-parse", "HEAD"))
	upB, baseB := makeUpstream("up-b")
	upC, baseC := makeUpstream("up-c")

	patches := filepath.Join(t.TempDir(), "shared-patches.git")
	gitCmd(t, filepath.Dir(patches), "init", "-q", "--bare", patches)
	patchWork := filepath.Join(t.TempDir(), "patch-work")
	gitCmd(t, filepath.Dir(patchWork), "clone", "-q", upA, patchWork)
	gitCmd(t, patchWork, "config", "user.email", "test@example.com")
	gitCmd(t, patchWork, "config", "user.name", "Test")
	addPatchBranch := func(branch, base, repo, remote string) {
		if remote != "" {
			gitCmd(t, patchWork, "remote", "add", remote, repo)
			gitCmd(t, patchWork, "fetch", "-q", remote)
		}
		gitCmd(t, patchWork, "checkout", "-q", "-b", branch, base)
		writeFile(t, filepath.Join(patchWork, "patch-"+strings.ReplaceAll(branch, "/", "-")+".txt"), branch+"\n")
		gitCmd(t, patchWork, "add", ".")
		gitCmd(t, patchWork, "commit", "-qm", "patch "+branch)
		gitCmd(t, patchWork, "push", "-q", patches, branch+":"+branch)
	}
	addPatchBranch("patch/a", baseA, "", "")
	addPatchBranch("patch/b", baseB, upB, "upB")
	addPatchBranch("patch/c", baseC, upC, "upC")

	dir := filepath.Join(pf.packs, "treepool")
	writeFile(t, filepath.Join(dir, "pack.json"), `{"name":"treepool","contributes":[`+
		`{"kind":"files","into":".tool/ext/ext-a","source":"git+file://`+upA+`?ref=main","patch_branch":"git+file://`+patches+`?ref=patch/a"},`+
		`{"kind":"files","into":".tool/ext/ext-b","source":"git+file://`+upB+`?ref=main","patch_branch":"git+file://`+patches+`?ref=patch/b"},`+
		`{"kind":"files","into":".tool/ext/ext-c","source":"git+file://`+upC+`?ref=main","patch_branch":"git+file://`+patches+`?ref=patch/c"}]}`)
	writeFile(t, filepath.Join(pf.home, ".config", "yolo-jail", "config.jsonc"), `{"packs":[`+
		`{"source":"file://`+dir+`","name":"treepool"}]}`)

	shimDir := t.TempDir()
	fifo := func(name string) (string, *os.File) {
		p := filepath.Join(shimDir, name)
		if err := syscall.Mkfifo(p, 0o600); err != nil {
			t.Fatal(err)
		}
		f, err := os.OpenFile(p, os.O_RDWR, 0)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { f.Close() })
		return p, f
	}
	startedPath, startedF := fifo("started")
	releasePath, releaseF := fifo("release")
	fetchLog := filepath.Join(shimDir, "fetches.log")

	realGit := "git"
	script := "#!/bin/sh\n" +
		"cmd=; cdir=; hit_patch=\n" +
		"prev=\n" +
		"for a in \"$@\"; do\n" +
		"  [ \"$prev\" = -C ] && cdir=$a\n" +
		"  prev=$a\n" +
		"  case \"$a\" in fetch|clone) cmd=1;; esac\n" +
		"  case \"$a\" in *" + shquote.Quote(patches) + "*) hit_patch=1;; esac\n" +
		"done\n" +
		"if [ -n \"$cmd\" ]; then\n" +
		"  if [ -z \"$hit_patch\" ] && [ -n \"$cdir\" ] && [ -f \"$cdir/config\" ] && grep -qF " + shquote.Quote(patches) + " \"$cdir/config\"; then\n" +
		"    hit_patch=1\n" +
		"  fi\n" +
		"  if [ -n \"$hit_patch\" ]; then\n" +
		"    echo fetch >> " + shquote.Quote(fetchLog) + "\n" +
		"    echo started >> " + shquote.Quote(startedPath) + "\n" +
		"    read _ < " + shquote.Quote(releasePath) + "\n" +
		"  fi\n" +
		"fi\n" +
		"exec " + shquote.Quote(realGit) + " \"$@\"\n"
	gitShim := filepath.Join(shimDir, "git")
	if err := os.WriteFile(gitShim, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	prevStore := patchedAdvanceStore
	patchedAdvanceStore = func(launch bool) *packsrc.Store {
		s := prevStore(launch)
		s.Git = gitShim
		return s
	}
	t.Cleanup(func() { patchedAdvanceStore = prevStore })

	trees := packload.PatchedTrees(selectConfiguredHostPacks().packs)
	if len(trees) != 3 {
		t.Fatalf("got %d trees, want 3", len(trees))
	}

	var out syncBuffer
	results := make([]advanceResult, len(trees))
	done := make(chan error, 1)
	go func() {
		done <- runTreesInParallelPrepared(trees, "podman", &run.ActInterrupt{}, &out, &out, nil,
			func(i int, f packload.Fork, lane treeLane) {
				opts := lane.options(advanceOptions{
					platform: patchedTestPlatform,
					runtime:  "podman",
					launch:   true,
					host:     true,
					force:    true,
				})
				results[i] = advancePatchedFork(f, opts)
			})
	}()

	// Wait for the single leader fetch of the shared patch repo to start, then release it.
	startedReader := bufio.NewReader(startedF)
	startedDone := make(chan error, 1)
	go func() {
		_, err := startedReader.ReadString('\n')
		startedDone <- err
	}()
	select {
	case err := <-startedDone:
		if err != nil {
			t.Fatalf("reading started fifo: %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("timed out waiting for shared patch-repo fetch to start")
	}

	if _, err := releaseF.WriteString("go\n"); err != nil {
		t.Fatalf("releasing fetch fifo: %v", err)
	}

	if err := <-done; err != nil {
		t.Fatalf("runTreesInParallelPrepared: %v", err)
	}

	for i, r := range results {
		if r.failed || r.delivery.Key == "" {
			t.Fatalf("tree %d (%s) failed: %+v\noutput:\n%s", i, trees[i].Key(), r, out.String())
		}
	}

	data, err := os.ReadFile(fetchLog)
	if err != nil {
		t.Fatalf("reading fetch log: %v", err)
	}
	if lines := strings.Fields(string(data)); len(lines) != 1 {
		t.Fatalf("shared patch-repo fetch count = %d, want 1 (log=%q)", len(lines), string(data))
	}

	if strings.Contains(out.String(), "waiting for other work") {
		t.Fatalf("unexpected mirror lock wait in output:\n%s", out.String())
	}
}
