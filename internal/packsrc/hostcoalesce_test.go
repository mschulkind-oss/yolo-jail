package packsrc

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/pidlock"
)

// newCoalesceStore is a store whose clock the test moves by hand, with a mirror already fetched for repo.
func newCoalesceStore(t *testing.T, clock *time.Time) (*Store, string) {
	t.Helper()
	dir := t.TempDir()
	s := &Store{Dir: dir, Now: func() time.Time { return *clock }}
	repo := "https://example.invalid/packs.git"
	mirror := s.mirrorPath(repo)
	if err := os.MkdirAll(mirror, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mirror, "HEAD"), []byte("ref: refs/heads/main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return s, repo
}

func TestHostCoalesceTTLHitAndExpiry(t *testing.T) {
	clock := time.Unix(1_000_000, 0)
	s, repo := newCoalesceStore(t, &clock)
	var fetches int
	fetch := func() error { fetches++; return nil }
	obs := func() int64 { return 0 }

	if out, ran, err := s.hostCoalesced(context.Background(), repo, "main", fetchMode{}, nil, obs, fetch); err != nil || out != CoalesceMiss || !ran {
		t.Fatalf("first check = %q ran=%v err=%v; want miss run", out, ran, err)
	}
	clock = clock.Add(HostCheckCoalesceTTL - time.Second)
	if out, ran, err := s.hostCoalesced(context.Background(), repo, "main", fetchMode{}, nil, obs, fetch); err != nil || out != CoalesceHitTTL || ran {
		t.Fatalf("within TTL = %q ran=%v err=%v; want hit_ttl without running", out, ran, err)
	}
	clock = clock.Add(2 * time.Second) // now past the TTL measured from the stamp's completion
	if out, _, err := s.hostCoalesced(context.Background(), repo, "main", fetchMode{}, nil, obs, fetch); err != nil || out != CoalesceMiss {
		t.Fatalf("after TTL = %q err=%v; want miss", out, err)
	}
	if fetches != 2 {
		t.Fatalf("fetches = %d; want 2", fetches)
	}
}

func TestHostCoalesceMirrorStampChangeInvalidates(t *testing.T) {
	clock := time.Unix(1_000_000, 0)
	s, repo := newCoalesceStore(t, &clock)
	stamp := int64(1)
	obs := func() int64 { return stamp }
	fetch := func() error { return nil }
	if _, _, err := s.hostCoalesced(context.Background(), repo, "main", fetchMode{}, nil, obs, fetch); err != nil {
		t.Fatal(err)
	}
	stamp = 2 // the mirror was fetched by another path since the stamp was written
	if out, _, _ := s.hostCoalesced(context.Background(), repo, "main", fetchMode{}, nil, obs, fetch); out != CoalesceMiss {
		t.Fatalf("changed mirror stamp = %q; want miss", out)
	}
}

func TestHostCoalesceSingleflightSharesLeaderResult(t *testing.T) {
	clock := time.Unix(1_000_000, 0)
	s, repo := newCoalesceStore(t, &clock)
	obs := func() int64 { return 0 }
	entered := make(chan struct{})
	release := make(chan struct{})
	queued := make(chan string, 1)
	type result struct {
		out string
		ran bool
		err error
	}
	leader := make(chan result, 1)
	go func() {
		out, ran, err := s.hostCoalesced(context.Background(), repo, "main", fetchMode{}, nil, obs, func() error {
			close(entered)
			<-release
			return nil
		})
		leader <- result{out, ran, err}
	}()
	<-entered
	var peerFetches atomic.Int32
	peer := make(chan result, 1)
	go func() {
		out, ran, err := s.hostCoalesced(context.Background(), repo, "main", fetchMode{},
			func(msg string) {
				select {
				case queued <- msg:
				default:
				}
			}, obs, func() error { peerFetches.Add(1); return nil })
		peer <- result{out, ran, err}
	}()
	<-queued // the peer is queued on the host lock behind the leader
	close(release)
	if r := <-leader; r.err != nil || r.out != CoalesceMiss || !r.ran {
		t.Fatalf("leader = %+v; want miss ran", r)
	}
	if r := <-peer; r.err != nil || r.out != CoalesceHitSingleflight || r.ran {
		t.Fatalf("peer = %+v; want hit_singleflight without running", r)
	}
	if peerFetches.Load() != 0 {
		t.Fatalf("peer fetched %d times; want 0", peerFetches.Load())
	}
}

func TestHostCoalesceFailedFetchIsNeverStamped(t *testing.T) {
	clock := time.Unix(1_000_000, 0)
	s, repo := newCoalesceStore(t, &clock)
	obs := func() int64 { return 0 }
	boom := errors.New("transport error")
	if out, ran, err := s.hostCoalesced(context.Background(), repo, "main", fetchMode{}, nil, obs, func() error { return boom }); !errors.Is(err, boom) || out != CoalesceMiss || !ran {
		t.Fatalf("failed fetch = %q ran=%v err=%v", out, ran, err)
	}
	var fetches int
	if out, ran, err := s.hostCoalesced(context.Background(), repo, "main", fetchMode{}, nil, obs, func() error { fetches++; return nil }); err != nil || out != CoalesceMiss || !ran || fetches != 1 {
		t.Fatalf("retry after failure = %q ran=%v err=%v fetches=%d; want a fresh run", out, ran, err, fetches)
	}
}

func TestHostCoalesceCancelledContextRunsNothing(t *testing.T) {
	clock := time.Unix(1_000_000, 0)
	s, repo := newCoalesceStore(t, &clock)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var fetches int
	_, _, err := s.hostCoalesced(ctx, repo, "main", fetchMode{}, nil, func() int64 { return 0 }, func() error { fetches++; return nil })
	if !errors.Is(err, context.Canceled) || fetches != 0 {
		t.Fatalf("cancelled = err %v fetches %d; want context.Canceled and no fetch", err, fetches)
	}
}

func TestHostCoalesceUnwritableDirDegradesToUncoalesced(t *testing.T) {
	clock := time.Unix(1_000_000, 0)
	s, repo := newCoalesceStore(t, &clock)
	// A file where the locks directory must be makes every lock and stamp write fail.
	blocker := filepath.Join(s.Dir, "locks")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	var fetches int
	out, ran, err := s.hostCoalesced(context.Background(), repo, "main", fetchMode{}, nil, func() int64 { return 0 }, func() error { fetches++; return nil })
	if err != nil || !ran || fetches != 1 || out != CoalesceMiss {
		t.Fatalf("unwritable = %q ran=%v err=%v fetches=%d; want an uncoalesced run", out, ran, err, fetches)
	}
}

func TestLocalCheckoutReposAreNotCoalesced(t *testing.T) {
	for repo, want := range map[string]bool{
		"file:///srv/packs": true,
		"/srv/packs":        true,
		"https://h/x.git":   false,
		"git@h:x.git":       false,
	} {
		if got := localCheckoutRepo(repo); got != want {
			t.Errorf("localCheckoutRepo(%q) = %v; want %v", repo, got, want)
		}
	}
}

func TestHostCoalesceKeyIsCanonicalAcrossSpellings(t *testing.T) {
	dir := t.TempDir()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	rel, err := filepath.Rel(wd, dir)
	if err != nil {
		t.Skip("no relative spelling of the store on this filesystem")
	}
	abs := hostCoalesceKey(dir, "https://h/x.git", "main", fetchMode{})
	if got := hostCoalesceKey(rel, "https://h/x.git", "main", fetchMode{}); got != abs {
		t.Fatalf("relative store key %s != absolute %s", got, abs)
	}
	if got := hostCoalesceKey(dir+string(filepath.Separator), "https://h/x.git", "main", fetchMode{}); got != abs {
		t.Fatalf("trailing-separator store key %s != absolute %s", got, abs)
	}
}

// A waiter cancelled while another process holds the host lock returns the context error and runs nothing.
// The cancel fires from the waiting callback, so the wait is entered deterministically with no sleeps.
func TestHostCoalesceCancelledWhileWaitingRunsNothing(t *testing.T) {
	clock := time.Unix(1_000_000, 0)
	s, repo := newCoalesceStore(t, &clock)
	key := hostCoalesceKey(s.Dir, repo, "main", fetchMode{})
	held, err := pidlock.Acquire(s.hostLockPath(key), pidlock.Mode{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var fetches int
	waiting := func(string) { cancel() }
	_, _, err = s.hostCoalesced(ctx, repo, "main", fetchMode{}, waiting, func() int64 { return 0 }, func() error { fetches++; return nil })
	if err == nil || fetches != 0 {
		t.Fatalf("cancelled wait = err %v fetches %d; want an error and no fetch", err, fetches)
	}
}

// The host lock wait is reported exactly when a lock was taken (preparation.check_lock).
func TestHostCoalesceReportsLockWaitOnlyWhenLocking(t *testing.T) {
	clock := time.Unix(1_000_000, 0)
	s, repo := newCoalesceStore(t, &clock)
	var waits int
	s.CoalesceLockObserve = func(time.Duration) { waits++ }
	obs := func() int64 { return 0 }
	fetch := func() error { return nil }
	if _, _, err := s.hostCoalesced(context.Background(), repo, "main", fetchMode{}, nil, obs, fetch); err != nil {
		t.Fatal(err)
	}
	if waits != 1 {
		t.Fatalf("first check reported %d lock waits; want 1", waits)
	}
	if _, _, err := s.hostCoalesced(context.Background(), repo, "main", fetchMode{}, nil, obs, fetch); err != nil {
		t.Fatal(err)
	}
	if waits != 1 {
		t.Fatalf("TTL hit reported a lock wait (%d total); want none", waits)
	}
}

// A local checkout's patch-branch read is never answered from a host stamp: even with a valid stamp for its
// ref, an ordinary launch asks the checkout again, so a branch moved locally is seen at once (HLC-D1).
func TestLocalCheckoutReadIgnoresHostStamp(t *testing.T) {
	f := newCheckoutFixture(t)
	_, fetches := f.originWrapper(t)
	f.launch(t) // the mirror exists
	base := fetches()
	clock := f.now.Add(2 * time.Minute) // past the process-local reuse window of f.launch (patchBranchFetchReuse)
	ra := Addr{Kind: KindGit, Raw: f.origin, Repo: f.origin, Ref: "mine"}
	mode := fetchMode{keepTags: true}
	obs := func() int64 { return f.store.stampAt(ra) }
	stamper := *f.store
	stamper.Now = func() time.Time { return clock }
	if _, _, err := stamper.hostCoalesced(context.Background(), f.origin, "mine", fetchMode{}, nil, obs, func() error { return nil }); err != nil {
		t.Fatal(err)
	}

	ordinary := *f.store
	ordinary.Now = func() time.Time { return clock }
	ordinary.hostCoalesce = true
	b, cancel := f.store.newBudget()
	defer cancel()
	if err := ordinary.patchBranchFetchWith(b, ra, mode, clock, nil, true, nil); err != nil {
		t.Fatalf("ordinary fetch: %v", err)
	}
	if n := fetches() - base; n != 1 {
		t.Fatalf("local ordinary read fetched %d times; want 1 despite the valid stamp", n)
	}
}

// The coalescer's gate is the call-site rule of CheckPatched: only an ordinary launch (neither Force nor a
// FreshAfter boundary) may reuse a host stamp (HLC-D1, LPC-D6). Pinning the helper pins that call site.
func TestHostCoalesceAllowedOnlyForOrdinaryLaunches(t *testing.T) {
	boundary := &CheckStart{}
	cases := []struct {
		name string
		opts CheckOptions
		want bool
	}{
		{"ordinary", CheckOptions{}, true},
		{"force", CheckOptions{Force: true}, false},
		{"fresh boundary", CheckOptions{FreshAfter: boundary}, false},
		{"force and boundary", CheckOptions{Force: true, FreshAfter: boundary}, false},
	}
	for _, c := range cases {
		if got := hostCoalesceAllowed(c.opts); got != c.want {
			t.Errorf("%s: hostCoalesceAllowed = %v; want %v", c.name, got, c.want)
		}
	}
}

// The production call site: CheckPatched on an ordinary launch reuses a host stamp inside the TTL, while Force and
// a FreshAfter boundary bypass it. Outcomes are read from the CoalesceObserve hook the call site feeds, so the test
// fails if CheckPatched stops applying hostCoalesceAllowed.
func TestCheckPatchedUsesHostStampOnlyForOrdinaryLaunches(t *testing.T) {
	f := newCheckoutFixture(t)
	f.urlReachesOrigin(t)
	clock := f.now
	var outcomes []string
	s := *f.store
	s.Now = func() time.Time { return clock }
	w := PatchedWant{Owner: "forkpack/tool", Source: "git+https://github.com/o/r?ref=mine"}
	check := func(opts CheckOptions) []string {
		t.Helper()
		outcomes = nil
		opts.Now = func() time.Time { return clock }
		opts.CoalesceObserve = func(o string) { outcomes = append(outcomes, o) }
		if res := s.CheckPatched(w, opts); res.Err != nil {
			t.Fatalf("CheckPatched: %v", res.Err)
		}
		return slices.Clone(outcomes)
	}
	has := func(list []string, want string) bool { return slices.Contains(list, want) }

	if got := check(CheckOptions{}); !has(got, CoalesceMiss) {
		t.Fatalf("first ordinary check outcomes = %v; want a miss that writes the stamp", got)
	}
	clock = clock.Add(time.Second)
	if got := check(CheckOptions{}); !has(got, CoalesceHitTTL) {
		t.Fatalf("ordinary check within TTL outcomes = %v; want hit_ttl", got)
	}
	clock = clock.Add(time.Second)
	if got := check(CheckOptions{Force: true}); has(got, CoalesceHitTTL) || has(got, CoalesceHitSingleflight) || !has(got, CoalesceBypass) {
		t.Fatalf("forced check outcomes = %v; want bypass and no stamp reuse", got)
	}
	clock = clock.Add(time.Second)
	boundary, err := s.CheckBoundary(w.Owner)
	if err != nil {
		t.Fatal(err)
	}
	if got := check(CheckOptions{FreshAfter: &boundary}); has(got, CoalesceHitTTL) || has(got, CoalesceHitSingleflight) || !has(got, CoalesceBypass) {
		t.Fatalf("fresh-boundary check outcomes = %v; want bypass and no stamp reuse", got)
	}
}

// TestHostCoalesceProbeModesDoNotShareStamps pins the key's probe mode: a branch fetch's stamp (no tag probe)
// never answers a check that asked the remote for tags, and the reverse, while equal modes still share one.
func TestHostCoalesceProbeModesDoNotShareStamps(t *testing.T) {
	clock := time.Unix(1_000_000, 0)
	s, repo := newCoalesceStore(t, &clock)
	var fetches int
	fetch := func() error { fetches++; return nil }
	obs := func() int64 { return 0 }
	branch := fetchMode{remoteTracking: true}
	tags := fetchMode{probeTags: true, keepTags: true}

	if out, ran, err := s.hostCoalesced(context.Background(), repo, "main", branch, nil, obs, fetch); err != nil || out != CoalesceMiss || !ran {
		t.Fatalf("branch fetch = %q ran=%v err=%v; want miss run", out, ran, err)
	}
	if out, ran, err := s.hostCoalesced(context.Background(), repo, "main", tags, nil, obs, fetch); err != nil || out != CoalesceMiss || !ran {
		t.Fatalf("tag probe after branch stamp = %q ran=%v err=%v; want miss run, not the branch stamp", out, ran, err)
	}
	if out, ran, _ := s.hostCoalesced(context.Background(), repo, "main", tags, nil, obs, fetch); out != CoalesceHitTTL || ran {
		t.Fatalf("equal tag probe = %q ran=%v; want hit_ttl", out, ran)
	}
	if out, ran, _ := s.hostCoalesced(context.Background(), repo, "main", branch, nil, obs, fetch); out != CoalesceHitTTL || ran {
		t.Fatalf("branch after tag stamp = %q ran=%v; want its own hit_ttl without running", out, ran)
	}
	if fetches != 2 {
		t.Fatalf("fetches = %d; want 2 (one per probe mode)", fetches)
	}
}
