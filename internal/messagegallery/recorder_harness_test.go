package messagegallery

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/progress"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
)

// Compile-time check that StreamWriter satisfies progress.TransientWriter.
var _ progress.TransientWriter = (*StreamWriter)(nil)

func testSyncEntry(w io.Writer, rec *Recorder) {
	// Calls through richtext.Printer (plumbing) -> emitter should be testSyncEntry, not richtext.
	pr := richtext.Printer{W: w, Color: true}
	pr.Print("[bold]Before spawn[/bold]")
	rec.Mark("spawn")
	fmt.Fprintln(w, "After spawn")
	if tw, ok := w.(progress.TransientWriter); ok {
		_, _ = tw.WriteTransient([]byte("\rredraw"))
	}
}

func testDirectHelper(w io.Writer) {
	fmt.Fprintln(w, "Helper line")
}

func TestRecorderSkipsPlumbingAndEnforcesSyncAndStage1(t *testing.T) {
	root, err := FindModuleRoot()
	if err != nil {
		t.Fatal(err)
	}

	// 1. Sync caller through richtext.Printer plumbing.
	rec := NewRecorder(RecorderConfig{
		RepoRoot:      root,
		Entry:         "testSyncEntry",
		EvidenceClass: EvidenceCaller,
		Stage:         1,
	})
	rec.allowTestProductionFrames = true
	sw := rec.Writer(StreamStderr)
	testSyncEntry(sw, rec)

	if errs := rec.Errors(); len(errs) != 0 {
		t.Fatalf("unexpected recorder errors: %v", errs)
	}
	segs := rec.Segments()
	if len(segs) != 3 {
		t.Fatalf("got %d segments, want 3", len(segs))
	}
	if segs[0].Emitter != "messagegallery.testSyncEntry" {
		t.Fatalf("expected emitter messagegallery.testSyncEntry (skipping richtext), got %q", segs[0].Emitter)
	}
	if segs[0].Attribution != AttrSync || segs[0].Transient {
		t.Fatalf("unexpected segs[0]: %+v", segs[0])
	}
	if !segs[2].Transient {
		t.Fatalf("expected WriteTransient segment to have Transient=true")
	}
	if segs[0].EmitSite == nil || segs[0].EmitSite.CallForm != "richtext.Printer.Print" {
		t.Fatalf("expected EmitSite richtext.Printer.Print, got %+v", segs[0].EmitSite)
	}

	// 2. Direct helper call claiming caller must fail (B2).
	recHelper := NewRecorder(RecorderConfig{
		RepoRoot:      root,
		Entry:         "testSyncEntry",
		EvidenceClass: EvidenceCaller,
		Stage:         1,
	})
	recHelper.allowTestProductionFrames = true
	testDirectHelper(recHelper.Writer(StreamStderr))
	if errs := recHelper.Errors(); len(errs) == 0 || !strings.Contains(errs[0].Error(), "not on stack") {
		t.Fatalf("expected entry-not-on-stack error for direct helper call, got: %v", errs)
	}

	// 3. Driven segment via AdvanceClock must be rejected in Stage 1 (B16), accepted in Stage 2.
	recDriven1 := NewRecorder(RecorderConfig{
		RepoRoot:      root,
		Entry:         "testSyncEntry",
		EvidenceClass: EvidenceCaller,
		Stage:         1,
	})
	recDriven1.allowTestProductionFrames = true
	recDriven1.AdvanceClock(100, func() {
		fmt.Fprintln(recDriven1.Writer(StreamStderr), "tick")
	})
	if errs := recDriven1.Errors(); len(errs) == 0 || !strings.Contains(errs[0].Error(), "stage 1 accepts sync segments only") {
		t.Fatalf("expected Stage 1 rejection for driven segment, got: %v", errs)
	}

	recDriven2 := NewRecorder(RecorderConfig{
		RepoRoot:      root,
		Entry:         "testSyncEntry",
		EvidenceClass: EvidenceCaller,
		Stage:         2,
	})
	recDriven2.allowTestProductionFrames = true
	recDriven2.AdvanceClock(500, func() {
		fmt.Fprintln(recDriven2.Writer(StreamStderr), "tick")
	})
	if errs := recDriven2.Errors(); len(errs) != 0 {
		t.Fatalf("expected Stage 2 driven segment to succeed, got: %v", errs)
	}
	if got := recDriven2.Segments()[0].Attribution; got != AttrDriven {
		t.Fatalf("expected AttrDriven, got %q", got)
	}

	// 4. Test-started goroutine is rejected (B12), and production async goroutine is rejected in Stage 1 (B16).
	recTestAsync := NewRecorder(RecorderConfig{
		RepoRoot:      root,
		Entry:         "testSyncEntry",
		EvidenceClass: EvidenceCaller,
		Stage:         2,
	})
	done0 := make(chan struct{})
	go func() {
		defer close(done0)
		fmt.Fprintln(recTestAsync.Writer(StreamStderr), "test async line")
	}()
	<-done0
	if errs := recTestAsync.Errors(); len(errs) == 0 || !strings.Contains(errs[0].Error(), "not on stack") {
		t.Fatalf("expected test-async rejection, got: %v", errs)
	}

	recAsync1 := NewRecorder(RecorderConfig{
		RepoRoot:      root,
		Entry:         "testSyncEntry",
		EvidenceClass: EvidenceCaller,
		Stage:         1,
	})
	recAsync1.allowTestProductionFrames = true
	done := make(chan struct{})
	go func() {
		defer close(done)
		fmt.Fprintln(recAsync1.Writer(StreamStderr), "async line")
	}()
	<-done
	if errs := recAsync1.Errors(); len(errs) == 0 || !strings.Contains(errs[0].Error(), "stage 1 accepts sync segments only") {
		t.Fatalf("expected Stage 1 rejection for async segment, got: %v", errs)
	}
}

func TestRequiredFactsBeforeMarkAndNextStep(t *testing.T) {
	v := Variant{
		Name:    "default",
		Outcome: OutcomeRefuses,
		Segments: []Segment{
			{Stream: StreamStderr, Text: "\x1b[1mHost access:\x1b[0m /home/dev/code/app\n"},
			{Stream: StreamStderr, Text: "Next: yolo allow --root /home/dev/code/app\n"},
		},
		Marks: []Mark{
			{Name: "spawn", SegmentIndex: 1},
		},
	}

	// Fact present before mark "spawn" passes.
	if err := CheckRequiredFacts([]RequiredFact{
		{Description: "host access before spawn", Substring: "Host access:", BeforeMark: "spawn"},
		{Description: "next step", Substring: "yolo allow", NextStep: true},
	}, v); err != nil {
		t.Fatalf("expected required facts to pass, got: %v", err)
	}

	// Fact present only AFTER mark "spawn" must fail (B3).
	if err := CheckRequiredFacts([]RequiredFact{
		{Description: "next step before spawn", Substring: "yolo allow", BeforeMark: "spawn"},
	}, v); err == nil || !strings.Contains(err.Error(), "before mark \"spawn\"") {
		t.Fatalf("expected before-mark failure, got: %v", err)
	}
}

func TestScrubEnvDoesNotMutateOuterShellEnv(t *testing.T) {
	// Set sentinel vars in this outer test, then run a subtest that calls ScrubEnv.
	t.Setenv("HOME", "/outer/home")
	t.Setenv("GITHUB_TOKEN", "ghp_outertoken1234567890")
	t.Setenv("MY_CUSTOM_API_KEY", "sk-outerkey1234567890")

	t.Run("scrubbed", func(t *testing.T) {
		env := ScrubEnv(t)
		if os.Getenv("HOME") != env.HomeDir {
			t.Fatalf("HOME = %q, want %q", os.Getenv("HOME"), env.HomeDir)
		}
		if os.Getenv("PATH") != env.EmptyPathDir {
			t.Fatalf("PATH = %q, want %q", os.Getenv("PATH"), env.EmptyPathDir)
		}
		if os.Getenv("GITHUB_TOKEN") != "" || os.Getenv("MY_CUSTOM_API_KEY") != "" {
			t.Fatalf("credential vars were not cleared")
		}
		for _, k := range []string{"YOLO_NO_AUTO_CAPTURE", "YOLO_NO_PROGRAM_READINESS", "YOLO_NO_UPDATE_CHECK"} {
			if os.Getenv(k) != "1" {
				t.Fatalf("%s = %q, want 1", k, os.Getenv(k))
			}
		}
	})

	// Outer env must be restored intact (D8).
	if os.Getenv("HOME") != "/outer/home" {
		t.Fatalf("outer HOME mutated: %q", os.Getenv("HOME"))
	}
	if os.Getenv("GITHUB_TOKEN") != "ghp_outertoken1234567890" {
		t.Fatalf("outer GITHUB_TOKEN mutated")
	}
}

func TestFixtureTreeDiffAndFakeExecChecks(t *testing.T) {
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "keep.txt"), []byte("v1"), 0o644); err != nil {
		t.Fatal(err)
	}
	before, err := SnapshotTree(tmp)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "unexpected.txt"), []byte("bad"), 0o644); err != nil {
		t.Fatal(err)
	}
	after, err := SnapshotTree(tmp)
	if err != nil {
		t.Fatal(err)
	}

	diff := DiffTree(before, after)
	if err := CheckAllowedFiles(diff, []string{"keep.txt"}); err == nil || !strings.Contains(err.Error(), "unexpected.txt") {
		t.Fatalf("expected undeclared file error, got: %v", err)
	}
	if err := CheckAllowedFiles(diff, []string{"unexpected.txt"}); err != nil {
		t.Fatalf("expected declared file to pass, got: %v", err)
	}

	execLog := &FakeExec{}
	execLog.Record("podman", "ps")
	if err := CheckAllowedCommands(execLog.Commands(), nil); err == nil || !strings.Contains(err.Error(), "podman ps") {
		t.Fatalf("expected undeclared command error, got: %v", err)
	}
	if err := CheckAllowedCommands(execLog.Commands(), []string{"podman ps"}); err != nil {
		t.Fatalf("expected declared command to pass, got: %v", err)
	}
}

func TestCaptureCompareAndUpdateFlow(t *testing.T) {
	tmpRoot := t.TempDir()
	s := Scenario{
		ID:            "uncovered-sample",
		Title:         "Uncovered sample",
		Domain:        "scope",
		Story:         "Demonstrates compare and update flow.",
		OwnerPackage:  "internal/messagegallery",
		OwnerTest:     "TestCaptureCompareAndUpdateFlow",
		Entry:         "sample.Entry",
		EvidenceClass: EvidenceCaller,
		Support:       SupportSupported,
		Uncovered:     &Uncovered{Reason: "no writer seam"},
	}

	// Update mode writes the capture file.
	t.Setenv(UpdateEnv, "1")
	RunScenarioWithRoot(t, tmpRoot, s)

	capFile := CapturePath(tmpRoot, s.Domain, s.ID)
	if _, err := os.Stat(capFile); err != nil {
		t.Fatalf("expected capture file to be written: %v", err)
	}

	// Compare mode passes against the written capture.
	t.Setenv(UpdateEnv, "")
	RunScenarioWithRoot(t, tmpRoot, s)
}
