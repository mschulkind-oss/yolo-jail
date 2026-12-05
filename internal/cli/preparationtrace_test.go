package cli

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/pidlock"
	"github.com/mschulkind-oss/yolo-jail/internal/tracefile"
)

func enablePreparationTracing(t *testing.T, on bool) {
	t.Helper()
	// Canonicalize XDG_DATA_HOME / XDG_STATE_HOME so TraceStore's no-symlink ancestor check
	// succeeds even when TMPDIR itself traverses a symlink (e.g. macOS /var -> /private/var).
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_DATA_HOME", filepath.Join(base, "data"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(base, "state"))
	// Hostile ambient traceparent must never be adopted as a parent.
	t.Setenv("YOLO_TRACEPARENT", "00-11111111111111111111111111111111-2222222222222222-01")
	prev := preparationTimingRecording
	preparationTimingRecording = func() bool { return on }
	t.Cleanup(func() { preparationTimingRecording = prev })
}

func readAllPreparationTraces(t *testing.T) []*tracefile.Trace {
	t.Helper()
	if _, err := os.Lstat(paths.TracesDir()); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	traces, skipped, err := tracefile.ReadRoot(paths.TracesDir())
	if err != nil {
		t.Fatalf("ReadRoot(%s): %v", paths.TracesDir(), err)
	}
	if len(skipped) != 0 {
		t.Fatalf("unexpected skipped traces: %v", skipped)
	}
	return traces
}

func assertIndependentPreparationTrace(t *testing.T, tr *tracefile.Trace, wantKey string) {
	t.Helper()
	if tr.Kind() != "preparation" {
		t.Errorf("trace %s kind = %q, want preparation", tr.ID, tr.Kind())
	}
	if tr.ID == "11111111111111111111111111111111" {
		t.Errorf("trace %s adopted ambient YOLO_TRACEPARENT", tr.ID)
	}
	var root, act *tracefile.Span
	for _, sp := range tr.Spans {
		if sp.Name == "preparation" {
			root = sp
		}
		if sp.Name == "preparation.act" {
			act = sp
		}
	}
	if root == nil {
		t.Fatalf("trace %s missing preparation root span (spans=%d)", tr.ID, len(tr.Spans))
	}
	if root.Parent != nil {
		t.Errorf("preparation root parent = %q, want nil (never a child of a launch)", root.Parent.ID)
	}
	if !root.Ended {
		t.Errorf("preparation root span %s was not closed on completion", root.ID)
	}
	if act == nil {
		t.Fatalf("trace %s missing preparation.act child span", tr.ID)
	}
	if act.Parent != root {
		t.Errorf("preparation.act parent = %v, want root %q", act.Parent, root.ID)
	}
	if !act.Ended {
		t.Errorf("preparation.act span %s was not closed on completion", act.ID)
	}
	if got := act.Attrs["key"]; got != wantKey {
		t.Errorf("preparation.act key attr = %q, want %q", got, wantKey)
	}
}

func TestPreparationTraceOrdinaryRunnerAndLockSkip(t *testing.T) {
	f := newSelectedNPMFixture(t)
	req := selectedNPMUser(t, f, true)
	enablePreparationTracing(t, true)

	rec := preparationRecord{
		Kind:          preparationOrdinaryProgramKind,
		Key:           ordinaryProgramKey(f.in),
		Runtime:       req.Runtime,
		Platform:      req.Platform,
		InputIdentity: ordinaryProgramIdentity(f.in, req.Fingerprint, req.Runtime, req.Platform),
	}

	// 1. Owned act mints its own independent preparation trace and closes its root on completion.
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	oldSpawn := sharedPreparationSpawn
	t.Cleanup(func() { sharedPreparationSpawn = oldSpawn })
	sharedPreparationSpawn = func(ctx context.Context, d preparationDemand) error {
		select {
		case started <- struct{}{}:
		default:
		}
		select {
		case <-release:
		case <-ctx.Done():
			return ctx.Err()
		}
		dir := sharedDemandDir(d.Key, d.Runtime, d.Platform)
		return withDemandState(ctx, dir, true, func() error {
			live, err := livePreparationDemands(dir)
			if err != nil {
				return err
			}
			for _, r := range live {
				if err := writeDemandJSON(r.path+".result", preparationDemandResult{
					Program: &npmCaptureRecord{Entry: "entry-1"},
				}); err != nil {
					return err
				}
			}
			return nil
		})
	}

	done := make(chan error, 1)
	go func() {
		_, err := runOrdinaryScheduledPreparation(context.Background(), rec, io.Discard)
		done <- err
	}()
	select {
	case <-started:
	case err := <-done:
		t.Fatalf("ordinary runner finished early: %v", err)
	case <-time.After(eventGuard):
		t.Fatal("ordinary runner never started")
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("ordinary runner failed: %v", err)
	}
	traces := readAllPreparationTraces(t)
	if len(traces) != 1 {
		t.Fatalf("got %d traces after owned ordinary act, want 1", len(traces))
	}
	assertIndependentPreparationTrace(t, traces[0], rec.Key)

	// 2. Cancellation preserves ctx.Err() and still closes the minted root.
	cancelStarted := make(chan struct{}, 1)
	sharedPreparationSpawn = func(ctx context.Context, d preparationDemand) error {
		select {
		case cancelStarted <- struct{}{}:
		default:
		}
		<-ctx.Done()
		return ctx.Err()
	}
	cctx, cancel := context.WithCancel(context.Background())
	cancelDone := make(chan error, 1)
	go func() {
		_, err := runOrdinaryScheduledPreparation(cctx, rec, io.Discard)
		cancelDone <- err
	}()
	select {
	case <-cancelStarted:
	case err := <-cancelDone:
		t.Fatalf("canceled ordinary runner finished before start: %v", err)
	case <-time.After(eventGuard):
		t.Fatal("canceled ordinary runner never started")
	}
	cancel()
	if err := <-cancelDone; !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled ordinary runner err = %v, want context.Canceled", err)
	}
	traces = readAllPreparationTraces(t)
	if len(traces) != 2 {
		t.Fatalf("got %d traces after canceled ordinary act, want 2", len(traces))
	}
	if traces[0].ID == traces[1].ID {
		t.Errorf("two ordinary acts reused trace ID %s", traces[0].ID)
	}
	for _, tr := range traces {
		assertIndependentPreparationTrace(t, tr, rec.Key)
	}

	// 3. Lock-skip mints nothing: hold the npm-check / pack-record lock or return ErrLockHeld
	// from the scheduler's ordinary runner.
	prevRun := preparationRunOrdinary
	t.Cleanup(func() { preparationRunOrdinary = prevRun })
	preparationRunOrdinary = func(context.Context, preparationRecord, io.Writer) (*npmCaptureRecord, error) {
		return nil, packsrc.ErrLockHeld
	}
	lockSkipKey := "ordinary-lock-skip"
	if err := withPreparationState(func(state *preparationState) error {
		state.Subscriptions = append(state.Subscriptions, preparationRecord{
			Key: lockSkipKey, Runtime: req.Runtime, Platform: req.Platform,
			Kind: preparationOrdinaryProgramKind, InputIdentity: "id", Generation: 1, Active: true, Phase: "pending",
		})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	prevRefresh, prevDue := preparationRefreshOrdinary, preparationOrdinaryDue
	t.Cleanup(func() { preparationRefreshOrdinary, preparationOrdinaryDue = prevRefresh, prevDue })
	preparationRefreshOrdinary = func(_ context.Context, records []preparationRecord) []preparationRecord { return records }
	preparationOrdinaryDue = func(_ context.Context, r preparationRecord) bool { return r.Key == lockSkipKey }
	settled := make(chan string, 2)
	prevSettled := preparationTaskSettled
	preparationTaskSettled = func(k string) { settled <- k }
	t.Cleanup(func() { preparationTaskSettled = prevSettled })

	sctx, scancel := context.WithCancel(context.Background())
	defer scancel()
	ticks := make(chan time.Time)
	sDone := make(chan error, 1)
	go func() { sDone <- runPreparationScheduler(sctx, ticks, io.Discard) }()
	ticks <- time.Now()
	select {
	case <-settled:
	case <-time.After(eventGuard):
		t.Fatal("scheduler lock-skip never settled")
	}
	scancel()
	<-sDone
	if got := readAllPreparationTraces(t); len(got) != 2 {
		t.Fatalf("lock-skip minted a trace: got %d traces, want 2", len(got))
	}
}

func TestPreparationTracePlainRunnerAndLockSkip(t *testing.T) {
	forkBuildHome(t)
	f := packload.Forks(selectConfiguredHostPacks().packs)[0]
	setForkNextLaunch(t)
	stubPreparationWorkerStart(t)
	enablePreparationTracing(t, true)

	started := make(chan struct{}, 1)
	release := make(chan struct{})
	prevChild := forkBuildChild
	t.Cleanup(func() { forkBuildChild = prevChild })
	forkBuildChild = func(ctx context.Context, _ time.Duration, _ string, _ forkBuild, _ captureStreams, _ bool) (int, bool) {
		select {
		case started <- struct{}{}:
		default:
		}
		select {
		case <-release:
			return 1, false
		case <-ctx.Done():
			return 1, true
		}
	}

	record := preparationRecord{
		Key: f.Key(), Runtime: "podman", Platform: "linux/arm64",
		Kind: preparationPlainProgramKind, Generation: 1, PinCommit: forkTestCommit,
	}

	// 1. Owned plain act mints its own preparation trace and closes its root on completion.
	done := make(chan error, 1)
	go func() { done <- runPlainForkPreparation(context.Background(), record, f, io.Discard) }()
	select {
	case <-started:
	case err := <-done:
		t.Fatalf("plain runner finished early: %v", err)
	case <-time.After(eventGuard):
		t.Fatal("plain runner never started")
	}
	close(release)
	<-done
	traces := readAllPreparationTraces(t)
	if len(traces) != 1 {
		t.Fatalf("got %d traces after owned plain act, want 1", len(traces))
	}
	assertIndependentPreparationTrace(t, traces[0], f.Key())

	// 2. Cancellation preserves ctx.Err() and closes the minted root.
	cancelStarted := make(chan struct{}, 1)
	forkBuildChild = func(ctx context.Context, _ time.Duration, _ string, _ forkBuild, _ captureStreams, _ bool) (int, bool) {
		select {
		case cancelStarted <- struct{}{}:
		default:
		}
		<-ctx.Done()
		return 1, true
	}
	cctx, cancel := context.WithCancel(context.Background())
	cancelDone := make(chan error, 1)
	go func() { cancelDone <- runPlainForkPreparation(cctx, record, f, io.Discard) }()
	select {
	case <-cancelStarted:
	case err := <-cancelDone:
		t.Fatalf("canceled plain runner finished early: %v", err)
	case <-time.After(eventGuard):
		t.Fatal("canceled plain runner never started")
	}
	cancel()
	if err := <-cancelDone; !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled plain runner err = %v, want context.Canceled", err)
	}
	traces = readAllPreparationTraces(t)
	if len(traces) != 2 {
		t.Fatalf("got %d traces after canceled plain act, want 2", len(traces))
	}
	for _, tr := range traces {
		assertIndependentPreparationTrace(t, tr, f.Key())
	}

	// 3. Lock-skip mints nothing when backgroundKeyLock is held.
	lk, err := pidlock.Acquire(backgroundKeyLock(f.Key()), pidlock.NoWait, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer lk.Release()
	if err := runPlainForkPreparation(context.Background(), record, f, io.Discard); err != nil {
		t.Fatalf("lock-skip plain runner err = %v, want nil", err)
	}
	if got := readAllPreparationTraces(t); len(got) != 2 {
		t.Fatalf("plain lock-skip minted a trace: got %d traces, want 2", len(got))
	}
}

func TestPreparationTraceAdvanceRunnerOverlapAndLockSkip(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	newPoolFixture(t)
	f := packload.PatchedTrees(selectConfiguredHostPacks().packs)[0]
	enablePreparationTracing(t, true)

	started := make(chan struct{}, 1)
	release := make(chan struct{})
	prevAdvance := treeAdvance
	t.Cleanup(func() { treeAdvance = prevAdvance })
	treeAdvance = func(_ packload.Fork, _ advanceOptions) advanceResult {
		select {
		case started <- struct{}{}:
		default:
		}
		<-release
		return advanceResult{built: true}
	}

	args := backgroundArgs{runtime: "podman", platform: patchedTestPlatform, keys: []string{f.Key()}}

	// 1. Owned advance act mints its own preparation trace and closes its root on completion.
	done := make(chan struct{})
	go func() {
		runBackgroundAdvanceUnder(context.Background(), args, io.Discard)
		close(done)
	}()
	select {
	case <-started:
	case <-done:
		t.Fatal("advance runner finished early")
	case <-time.After(eventGuard):
		t.Fatal("advance runner never started")
	}
	close(release)
	<-done

	traces := readAllPreparationTraces(t)
	if len(traces) != 1 {
		t.Fatalf("got %d traces after owned advance act, want 1", len(traces))
	}
	prep := traces[0]
	assertIndependentPreparationTrace(t, prep, f.Key())

	// 2. Summary overlap lists the concurrent preparation trace by time without assigning a launch parent.
	launchTrace := &tracefile.Trace{
		ID:    "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		Meta:  &tracefile.Meta{Trace: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Kind: "launch", Start: prep.Start - 1_000_000},
		Start: prep.Start - 1_000_000,
		End:   prep.End + 1_000_000,
		Lanes: []*tracefile.Lane{{
			Name:  "launcher",
			Start: prep.Start - 1_000_000,
			End:   prep.End + 1_000_000,
			Events: []tracefile.Event{
				{Kind: tracefile.KindMark, Name: tracefile.SessionExecMark, T: prep.End + 1_000_000},
			},
		}},
	}
	sum := tracefile.Summarize(launchTrace, tracefile.Options{Others: []*tracefile.Trace{launchTrace, prep}})
	if len(sum.Overlapping) != 1 || sum.Overlapping[0].Trace.ID != prep.ID {
		t.Fatalf("summary overlapping = %+v, want [%s]", sum.Overlapping, prep.ID)
	}
	if prep.Spans[0].Parent != nil {
		t.Errorf("summary overlap mutated preparation root parent to %q", prep.Spans[0].Parent.ID)
	}

	// 3. Cancellation preserves ctx.Err() (bgInterrupted) and closes the minted root.
	cancelStarted := make(chan struct{}, 1)
	treeAdvance = func(_ packload.Fork, _ advanceOptions) advanceResult {
		select {
		case cancelStarted <- struct{}{}:
		default:
		}
		return advanceResult{}
	}
	cctx, cancel := context.WithCancel(context.Background())
	// Hold inside treeAdvance until canceled.
	treeAdvance = func(_ packload.Fork, _ advanceOptions) advanceResult {
		select {
		case cancelStarted <- struct{}{}:
		default:
		}
		<-cctx.Done()
		return advanceResult{}
	}
	cancelDone := make(chan struct{})
	go func() {
		runBackgroundAdvanceUnder(cctx, args, io.Discard)
		close(cancelDone)
	}()
	select {
	case <-cancelStarted:
	case <-cancelDone:
		t.Fatal("canceled advance runner finished early")
	case <-time.After(eventGuard):
		t.Fatal("canceled advance runner never started")
	}
	cancel()
	<-cancelDone
	if out := outcomeOf(t, f.Key()); out.State != bgInterrupted {
		t.Errorf("canceled advance outcome state = %q, want %q", out.State, bgInterrupted)
	}
	traces = readAllPreparationTraces(t)
	if len(traces) != 2 {
		t.Fatalf("got %d traces after canceled advance act, want 2", len(traces))
	}
	for _, tr := range traces {
		assertIndependentPreparationTrace(t, tr, f.Key())
	}

	// 4. Lock-skip mints nothing when backgroundKeyLock is held.
	lk, err := pidlock.Acquire(backgroundKeyLock(f.Key()), pidlock.NoWait, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer lk.Release()
	var skipOut strings.Builder
	runBackgroundAdvanceUnder(context.Background(), args, &skipOut)
	if !strings.Contains(skipOut.String(), "skipped") {
		t.Fatalf("expected lock-skip message, got %q", skipOut.String())
	}
	if got := readAllPreparationTraces(t); len(got) != 2 {
		t.Fatalf("advance lock-skip minted a trace: got %d traces, want 2", len(got))
	}
}

func TestPreparationTraceOffByDefault(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	newPoolFixture(t)
	f := packload.PatchedTrees(selectConfiguredHostPacks().packs)[0]
	enablePreparationTracing(t, false)

	prevAdvance := treeAdvance
	t.Cleanup(func() { treeAdvance = prevAdvance })
	treeAdvance = func(_ packload.Fork, _ advanceOptions) advanceResult {
		return advanceResult{built: true}
	}

	runBackgroundAdvanceUnder(context.Background(), backgroundArgs{
		runtime: "podman", platform: patchedTestPlatform, keys: []string{f.Key()},
	}, io.Discard)
	if got := readAllPreparationTraces(t); len(got) != 0 {
		t.Fatalf("recording off minted %d traces, want 0", len(got))
	}
}
