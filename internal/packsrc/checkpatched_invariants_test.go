package packsrc

// checkpatched_invariants_test.go pins CheckPatched-level invariants of the launch-scoped CheckCoalescer
// (docs/design/fork-check-concurrency-plan.md, task t2 c3). Orderings are FIFO-gated or channel-gated:
// nothing sleeps and no elapsed time is bounded.

import (
	"bufio"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
)

// fetchGate is one path (a repository, a patch repository or a checkout) whose fetches the shim logs. Unless
// observe is set, its first fetch announces itself and blocks until released, and fails after release when fail
// is set.
type fetchGate struct {
	path    string
	fail    bool
	observe bool
}

// gateFIFOs is the pair of FIFOs one gate speaks through.
type gateFIFOs struct {
	started *bufio.Reader
	release *os.File
}

// fetchShim wraps git: every fetch or clone naming a gated path (or its mirror) is logged under that path, and
// gated ones block at their FIFO. A remote's first mirror is a clone, not a fetch, so both verbs are gated.
type fetchShim struct {
	git   string
	log   string
	gates map[string]gateFIFOs
}

func newFetchShim(t *testing.T, s *Store, gates ...fetchGate) *fetchShim {
	t.Helper()
	dir := t.TempDir()
	sh := &fetchShim{log: filepath.Join(dir, "fetches.log"), gates: map[string]gateFIFOs{}}
	fifo := func(name string) (*os.File, string) {
		p := filepath.Join(dir, name)
		if err := syscall.Mkfifo(p, 0o600); err != nil {
			t.Fatal(err)
		}
		f, err := os.OpenFile(p, os.O_RDWR, 0)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { f.Close() })
		return f, p
	}
	var cases strings.Builder
	for i, g := range gates {
		logLine := "  echo " + shquote.Quote(g.path) + " >> " + shquote.Quote(sh.log) + "\n"
		body := logLine
		if !g.observe {
			startedF, startedP := fifo("started-" + string(rune('a'+i)))
			releaseF, releaseP := fifo("release-" + string(rune('a'+i)))
			sh.gates[g.path] = gateFIFOs{started: bufio.NewReader(startedF), release: releaseF}
			// Only the first fetch under a gate blocks: a later fetch on the same mirror (a remote's own fetch,
			// say) passes through, so one release answers one barrier.
			marker := filepath.Join(dir, "gate-"+string(rune('a'+i)))
			body += "  if mkdir " + shquote.Quote(marker) + " 2>/dev/null; then\n" +
				"  echo started >> " + shquote.Quote(startedP) + "\n" +
				"  read _ < " + shquote.Quote(releaseP) + "\n" +
				"  fi\n"
		}
		if g.fail {
			body += "  exit 1\n"
		}
		cases.WriteString("  " + casePattern(s, g.path) + ")\n" + body + "  ;;\n")
	}
	script := "#!/bin/sh\nfetch=\nfor a in \"$@\"; do case \"$a\" in fetch|clone) fetch=1;; esac; done\n" +
		"if [ -n \"$fetch\" ]; then\n case \"$*\" in\n" + cases.String() + " esac\nfi\n" +
		"exec " + shquote.Quote(storeGit()) + " \"$@\"\n"
	sh.git = filepath.Join(dir, "git")
	if err := os.WriteFile(sh.git, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return sh
}

// casePattern matches a fetch or clone naming path, its mirror, or a mirror keyed by its file URL.
func casePattern(s *Store, path string) string {
	pats := []string{path, s.mirrorPath(path), s.mirrorPath("file://" + path), s.mirrorPath("git+file://" + path)}
	var match []string
	for _, p := range pats {
		match = append(match, "*"+shquote.Quote(p)+"*")
	}
	return strings.Join(match, "|")
}

// fetches is the number of logged fetches or clones that named path.
func (sh *fetchShim) fetches(t *testing.T, path string) int {
	t.Helper()
	data, err := os.ReadFile(sh.log)
	if errors.Is(err, os.ErrNotExist) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, line := range strings.Fields(string(data)) {
		if line == path {
			n++
		}
	}
	return n
}

// awaitStarted blocks until a gated fetch of path has announced itself.
func (sh *fetchShim) awaitStarted(t *testing.T, path string) {
	t.Helper()
	if _, err := sh.gates[path].started.ReadString('\n'); err != nil {
		t.Fatal(err)
	}
}

// releaseFetch lets the gated fetch of path proceed.
func (sh *fetchShim) releaseFetch(t *testing.T, path string) {
	t.Helper()
	if _, err := sh.gates[path].release.WriteString("go\n"); err != nil {
		t.Fatal(err)
	}
}

// sharedPatchRepo makes one bare patch repository with a patch branch per name, each on top of the upstream base.
func sharedPatchRepo(t *testing.T, u *patchedUpstream, branches ...string) string {
	t.Helper()
	root := t.TempDir()
	patches := filepath.Join(root, "shared-patches.git")
	gitIn(t, root, "init", "-q", "--bare", patches)
	work := filepath.Join(root, "work")
	gitIn(t, root, "clone", "-q", u.repo, work)
	for _, br := range branches {
		gitIn(t, work, "checkout", "-q", "-b", br, u.base)
		commitFile(t, work, "f.txt", thirtyLines(map[int]string{10: br + " ten"}))
		gitIn(t, work, "push", "-q", patches, br+":"+br)
		gitIn(t, work, "checkout", "-q", "main")
	}
	return patches
}

// patchWant is a fork whose patch branch lives in the shared repository.
func patchWant(u *patchedUpstream, owner, patches, branch string) PatchedWant {
	return PatchedWant{Owner: owner, Source: u.source("main"), PatchBranch: "git+file://" + patches + "?ref=" + branch}
}

// fanOutLocalCheckout runs n forced checks of f's local-checkout patch branch on one coalescer, each fork its
// own owner (one owner's checks serialize on its check-start lock and never reach the coalescer together). The
// checkout's fetch is gated: every caller attaches to it before it is released, so it runs once with n-1 siblings.
func fanOutLocalCheckout(t *testing.T, f *checkoutFixture, sh *fetchShim, n int) []CheckResult {
	t.Helper()
	c := NewCheckCoalescer(context.Background())
	attached := make(chan struct{}, 2*n)
	c.onWait = func() { attached <- struct{}{} }
	results := make([]CheckResult, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			want := f.want()
			want.Owner = "ext/" + string(rune('a'+i))
			results[i] = f.store.CheckPatched(want, CheckOptions{
				Force: true, Coalescer: c, Now: func() time.Time { return f.now },
			})
		}()
	}
	sh.awaitStarted(t, f.machine)
	for range n - 1 {
		<-attached
	}
	sh.releaseFetch(t, f.machine)
	wg.Wait()
	return results
}

// A NEW CheckCoalescer PER LAUNCH PROBES AFRESH (LPC-D6): a second launch, inside the reuse window of the
// first, still fetches the shared patch repository, because the coalescer, not the clock, bounds sharing.
func TestSecondLaunchWithANewCoalescerFetchesTheSharedPatchRepositoryAfresh(t *testing.T) {
	u := newPatchedUpstream(t)
	patches := sharedPatchRepo(t, u, "patch/a")
	sh := newFetchShim(t, u.store, fetchGate{path: patches, observe: true})
	u.store.Git = sh.git

	launch := func() {
		t.Helper()
		res := u.store.CheckPatched(patchWant(u, "ext/a", patches, "patch/a"), CheckOptions{
			Force: true, Coalescer: NewCheckCoalescer(context.Background()), Now: func() time.Time { return u.now },
		})
		if res.Err != nil {
			t.Fatalf("launch: %v", res.Err)
		}
		if p := res.Record.Check.Problem; p != "" {
			t.Fatalf("launch problem: %s", p)
		}
	}
	launch()
	first := sh.fetches(t, patches)
	if first < 1 {
		t.Fatalf("first launch fetched the patch repository %d times, want at least 1", first)
	}
	launch()
	if n := sh.fetches(t, patches); n <= first {
		t.Fatalf("second launch with a new coalescer fetched the patch repository %d times in total (was %d), want a fresh fetch (LPC-D6)", n, first)
	}
}

// A COALESCED FETCH ERROR REACHES EVERY SHARING CALLER: the leader's fetch of the shared patch repository
// fails, the siblings attached to it see the same error, and each caller's check records it.
func TestACoalescedPatchFetchErrorReachesEverySharingCaller(t *testing.T) {
	u := newPatchedUpstream(t)
	patches := sharedPatchRepo(t, u, "patch/a", "patch/b", "patch/c")
	sh := newFetchShim(t, u.store, fetchGate{path: patches, fail: true})
	u.store.Git = sh.git

	c := NewCheckCoalescer(context.Background())
	const n = 3
	attached := make(chan struct{}, n)
	c.onWait = func() { attached <- struct{}{} }

	results := make([]CheckResult, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i] = u.store.CheckPatched(patchWant(u, "ext/"+string(rune('a'+i)), patches, "patch/"+string(rune('a'+i))), CheckOptions{
				Force: true, Coalescer: c, Now: func() time.Time { return u.now },
			})
		}()
	}
	sh.awaitStarted(t, patches)
	for range n - 1 {
		<-attached
	}
	sh.releaseFetch(t, patches)
	wg.Wait()

	for i, res := range results {
		if res.Err != nil || res.Record == nil || res.Record.Check == nil {
			t.Fatalf("caller %d: err %v, want a recorded check", i, res.Err)
		}
		if res.Record.Check.FetchErr == "" {
			t.Errorf("caller %d: the coalesced fetch's failure did not reach this caller's record", i)
		}
	}
}

// Store.NoWait NEVER BLOCKS ON AN IN-FLIGHT COALESCER CALL: while the leader is held inside the shared patch
// fetch, a NoWait check returns at once with ErrLockHeld and never waits on the leader.
func TestANoWaitCheckDoesNotWaitOnAnInFlightCoalescerCall(t *testing.T) {
	u := newPatchedUpstream(t)
	patches := sharedPatchRepo(t, u, "patch/a")
	sh := newFetchShim(t, u.store, fetchGate{path: patches})
	u.store.Git = sh.git

	c := NewCheckCoalescer(context.Background())
	done := make(chan CheckResult, 1)
	go func() {
		done <- u.store.CheckPatched(patchWant(u, "ext/a", patches, "patch/a"), CheckOptions{
			Force: true, Coalescer: c, Now: func() time.Time { return u.now },
		})
	}()
	sh.awaitStarted(t, patches)

	nw := *u.store
	nw.NoWait = true
	var waits []string
	res := nw.CheckPatched(patchWant(u, "ext/b", patches, "patch/a"), CheckOptions{
		Force: true, Coalescer: c, Now: func() time.Time { return u.now },
		Begin: func() (func(string), func()) { return func(line string) { waits = append(waits, line) }, func() {} },
	})
	sh.releaseFetch(t, patches)
	leader := <-done
	if !errors.Is(res.Err, ErrLockHeld) || res.Ran {
		t.Fatalf("NoWait check = ran %v err %v, want ErrLockHeld without running", res.Ran, res.Err)
	}
	if len(waits) != 0 {
		t.Fatalf("NoWait check waited on the in-flight fetch: %q", waits)
	}
	if leader.Err != nil {
		t.Fatalf("leader err %v", leader.Err)
	}
}

// A LOCAL CHECKOUT'S CONCURRENT CALLERS SHARE ONE CHECKOUT FETCH AND ONE REMOTE FETCH: n forced checks on one
// coalescer each fetch the checkout and its remote (p.url) once, the remote's FIFO barrier holding the in-flight
// fetch until every sibling has attached to it.
func TestConcurrentLocalCheckoutCallersShareOneCheckoutFetchAndOneRemoteFetch(t *testing.T) {
	f := newCheckoutFixture(t)
	sh := newFetchShim(t, f.store, fetchGate{path: f.machine})
	f.store.Git = sh.git

	const n = 3
	results := fanOutLocalCheckout(t, f, sh, n)

	for i, res := range results {
		if res.Err != nil || res.Record == nil || res.Record.Check == nil {
			t.Fatalf("caller %d: err %v, want a recorded check", i, res.Err)
		}
		if p := res.Record.Check.Problem; p != "" {
			t.Errorf("caller %d: problem %q", i, p)
		}
		if res.Record.PatchBranch == nil || res.Record.PatchBranch.FetchErr != "" {
			t.Errorf("caller %d: remote fetch not clean: %+v", i, res.Record.PatchBranch)
		}
	}
	// The checkout fetch and the remote (p.url) fetch both run against the machine mirror, so exactly two
	// fetches of it, one per fetch, is the shared total for all callers.
	if n := sh.fetches(t, f.machine); n != 2 {
		t.Errorf("fetches of the checkout mirror = %d, want 2 (one checkout, one remote) shared by all %d callers", n, len(results))
	}
}

// A FORK WITH A FETCH IN FLIGHT ON A SHARED COALESCER DOES NOT HOLD ANOTHER FORK'S CHECK: fork a's shared patch
// fetch is held at its FIFO barrier, and fork b, on the same coalescer with its own patch repository, completes
// its check (its upstream probe included) before the barrier is released.
func TestAForkDoesNotWaitOnAnotherForksSharedFetchOnOneCoalescer(t *testing.T) {
	ua := newPatchedUpstream(t)
	ub := newPatchedUpstream(t)
	ub.store = ua.store
	patchesA := sharedPatchRepo(t, ua, "patch/a")
	patchesB := sharedPatchRepo(t, ub, "patch/b")
	sh := newFetchShim(t, ua.store, fetchGate{path: patchesA})
	ua.store.Git = sh.git

	c := NewCheckCoalescer(context.Background())
	doneA := make(chan CheckResult, 1)
	go func() {
		doneA <- ua.store.CheckPatched(patchWant(ua, "ext/a", patchesA, "patch/a"), CheckOptions{
			Force: true, Coalescer: c, Now: func() time.Time { return ua.now },
		})
	}()
	sh.awaitStarted(t, patchesA)

	resB := ub.store.CheckPatched(patchWant(ub, "ext/b", patchesB, "patch/b"), CheckOptions{
		Force: true, Coalescer: c, Now: func() time.Time { return ub.now },
	})
	sh.releaseFetch(t, patchesA)
	resA := <-doneA

	if resB.Err != nil || !resB.Ran || resB.Record.Check.Problem != "" {
		t.Fatalf("fork b's check = ran %v err %v problem %q, want a check that never waited on fork a",
			resB.Ran, resB.Err, resB.Record.Check.Problem)
	}
	if resA.Err != nil || resA.Record.Check.Problem != "" {
		t.Fatalf("fork a's check = err %v problem %q", resA.Err, resA.Record.Check.Problem)
	}
}
