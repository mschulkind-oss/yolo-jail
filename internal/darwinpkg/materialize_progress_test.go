package darwinpkg

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeNix writes a `nix` script into a fresh PATH dir. evalBody runs for the skip-list eval
// (argv mentions the unavailable attr via "eval"), buildBody for everything else.
func progressFakeNix(t *testing.T, evalBody, buildBody string) string {
	t.Helper()
	dir := t.TempDir()
	script := "#!/bin/sh\ncase \"$*\" in\n*eval*) " + evalBody + " ;;\n*) " + buildBody + " ;;\nesac\n"
	if err := os.WriteFile(filepath.Join(dir, "nix"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return t.TempDir() // repo root
}

type recorder struct{ status, notice []string }

func (r *recorder) obs() *MaterializeObserver {
	return &MaterializeObserver{
		OnStatus: func(s string) { r.status = append(r.status, s) },
		OnNotice: func(s string) { r.notice = append(r.notice, s) },
	}
}

func TestSkipEvalTimeoutDefault(t *testing.T) {
	if DefaultSkipEvalTimeout != 10*time.Minute {
		t.Fatalf("DefaultSkipEvalTimeout = %s", DefaultSkipEvalTimeout)
	}
}

// TestSkipEvalTimeoutDisclosedAndFloorWithheld: the timer fires (seam closed up front) while the
// eval child blocks on a FIFO read; the disclosure goes to OnNotice, Skipped stays nil.
func TestSkipEvalTimeoutDisclosedAndFloorWithheld(t *testing.T) {
	fifo := filepath.Join(t.TempDir(), "hold")
	if err := mkfifo(fifo); err != nil {
		t.Skipf("no mkfifo: %v", err)
	}
	repo := progressFakeNix(t, "exec cat '"+fifo+"' >/dev/null", "echo /nix/store/aaa-profile")
	old := skipEvalAfter
	t.Cleanup(func() { skipEvalAfter = old })
	fired := make(chan time.Time)
	close(fired)
	var gotD time.Duration
	skipEvalAfter = func(d time.Duration) <-chan time.Time { gotD = d; return fired }

	rec := &recorder{}
	var errOut strings.Builder
	pkgs, err := materializeWithArgv(repo, nil, "aarch64-darwin", []string{"nix", "build"}, &errOut, nil, rec.obs())
	if err != nil {
		t.Fatal(err)
	}
	if gotD != DefaultSkipEvalTimeout {
		t.Errorf("timer asked for %s", gotD)
	}
	if pkgs.Skipped != nil {
		t.Errorf("Skipped = %#v, want nil so the floor is not recorded", pkgs.Skipped)
	}
	if len(rec.notice) != 1 || !strings.Contains(rec.notice[0], "timed out after 10m0s") ||
		!strings.Contains(rec.notice[0], "aarch64-darwin") || !strings.Contains(rec.notice[0], "re-run") {
		t.Errorf("notice = %q", rec.notice)
	}
	if errOut.Len() != 0 {
		t.Errorf("errStderr got %q though OnNotice was set", errOut.String())
	}
	if len(rec.status) == 0 || rec.status[0] != "checking package availability" {
		t.Errorf("status = %q", rec.status)
	}
}

// TestSkipEvalTimeoutFallsBackToErrStderr: no observer, the disclosure still lands.
func TestSkipEvalTimeoutFallsBackToErrStderr(t *testing.T) {
	fifo := filepath.Join(t.TempDir(), "hold")
	if err := mkfifo(fifo); err != nil {
		t.Skipf("no mkfifo: %v", err)
	}
	repo := progressFakeNix(t, "exec cat '"+fifo+"' >/dev/null", "echo /nix/store/aaa-profile")
	old := skipEvalAfter
	t.Cleanup(func() { skipEvalAfter = old })
	fired := make(chan time.Time)
	close(fired)
	skipEvalAfter = func(time.Duration) <-chan time.Time { return fired }
	var errOut strings.Builder
	if _, err := materializeWithArgv(repo, nil, "aarch64-darwin", []string{"nix", "build"}, &errOut, nil, nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(errOut.String(), "timed out after") {
		t.Errorf("errStderr = %q", errOut.String())
	}
}

// TestFastEvalFailureIsNotATimeout: the eval exits non-zero at once while the timer never fires.
func TestFastEvalFailureIsNotATimeout(t *testing.T) {
	repo := progressFakeNix(t, "exit 1", "echo /nix/store/aaa-profile")
	old := skipEvalAfter
	t.Cleanup(func() { skipEvalAfter = old })
	skipEvalAfter = func(time.Duration) <-chan time.Time { return nil } // never fires
	rec := &recorder{}
	pkgs, err := materializeWithArgv(repo, nil, "aarch64-darwin", []string{"nix", "build"}, &strings.Builder{}, nil, rec.obs())
	if err != nil {
		t.Fatal(err)
	}
	if pkgs.Skipped != nil || len(rec.notice) != 0 {
		t.Errorf("Skipped=%#v notice=%q", pkgs.Skipped, rec.notice)
	}
}

// TestBuildStderrIsSummarizedAndRawTailKept: with OnStatus set the raw lines are not passed
// through, summaries are reported, and a failing build still carries the raw tail.
func TestBuildStderrIsSummarizedAndRawTailKept(t *testing.T) {
	repo := progressFakeNix(t, "echo '[]'",
		"echo \"building '/nix/store/def456-foo.drv'...\" >&2; echo 'raw noise' >&2; echo '[1/2 built]' >&2; exit 3")
	old := skipEvalAfter
	t.Cleanup(func() { skipEvalAfter = old })
	skipEvalAfter = func(time.Duration) <-chan time.Time { return nil }
	rec := &recorder{}
	var errOut strings.Builder
	_, err := materializeWithArgv(repo, nil, "aarch64-darwin", []string{"nix", "build"}, &errOut, nil, rec.obs())
	if err == nil {
		t.Fatal("want build failure")
	}
	if errOut.Len() != 0 {
		t.Errorf("raw passthrough not suppressed: %q", errOut.String())
	}
	want := []string{"checking package availability", "Building foo", "[1/2 built]"}
	if strings.Join(rec.status, "|") != strings.Join(want, "|") {
		t.Errorf("status = %q, want %q", rec.status, want)
	}
	if !strings.Contains(err.Error(), "raw noise") {
		t.Errorf("error lost the raw tail: %v", err)
	}
}
