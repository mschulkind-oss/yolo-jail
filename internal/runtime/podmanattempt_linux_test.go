package runtime

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A podman binary still open for writing — a package upgrade replacing it in place — cannot be
// executed (ETXTBSY), and that clears the moment the writer is done. On the REAL runner: the
// first attempt fails to start with ETXTBSY, the gate retries it instead of refusing, and the
// attempt after the writer closes answers (PR-D23). Linux only: other kernels execute a file
// open for writing, so there is no ETXTBSY to reproduce.
func TestABinaryBusyBeingWrittenIsRetriedNotRefused(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "podman")
	w, err := os.OpenFile(bin, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.WriteString("#!/bin/sh\necho '{\"host\":{}}'\n"); err != nil {
		t.Fatal(err)
	}
	var first Attempt
	calls := 0
	res := WaitForPodman([]string{bin, "info", "--format", "json"}, PodmanReadyBudget, ReadySeams{
		Attempt: func(argv []string, d time.Time, i <-chan struct{}) Attempt {
			calls++
			a := RunPodmanAttempt(argv, d, i)
			if calls == 1 {
				first = a
			}
			return a
		},
		// The backoff is where the upgrade finishes: the writer closes the binary.
		Sleep: func(time.Duration, <-chan struct{}) bool {
			_ = w.Close()
			return true
		},
	}, ReadyHooks{})
	_ = w.Close()
	if !errors.Is(first.StartErr, syscall.ETXTBSY) {
		t.Fatalf("the first attempt was %+v, want a start error of ETXTBSY", first)
	}
	if res.Outcome != PodmanReady {
		t.Fatalf("outcome=%v after %d attempts: a binary busy being written refused the launch "+
			"(%s)", res.Outcome, calls, res.Refusal("podman"))
	}
}

// On Linux, RunPodmanAttempt uses memfd_create so it never touches /tmp or TMPDIR: even when
// TMPDIR points at an unusable/missing directory, the probe succeeds and reads back both
// streams without touching /tmp.
func TestRunPodmanAttemptSucceedsWhenTmpDirIsUnusableOnLinux(t *testing.T) {
	t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "no-such-dir"))
	a := RunPodmanAttempt([]string{"sh", "-c", `echo '{"ok":true}'; echo warm >&2`},
		time.Now().Add(5*time.Second), nil)
	if a.StartErr != nil || !a.Exited || a.RC != 0 {
		t.Fatalf("attempt = %+v, want memfd-backed attempt to succeed without TMPDIR", a)
	}
	if strings.TrimSpace(a.Stdout) != `{"ok":true}` || strings.TrimSpace(a.Stderr) != "warm" {
		t.Errorf("unexpected output: stdout=%q stderr=%q", a.Stdout, a.Stderr)
	}
}
