package packsrc

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestCheckCoalescerSingleflightAndReuse(t *testing.T) {
	c := NewCheckCoalescer(context.Background())

	var calls atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})

	const n = 5
	results := make([]any, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	wg.Add(n)
	for i := range n {
		go func(idx int) {
			defer wg.Done()
			results[idx], errs[idx] = c.Do(context.Background(), "repo-a", func(ctx context.Context) (any, error) {
				if calls.Add(1) == 1 {
					close(started)
				}
				<-release
				return "ok-a", nil
			})
		}(i)
	}

	<-started
	close(release)
	wg.Wait()

	if got := calls.Load(); got != 1 {
		t.Fatalf("leader called %d times, want 1", got)
	}
	for i := range n {
		if errs[i] != nil || results[i] != "ok-a" {
			t.Fatalf("waiter %d got (%v, %v), want (ok-a, nil)", i, results[i], errs[i])
		}
	}

	// Subsequent call on the same coalescer reuses the completed result.
	v, err := c.Do(context.Background(), "repo-a", func(ctx context.Context) (any, error) {
		calls.Add(1)
		return "should-not-run", nil
	})
	if err != nil || v != "ok-a" {
		t.Fatalf("reused call got (%v, %v), want (ok-a, nil)", v, err)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("leader called %d times after reuse, want 1", got)
	}

	// A distinct key runs independently.
	v, err = c.Do(context.Background(), "repo-b", func(ctx context.Context) (any, error) {
		calls.Add(1)
		return "ok-b", nil
	})
	if err != nil || v != "ok-b" {
		t.Fatalf("distinct key got (%v, %v), want (ok-b, nil)", v, err)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("total calls = %d, want 2", got)
	}

	// A new coalescer instance does not reuse results from the earlier one.
	c2 := NewCheckCoalescer(context.Background())
	v, err = c2.Do(context.Background(), "repo-a", func(ctx context.Context) (any, error) {
		calls.Add(1)
		return "ok-a-2", nil
	})
	if err != nil || v != "ok-a-2" {
		t.Fatalf("new coalescer got (%v, %v), want (ok-a-2, nil)", v, err)
	}
	if got := calls.Load(); got != 3 {
		t.Fatalf("total calls after second coalescer = %d, want 3", got)
	}
}

func TestCheckCoalescerIndividualWaiterCancelDoesNotCancelLeader(t *testing.T) {
	w2Waiting := make(chan struct{})
	c := NewCheckCoalescer(context.Background())
	c.onWait = func() { close(w2Waiting) }

	leaderStarted := make(chan struct{})
	release := make(chan struct{})
	leaderCancelled := make(chan struct{})
	var leaderCtxErr atomic.Value

	type res struct {
		val any
		err error
	}
	w1Done := make(chan res, 1)
	w2Done := make(chan res, 1)

	ctx1 := context.Background()
	ctx2, cancel2 := context.WithCancel(context.Background())

	go func() {
		v, err := c.Do(ctx1, "repo-a", func(ctx context.Context) (any, error) {
			close(leaderStarted)
			select {
			case <-release:
				leaderCtxErr.Store(ctx.Err() == nil)
				return "completed", nil
			case <-ctx.Done():
				close(leaderCancelled)
				return nil, ctx.Err()
			}
		})
		w1Done <- res{v, err}
	}()

	<-leaderStarted

	go func() {
		v, err := c.Do(ctx2, "repo-a", func(ctx context.Context) (any, error) {
			t.Error("waiter 2 should not become leader")
			return nil, nil
		})
		w2Done <- res{v, err}
	}()

	<-w2Waiting
	// Cancel waiter 2 while waiter 1 is still active.
	cancel2()
	r2 := <-w2Done
	if !errors.Is(r2.err, context.Canceled) {
		t.Fatalf("cancelled waiter 2 err = %v, want context.Canceled", r2.err)
	}

	select {
	case <-leaderCancelled:
		t.Fatal("leader was cancelled when waiter 1 was still active")
	default:
	}

	// Release leader; waiter 1 should receive the completed result.
	close(release)
	r1 := <-w1Done
	if r1.err != nil || r1.val != "completed" {
		t.Fatalf("waiter 1 got (%v, %v), want (completed, nil)", r1.val, r1.err)
	}
	if ok, _ := leaderCtxErr.Load().(bool); !ok {
		t.Fatal("leader context was cancelled before completion")
	}

	// Subsequent caller reuses the completed result.
	c.onWait = nil
	v, err := c.Do(context.Background(), "repo-a", func(ctx context.Context) (any, error) {
		t.Error("subsequent caller should reuse completed result")
		return nil, nil
	})
	if err != nil || v != "completed" {
		t.Fatalf("reused call got (%v, %v), want (completed, nil)", v, err)
	}
}

func TestCheckCoalescerAllWaitersCancelCancelsLeaderAndAllowsRetry(t *testing.T) {
	w2Waiting := make(chan struct{})
	c := NewCheckCoalescer(context.Background())
	c.onWait = func() { close(w2Waiting) }

	var calls atomic.Int32
	leaderStarted := make(chan struct{})
	leaderDone := make(chan error, 1)

	ctx1, cancel1 := context.WithCancel(context.Background())
	ctx2, cancel2 := context.WithCancel(context.Background())

	w1Err := make(chan error, 1)
	w2Err := make(chan error, 1)

	go func() {
		_, err := c.Do(ctx1, "repo-a", func(ctx context.Context) (any, error) {
			calls.Add(1)
			close(leaderStarted)
			<-ctx.Done()
			leaderDone <- ctx.Err()
			return nil, ctx.Err()
		})
		w1Err <- err
	}()

	<-leaderStarted

	go func() {
		_, err := c.Do(ctx2, "repo-a", func(ctx context.Context) (any, error) {
			calls.Add(1)
			return nil, nil
		})
		w2Err <- err
	}()

	<-w2Waiting
	cancel1()
	if err := <-w1Err; !errors.Is(err, context.Canceled) {
		t.Fatalf("waiter 1 err = %v, want context.Canceled", err)
	}
	select {
	case err := <-leaderDone:
		t.Fatalf("leader exited early (%v) while waiter 2 was still active", err)
	default:
	}
	cancel2()
	if err := <-w2Err; !errors.Is(err, context.Canceled) {
		t.Fatalf("waiter 2 err = %v, want context.Canceled", err)
	}

	if err := <-leaderDone; !errors.Is(err, context.Canceled) {
		t.Fatalf("leader err = %v, want context.Canceled", err)
	}

	// An abandoned call must not poison a subsequent caller for the same key.
	c.onWait = nil
	v, err := c.Do(context.Background(), "repo-a", func(ctx context.Context) (any, error) {
		calls.Add(1)
		return "retried-ok", nil
	})
	if err != nil || v != "retried-ok" {
		t.Fatalf("retry after abandon got (%v, %v), want (retried-ok, nil)", v, err)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("calls = %d, want 2", got)
	}
}

func TestCheckCoalescerParentCancelCancelsLeader(t *testing.T) {
	parentCtx, parentCancel := context.WithCancel(context.Background())
	c := NewCheckCoalescer(parentCtx)

	leaderStarted := make(chan struct{})
	leaderSawCancel := make(chan struct{})
	w1Err := make(chan error, 1)

	go func() {
		_, err := c.Do(context.Background(), "repo-a", func(ctx context.Context) (any, error) {
			close(leaderStarted)
			<-ctx.Done()
			close(leaderSawCancel)
			return nil, ctx.Err()
		})
		w1Err <- err
	}()

	<-leaderStarted
	parentCancel()
	<-leaderSawCancel

	if err := <-w1Err; !errors.Is(err, context.Canceled) {
		t.Fatalf("waiter err = %v, want context.Canceled", err)
	}
}

func TestCheckCoalescerReusesError(t *testing.T) {
	c := NewCheckCoalescer(context.Background())
	sentinel := errors.New("fetch failed")
	var calls atomic.Int32

	for i := range 2 {
		_, err := c.Do(context.Background(), "repo-err", func(ctx context.Context) (any, error) {
			calls.Add(1)
			return nil, sentinel
		})
		if !errors.Is(err, sentinel) {
			t.Fatalf("call %d err = %v, want %v", i, err, sentinel)
		}
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("calls = %d, want 1", got)
	}
}

func TestPatchBranchFetchBypassesProcessMapWhenCoalescerSet(t *testing.T) {
	f := newCheckoutFixture(t)
	_, fetches := f.originWrapper(t)
	f.launch(t) // ensure mirror exists
	base := fetches()
	f.now = f.now.Add(2 * time.Minute) // past patchBranchFetchReuse from f.launch(t)

	ra := Addr{Kind: KindGit, Raw: f.origin, Repo: f.origin, Ref: "mine"}
	mode := fetchMode{keepTags: true}

	// Pre-populate patchBranchFetches for this store/repo/mode via coalescer == nil.
	b, cancel := f.store.newBudget()
	defer cancel()
	if err := f.store.patchBranchFetchWith(b, ra, mode, f.now, nil, true, nil); err != nil {
		t.Fatalf("uncoalesced fetch: %v", err)
	}
	if n := fetches() - base; n != 1 {
		t.Fatalf("uncoalesced fetch count = %d, want 1", n)
	}

	// A second uncoalesced call within patchBranchFetchReuse hits patchBranchFetches.
	if err := f.store.patchBranchFetchWith(b, ra, mode, f.now.Add(10*time.Second), nil, true, nil); err != nil {
		t.Fatalf("cached uncoalesced fetch: %v", err)
	}
	if n := fetches() - base; n != 1 {
		t.Fatalf("cached uncoalesced fetch count = %d, want 1", n)
	}

	// With a CheckCoalescer supplied, patchBranchFetches MUST be bypassed so the
	// fresh launch probes afresh (LPC-D6), even within patchBranchFetchReuse.
	c := NewCheckCoalescer(context.Background())
	if err := f.store.patchBranchFetchWith(b, ra, mode, f.now.Add(10*time.Second), nil, true, c); err != nil {
		t.Fatalf("coalesced fetch: %v", err)
	}
	if n := fetches() - base; n != 2 {
		t.Fatalf("coalesced fetch did not bypass patchBranchFetches: count = %d, want 2", n)
	}

	// A second call on the SAME CheckCoalescer for a different ref of the same repo
	// coalesces to 0 additional fetches.
	raOther := Addr{Kind: KindGit, Raw: f.origin, Repo: f.origin, Ref: "other"}
	if err := f.store.patchBranchFetchWith(b, raOther, mode, f.now.Add(10*time.Second), nil, true, c); err != nil {
		t.Fatalf("second ref on same coalescer: %v", err)
	}
	if n := fetches() - base; n != 2 {
		t.Fatalf("second ref on same coalescer ran extra fetch: count = %d, want 2", n)
	}
}
