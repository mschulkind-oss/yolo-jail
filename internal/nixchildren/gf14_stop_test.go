package nixchildren

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/procgroup/procgrouptest"
)

// TestStopKillsTheGroupOfATrackedChildThatExitedInTime (GF-D14): a tracked child that has already
// exited when the stop runs, because it took the interrupt, does not leave its grandchild running.
// The grandchild ignores the interrupt and the terminate, so only the stop's kill of the group ends it.
func TestStopKillsTheGroupOfATrackedChildThatExitedInTime(t *testing.T) {
	s := Isolate(t)
	h := procgrouptest.NewHolder(t)
	prog := filepath.Join(t.TempDir(), "child")
	// The shell dies on the interrupt (default disposition); its sleep ignores INT and TERM.
	script := fmt.Sprintf("#!/bin/sh\nsh -c 'trap \"\" INT TERM; exec sleep 600 3>\"%s\"' &\nwait\n", h.Path)
	if err := os.WriteFile(prog, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- Run(exec.Command(prog)) }()
	awaitRunning(t, s, 1)
	select {
	case <-h.Started:
	case <-time.After(30 * time.Second):
		t.Fatal("the fake child never started its grandchild")
	}
	s.stop(stopGrace, nil)
	select {
	case <-h.Ended:
	case <-time.After(30 * time.Second):
		t.Fatal("a child that exited in time left its grandchild running after the stop")
	}
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("the tracked child did not return after the stop")
	}
}

// TestAContainerRuntimeIsNotTrackedByTheStop (GF-D13): a podman or container command is started bare
// and untracked, so a stop neither waits for it nor kills its group; its present behavior is kept.
func TestAContainerRuntimeIsNotTrackedByTheStop(t *testing.T) {
	s := Isolate(t)
	dir := t.TempDir()
	prog := filepath.Join(dir, "podman")
	if err := os.WriteFile(prog, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	release, err := StartChild(exec.Command(prog))
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if got := s.Running(); got != 0 {
		t.Fatalf("a container runtime is tracked by the stop: %d children tracked, want 0", got)
	}
}
