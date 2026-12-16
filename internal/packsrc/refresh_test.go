package packsrc

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/perf"
	"github.com/mschulkind-oss/yolo-jail/internal/testsupport"
)

// refresh_test.go pins the launch-time refresh (refresh.go) against REAL git repositories:
// the ref rule (a–d), failure handling (e, f), the disclosure lines (g), the lockfile record
// (h) and the concurrency guarantee (i). A mocked git would pass while the real invocations
// were wrong, which is the only failure mode that matters for a fetch.

// gitTestEnv is the environment every fixture git runs in: a clean, hermetic environment and a
// fixed identity, so a commit a test makes never depends on the machine's git configuration (a
// runner with no identity configured otherwise fails every commit with "Author identity unknown").
func gitTestEnv() []string {
	return append(testsupport.HermeticGitEnv(CleanGitEnv(os.Environ())),
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@e",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@e")
}

// gitIn runs git in dir in gitTestEnv, returning stdout.
func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = gitTestEnv()
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// commitFile writes one file into repo and commits it, returning the new HEAD.
func commitFile(t *testing.T, repo, rel, body string) string {
	t.Helper()
	p := filepath.Join(repo, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, repo, "add", "-A")
	gitIn(t, repo, "commit", "-qm", "c "+rel)
	return gitIn(t, repo, "rev-parse", "HEAD")
}

// refreshFixture is a remote repo with one commit on main, a store, a lockfile path, and a
// controllable clock.
type refreshFixture struct {
	repo  string
	store *Store
	lock  string
	now   time.Time
}

func newRefreshFixture(t *testing.T) *refreshFixture {
	t.Helper()
	repo := gitRepo(t, map[string]string{"pack.json": `{"name":"p"}`})
	return &refreshFixture{
		repo:  repo,
		store: &Store{Dir: t.TempDir(), Getenv: noStagedTree},
		lock:  filepath.Join(t.TempDir(), "packs.lock.json"),
		now:   time.Unix(1_800_000_000, 0),
	}
}

func (f *refreshFixture) source(ref string) string {
	return "git+file://" + f.repo + "?ref=" + ref
}

// refresh runs one Refresh of the named packs (name -> ref) at the fixture's clock.
func (f *refreshFixture) refresh(t *testing.T, force bool, packs ...RefreshPack) []Outcome {
	t.Helper()
	outs, err := f.store.Refresh(packs, RefreshOptions{
		Force: force, LockPath: f.lock, Now: func() time.Time { return f.now },
	})
	if err != nil {
		t.Fatalf("Refresh: lockfile error: %v", err)
	}
	return outs
}

func (f *refreshFixture) head(t *testing.T) string { return gitIn(t, f.repo, "rev-parse", "HEAD") }

// breakRemote makes the remote unreachable, so any fetch attempt FAILS — which is how the
// tests below prove a refresh did not try: it would have reported the failure.
func (f *refreshFixture) breakRemote(t *testing.T) {
	t.Helper()
	if err := os.Rename(f.repo, f.repo+".gone"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Rename(f.repo+".gone", f.repo) })
}

// (a) NEVER FETCHED: fetched and checked out, recorded in the lockfile, and disclosed.
func TestRefreshFetchesANeverFetchedPack(t *testing.T) {
	f := newRefreshFixture(t)
	want := f.head(t)
	outs := f.refresh(t, false, RefreshPack{Name: "p", Source: f.source("main")})
	o := outs[0]
	if o.Err != nil || o.FetchErr != nil {
		t.Fatalf("outcome: %+v", o)
	}
	if !o.First || !o.Fetched || o.Commit != want {
		t.Errorf("outcome = %+v, want a first fetch resolving to %s", o, want)
	}
	if got, wantLine := o.Disclosure(), "Fetched pack p: main → "+want[:8]; got != wantLine {
		t.Errorf("Disclosure() = %q, want %q", got, wantLine)
	}
	if _, err := os.Stat(filepath.Join(f.store.Dir, "trees", want, treeCompleteMarker)); err != nil {
		t.Errorf("the commit was not checked out: %v", err)
	}
	// Resolve — the launch's offline half — now answers from what the refresh left.
	a, _ := Parse(f.source("main"))
	if res, err := f.store.Resolve(a, "p"); err != nil || res.Commit != want {
		t.Errorf("Resolve after refresh: %+v, %v", res, err)
	}
	l, err := LoadLock(f.lock)
	if err != nil {
		t.Fatal(err)
	}
	if e, ok := l.Get("p"); !ok || e != (LockEntry{Name: "p", Source: f.source("main"), Commit: want, Ref: "main"}) {
		t.Errorf("lock entry = %+v (present %v)", e, ok)
	}
}

// (a) again, for a mirror that EXISTS but lacks the ref: a newly-configured tag is fetched even
// though the mirror's other ref was fetched a moment ago. A ref the mirror lacks is git's
// answer, not a failure, so nothing is reported beyond the fetch.
func TestRefreshFetchesARefTheMirrorLacks(t *testing.T) {
	f := newRefreshFixture(t)
	f.refresh(t, false, RefreshPack{Name: "p", Source: f.source("main")})
	c2 := commitFile(t, f.repo, "two", "2")
	gitIn(t, f.repo, "tag", "v2")
	outs := f.refresh(t, false, RefreshPack{Name: "q", Source: f.source("v2")})
	if o := outs[0]; o.Err != nil || o.FetchErr != nil || o.Warning() != "" || !o.Fetched || !o.First || o.Commit != c2 {
		t.Errorf("outcome = %+v, want v2 fetched at %s", o, c2)
	}
}

// ONLY GIT'S OWN "NO SUCH COMMIT" IS ABSENT, and classifyRef returns it with no error for
// every shape git answers it in (exit status 1, measured with git 2.55): a ref the mirror
// lacks, silently; a tag naming a tree, with "expected commit type" on stderr; a full SHA the
// partial mirror lacks, silently, since no lookup fetches it (this one the remote lacks too;
// TestALookupOfACommitTheMirrorLacksFetchesNothing asks about one it holds). What does resolve
// is classified by kind, a tag before a branch.
func TestClassifyRefAbsentIsGitsOwnAnswer(t *testing.T) {
	f := newRefreshFixture(t)
	c1 := f.head(t)
	gitIn(t, f.repo, "tag", "v1")
	gitIn(t, f.repo, "tag", "treetag", gitIn(t, f.repo, "rev-parse", "HEAD^{tree}"))
	gitIn(t, f.repo, "tag", "both")
	gitIn(t, f.repo, "branch", "both")
	f.refresh(t, false, RefreshPack{Name: "p", Source: f.source("main")})
	mirror := f.store.mirrorPath(mustParse(t, f.source("main")).Repo)
	for _, tc := range []struct {
		ref         string
		kind        refKind
		name, local string
	}{
		{"main", refBranch, "refs/heads/main", c1},
		{"refs/heads/main", refBranch, "refs/heads/main", c1},
		{"v1", refTag, "refs/tags/v1", c1},
		{"refs/tags/v1", refTag, "refs/tags/v1", c1},
		{"both", refTag, "refs/tags/both", c1},
		{c1, refCommit, "", c1},
		{"HEAD", refOther, "", c1},
		{"nope", refUnresolved, "", ""},
		{"refs/heads/nope", refUnresolved, "", ""},
		{"refs/tags/nope", refUnresolved, "", ""},
		{"treetag", refUnresolved, "", ""},
		{"0123456789abcdef0123456789abcdef01234567", refUnresolved, "", ""},
	} {
		kind, name, local, err := f.store.classifyRef(mirror, tc.ref)
		if err != nil || kind != tc.kind || name != tc.name || local != tc.local {
			t.Errorf("classifyRef(%q) = %v, %q, %q, %v; want %v, %q, %q, nil",
				tc.ref, kind, name, local, err, tc.kind, tc.name, tc.local)
		}
	}
}

// (b) A FULL COMMIT SHA THAT RESOLVES IS NEVER FETCHED, however stale: the remote is broken,
// so a fetch attempt would have come back as FetchErr.
func TestRefreshNeverFetchesAPinnedCommit(t *testing.T) {
	f := newRefreshFixture(t)
	sha := f.head(t)
	f.refresh(t, false, RefreshPack{Name: "p", Source: f.source(sha)})
	f.breakRemote(t)
	f.now = f.now.Add(30 * 24 * time.Hour)
	o := f.refresh(t, false, RefreshPack{Name: "p", Source: f.source(sha)})[0]
	if o.Err != nil || o.FetchErr != nil || o.Fetched || o.Commit != sha {
		t.Errorf("a pinned commit was fetched (or failed to resolve): %+v", o)
	}
	if o.Disclosure() != "" || o.Warning() != "" {
		t.Errorf("nothing moved, so nothing is said: %q %q", o.Disclosure(), o.Warning())
	}
}

// (c) A TAG THAT RESOLVES IS NEVER FETCHED: re-pointing it upstream moves nothing at launch,
// and `yolo pack update` (Force) is what moves it — disclosed as an update.
func TestRefreshNeverFetchesATagButForceDoes(t *testing.T) {
	f := newRefreshFixture(t)
	c1 := f.head(t)
	gitIn(t, f.repo, "tag", "v1")
	f.refresh(t, false, RefreshPack{Name: "p", Source: f.source("v1")})

	c2 := commitFile(t, f.repo, "two", "2")
	gitIn(t, f.repo, "tag", "-f", "v1")
	f.now = f.now.Add(48 * time.Hour)
	o := f.refresh(t, false, RefreshPack{Name: "p", Source: f.source("v1")})[0]
	if o.Fetched || o.Commit != c1 {
		t.Fatalf("a launch moved a tag pin: %+v (want %s, unfetched)", o, c1)
	}
	o = f.refresh(t, true, RefreshPack{Name: "p", Source: f.source("v1")})[0]
	if !o.Fetched || o.Commit != c2 {
		t.Fatalf("Force did not move to the re-pointed tag: %+v (want %s)", o, c2)
	}
	if got, want := o.Disclosure(), fmt.Sprintf("Updated pack p: v1 %s → %s", c1[:8], c2[:8]); got != want {
		t.Errorf("Disclosure() = %q, want %q", got, want)
	}
}

// (d) A BRANCH IS FETCHED WHEN THE REMOTE MOVED, whatever the stamp says (probe, LPC-D2), and the
// stamp is written only by a successful fetch.
func TestRefreshFetchesAMovedBranch(t *testing.T) {
	f := newRefreshFixture(t)
	c1 := f.head(t)
	pack := RefreshPack{Name: "p", Source: f.source("main")}
	f.refresh(t, false, pack)
	c2 := commitFile(t, f.repo, "two", "2")

	f.now = f.now.Add(time.Minute) // inside the old hourly interval
	o := f.refresh(t, false, pack)[0]
	if !o.Fetched || o.Commit != c2 {
		t.Fatalf("moved branch: %+v, want a fetch reaching %s", o, c2)
	}
	if got, want := o.Disclosure(), fmt.Sprintf("Updated pack p: main %s → %s", c1[:8], c2[:8]); got != want {
		t.Errorf("Disclosure() = %q, want %q", got, want)
	}

	a, _ := Parse(pack.Source)
	stamp := f.store.stampPath(a)
	before, err := os.ReadFile(stamp)
	if err != nil {
		t.Fatalf("no stamp after a successful fetch: %v", err)
	}
	// A FAILED fetch writes no stamp, so the next launch tries again.
	f.breakRemote(t)
	f.now = f.now.Add(2 * BranchRefreshInterval)
	if o := f.refresh(t, false, pack)[0]; o.FetchErr == nil {
		t.Fatalf("a fetch against a broken remote did not fail: %+v", o)
	}
	if after, _ := os.ReadFile(stamp); string(after) != string(before) {
		t.Errorf("a failed fetch rewrote the stamp: %q -> %q", before, after)
	}
}

// (e) A FAILED FETCH WITH A CACHED COPY IS A WARNING, not a failure: the cached commit is used,
// and the one line names the pack and the error.
func TestRefreshFetchFailureUsesTheCachedCommit(t *testing.T) {
	f := newRefreshFixture(t)
	c1 := f.head(t)
	gitIn(t, f.repo, "tag", "v1") // in the mirror, but no pack of the refresh below names it
	pack := RefreshPack{Name: "p", Source: f.source("main")}
	f.refresh(t, false, pack)
	f.breakRemote(t)
	f.now = f.now.Add(2 * BranchRefreshInterval)
	o := f.refresh(t, false, pack)[0]
	if o.Err != nil || o.FetchErr == nil || o.Commit != c1 {
		t.Fatalf("outcome = %+v, want the cached %s with the fetch error kept", o, c1)
	}
	w := o.Warning()
	if !strings.Contains(w, "pack p") || !strings.Contains(w, "copy it already has ("+c1[:8]) {
		t.Errorf("Warning() = %q, want a warning naming the pack, the error and the cached commit", w)
	}
	a, _ := Parse(pack.Source)
	if res, err := f.store.Resolve(a, "p"); err != nil || res.Commit != c1 {
		t.Errorf("resolution after a failed refresh: %+v, %v", res, err)
	}
	// A ref of the same mirror that this refresh did not decide is read from the mirror, and
	// the fetch failure recorded for the repository does not outrank it while it resolves
	// there. Fails if resolveCommit consults the failure before the mirror (mutation d2).
	other, _ := Parse(f.source("v1"))
	if res, err := f.store.Resolve(other, "q"); err != nil || res.Commit != c1 {
		t.Errorf("resolution of an undecided ref after a failed fetch: %+v, %v", res, err)
	}
}

// (e) WITH NO USABLE COPY the pack is unusable, and resolution's error — the one a launch
// dies on, by name — carries the FETCH error rather than advice to go fetch.
func TestRefreshFetchFailureWithNoCopyNamesTheError(t *testing.T) {
	store := &Store{Dir: t.TempDir(), Getenv: noStagedTree}
	src := "git+file://" + filepath.Join(t.TempDir(), "no-such-repo") + "?ref=main"
	outs, err := store.Refresh([]RefreshPack{{Name: "p", Source: src}}, RefreshOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if o := outs[0]; o.Err == nil || o.Commit != "" || o.Warning() != "" || o.Disclosure() != "" {
		t.Fatalf("outcome = %+v, want unusable with no warning or disclosure", o)
	}
	a, _ := Parse(src)
	_, rerr := store.Resolve(a, "p")
	if rerr == nil || !strings.Contains(rerr.Error(), "could not download") ||
		!strings.Contains(rerr.Error(), "Git said:") {
		t.Errorf("Resolve error = %v, want it to name the failed fetch", rerr)
	}
}

// (f) A parent cancellation at the actual fetch invocation is a failure like a deadline: the
// cached copy remains usable, and no successful-fetch stamp is rewritten. Timeout stays at 3s
// as a safety budget for local git; this test does not claim that the deadline fired.
func TestRefreshFetchCancellationIsAFailure(t *testing.T) {
	f := newRefreshFixture(t)
	c1 := f.head(t)
	pack := RefreshPack{Name: "p", Source: f.source("main")}
	f.refresh(t, false, pack)
	commitFile(t, f.repo, "two", "2")
	a := mustParse(t, pack.Source)
	stamp := f.store.stampPath(a)
	before, err := os.ReadFile(stamp)
	if err != nil {
		t.Fatalf("no stamp after initial successful fetch: %v", err)
	}
	f.store.Timeout = 3 * time.Second
	f.now = f.now.Add(2 * BranchRefreshInterval)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f.store.Ctx = ctx
	ready := filepath.Join(t.TempDir(), "fetch.ready")
	f.store.Env = append(gitTestEnv(), "YOLO_TEST_READY="+ready)
	var fetchPID fixtureProcess
	t.Cleanup(func() { killFixtureProcess(t, fetchPID) })
	f.store.Git = writeScript(t, pidReadinessShell()+`for a in "$@"; do [ "$a" = fetch ] && { publish_pid_ready "$$"; exec sleep 30; }; done
exec git "$@"
`)
	done := refreshAsync(f, pack)
	if err := awaitReadyMarker(ready, 2500*time.Millisecond); err != nil {
		cancel()
		waitRefreshResult(t, done, 8*time.Second)
		t.Fatal(err)
	}
	fetchPID = fixturePID(t, ready)
	cancelAt := time.Now()
	cancel()
	result := waitRefreshResult(t, done, 2*time.Second)
	if took := time.Since(cancelAt); took >= 2*time.Second {
		t.Errorf("Refresh took %s after parent cancellation; the 3s budget safety timeout may have fired instead", took)
	}
	if result.err != nil || len(result.outcomes) != 1 {
		t.Fatalf("Refresh result = %+v, %v", result.outcomes, result.err)
	}
	o := result.outcomes[0]
	if o.FetchErr == nil || !strings.Contains(o.FetchErr.Error(), "git fetch did not finish within") || o.Err != nil || o.Fetched || o.Commit != c1 {
		t.Errorf("outcome = %+v, want cancelled fetch error and cached commit %s usable", o, c1[:8])
	}
	if fixtureStillRunning(fetchPID) {
		t.Errorf("fetch process %d remained live after parent cancellation", fetchPID.pid)
	}
	if !mirrorHolds(t, f.store.mirrorPath(a.Repo), c1) {
		t.Errorf("cancelled fetch lost cached commit %s", c1)
	}
	if after, err := os.ReadFile(stamp); err != nil || string(after) != string(before) {
		t.Errorf("failed fetch changed successful-fetch stamp: %q -> %q (err %v)", before, after, err)
	}
}

// (g) NOTHING MOVED, NOTHING SAID: a fetch that brought nothing new discloses nothing.
func TestRefreshSaysNothingWhenNothingMoved(t *testing.T) {
	f := newRefreshFixture(t)
	pack := RefreshPack{Name: "p", Source: f.source("main")}
	f.refresh(t, false, pack)
	f.now = f.now.Add(2 * BranchRefreshInterval)
	o := f.refresh(t, true, pack)[0] // forced: a fetch that has nothing new to bring
	if !o.Fetched {
		t.Fatalf("fixture: expected a forced fetch: %+v", o)
	}
	if o.Disclosure() != "" || o.Warning() != "" {
		t.Errorf("a fetch that moved nothing said %q / %q", o.Disclosure(), o.Warning())
	}
}

// (h) THE LOCKFILE: entries the refresh did not process are untouched and nothing is pruned,
// and a refresh that changed nothing does not rewrite the file.
func TestRefreshRecordsWithoutPruning(t *testing.T) {
	f := newRefreshFixture(t)
	seed := &Lock{Packs: map[string]LockEntry{
		"departed": {Name: "departed", Source: "git+https://example.invalid/x?ref=main", Commit: strings.Repeat("a", 40), Ref: "main"},
		"local":    {Name: "local", Source: "file:///somewhere"},
	}}
	if err := seed.Save(f.lock); err != nil {
		t.Fatal(err)
	}
	pack := RefreshPack{Name: "p", Source: f.source("main")}
	f.refresh(t, false, pack)
	l, err := LoadLock(f.lock)
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range seed.Packs {
		if got, ok := l.Get(name); !ok || got != want {
			t.Errorf("entry %s = %+v (present %v), want it untouched: %+v", name, got, ok, want)
		}
	}
	if _, ok := l.Get("p"); !ok {
		t.Error("the refreshed pack was not recorded")
	}

	old := time.Unix(1_000_000_000, 0)
	if err := os.Chtimes(f.lock, old, old); err != nil {
		t.Fatal(err)
	}
	f.refresh(t, false, pack) // inside the interval: nothing to record
	if fi, err := os.Stat(f.lock); err != nil || !fi.ModTime().Equal(old) {
		t.Errorf("a refresh that changed nothing rewrote the lockfile (mtime %v)", fi.ModTime())
	}
}

// A FROZEN TAG STAYS FROZEN WHEN ITS MIRROR IS FETCHED FOR ANOTHER PACK. Two packs on one repo:
// the branch pack's stale stamp forces a fetch, which force-updates tags — so without the
// restore, the tag pack would move, and Resolve (reading the mirror's refs) would stage it.
func TestRefreshKeepsATagFrozenWhenAPackBesideItIsFetched(t *testing.T) {
	f := newRefreshFixture(t)
	c1 := f.head(t)
	gitIn(t, f.repo, "tag", "v1")
	tagged := RefreshPack{Name: "tagged", Source: f.source("v1")}
	branch := RefreshPack{Name: "branch", Source: f.source("main")}
	f.refresh(t, false, tagged, branch)

	c2 := commitFile(t, f.repo, "two", "2")
	gitIn(t, f.repo, "tag", "-f", "v1")
	f.now = f.now.Add(2 * BranchRefreshInterval)
	outs := f.refresh(t, false, tagged, branch)
	if outs[1].Commit != c2 {
		t.Fatalf("the branch pack did not move: %+v", outs[1])
	}
	if outs[0].Commit != c1 {
		t.Errorf("the tag pack moved with its neighbour's fetch: %+v (want %s)", outs[0], c1)
	}
	a, _ := Parse(tagged.Source)
	if res, err := f.store.Resolve(a, "tagged"); err != nil || res.Commit != c1 {
		t.Errorf("Resolve of the frozen tag after the fetch = %+v, %v; want %s", res, err, c1)
	}
}

// Packs sharing a mirror are disclosed individually on a first fetch: the second pack's ref
// resolving after the first pack's clone must not hide that this launch fetched it too.
func TestRefreshDisclosesEveryPackOfAFreshMirror(t *testing.T) {
	f := newRefreshFixture(t)
	outs := f.refresh(t, false,
		RefreshPack{Name: "one", Source: f.source("main")},
		RefreshPack{Name: "two", Source: f.source("main")})
	for _, o := range outs {
		if !strings.HasPrefix(o.Disclosure(), "Fetched pack "+o.Name+":") {
			t.Errorf("%s: Disclosure() = %q", o.Name, o.Disclosure())
		}
	}
}

// (i) CONCURRENCY. Eight refreshes of one never-fetched mirror at once, each recording a
// different pack name: exactly one clone reaches the network, with no fetch after it (every waiter
// re-checks the stamp the first one wrote), and the lockfile keeps all eight entries.
//
// flock is per open file description, so goroutines opening the lock file separately contend
// exactly as separate processes do.
func TestRefreshConcurrentLaunchesFetchOnceAndLoseNothing(t *testing.T) {
	f := newRefreshFixture(t)
	calls := filepath.Join(t.TempDir(), "calls")
	wrapper := filepath.Join(t.TempDir(), "git-counting")
	script := "#!/bin/sh\nfor a in \"$@\"; do case \"$a\" in clone|fetch) echo \"$a\" >> '" +
		calls + "';; esac; done\nexec git \"$@\"\n"
	if err := os.WriteFile(wrapper, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	const n = 8
	var wg sync.WaitGroup
	errs := make(chan string, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			store := &Store{Dir: f.store.Dir, Git: wrapper, Getenv: noStagedTree}
			outs, err := store.Refresh([]RefreshPack{{Name: fmt.Sprintf("p%d", i), Source: f.source("main")}},
				RefreshOptions{LockPath: f.lock, Now: func() time.Time { return f.now }})
			if err != nil {
				errs <- err.Error()
				return
			}
			if outs[0].Err != nil || outs[0].Commit == "" {
				errs <- fmt.Sprintf("p%d: %+v", i, outs[0])
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Error(e)
	}
	data, _ := os.ReadFile(calls)
	if got := strings.Fields(string(data)); len(got) != 1 || got[0] != "clone" {
		t.Errorf("network calls = %v, want exactly [clone]: a fresh clone needs no fetch", got)
	}
	l, err := LoadLock(f.lock)
	if err != nil {
		t.Fatal(err)
	}
	if len(l.Packs) != n {
		t.Errorf("lockfile has %d entries, want %d: %+v", len(l.Packs), n, l.Packs)
	}
}

// A local address handed to Refresh touches nothing: no mirror, no lock, no network.
func TestRefreshIgnoresALocalPack(t *testing.T) {
	store := &Store{Dir: t.TempDir(), Git: "/nonexistent/git", Getenv: noStagedTree}
	outs, err := store.Refresh([]RefreshPack{{Name: "l", Source: "file://" + t.TempDir()}}, RefreshOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if outs[0].Err == nil || outs[0].Commit != "" {
		t.Errorf("outcome = %+v", outs[0])
	}
	if entries, _ := os.ReadDir(store.Dir); len(entries) != 0 {
		t.Errorf("a local pack wrote into the store: %v", entries)
	}
}

// (i), the lockfile half on its own: concurrent load-modify-save cycles lose no entry. Each
// writer holds its loaded copy for a moment before saving, which is the window a lost update
// needs — so without WithLock's flock this test drops entries.
func TestWithLockSerialisesLockfileWriters(t *testing.T) {
	storeDir := t.TempDir()
	lockPath := filepath.Join(t.TempDir(), "packs.lock.json")
	const n = 12
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			err := WithLock(storeDir, lockPath, nil, func(l *Lock) (bool, error) {
				time.Sleep(5 * time.Millisecond)
				l.Set(LockEntry{Name: fmt.Sprintf("p%d", i), Source: "s"})
				return true, nil
			})
			if err != nil {
				t.Error(err)
			}
		}(i)
	}
	wg.Wait()
	l, err := LoadLock(lockPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(l.Packs) != n {
		t.Errorf("lockfile has %d entries after %d concurrent writers, want all of them", len(l.Packs), n)
	}
}

func TestRefreshPreservesLegacyMandatoryRefSemantics(t *testing.T) {
	store := &Store{Dir: t.TempDir(), Getenv: noStagedTree}
	outcomes, err := store.Refresh([]RefreshPack{{Name: "legacy", Source: "git+https://example.invalid/acme/tools"}}, RefreshOptions{
		LockPath: filepath.Join(t.TempDir(), "packs.lock.json"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(outcomes) != 1 || outcomes[0].Err == nil || !strings.Contains(outcomes[0].Err.Error(), "has no ?ref=") {
		t.Fatalf("legacy unpinned source outcome = %+v; want unchanged mandatory-ref refusal", outcomes)
	}
}

func TestRefreshRefusesOmittedRefWithoutLockfile(t *testing.T) {
	store := &Store{Dir: t.TempDir(), Getenv: noStagedTree}
	outcomes, err := store.Refresh([]RefreshPack{{Name: "tools", Source: "git+https://example.invalid/acme/tools", AllowDefaultRef: true}}, RefreshOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(outcomes) != 1 || outcomes[0].Err == nil || !strings.Contains(outcomes[0].Err.Error(), "no lockfile to pin") ||
		!strings.Contains(outcomes[0].Err.Error(), "That is a yolo bug: report it at https://github.com/mschulkind-oss/yolo-jail/issues") {
		t.Fatalf("lockless omitted ref outcome = %+v", outcomes)
	}
}

func TestRefreshPinsOmittedRemoteDefaultUntilForcedUpdate(t *testing.T) {
	remote := filepath.Join(t.TempDir(), "packs.git")
	work := filepath.Join(t.TempDir(), "work")
	gitIn(t, t.TempDir(), "init", "--bare", "--initial-branch=trunk", remote)
	gitIn(t, t.TempDir(), "init", "--initial-branch=trunk", work)
	first := commitFile(t, work, "pack.json", `{"name":"tools"}`)
	gitIn(t, t.TempDir(), "--git-dir="+remote, "fetch", work, "refs/heads/trunk:refs/heads/trunk")
	gitIn(t, t.TempDir(), "--git-dir="+remote, "symbolic-ref", "HEAD", "refs/heads/trunk")

	store := &Store{Dir: t.TempDir(), Getenv: noStagedTree}
	lockPath := filepath.Join(t.TempDir(), "packs.lock.json")
	source := "git+file://" + filepath.ToSlash(remote)
	refresh := func(force bool) Outcome {
		t.Helper()
		outcomes, err := store.Refresh([]RefreshPack{{Name: "acme/tools", Source: source, AllowDefaultRef: true}}, RefreshOptions{
			Force: force, LockPath: lockPath, Now: func() time.Time { return time.Unix(1_800_000_000, 0) },
		})
		if err != nil {
			t.Fatalf("Refresh: %v", err)
		}
		return outcomes[0]
	}

	initial := refresh(false)
	if initial.Err != nil || initial.Commit != first || initial.Ref != "trunk" || !initial.Fetched {
		t.Fatalf("initial default resolution = %+v; want trunk at %s", initial, first)
	}
	locked, err := LoadLock(lockPath)
	if err != nil {
		t.Fatal(err)
	}
	entry, ok := locked.Get("acme/tools")
	if !ok || entry.Source != source || entry.Ref != "trunk" || entry.Commit != first {
		t.Fatalf("lock entry = %+v, want source as authored + resolved trunk and commit", entry)
	}

	// Make the remote advertise a different branch and commit. A normal resolution uses
	// the lock's commit and neither re-reads HEAD nor fetches the moved default.
	second := commitFile(t, work, "new.txt", "next branch\n")
	gitIn(t, t.TempDir(), "--git-dir="+remote, "fetch", work, "refs/heads/trunk:refs/heads/next")
	gitIn(t, t.TempDir(), "--git-dir="+remote, "symbolic-ref", "HEAD", "refs/heads/next")
	offline := remote + ".offline"
	if err := os.Rename(remote, offline); err != nil {
		t.Fatal(err)
	}
	restored := false
	t.Cleanup(func() {
		if !restored {
			_ = os.Rename(offline, remote)
		}
	})
	cached := refresh(false)
	if err := os.Rename(offline, remote); err != nil {
		t.Fatal(err)
	}
	restored = true
	if cached.Err != nil || cached.Commit != first || cached.Ref != "trunk" || cached.Fetched {
		t.Fatalf("cached default resolution = %+v; want the locked trunk commit without fetching (remote next=%s)", cached, second)
	}

	updated := refresh(true)
	if updated.Err != nil || updated.Commit != second || updated.Ref != "next" || !updated.Fetched {
		t.Fatalf("forced update = %+v; want new advertised branch next at %s", updated, second)
	}
	locked, err = LoadLock(lockPath)
	if err != nil {
		t.Fatal(err)
	}
	entry, ok = locked.Get("acme/tools")
	if !ok || entry.Ref != "next" || entry.Commit != second || entry.Source != source {
		t.Fatalf("updated lock entry = %+v", entry)
	}
	addr, err := ParsePackAddress(source)
	if err != nil {
		t.Fatal(err)
	}
	addr.Ref = entry.Commit
	resolved, err := store.ResolveExisting(addr, "acme/tools")
	if err != nil || resolved.Commit != second {
		t.Fatalf("resolve through locked default commit = %+v, %v", resolved, err)
	}
}

func TestRefreshOmittedDefaultUsesBranchWhenTagHasSameName(t *testing.T) {
	remote := filepath.Join(t.TempDir(), "packs.git")
	work := filepath.Join(t.TempDir(), "work")
	gitIn(t, t.TempDir(), "init", "--bare", "--initial-branch=trunk", remote)
	gitIn(t, t.TempDir(), "init", "--initial-branch=trunk", work)
	tagCommit := commitFile(t, work, "pack.json", `{"name":"tag"}`)
	gitIn(t, work, "tag", "trunk", tagCommit)
	branchCommit := commitFile(t, work, "pack.json", `{"name":"branch"}`)
	gitIn(t, t.TempDir(), "--git-dir="+remote, "fetch", work,
		"refs/heads/trunk:refs/heads/trunk", "refs/tags/trunk:refs/tags/trunk")
	gitIn(t, t.TempDir(), "--git-dir="+remote, "symbolic-ref", "HEAD", "refs/heads/trunk")

	store := &Store{Dir: t.TempDir(), Getenv: noStagedTree}
	lockPath := filepath.Join(t.TempDir(), "packs.lock.json")
	source := "git+file://" + filepath.ToSlash(remote)
	outcomes, err := store.Refresh([]RefreshPack{
		{Name: "default", Source: source, AllowDefaultRef: true},
		{Name: "explicit-tag", Source: source + "?ref=trunk"},
	}, RefreshOptions{LockPath: lockPath, Now: func() time.Time { return time.Unix(1_800_000_000, 0) }})
	if err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if len(outcomes) != 2 || outcomes[0].Err != nil || outcomes[0].Ref != "trunk" || outcomes[0].Commit != branchCommit {
		t.Fatalf("omitted-ref default branch outcome = %+v; want branch trunk at %s", outcomes, branchCommit)
	}
	if outcomes[1].Err != nil || outcomes[1].Ref != "trunk" || outcomes[1].Commit != tagCommit {
		t.Fatalf("explicit bare ref outcome = %+v; want legacy tag trunk at %s", outcomes[1], tagCommit)
	}
	lock, err := LoadLock(lockPath)
	if err != nil {
		t.Fatal(err)
	}
	defaultEntry, ok := lock.Get("default")
	if !ok || defaultEntry.Ref != "trunk" || defaultEntry.Commit != branchCommit {
		t.Fatalf("default lock entry = %+v, want branch trunk at %s", defaultEntry, branchCommit)
	}
	explicitEntry, ok := lock.Get("explicit-tag")
	if !ok || explicitEntry.Ref != "trunk" || explicitEntry.Commit != tagCommit {
		t.Fatalf("explicit-tag lock entry = %+v, want legacy tag trunk at %s", explicitEntry, tagCommit)
	}
	addr, err := ParsePackAddress(source)
	if err != nil {
		t.Fatal(err)
	}
	addr.Ref = defaultEntry.Commit
	resolved, err := store.ResolveExisting(addr, "default")
	if err != nil || resolved.Commit != branchCommit {
		t.Fatalf("ResolveExisting default branch = %+v, %v; want %s", resolved, err, branchCommit)
	}
	contents, err := os.ReadFile(filepath.Join(resolved.Root, "pack.json"))
	if err != nil || string(contents) != `{"name":"branch"}` {
		t.Fatalf("ResolveExisting branch contents = %q, %v; want branch commit contents", contents, err)
	}
	mirror := store.mirrorPath(addr.Repo)
	if got := gitIn(t, mirror, "rev-parse", "refs/tags/trunk"); got != tagCommit {
		t.Fatalf("tag trunk moved in mirror: %s, want unchanged %s", got, tagCommit)
	}
	if got := gitIn(t, t.TempDir(), "--git-dir="+remote, "rev-parse", "refs/tags/trunk"); got != tagCommit {
		t.Fatalf("remote tag trunk changed: %s, want %s", got, tagCommit)
	}
}

func TestRefreshRefusesMissingRemoteDefaultWithoutInventingMain(t *testing.T) {
	remote := filepath.Join(t.TempDir(), "empty-default.git")
	work := filepath.Join(t.TempDir(), "work")
	gitIn(t, t.TempDir(), "init", "--bare", "--initial-branch=trunk", remote)
	gitIn(t, t.TempDir(), "init", "--initial-branch=trunk", work)
	commit := commitFile(t, work, "pack.json", `{"name":"tools"}`)
	gitIn(t, t.TempDir(), "--git-dir="+remote, "fetch", work, "refs/heads/trunk:refs/heads/trunk")
	gitIn(t, t.TempDir(), "--git-dir="+remote, "symbolic-ref", "HEAD", "refs/heads/missing")

	lockPath := filepath.Join(t.TempDir(), "packs.lock.json")
	store := &Store{Dir: t.TempDir(), Getenv: noStagedTree}
	source := "git+file://" + filepath.ToSlash(remote)
	outcomes, err := store.Refresh([]RefreshPack{{Name: "tools", Source: source, AllowDefaultRef: true}}, RefreshOptions{LockPath: lockPath})
	if err != nil {
		t.Fatal(err)
	}
	if len(outcomes) != 1 || outcomes[0].Err == nil || !strings.Contains(outcomes[0].Err.Error(), "does not name a default branch") {
		t.Fatalf("missing HEAD outcome = %+v", outcomes)
	}
	if strings.Contains(outcomes[0].Err.Error(), "main") {
		t.Errorf("missing HEAD silently fell back to a conventional branch: %v", outcomes[0].Err)
	}
	lock, err := LoadLock(lockPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := lock.Get("tools"); ok {
		t.Errorf("missing remote HEAD wrote a lock entry for fixture commit %s", commit)
	}
}

func assertBalancedSpans(t *testing.T, events []perf.Event, names []string, wantPresent bool) {
	t.Helper()
	starts := map[string]int{}
	ends := map[string]int{}
	for _, e := range events {
		switch e.Kind {
		case perf.KindStart:
			starts[e.Name]++
		case perf.KindEnd:
			ends[e.Name]++
		}
	}
	for _, name := range names {
		if wantPresent {
			if starts[name] == 0 || starts[name] != ends[name] {
				t.Errorf("span %q: starts=%d ends=%d, want balanced > 0", name, starts[name], ends[name])
			}
		} else {
			if starts[name] != 0 || ends[name] != 0 {
				t.Errorf("span %q: starts=%d ends=%d, want 0", name, starts[name], ends[name])
			}
		}
	}
}

func TestRefreshEmitsSubSpans(t *testing.T) {
	f := newRefreshFixture(t)
	gitIn(t, f.repo, "tag", "v1.0.0")
	pack := RefreshPack{Name: "p", Source: f.source("v1.0.0")}

	// Nil Perf is safe.
	if _, err := f.store.Refresh([]RefreshPack{pack}, RefreshOptions{}); err != nil {
		t.Fatalf("Refresh(nil Perf): %v", err)
	}

	// Fresh refresh with LockPath emits all 5 sub-spans.
	f2 := newRefreshFixture(t)
	gitIn(t, f2.repo, "tag", "v1.0.0")
	var events []perf.Event
	perfLog := perf.New(nil, func(e perf.Event) { events = append(events, e) })
	outs, err := f2.store.Refresh([]RefreshPack{{Name: "p", Source: f2.source("v1.0.0")}}, RefreshOptions{
		LockPath: f2.lock,
		Now:      func() time.Time { return f2.now },
		Perf:     perfLog,
	})
	if err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if len(outs) != 1 || outs[0].Err != nil {
		t.Fatalf("outcomes = %+v", outs)
	}
	assertBalancedSpans(t, events, []string{
		"refresh.load_lock",
		"refresh.mirror_lock",
		"refresh.fetch_step",
		"refresh.materialize",
		"refresh.lockfile_write",
	}, true)

	// No-op refresh of a held pinned tag with complete tree emits only refresh.load_lock.
	events = nil
	outs, err = f2.store.Refresh([]RefreshPack{{Name: "p", Source: f2.source("v1.0.0")}}, RefreshOptions{
		LockPath: f2.lock,
		Now:      func() time.Time { return f2.now },
		Perf:     perfLog,
	})
	if err != nil {
		t.Fatalf("second Refresh: %v", err)
	}
	if len(outs) != 1 || outs[0].Err != nil {
		t.Fatalf("second outcomes = %+v", outs)
	}
	assertBalancedSpans(t, events, []string{"refresh.load_lock"}, true)
	assertBalancedSpans(t, events, []string{
		"refresh.mirror_lock",
		"refresh.fetch_step",
		"refresh.materialize",
		"refresh.lockfile_write",
	}, false)
}

func TestRefreshSkipsWithLockWhenLockfileUnchanged(t *testing.T) {
	f := newRefreshFixture(t)
	head := f.head(t)
	pack := RefreshPack{Name: "p", Source: f.source("main")}
	outs := f.refresh(t, false, pack)
	if outs[0].Commit != head {
		t.Fatalf("initial Commit = %s, want %s", outs[0].Commit, head)
	}

	// Hold the lockfile flock concurrently.
	lockfileFlock := filepath.Join(f.store.Dir, "locks", "lockfile-"+mirrorSlug(f.lock)+".lock")
	unlock, err := flockPath(lockfileFlock, "test lockfile", nil)
	if err != nil {
		t.Fatalf("flockPath: %v", err)
	}
	defer unlock()

	// Unchanged entry + EditLock == nil skips WithLock entirely, while populating Prev/Locked/First.
	var events []perf.Event
	perfLog := perf.New(nil, func(e perf.Event) { events = append(events, e) })
	outs, err = f.store.Refresh([]RefreshPack{pack}, RefreshOptions{
		LockPath: f.lock,
		Now:      func() time.Time { return f.now },
		Perf:     perfLog,
	})
	if err != nil {
		t.Fatalf("no-op Refresh: %v", err)
	}
	if outs[0].Err != nil || outs[0].Commit != head || outs[0].Prev != head || !outs[0].Locked || outs[0].First {
		t.Fatalf("no-op outcome = %+v, want Commit=%s Prev=%s Locked=true First=false", outs[0], head, head)
	}
	assertBalancedSpans(t, events, []string{"refresh.lockfile_write"}, false)

	// When EditLock != nil, WithLock IS acquired (waits for the held flock until released).
	waitingCh := make(chan struct{}, 1)
	doneCh := make(chan error, 1)
	events = nil
	edited := false
	go func() {
		_, rerr := f.store.Refresh([]RefreshPack{pack}, RefreshOptions{
			LockPath: f.lock,
			Now:      func() time.Time { return f.now },
			Perf:     perfLog,
			EditLock: func(l *Lock) { edited = true },
			Waiting: func(string) {
				select {
				case waitingCh <- struct{}{}:
				default:
				}
			},
		})
		doneCh <- rerr
	}()
	<-waitingCh
	unlock()
	if rerr := <-doneCh; rerr != nil {
		t.Fatalf("EditLock Refresh: %v", rerr)
	}
	if !edited {
		t.Error("EditLock was not called")
	}
	assertBalancedSpans(t, events, []string{"refresh.lockfile_write"}, true)

	// When an entry changes (new commit on branch), WithLock IS acquired.
	newHead := commitFile(t, f.repo, "new.txt", "v2")
	unlock2, err := flockPath(lockfileFlock, "test lockfile 2", nil)
	if err != nil {
		t.Fatalf("flockPath 2: %v", err)
	}
	waitingCh2 := make(chan struct{}, 1)
	doneCh2 := make(chan error, 1)
	events = nil
	go func() {
		_, rerr := f.store.Refresh([]RefreshPack{pack}, RefreshOptions{
			LockPath: f.lock,
			Now:      func() time.Time { return f.now },
			Perf:     perfLog,
			Waiting: func(string) {
				select {
				case waitingCh2 <- struct{}{}:
				default:
				}
			},
		})
		doneCh2 <- rerr
	}()
	<-waitingCh2
	unlock2()
	if rerr := <-doneCh2; rerr != nil {
		t.Fatalf("changed entry Refresh: %v", rerr)
	}
	assertBalancedSpans(t, events, []string{"refresh.lockfile_write"}, true)
	l, err := LoadLock(f.lock)
	if err != nil {
		t.Fatal(err)
	}
	if e, ok := l.Get("p"); !ok || e.Commit != newHead {
		t.Errorf("lockfile entry = %+v (ok=%v), want Commit=%s", e, ok, newHead)
	}
}

func TestRefreshMirrorSkipsLockForHeldPinnedRefsWithCompleteTree(t *testing.T) {
	f := newRefreshFixture(t)
	head := f.head(t)
	gitIn(t, f.repo, "tag", "v1.0.0")
	tagPack := RefreshPack{Name: "ptag", Source: f.source("v1.0.0")}
	shaPack := RefreshPack{Name: "psha", Source: f.source(head)}
	outs := f.refresh(t, false, tagPack, shaPack)
	for _, o := range outs {
		if o.Err != nil || o.Commit != head {
			t.Fatalf("initial refresh outcome = %+v, want Commit=%s", o, head)
		}
	}

	// Hold the mirror flock concurrently.
	repoURL := "file://" + f.repo
	mirrorFlock := filepath.Join(f.store.Dir, "locks", mirrorSlug(repoURL)+".lock")
	unlock, err := flockPath(mirrorFlock, "test mirror", nil)
	if err != nil {
		t.Fatalf("flockPath: %v", err)
	}
	defer unlock()

	// Both pinned tag and full SHA with complete trees resolve without acquiring lockMirror.
	var events []perf.Event
	perfLog := perf.New(nil, func(e perf.Event) { events = append(events, e) })
	outs, err = f.store.Refresh([]RefreshPack{tagPack, shaPack}, RefreshOptions{
		LockPath: f.lock,
		Now:      func() time.Time { return f.now },
		Perf:     perfLog,
	})
	if err != nil {
		t.Fatalf("pinned Refresh: %v", err)
	}
	for _, o := range outs {
		if o.Err != nil || o.Commit != head || o.Prev != head || !o.Locked || o.First {
			t.Errorf("pinned outcome = %+v, want Commit=%s Prev=%s Locked=true First=false", o, head, head)
		}
	}
	assertBalancedSpans(t, events, []string{"refresh.mirror_lock"}, false)

	// Force: true must still acquire lockMirror (fails immediately with ErrLockHeld under NoWait).
	noWaitStore := *f.store
	noWaitStore.NoWait = true
	outs, err = noWaitStore.Refresh([]RefreshPack{tagPack}, RefreshOptions{
		Force:    true,
		LockPath: f.lock,
		Now:      func() time.Time { return f.now },
	})
	if err != nil {
		t.Fatalf("Force Refresh: %v", err)
	}
	if outs[0].Err == nil || !strings.Contains(outs[0].Err.Error(), ErrLockHeld.Error()) {
		t.Errorf("Force Refresh under held mirror lock = %+v, want ErrLockHeld", outs[0])
	}

	// A branch pack on the same mirror must still acquire lockMirror.
	branchPack := RefreshPack{Name: "pbranch", Source: f.source("main")}
	outs, err = noWaitStore.Refresh([]RefreshPack{tagPack, branchPack}, RefreshOptions{
		LockPath: f.lock,
		Now:      func() time.Time { return f.now },
	})
	if err != nil {
		t.Fatalf("branch Refresh: %v", err)
	}
	if outs[0].Err == nil || !strings.Contains(outs[0].Err.Error(), ErrLockHeld.Error()) {
		t.Errorf("mixed branch+tag Refresh under held mirror lock = %+v, want ErrLockHeld", outs[0])
	}

	// Removing treeCompleteMarker must fall back to lockMirror.
	addr, _ := Parse(tagPack.Source)
	marker := filepath.Join(f.store.treeDir(addr, head), treeCompleteMarker)
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	outs, err = noWaitStore.Refresh([]RefreshPack{tagPack}, RefreshOptions{
		LockPath: f.lock,
		Now:      func() time.Time { return f.now },
	})
	if err != nil {
		t.Fatalf("incomplete-tree Refresh: %v", err)
	}
	if outs[0].Err == nil || !strings.Contains(outs[0].Err.Error(), ErrLockHeld.Error()) {
		t.Errorf("incomplete-tree Refresh under held mirror lock = %+v, want ErrLockHeld", outs[0])
	}
}

func TestRefreshCleansStaleMirrorGitLocks(t *testing.T) {
	f := newRefreshFixture(t)
	pack := RefreshPack{Name: "p", Source: f.source("main")}

	outs, err := f.store.Refresh([]RefreshPack{pack}, RefreshOptions{
		LockPath: f.lock,
		Now:      func() time.Time { return f.now },
	})
	if err != nil || outs[0].Err != nil {
		t.Fatalf("initial Refresh: err=%v out=%+v", err, outs)
	}

	addr, err := Parse(pack.Source)
	if err != nil {
		t.Fatal(err)
	}
	mirror := f.store.mirrorPath(addr.Repo)
	headLock := filepath.Join(mirror, "HEAD.lock")
	refLock := filepath.Join(mirror, "refs", "heads", "main.lock")
	if err := os.MkdirAll(filepath.Dir(refLock), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(headLock, []byte("stale"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(refLock, []byte("stale"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Symlink lock must not be removed or followed.
	outsideTarget := filepath.Join(t.TempDir(), "keep")
	if err := os.WriteFile(outsideTarget, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	symLock := filepath.Join(mirror, "packed-refs.lock")
	if err := os.Symlink(outsideTarget, symLock); err != nil {
		t.Fatal(err)
	}

	next := commitFile(t, f.repo, "v2.txt", "v2")
	f.now = f.now.Add(2 * time.Hour)
	outs, err = f.store.Refresh([]RefreshPack{pack}, RefreshOptions{
		LockPath: f.lock,
		Force:    true,
		Now:      func() time.Time { return f.now },
	})
	if err != nil || outs[0].Err != nil {
		t.Fatalf("Refresh with stale HEAD.lock failed: err=%v out=%+v", err, outs)
	}
	if outs[0].Commit != next {
		t.Fatalf("Commit = %q, want %q", outs[0].Commit, next)
	}
	for _, removed := range []string{headLock, refLock} {
		if _, err := os.Stat(removed); !os.IsNotExist(err) {
			t.Errorf("stale lock %s still exists (err=%v)", removed, err)
		}
	}
	if _, err := os.Lstat(symLock); err != nil {
		t.Errorf("symlink %s was removed: %v", symLock, err)
	}
	if _, err := os.Stat(outsideTarget); err != nil {
		t.Errorf("symlink target %s was touched: %v", outsideTarget, err)
	}
}
