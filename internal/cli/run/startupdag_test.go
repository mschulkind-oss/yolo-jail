package run

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/mschulkind-oss/yolo-jail/internal/progress"
)

func TestStartupDAGValidation(t *testing.T) {
	noop := func(context.Context, *nodeBuffer) error { return nil }

	cases := []struct {
		name    string
		dag     startupDAG
		wantErr string
	}{
		{
			name: "empty ID",
			dag: startupDAG{
				Nodes: []startupNode{{ID: "", Enabled: true, Run: noop}},
			},
			wantErr: "empty ID",
		},
		{
			name: "duplicate ID",
			dag: startupDAG{
				Nodes: []startupNode{
					{ID: "a", Enabled: true, Run: noop},
					{ID: "a", Enabled: true, Run: noop},
				},
			},
			wantErr: "duplicate node ID",
		},
		{
			name: "unknown dependency",
			dag: startupDAG{
				Nodes: []startupNode{
					{ID: "a", Enabled: true, Deps: []string{"missing"}, Run: noop},
				},
			},
			wantErr: "unknown node",
		},
		{
			name: "self cycle",
			dag: startupDAG{
				Nodes: []startupNode{
					{ID: "a", Enabled: true, Deps: []string{"a"}, Run: noop},
				},
			},
			wantErr: "cycle",
		},
		{
			name: "multi-node cycle",
			dag: startupDAG{
				Nodes: []startupNode{
					{ID: "a", Enabled: true, Deps: []string{"c"}, Run: noop},
					{ID: "b", Enabled: true, Deps: []string{"a"}, Run: noop},
					{ID: "c", Enabled: true, Deps: []string{"b"}, Run: noop},
				},
			},
			wantErr: "cycle",
		},
		{
			name: "enabled node with nil Run",
			dag: startupDAG{
				Nodes: []startupNode{
					{ID: "a", Enabled: true, Run: nil},
				},
			},
			wantErr: "nil Run",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := runDAG(context.Background(), tc.dag, &bytes.Buffer{})
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error %q does not contain %q", err.Error(), tc.wantErr)
			}
		})
	}
}

func TestStartupDAGDegenerateInputsAndDisabledDeps(t *testing.T) {
	if err := runDAG(context.Background(), startupDAG{}, &bytes.Buffer{}); err != nil {
		t.Fatalf("empty DAG failed: %v", err)
	}

	allDisabled := startupDAG{
		Nodes: []startupNode{
			{ID: "a", Order: 1, Enabled: false, Run: nil},
			{ID: "b", Order: 2, Deps: []string{"a"}, Enabled: false, Run: func(context.Context, *nodeBuffer) error {
				t.Fatal("disabled node should not run")
				return nil
			}},
		},
	}
	if err := runDAG(context.Background(), allDisabled, &bytes.Buffer{}); err != nil {
		t.Fatalf("all-disabled DAG failed: %v", err)
	}

	var singleOut bytes.Buffer
	single := startupDAG{
		Nodes: []startupNode{
			{ID: "only", Order: 1, Enabled: true, Run: func(_ context.Context, out *nodeBuffer) error {
				out.Println("single-node")
				return nil
			}},
		},
	}
	if err := runDAG(context.Background(), single, &singleOut); err != nil {
		t.Fatalf("single-node DAG failed: %v", err)
	}
	if singleOut.String() != "single-node\n" {
		t.Fatalf("single-node output = %q, want %q", singleOut.String(), "single-node\n")
	}

	var depOut bytes.Buffer
	disabledDepRan := false
	withDisabledDep := startupDAG{
		Nodes: []startupNode{
			{ID: "disabled", Order: 1, Enabled: false, Run: func(context.Context, *nodeBuffer) error {
				disabledDepRan = true
				return nil
			}},
			{ID: "downstream", Order: 2, Deps: []string{"disabled"}, Enabled: true, Run: func(_ context.Context, out *nodeBuffer) error {
				out.Println("downstream-ok")
				return nil
			}},
		},
	}
	if err := runDAG(context.Background(), withDisabledDep, &depOut); err != nil {
		t.Fatalf("DAG with disabled dep failed: %v", err)
	}
	if disabledDepRan {
		t.Fatal("disabled dependency ran unexpectedly")
	}
	if depOut.String() != "downstream-ok\n" {
		t.Fatalf("downstream output = %q, want %q", depOut.String(), "downstream-ok\n")
	}
}

func TestStartupDAGParallelOverlapAndBound(t *testing.T) {
	entered := make(chan string, 2)
	release := make(chan struct{})

	var out bytes.Buffer
	dag := startupDAG{
		Nodes: []startupNode{
			{
				ID:      "second",
				Order:   20,
				Enabled: true,
				Run: func(ctx context.Context, buf *nodeBuffer) error {
					entered <- "second"
					select {
					case <-release:
					case <-ctx.Done():
						return ctx.Err()
					}
					buf.Println("second-line")
					return nil
				},
			},
			{
				ID:      "first",
				Order:   10,
				Enabled: true,
				Run: func(ctx context.Context, buf *nodeBuffer) error {
					entered <- "first"
					select {
					case <-release:
					case <-ctx.Done():
						return ctx.Err()
					}
					buf.Println("first-line")
					return nil
				},
			},
		},
	}

	done := make(chan error, 1)
	go func() {
		done <- runDAG(context.Background(), dag, &out)
	}()

	// Both nodes must enter concurrently before either is released.
	<-entered
	<-entered
	close(release)

	if err := <-done; err != nil {
		t.Fatalf("runDAG failed: %v", err)
	}
	// Output must still flush in ascending Order regardless of completion order.
	want := "first-line\nsecond-line\n"
	if out.String() != want {
		t.Fatalf("output = %q, want %q", out.String(), want)
	}

	// Verify MaxParallel bounds active goroutines.
	var active atomic.Int32
	var maxSeen atomic.Int32
	bounded := startupDAG{
		MaxParallel: 2,
		Nodes:       make([]startupNode, 5),
	}
	gate := make(chan struct{})
	twoActive := make(chan struct{})
	var signalled atomic.Bool
	for i := range bounded.Nodes {
		id := fmt.Sprintf("n%d", i)
		bounded.Nodes[i] = startupNode{
			ID:      id,
			Order:   i,
			Enabled: true,
			Run: func(ctx context.Context, _ *nodeBuffer) error {
				cur := active.Add(1)
				for {
					prev := maxSeen.Load()
					if cur <= prev || maxSeen.CompareAndSwap(prev, cur) {
						break
					}
				}
				if cur == 2 && signalled.CompareAndSwap(false, true) {
					close(twoActive)
				}
				select {
				case <-gate:
				case <-ctx.Done():
				}
				active.Add(-1)
				return nil
			},
		}
	}
	boundedDone := make(chan error, 1)
	go func() {
		boundedDone <- runDAG(context.Background(), bounded, nil)
	}()
	<-twoActive
	close(gate)
	if err := <-boundedDone; err != nil {
		t.Fatalf("bounded runDAG failed: %v", err)
	}
	if got := maxSeen.Load(); got > 2 {
		t.Fatalf("max concurrent nodes = %d, want <= 2", got)
	}
}

func TestStartupDAGDependencyOrder(t *testing.T) {
	var mu sync.Mutex
	var events []string
	record := func(s string) {
		mu.Lock()
		defer mu.Unlock()
		events = append(events, s)
	}

	dag := startupDAG{
		Nodes: []startupNode{
			{ID: "d", Order: 40, Deps: []string{"b", "c"}, Enabled: true, Run: func(context.Context, *nodeBuffer) error {
				record("d")
				return nil
			}},
			{ID: "b", Order: 20, Deps: []string{"a"}, Enabled: true, Run: func(context.Context, *nodeBuffer) error {
				record("b")
				return nil
			}},
			{ID: "c", Order: 30, Deps: []string{"a"}, Enabled: true, Run: func(context.Context, *nodeBuffer) error {
				record("c")
				return nil
			}},
			{ID: "a", Order: 10, Enabled: true, Run: func(context.Context, *nodeBuffer) error {
				record("a")
				return nil
			}},
		},
	}

	if err := runDAG(context.Background(), dag, nil); err != nil {
		t.Fatalf("runDAG failed: %v", err)
	}
	if len(events) != 4 || events[0] != "a" || events[3] != "d" {
		t.Fatalf("unexpected execution order: %v", events)
	}
}

func TestStartupDAGRefusalPrecedenceAndOutputOrder(t *testing.T) {
	errEarly := errors.New("early failure")
	errLate := errors.New("late failure")

	t.Run("lowest order non-cancel error wins and suppresses later buffers", func(t *testing.T) {
		lateFailed := make(chan struct{})
		earlyReady := make(chan struct{})

		var out bytes.Buffer
		dag := startupDAG{
			Nodes: []startupNode{
				{
					ID:      "n10",
					Order:   10,
					Enabled: true,
					Run: func(ctx context.Context, buf *nodeBuffer) error {
						buf.Println("n10-disclosure")
						close(earlyReady)
						<-lateFailed
						return errEarly
					},
				},
				{
					ID:      "n20",
					Order:   20,
					Enabled: true,
					Run: func(ctx context.Context, buf *nodeBuffer) error {
						buf.Println("n20-noise")
						<-ctx.Done()
						return fmt.Errorf("cancelled sibling: %w", ctx.Err())
					},
				},
				{
					ID:      "n30",
					Order:   30,
					Enabled: true,
					Run: func(ctx context.Context, buf *nodeBuffer) error {
						<-earlyReady
						buf.Println("n30-late-error")
						close(lateFailed)
						return errLate
					},
				},
			},
		}

		err := runDAG(context.Background(), dag, &out)
		if !errors.Is(err, errEarly) {
			t.Fatalf("got error %v, want %v", err, errEarly)
		}
		if out.String() != "n10-disclosure\n" {
			t.Fatalf("output = %q, want only n10 buffer", out.String())
		}
	})

	t.Run("derived context.Canceled on lower-order sibling loses to real failure", func(t *testing.T) {
		n10Entered := make(chan struct{})
		var out bytes.Buffer
		dag := startupDAG{
			Nodes: []startupNode{
				{
					ID:      "n10",
					Order:   10,
					Enabled: true,
					Run: func(ctx context.Context, buf *nodeBuffer) error {
						buf.Println("n10-ok-prefix")
						close(n10Entered)
						<-ctx.Done()
						return fmt.Errorf("aborted: %w", ctx.Err())
					},
				},
				{
					ID:      "n20",
					Order:   20,
					Enabled: true,
					Run: func(ctx context.Context, buf *nodeBuffer) error {
						<-n10Entered
						buf.Println("n20-real-failure")
						return errLate
					},
				},
				{
					ID:      "n30",
					Order:   30,
					Enabled: true,
					Run: func(ctx context.Context, buf *nodeBuffer) error {
						buf.Println("n30-suppressed")
						<-ctx.Done()
						return ctx.Err()
					},
				},
			},
		}

		err := runDAG(context.Background(), dag, &out)
		if !errors.Is(err, errLate) {
			t.Fatalf("got error %v, want %v", err, errLate)
		}
		want := "n10-ok-prefix\nn20-real-failure\n"
		if out.String() != want {
			t.Fatalf("output = %q, want %q", out.String(), want)
		}
	})
}

func TestStartupDAGPanicRecoveryAndNoLeakedGoroutines(t *testing.T) {
	siblingExited := make(chan struct{})
	siblingEntered := make(chan struct{})

	dag := startupDAG{
		Nodes: []startupNode{
			{
				ID:      "panicker",
				Order:   10,
				Enabled: true,
				Run: func(context.Context, *nodeBuffer) error {
					<-siblingEntered
					panic("boom")
				},
			},
			{
				ID:      "sibling",
				Order:   20,
				Enabled: true,
				Run: func(ctx context.Context, _ *nodeBuffer) error {
					defer close(siblingExited)
					close(siblingEntered)
					<-ctx.Done()
					return ctx.Err()
				},
			},
		},
	}

	err := runDAG(context.Background(), dag, nil)
	if err == nil || !strings.Contains(err.Error(), "panicked") || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("expected panic error, got %v", err)
	}
	select {
	case <-siblingExited:
	default:
		t.Fatal("runDAG returned before sibling goroutine exited")
	}
}

func TestStartupDAGParentCancellationWaitsForExit(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	entered := make(chan struct{}, 2)
	exited := make(chan struct{}, 2)

	dag := startupDAG{
		Nodes: []startupNode{
			{
				ID:      "a",
				Order:   10,
				Enabled: true,
				Run: func(ctx context.Context, _ *nodeBuffer) error {
					defer func() { exited <- struct{}{} }()
					entered <- struct{}{}
					<-ctx.Done()
					return ctx.Err()
				},
			},
			{
				ID:      "b",
				Order:   20,
				Enabled: true,
				Run: func(ctx context.Context, _ *nodeBuffer) error {
					defer func() { exited <- struct{}{} }()
					entered <- struct{}{}
					<-ctx.Done()
					return ctx.Err()
				},
			},
		},
	}

	done := make(chan error, 1)
	go func() {
		done <- runDAG(ctx, dag, nil)
	}()

	<-entered
	<-entered
	cancel()

	err := <-done
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got error %v, want context.Canceled", err)
	}
	if len(exited) != 2 {
		t.Fatalf("exited count = %d, want 2 before runDAG returned", len(exited))
	}
}

func TestStartupDAGSingleNodePreCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	var ran atomic.Bool
	var out bytes.Buffer
	dag := startupDAG{
		Nodes: []startupNode{
			{
				ID:      "only",
				Order:   10,
				Enabled: true,
				Run: func(context.Context, *nodeBuffer) error {
					ran.Store(true)
					return nil
				},
			},
		},
	}

	err := runDAG(ctx, dag, &out)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got error %v, want context.Canceled", err)
	}
	if ran.Load() {
		t.Fatal("single enabled node ran despite pre-cancelled context")
	}
	if out.Len() != 0 {
		t.Fatalf("expected no output on pre-cancelled context, got %q", out.String())
	}
}

// fixedClock is a coordinator clock that never advances, so every elapsed time is 0.0s.
func fixedClock() time.Time { return time.Unix(1_000_000, 0) }

// TestProgressCoordinatorHeartbeatOffTerminal drives the coordinator's clock by hand: off a terminal
// an active step writes a heartbeat with its elapsed time once every heartbeat interval, and its
// result line carries the time it took.
func TestProgressCoordinatorHeartbeatOffTerminal(t *testing.T) {
	var nowNs atomic.Int64
	nowNs.Store(time.Unix(1_000_000, 0).UnixNano())
	clock := func() time.Time { return time.Unix(0, nowNs.Load()) }
	tick := make(chan time.Time)
	var buf syncBuffer
	coord := newProgressCoordinator(&buf, progress.Config{Live: false, Now: clock, Tick: tick, Heartbeat: 15 * time.Second})

	coord.Start("img", 10, "Loading image")
	nowNs.Add(int64(14 * time.Second))
	tick <- clock() // before the interval: no heartbeat yet
	nowNs.Add(int64(time.Second))
	tick <- clock() // at the interval: one heartbeat
	coord.Close()   // waits for the timer to finish that tick before the row ends
	coord.Done("img", "done")

	got := buf.String()
	want := "Loading image…\n  Loading image… (15.0s)\nLoading image: done (15.0s)\n"
	if got != want {
		t.Fatalf("heartbeat output = %q, want %q", got, want)
	}
}

// TestProgressCoordinatorFailNamesLogOffTerminal pins a failed logged step's result line off a
// terminal: its elapsed time from the injected clock, and the log path the caller names in the reason.
func TestProgressCoordinatorFailNamesLogOffTerminal(t *testing.T) {
	var nowNs atomic.Int64
	nowNs.Store(time.Unix(1_000_000, 0).UnixNano())
	clock := func() time.Time { return time.Unix(0, nowNs.Load()) }
	var buf syncBuffer
	coord := newProgressCoordinator(&buf, progress.Config{Live: false, Now: clock, Tick: make(chan time.Time)})
	coord.Start("build", 10, "Building fork")
	nowNs.Add(int64(2500 * time.Millisecond))
	coord.Fail("build", "see /ws/.yolo/logs/build.log")
	coord.Close()
	want := "Building fork: failed (see /ws/.yolo/logs/build.log, 2.5s)\n"
	if !strings.HasSuffix(buf.String(), want) {
		t.Fatalf("fail output = %q, want suffix %q", buf.String(), want)
	}
}

func TestProgressCoordinatorTTYAndNonTTY(t *testing.T) {
	t.Run("non-TTY emits plain milestones without ANSI", func(t *testing.T) {
		var buf syncBuffer
		coord := newProgressCoordinator(&buf, progress.Config{Live: false, Now: fixedClock})

		var wg sync.WaitGroup
		for i := 0; i < 3; i++ {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				id := fmt.Sprintf("node-%d", idx)
				label := fmt.Sprintf("Step %d", idx)
				coord.Start(id, idx*10, label)
				coord.Update(id, "working")
				coord.Done(id, "done")
			}(i)
		}
		wg.Wait()
		_, _ = coord.Writer().Write([]byte("persistent line\n"))
		coord.Close()

		got := buf.String()
		if strings.Contains(got, "\r") || strings.Contains(got, "\x1b") {
			t.Fatalf("non-TTY output contained control escapes: %q", got)
		}
		if !strings.Contains(got, "Step 0…\n") || !strings.Contains(got, "Step 0: done (0.0s)\n") {
			t.Fatalf("non-TTY output missing milestones: %q", got)
		}
		if !strings.Contains(got, "persistent line\n") {
			t.Fatalf("non-TTY output missing persistent write: %q", got)
		}
	})

	t.Run("TTY redraws in canonical order and keeps redraws out of log", func(t *testing.T) {
		var term, log syncBuffer
		tee := teeLog{w: &term, log: &log}
		coord := newProgressCoordinator(tee, progress.Config{
			Live:  true,
			Width: func() int { return 80 },
			Now:   fixedClock,
		})

		// Start higher-order node first, then lower-order node; TTY frame must order them canonically.
		coord.Start("img", 20, "Loading image")
		coord.Start("fork", 10, "Building forks")
		coord.Update("img", "layer 1")
		coord.Done("fork", "done")
		coord.SetPanelActive(true)
		coord.SetPanelActive(false)
		coord.Fail("img", "bad ref")
		coord.Close()

		termOut := term.String()
		idxFork := strings.LastIndex(termOut, "Building forks…")
		idxImg := strings.LastIndex(termOut, "Loading image… layer 1")
		if idxFork == -1 || idxImg == -1 {
			t.Fatalf("TTY output missing expected frames: %q", termOut)
		}
		// In the two-row frame before fork finished, Building forks precedes Loading image.
		frameIdx := strings.Index(termOut, "Building forks… (0.0s)\nLoading image… (0.0s)")
		if frameIdx == -1 {
			t.Fatalf("TTY output did not render rows in canonical Order: %q", termOut)
		}
		if strings.Contains(log.String(), "\r") || strings.Contains(log.String(), "\x1b") {
			t.Fatalf("launch.log received transient TTY escapes: %q", log.String())
		}
		if !strings.Contains(log.String(), "Building forks: done (0.0s)\n") {
			t.Fatalf("launch.log missing done line: %q", log.String())
		}
		if !strings.Contains(log.String(), "Loading image: failed (bad ref, 0.0s)\n") {
			t.Fatalf("launch.log missing fail line: %q", log.String())
		}
	})

	t.Run("TTY truncation counts runes and preserves valid UTF-8", func(t *testing.T) {
		// "Loading… a" is 10 runes (12 UTF-8 bytes because "…" is 3 bytes).
		var termExact syncBuffer
		coordExact := newProgressCoordinator(&termExact, progress.Config{
			Live:  true,
			Width: func() int { return 17 },
			Now:   fixedClock,
		})
		coordExact.Start("exact", 10, "Loading")
		coordExact.Update("exact", "a")
		coordExact.Close()
		if !utf8.ValidString(termExact.String()) {
			t.Fatalf("exact-width TTY output is invalid UTF-8: %q", termExact.String())
		}
		if !strings.Contains(termExact.String(), "Loading… a (0.0s)") {
			t.Fatalf("expected 10-rune line not to be truncated at width 10, got %q", termExact.String())
		}

		// At width 9, "Loading… a" (10 runes) must truncate to 9 runes ("Loading……"),
		// whereas byte slicing at 8 would split "…" mid-sequence.
		var termSplit syncBuffer
		coordSplit := newProgressCoordinator(&termSplit, progress.Config{
			Live:  true,
			Width: func() int { return 9 },
			Now:   fixedClock,
		})
		coordSplit.Start("split", 10, "Loading")
		coordSplit.Update("split", "a")
		coordSplit.Close()
		if !utf8.ValidString(termSplit.String()) {
			t.Fatalf("truncated TTY output is invalid UTF-8: %q", termSplit.String())
		}
		if !strings.Contains(termSplit.String(), "Loading……") {
			t.Fatalf("expected rune-truncated prefix %q in %q", "Loading……", termSplit.String())
		}

		// At width 6, "Loading…" (8 runes) must truncate to 6 runes ("Loadi…") and
		// "αβγδε…" (6 runes, 13 bytes) must not be truncated or mid-rune sliced.
		var termNarrow syncBuffer
		coordNarrow := newProgressCoordinator(&termNarrow, progress.Config{
			Live:  true,
			Width: func() int { return 6 },
		})
		coordNarrow.Start("narrow", 10, "Loading")
		coordNarrow.Start("mb", 20, "αβγδε")
		coordNarrow.Close()

		got := termNarrow.String()
		if !utf8.ValidString(got) {
			t.Fatalf("truncated TTY output is invalid UTF-8: %q", got)
		}
		if !strings.Contains(got, "Loadi…") {
			t.Fatalf("expected rune-truncated prefix %q in %q", "Loadi…", got)
		}
		if !strings.Contains(got, "αβγδε…") {
			t.Fatalf("expected 6-rune multi-byte line %q not to be mid-rune sliced in %q", "αβγδε…", got)
		}
	})
}
