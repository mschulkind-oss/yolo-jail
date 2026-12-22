package cli

import (
	"context"
	"errors"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
	"github.com/mschulkind-oss/yolo-jail/internal/testsupport"
)

func TestPreparationRetainedNoticeTimerAdvancesWithoutAnotherLaunch(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	pf := newPoolFixture(t)
	pf.agentUpdates(t, `{"treepool":true}`)
	stubSpawn(t)
	// The launch at the first upstream delivers synchronously and registers both subscriptions.
	first, out := pf.launch(t, "podman", &run.ActInterrupt{})
	if out == "" {
		t.Fatal("no launch report")
	}
	if first[poolKeyA].Dir == "" || first[poolKeyB].Dir == "" {
		t.Fatalf("the first launch delivered %+v\n%s", first, out)
	}
	pf.commit(t, "", map[int]string{5: "five"})
	pf.setNow(pf.now.Add(2 * time.Hour))
	// This in-process timer has no lifecycle owner; bind a diagnostic owner in
	// its state fixture. Authenticated production ownership is tested separately.
	if err := withPreparationState(func(state *preparationState) error { state.Worker.Identity = "timer-fixture"; return nil }); err != nil {
		t.Fatal(err)
	}
	builds := pf.countBuilds()
	subs, err := readPreparationSubscriptions(preparationRoot())
	if err != nil || len(subs) != 2 {
		t.Fatalf("timer fixture subscriptions: %d %v", len(subs), err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ticks := make(chan time.Time)
	drain := make(chan struct{})
	done := make(chan error, 1)
	go func() { done <- runPreparationScheduler(ctx, ticks, io.Discard, nil, drain) }()
	ticks <- pf.now
	deadline := time.NewTimer(testsupport.ReadinessBudget(t))
	defer deadline.Stop()
	for {
		// The tick moves each subscription to the second upstream's generation, so the wait reads them afresh.
		subs, err = readPreparationSubscriptions(preparationRoot())
		if err != nil {
			cancel()
			<-done
			t.Fatal(err)
		}
		complete := builds.Load() == 2
		for _, sub := range subs {
			got, err := readBackgroundOutcome(backgroundOutcomePath(sub.Key))
			complete = complete && err == nil && got.To != ""
			snapshot, snapshotErr := readPreparationSnapshotFor(preparationRoot(), sub)
			complete = complete && snapshotErr == nil && snapshot.Generation == sub.Generation &&
				snapshot.InputIdentity == sub.InputIdentity && snapshot.Phase == "admitted" && snapshot.ServingEntry != ""
		}
		if complete {
			break
		}
		select {
		case <-deadline.C:
			cancel()
			<-done
			t.Fatal("registered timer did not settle both admitted snapshots")
		case err := <-done:
			t.Fatalf("scheduler stopped: %v", err)
		case <-time.After(time.Millisecond):
		}
	}
	close(drain)
	finishDeadline := time.NewTimer(testsupport.ReadinessBudget(t))
	defer finishDeadline.Stop()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-finishDeadline.C:
		cancel()
		<-done
		t.Fatal("scheduler did not drain admitted timer outcomes")
	}
	if builds.Load() != 2 {
		t.Fatalf("timer ran %d builds, want exactly two", builds.Load())
	}
	for _, sub := range subs {
		before, err := readPreparationSnapshotFor(preparationRoot(), sub)
		if err != nil {
			t.Fatal(err)
		}
		f, err := currentPreparationTree(context.Background(), sub)
		if err != nil {
			t.Fatal(err)
		}
		noteBackgroundOutcome(f, richtext.Printer{W: io.Discard})
		after, err := readPreparationSnapshotFor(preparationRoot(), sub)
		if err != nil || before != after || after.ServingEntry == "" || after.WorkerIdentity == "" {
			t.Fatalf("notice consumed diagnostic evidence: %+v %v", after, err)
		}
	}
}

func TestPreparationTimerReauthorizesBeforeAdmission(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	pf := newPoolFixture(t)
	pf.agentUpdates(t, `{"treepool":true}`)
	stubSpawn(t)
	// The launch at the first upstream delivers synchronously and registers both subscriptions.
	if first, out := pf.launch(t, "podman", &run.ActInterrupt{}); first[poolKeyA].Dir == "" || first[poolKeyB].Dir == "" {
		t.Fatalf("the first launch delivered %+v\n%s", first, out)
	}
	pf.commit(t, "", map[int]string{5: "five"})
	pf.setNow(pf.now.Add(2 * time.Hour))
	old := outcomeOfRecord(t, poolKeyA)
	entered := make(chan struct{})
	release := make(chan struct{})
	pf.child = func(ctx context.Context, _ forkBuild) int { close(entered); <-release; return 0 }
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ticks := make(chan time.Time)
	done := make(chan error, 1)
	go func() { done <- runPreparationScheduler(ctx, ticks, io.Discard) }()
	ticks <- pf.now
	select {
	case <-entered:
	case <-time.After(eventGuard):
		cancel()
		<-done
		t.Fatal("no owned child")
	}
	// Revoke while a child that ignores cancellation is paused; settle must recheck.
	pf.agentUpdates(t, `false`)
	close(release)
	deadline := time.Now().Add(eventGuard)
	for time.Now().Before(deadline) {
		o, err := readBackgroundOutcome(backgroundOutcomePath(poolKeyA))
		if err == nil && o.State != bgRunning {
			break
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	if err := <-done; err != nil && !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if current := outcomeOfRecord(t, poolKeyA); current != old {
		t.Fatalf("revoked worker admitted %s, previously %s", current, old)
	}
}

func outcomeOfRecord(t *testing.T, key string) string {
	t.Helper()
	record, err := patchedAdvanceStore(true).LoadCheckRecord(key)
	if err != nil || record.Good == nil {
		t.Fatalf("record: %v %v", record, err)
	}
	return record.Good.Entry
}

func TestPreparationNoDueRegistrationSurvivesUntilLaterTimer(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	pf := newPoolFixture(t)
	pf.launch(t, "podman", &run.ActInterrupt{})
	pf.agentUpdates(t, `{"treepool":true}`)
	stubSpawn(t)
	builds := pf.countBuilds()
	pf.launch(t, "podman", &run.ActInterrupt{})
	if builds.Load() != 0 {
		t.Fatal("no-due registration built")
	}
	pf.commit(t, "", map[int]string{5: "five"})
	pf.setNow(pf.now.Add(2 * time.Hour))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ticks := make(chan time.Time)
	done := make(chan error, 1)
	go func() { done <- runPreparationScheduler(ctx, ticks, io.Discard) }()
	ticks <- pf.now
	deadline := time.After(eventGuard)
	for builds.Load() < 2 {
		select {
		case <-deadline:
			cancel()
			<-done
			t.Fatal("idle registration lost later timer work")
		case <-time.After(time.Millisecond):
		}
	}
	// Cancellation may interrupt final publication; the first admitted result is enough
	// here, and the main timer fixture separately proves both outcomes admitted.
	cancel()
	if err := <-done; err != nil && !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestPreparationGenerationEditWhileChildPausedCannotAdmit(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	pf := newPoolFixture(t)
	pf.agentUpdates(t, `{"treepool":true}`)
	stubSpawn(t)
	// The launch at the first upstream delivers synchronously and registers both subscriptions.
	if first, out := pf.launch(t, "podman", &run.ActInterrupt{}); first[poolKeyA].Dir == "" || first[poolKeyB].Dir == "" {
		t.Fatalf("the first launch delivered %+v\n%s", first, out)
	}
	pf.commit(t, "", map[int]string{5: "five"})
	pf.setNow(pf.now.Add(2 * time.Hour))
	old := outcomeOfRecord(t, poolKeyA)
	subscriptions, err := readPreparationSubscriptions(preparationRoot())
	if err != nil {
		t.Fatal(err)
	}
	var original preparationSubscription
	for _, s := range subscriptions {
		if s.Key == poolKeyA {
			original = s
		}
	}
	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	pf.child = func(ctx context.Context, _ forkBuild) int { once.Do(func() { close(entered) }); <-release; return 0 }
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ticks := make(chan time.Time)
	done := make(chan error, 1)
	go func() { done <- runPreparationScheduler(ctx, ticks, io.Discard) }()
	ticks <- pf.now
	select {
	case <-entered:
	case <-time.After(eventGuard):
		cancel()
		<-done
		t.Fatal("no child")
	}
	edited := original
	edited.InputIdentity = "newly-registered-input"
	if _, err := registerPreparationSubscriptions(preparationRoot(), []preparationSubscription{edited}); err != nil {
		t.Fatal(err)
	}
	close(release)
	deadline := time.Now().Add(eventGuard)
	for time.Now().Before(deadline) {
		o, err := readBackgroundOutcome(backgroundOutcomePath(poolKeyA))
		if err == nil && o.State != bgRunning {
			break
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	if err := <-done; err != nil && !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if current := outcomeOfRecord(t, poolKeyA); current != old {
		t.Fatalf("old generation admitted %s", current)
	}
}
