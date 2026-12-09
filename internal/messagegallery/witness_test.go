package messagegallery

import (
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/progress"
)

func prodWitnessedEntry(w io.Writer, rec *Recorder, runAsync bool) {
	fmt.Fprintln(w, "Starting step")
	rec.Mark("step-started")
	if runAsync {
		done := make(chan struct{})
		go func() {
			defer close(done)
			prodPumpWrite(w)
		}()
		<-done
	}
}

func prodPumpWrite(w io.Writer) {
	fmt.Fprintln(w, "Async pump output")
}

func prodClockRedraw(w io.Writer) {
	fmt.Fprintln(w, "Driven redraw")
}

func testDirectRedrawHelper(w io.Writer) {
	fmt.Fprintln(w, "Direct test redraw")
}

func TestWitnessAcceptsValidDrivenAndAsyncCallerSegments(t *testing.T) {
	root, err := FindModuleRoot()
	if err != nil {
		t.Fatal(err)
	}

	// A6: Valid witnessed async segment on exclusive writer.
	t.Run("async_witnessed_A6", func(t *testing.T) {
		rec := NewRecorder(RecorderConfig{
			RepoRoot:      root,
			Entry:         "prodWitnessedEntry",
			EvidenceClass: EvidenceCaller,
			Stage:         2,
			WitnessMark:   "step-started",
		})
		rec.allowTestProductionFrames = true

		w := rec.Writer(StreamStderr)
		prodWitnessedEntry(w, rec, true)

		if errs := rec.Errors(); len(errs) != 0 {
			t.Fatalf("unexpected recorder errors: %v", errs)
		}
		if err := rec.ValidateAndBindWitnesses("step-started"); err != nil {
			t.Fatalf("expected valid witnessed async segment, got: %v", err)
		}
		segs := rec.Segments()
		if len(segs) != 2 {
			t.Fatalf("got %d segments, want 2", len(segs))
		}
		if segs[0].Attribution != AttrSync || segs[0].WitnessMark != "" {
			t.Fatalf("unexpected sync segment: %+v", segs[0])
		}
		if segs[1].Attribution != AttrAsync || segs[1].WitnessMark != "step-started" {
			t.Fatalf("expected AttrAsync witnessed by step-started, got: %+v", segs[1])
		}
	})

	// B14: Valid witnessed driven segment via AdvanceClock on exclusive writer.
	t.Run("driven_witnessed_B14", func(t *testing.T) {
		rec := NewRecorder(RecorderConfig{
			RepoRoot:      root,
			Entry:         "prodWitnessedEntry",
			EvidenceClass: EvidenceCaller,
			Stage:         2,
			WitnessMark:   "step-started",
		})
		rec.allowTestProductionFrames = true

		w := rec.Writer(StreamStderr)
		prodWitnessedEntry(w, rec, false)
		rec.AdvanceClock(int64(time.Second), func() {
			prodClockRedraw(w)
		})

		if errs := rec.Errors(); len(errs) != 0 {
			t.Fatalf("unexpected recorder errors: %v", errs)
		}
		if err := rec.ValidateAndBindWitnesses("step-started"); err != nil {
			t.Fatalf("expected valid witnessed driven segment, got: %v", err)
		}
		segs := rec.Segments()
		if len(segs) != 2 {
			t.Fatalf("got %d segments, want 2", len(segs))
		}
		if segs[1].Attribution != AttrDriven || segs[1].WitnessMark != "step-started" {
			t.Fatalf("expected AttrDriven witnessed by step-started, got: %+v", segs[1])
		}
		if segs[1].ClockOffsetNS != int64(time.Second) {
			t.Fatalf("expected ClockOffsetNS=%d, got %d", time.Second, segs[1].ClockOffsetNS)
		}
	})

	// Non-exclusive (shared) writer must be rejected even with a valid witness mark.
	t.Run("non_exclusive_writer_rejected", func(t *testing.T) {
		rec := NewRecorder(RecorderConfig{
			RepoRoot:      root,
			Entry:         "prodWitnessedEntry",
			EvidenceClass: EvidenceCaller,
			Stage:         2,
			WitnessMark:   "step-started",
		})
		rec.allowTestProductionFrames = true

		w := rec.SharedWriter(StreamStderr)
		prodWitnessedEntry(w, rec, true)

		err := rec.ValidateAndBindWitnesses("step-started")
		if err == nil || !strings.Contains(err.Error(), "exclusively") {
			t.Fatalf("expected exclusive-writer rejection, got: %v", err)
		}
	})
}

func TestWitnessRejectsUnwitnessedPumpOnlyCallerAndLabelsHelperB11(t *testing.T) {
	root, err := FindModuleRoot()
	if err != nil {
		t.Fatal(err)
	}

	// B11: Unwitnessed pump-only scenario claiming caller must fail red.
	recCaller := NewRecorder(RecorderConfig{
		RepoRoot:      root,
		Entry:         "prodWitnessedEntry",
		EvidenceClass: EvidenceCaller,
		Stage:         2,
	})
	recCaller.allowTestProductionFrames = true
	recCaller.AdvanceClock(100, func() {
		prodClockRedraw(recCaller.Writer(StreamStderr))
	})
	if errs := recCaller.Errors(); len(errs) != 0 {
		t.Fatalf("unexpected recorder errors: %v", errs)
	}
	err = recCaller.ValidateAndBindWitnesses("")
	if err == nil || !strings.Contains(err.Error(), PumpOnlyLabel) {
		t.Fatalf("expected unwitnessed pump-only caller rejection naming %q, got: %v", PumpOnlyLabel, err)
	}

	// B11: Same pump-only scenario registered as helper succeeds and is labelled "pump only".
	s := Scenario{
		ID:            "pump-only-helper-test",
		Title:         "Pump only helper",
		Domain:        "progress",
		Story:         "Standalone pump helper",
		OwnerPackage:  "internal/messagegallery",
		OwnerTest:     "TestWitnessRejectsUnwitnessedPumpOnlyCallerAndLabelsHelperB11",
		Entry:         "prodWitnessedEntry",
		EvidenceClass: EvidenceHelper,
		Supplements:   "uncovered",
		Support:       SupportSynthetic,
		Stage:         2,
		Variants: []VariantSpec{
			{
				Name:  "default",
				Width: 80,
				Run: func(v *VariantContext) (string, error) {
					v.Recorder.allowTestProductionFrames = true
					v.Recorder.AdvanceClock(100, func() {
						prodClockRedraw(v.Stderr)
					})
					return OutcomeProceeds, nil
				},
			},
		},
	}
	cap, err := ExecuteScenario(t, root, s)
	if err != nil {
		t.Fatalf("expected pump-only helper scenario to succeed, got: %v", err)
	}
	if cap.HelperLabel != PumpOnlyLabel {
		t.Fatalf("HelperLabel = %q, want %q", cap.HelperLabel, PumpOnlyLabel)
	}
}

func TestWitnessRejectsTestStartedPumpGoroutineB12(t *testing.T) {
	root, err := FindModuleRoot()
	if err != nil {
		t.Fatal(err)
	}

	rec := NewRecorder(RecorderConfig{
		RepoRoot:      root,
		Entry:         "prodWitnessedEntry",
		EvidenceClass: EvidenceCaller,
		Stage:         2,
		WitnessMark:   "step-started",
	})
	// allowTestProductionFrames is false (the production package behavior):
	// a goroutine started by the test has a *_test.go frame on its stack.
	done := make(chan struct{})
	go func() {
		defer close(done)
		fmt.Fprintln(rec.Writer(StreamStderr), "test-started pump")
	}()
	<-done

	errs := rec.Errors()
	if len(errs) == 0 || !strings.Contains(errs[0].Error(), "not on stack") {
		t.Fatalf("expected test-started pump goroutine to fail red, got: %v", errs)
	}
}

func TestWitnessRejectsMissingEntryOrAfterSegmentMarkB13(t *testing.T) {
	root, err := FindModuleRoot()
	if err != nil {
		t.Fatal(err)
	}

	// 1. Mark recorded without entry on stack fails red.
	t.Run("mark_without_entry_on_stack", func(t *testing.T) {
		rec := NewRecorder(RecorderConfig{
			RepoRoot:      root,
			Entry:         "prodWitnessedEntry",
			EvidenceClass: EvidenceCaller,
			Stage:         2,
			WitnessMark:   "bad-mark",
		})
		rec.allowTestProductionFrames = true

		rec.Mark("bad-mark") // prodWitnessedEntry is NOT on stack
		rec.AdvanceClock(100, func() {
			prodClockRedraw(rec.Writer(StreamStderr))
		})

		err := rec.ValidateAndBindWitnesses("bad-mark")
		if err == nil || !strings.Contains(err.Error(), "without entry") {
			t.Fatalf("expected mark-without-entry rejection, got: %v", err)
		}
	})

	// 2. Mark recorded AFTER the segment fails red.
	t.Run("mark_recorded_after_segment", func(t *testing.T) {
		rec := NewRecorder(RecorderConfig{
			RepoRoot:      root,
			Entry:         "prodWitnessedEntry",
			EvidenceClass: EvidenceCaller,
			Stage:         2,
			WitnessMark:   "step-started",
		})
		rec.allowTestProductionFrames = true

		w := rec.Writer(StreamStderr)
		rec.AdvanceClock(100, func() {
			prodClockRedraw(w)
		})
		// Mark recorded after the driven segment.
		prodWitnessedEntry(w, rec, false)

		err := rec.ValidateAndBindWitnesses("step-started")
		if err == nil || !strings.Contains(err.Error(), "recorded after") {
			t.Fatalf("expected mark-after-segment rejection, got: %v", err)
		}
	})

	// 3. Mark never recorded fails red.
	t.Run("mark_not_recorded", func(t *testing.T) {
		rec := NewRecorder(RecorderConfig{
			RepoRoot:      root,
			Entry:         "prodWitnessedEntry",
			EvidenceClass: EvidenceCaller,
			Stage:         2,
			WitnessMark:   "missing-mark",
		})
		rec.allowTestProductionFrames = true

		rec.AdvanceClock(100, func() {
			prodClockRedraw(rec.Writer(StreamStderr))
		})

		err := rec.ValidateAndBindWitnesses("missing-mark")
		if err == nil || !strings.Contains(err.Error(), "was not recorded") {
			t.Fatalf("expected missing-mark rejection, got: %v", err)
		}
	})
}

func TestWitnessRejectsDirectTestRedrawOutsideClockDriverB15(t *testing.T) {
	root, err := FindModuleRoot()
	if err != nil {
		t.Fatal(err)
	}

	// 1. Test code calling production redraw directly without AdvanceClock fails red.
	t.Run("direct_call_without_clock_driver", func(t *testing.T) {
		rec := NewRecorder(RecorderConfig{
			RepoRoot:      root,
			Entry:         "prodWitnessedEntry",
			EvidenceClass: EvidenceCaller,
			Stage:         2,
			WitnessMark:   "step-started",
		})
		// allowTestProductionFrames is false, matching real package tests.
		testDirectRedrawHelper(rec.Writer(StreamStderr))

		errs := rec.Errors()
		if len(errs) == 0 || !strings.Contains(errs[0].Error(), "not on stack") {
			t.Fatalf("expected direct test redraw to fail red, got: %v", errs)
		}
	})

	// 2. Test code inside AdvanceClock calling redraw via a test frame (not directly
	// from clockDriverInvoke) fails red.
	t.Run("test_frame_between_clock_driver_and_redraw", func(t *testing.T) {
		rec := NewRecorder(RecorderConfig{
			RepoRoot:      root,
			Entry:         "prodWitnessedEntry",
			EvidenceClass: EvidenceCaller,
			Stage:         2,
			WitnessMark:   "step-started",
		})
		// allowTestProductionFrames is false: the closure passed to AdvanceClock is a *_test.go frame.
		rec.AdvanceClock(100, func() {
			testDirectRedrawHelper(rec.Writer(StreamStderr))
		})

		errs := rec.Errors()
		if len(errs) == 0 || !strings.Contains(errs[0].Error(), "instead of clock driver") {
			t.Fatalf("expected test-frame-below-clock-driver rejection, got: %v", errs)
		}
	})
}

func TestWitnessProgressBackgroundGoroutineAsync(t *testing.T) {
	root, err := FindModuleRoot()
	if err != nil {
		t.Fatal(err)
	}

	// Verify that a real internal/progress background goroutine emits AttrAsync
	// with zero test frames and resolves its emitter cleanly.
	rec := NewRecorder(RecorderConfig{
		RepoRoot:      root,
		Entry:         "progress.Config.Start",
		EvidenceClass: EvidenceHelper,
		Stage:         2,
	})
	now := time.Unix(1000, 0)
	tickCh := make(chan time.Time)

	line := progress.Config{
		Grace:     time.Second,
		Heartbeat: time.Second,
		Now:       func() time.Time { return now },
		Tick:      tickCh,
	}.Start(rec.Writer(StreamStderr), "Copying image")

	now = now.Add(2 * time.Second)
	tickCh <- now
	// Second unbuffered send blocks until the goroutine finishes processing the first tick.
	tickCh <- now

	if errs := rec.Errors(); len(errs) != 0 {
		line.Done("Copied image")
		t.Fatalf("unexpected recorder errors from progress goroutine: %v", errs)
	}
	segs := rec.Segments()
	line.Done("Copied image")
	if len(segs) == 0 {
		t.Fatalf("expected at least one segment from progress goroutine")
	}
	if segs[0].Attribution != AttrAsync {
		t.Fatalf("expected AttrAsync for progress background goroutine, got %q", segs[0].Attribution)
	}
}
