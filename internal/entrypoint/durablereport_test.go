package entrypoint

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/durable"
)

// THE LAUNCH LINE IS A STEP OF BOTH BOOTS, from the one table: the call site is the table
// entry, so deleting it, or excluding a boot from it, fails here — the durable dir is
// exported on podman, Apple Container and macos-user alike, and each prints its report.
func TestTheDurableReportIsAStepOfBothBoots(t *testing.T) {
	var step *bootStep
	for _, s := range bootSteps() {
		if s.name == "report_durable_dir" {
			s := s
			step = &s
		}
	}
	if step == nil {
		t.Fatal("the boot step table has no report_durable_dir: no launch reports the durable dir")
	}
	for _, target := range []bootTarget{bootContainer, bootDarwin} {
		if why := step.excludedFrom(target); why != "" {
			t.Errorf("the %s boot skips the durable report: %s", target, why)
		}
	}

	ws, dir := durableFixture(t)
	var stderr bytes.Buffer
	e := NewEnv(map[string]string{durable.EnvVar: dir})
	e.Workspace = ws
	e.Stderr = &stderr
	runSteps(&bootRun{e: e, target: bootContainer}, []bootStep{*step})
	if !strings.HasPrefix(stderr.String(), "Durable dir: 1 entry, 1 B — ") {
		t.Errorf("the step printed %q", stderr.String())
	}
}

// Worktrees made on the host record the host's spelling of the workspace; in the jail that
// is YOLO_HOST_DIR, and the report maps it to /workspace, so a live worktree is counted and a
// gone one outside the durable dir is reported as prunable.
func TestTheDurableReportMapsTheHostSpellingAndFindsGoneRegistrations(t *testing.T) {
	ws, dir := durableFixture(t)
	now := time.Date(2026, 9, 29, 0, 0, 0, 0, time.UTC)
	host := "/home/someone/code/proj"
	if err := os.MkdirAll(filepath.Join(dir, "worktrees", "land"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "worktrees", "land", ".git"), []byte("gitdir: x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	register := func(id, gitdir string) {
		admin := filepath.Join(ws, ".git", "worktrees", id)
		if err := os.MkdirAll(admin, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(admin, "gitdir"), []byte(gitdir+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		head := filepath.Join(admin, "HEAD")
		if err := os.WriteFile(head, []byte("ref: refs/heads/"+id+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(head, now.Add(-3*24*time.Hour), now.Add(-3*24*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	register("land", host+"/.yolo/durable/worktrees/land/.git")
	// Gone, and inside the workspace: judged. A tree under the jail's /tmp is judged the same
	// way (prune's slots are the gone roots too); a fixture cannot rely on t.TempDir() being
	// there, so the in-workspace case stands for both.
	gone := filepath.Join(ws, ".claude", "worktrees", "gone-land")
	register("gone", gone+"/.git")
	// Gone from here, but beside the repository on the host, where a container jail cannot
	// look: never called gone, which it was at every launch.
	// (A literal path: the fixture's own temp dir is under /tmp, which IS a gone root.)
	register("sib", "/home/someone/code/proj-wt/sib/.git")

	var stderr bytes.Buffer
	e := NewEnv(map[string]string{durable.EnvVar: dir, "YOLO_HOST_DIR": host})
	e.Workspace = ws
	e.Stderr = &stderr
	reportDurableDir(e, func() time.Time { return now })
	out := stderr.String()
	for _, want := range []string{
		"Durable dir: 1 worktree and 1 other entry, ",
		"oldest idle 3 days (land) — `yolo check` lists them; yolo deletes none of them but clean worktrees a pack's tool left idle for a day.",
		"Durable dir: 1 worktree registration points at paths that no longer exist (" + gone + ")",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the report does not say %q:\n%s", want, out)
		}
	}
}

// THE BOOT NEVER PRINTS A STOPPED WALK'S FLOOR AS THE SIZE: one launch printed "≥ 12.9 GB" for
// 410 GB. A walk that finishes records the total; one that stops shows the last recorded total
// beside its floor and starts the full count in the background. The clock jumps a minute per
// read, so the 2 s budget runs out at the first check.
func TestTheDurableReportShowsTheLastFullCountAndStartsTheNext(t *testing.T) {
	ws, dir := durableFixture(t)
	if err := os.MkdirAll(filepath.Join(dir, "worktrees", "a"), 0o755); err != nil {
		t.Fatal(err)
	}

	// A walk that finishes records what it counted.
	e := NewEnv(map[string]string{durable.EnvVar: dir})
	e.Workspace = ws
	e.Stderr = &bytes.Buffer{}
	reportDurableDir(e, time.Now)
	if rec, ok := durable.LastSize(ws); !ok || rec.Bytes != 1 {
		t.Fatalf("a finished walk recorded %+v, %v; want its 1 B", rec, ok)
	}

	if err := durable.RecordSize(ws, durable.Size{Bytes: 410_000_000_000}, time.Now().Add(-3*time.Hour)); err != nil {
		t.Fatal(err)
	}
	var started []string
	oldStart, oldLook := startDurableCountFn, lookJaild
	t.Cleanup(func() { startDurableCountFn, lookJaild = oldStart, oldLook })
	lookJaild = func(string) (string, error) { return "/fake/yolo-jaild", nil }
	startDurableCountFn = func(bin, w, _ string) error { started = append(started, bin+" "+w); return nil }

	clock := time.Now()
	jumping := func() time.Time { clock = clock.Add(time.Minute); return clock }
	var stderr bytes.Buffer
	e.Stderr = &stderr
	reportDurableDir(e, jumping)
	out := stderr.String()
	if !strings.Contains(out, "410.0 GB at the last full count, ") || !strings.Contains(out, "a full count is running for the next launch") {
		t.Errorf("the stopped walk's line does not lead with the last full count:\n%s", out)
	}
	if len(started) != 1 || started[0] != "/fake/yolo-jaild "+ws {
		t.Errorf("background counts started: %v; want one for %s", started, ws)
	}
	if rec, _ := durable.LastSize(ws); rec.Bytes != 410_000_000_000 {
		t.Errorf("a stopped walk overwrote the complete count: %+v", rec)
	}
}

// On a warm fresh boot (a complete record younger than 24h whose durable dir top-level mtime
// has not advanced past MeasuredAt), reportDurableDir skips the synchronous Measure walk,
// still runs ScanDir synchronously, reports the recorded size, and starts the background
// durable-size refresh. When the record is missing, >= 24h old, or the durable dir's mtime
// advanced past MeasuredAt, it falls back to the synchronous Measure walk.
func TestTheDurableReportWarmCacheAndFallbacks(t *testing.T) {
	baseNow := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	fixedNow := func() time.Time { return baseNow }

	setup := func(t *testing.T) (ws, dir string, measureCalls, bgCalls *int) {
		t.Helper()
		ws, dir = durableFixture(t)
		var mCalls, bCalls int
		oldMeasure, oldStart, oldLook := measureDurableFn, startDurableCountFn, lookJaild
		t.Cleanup(func() {
			measureDurableFn, startDurableCountFn, lookJaild = oldMeasure, oldStart, oldLook
		})
		measureDurableFn = func(workspace string, budget time.Duration, now func() time.Time) (durable.Size, error) {
			mCalls++
			return durable.Measure(workspace, budget, now)
		}
		lookJaild = func(string) (string, error) { return "/fake/yolo-jaild", nil }
		startDurableCountFn = func(bin, w, _ string) error {
			bCalls++
			return nil
		}
		return ws, dir, &mCalls, &bCalls
	}

	t.Run("warm cache skips Measure, scans synchronously, and starts background refresh", func(t *testing.T) {
		ws, dir, measureCalls, bgCalls := setup(t)
		measuredAt := baseNow.Add(-2 * time.Hour)
		if err := durable.RecordSize(ws, durable.Size{Bytes: 410_000_000_000}, measuredAt); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(dir, measuredAt, measuredAt); err != nil {
			t.Fatal(err)
		}
		var stderr bytes.Buffer
		e := NewEnv(map[string]string{durable.EnvVar: dir})
		e.Workspace = ws
		e.Stderr = &stderr
		reportDurableDir(e, fixedNow)

		if *measureCalls != 0 {
			t.Errorf("measureDurableFn calls = %d, want 0 on warm cache hit", *measureCalls)
		}
		if *bgCalls != 1 {
			t.Errorf("background count starts = %d, want 1 on warm cache hit", *bgCalls)
		}
		out := stderr.String()
		if !strings.Contains(out, "Durable dir: 1 entry, 410.0 GB — ") {
			t.Errorf("unexpected output on warm cache hit:\n%s", out)
		}
	})

	t.Run("missing record falls back to synchronous Measure", func(t *testing.T) {
		ws, dir, measureCalls, bgCalls := setup(t)
		var stderr bytes.Buffer
		e := NewEnv(map[string]string{durable.EnvVar: dir})
		e.Workspace = ws
		e.Stderr = &stderr
		reportDurableDir(e, fixedNow)

		if *measureCalls != 1 {
			t.Errorf("measureDurableFn calls = %d, want 1 on missing record", *measureCalls)
		}
		if *bgCalls != 0 {
			t.Errorf("background count starts = %d, want 0 when synchronous walk finishes", *bgCalls)
		}
		if !strings.Contains(stderr.String(), "Durable dir: 1 entry, 1 B — ") {
			t.Errorf("unexpected output on missing record:\n%s", stderr.String())
		}
	})

	t.Run("stale record (>= 24h) falls back to synchronous Measure", func(t *testing.T) {
		ws, dir, measureCalls, bgCalls := setup(t)
		measuredAt := baseNow.Add(-24 * time.Hour)
		if err := durable.RecordSize(ws, durable.Size{Bytes: 410_000_000_000}, measuredAt); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(dir, measuredAt, measuredAt); err != nil {
			t.Fatal(err)
		}
		var stderr bytes.Buffer
		e := NewEnv(map[string]string{durable.EnvVar: dir})
		e.Workspace = ws
		e.Stderr = &stderr
		reportDurableDir(e, fixedNow)

		if *measureCalls != 1 {
			t.Errorf("measureDurableFn calls = %d, want 1 on stale record", *measureCalls)
		}
		if *bgCalls != 0 {
			t.Errorf("background count starts = %d, want 0 when synchronous walk finishes", *bgCalls)
		}
		if !strings.Contains(stderr.String(), "Durable dir: 1 entry, 1 B — ") {
			t.Errorf("unexpected output on stale record:\n%s", stderr.String())
		}
	})

	t.Run("mtime advanced past MeasuredAt falls back to synchronous Measure", func(t *testing.T) {
		ws, dir, measureCalls, bgCalls := setup(t)
		measuredAt := baseNow.Add(-2 * time.Hour)
		if err := durable.RecordSize(ws, durable.Size{Bytes: 410_000_000_000}, measuredAt); err != nil {
			t.Fatal(err)
		}
		advanced := measuredAt.Add(time.Minute)
		if err := os.Chtimes(dir, advanced, advanced); err != nil {
			t.Fatal(err)
		}
		var stderr bytes.Buffer
		e := NewEnv(map[string]string{durable.EnvVar: dir})
		e.Workspace = ws
		e.Stderr = &stderr
		reportDurableDir(e, fixedNow)

		if *measureCalls != 1 {
			t.Errorf("measureDurableFn calls = %d, want 1 when durable dir mtime advanced", *measureCalls)
		}
		if *bgCalls != 0 {
			t.Errorf("background count starts = %d, want 0 when synchronous walk finishes", *bgCalls)
		}
		if !strings.Contains(stderr.String(), "Durable dir: 1 entry, 1 B — ") {
			t.Errorf("unexpected output on mtime-advanced fallback:\n%s", stderr.String())
		}
	})
}

// No variable, no line: the launcher said why the launch has no durable dir.
func TestTheDurableReportIsSilentWithoutTheVariable(t *testing.T) {
	var stderr bytes.Buffer
	e := NewEnv(map[string]string{})
	e.Stderr = &stderr
	reportDurableDir(e, time.Now)
	if stderr.Len() != 0 {
		t.Errorf("printed %q with no durable dir", stderr.String())
	}
}

// durableFixture is a workspace whose durable dir holds one entry, a note.
func durableFixture(t *testing.T) (ws, dir string) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ws = filepath.Join(base, "ws")
	if err := os.MkdirAll(filepath.Join(ws, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	dir, err = durable.Ensure(ws)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "notes.md"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	return ws, dir
}
