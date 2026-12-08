package run

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

func TestStopLoopholesStopsHandlesConcurrently(t *testing.T) {
	ws := t.TempDir()
	home := t.TempDir()
	t.Setenv("HOME", home)

	var buf bytes.Buffer
	o := &Options{
		Workspace: ws,
		Stderr:    &buf,
		Timing:    true,
	}
	fillDefaults(o)
	o.initPerf("yolo-ws-conc0000")

	entered := make(chan string, 3)
	release := make(chan struct{})

	handles := []loopholeDaemon{
		{
			name: "alpha",
			stop: func() {
				entered <- "alpha"
				<-release
			},
		},
		{
			name: "beta",
			stop: func() {
				entered <- "beta"
				<-release
			},
		},
		{
			name: "gamma",
			stop: func() {
				entered <- "gamma"
				<-release
			},
		},
	}

	done := make(chan bool, 1)
	go func() {
		done <- o.stopLoopholes(handles, "", "", "")
	}()

	seen := map[string]bool{}
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for len(seen) < len(handles) {
		select {
		case name := <-entered:
			seen[name] = true
		case <-deadline.C:
			t.Fatalf("handles did not enter stop() concurrently; only saw %v", seen)
		}
	}
	close(release)

	select {
	case failed := <-done:
		if failed {
			t.Fatalf("expected stopLoopholes to succeed, got failed=true; stderr=%q", buf.String())
		}
	case <-deadline.C:
		t.Fatal("stopLoopholes did not return after handles were released")
	}

	var report bytes.Buffer
	o.Perf.Report(&report, time.Now())
	got := report.String()
	for _, want := range []string{
		"shutdown.stop_front.alpha",
		"shutdown.stop_front.beta",
		"shutdown.stop_front.gamma",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("perf report missing %q; got:\n%s", want, got)
		}
	}

	// Verify both start and end were recorded in the perf log for every handle.
	fileBytes, err := os.ReadFile(paths.WorkspaceLogPath(ws, HostPerfLogName))
	if err != nil {
		t.Fatal(err)
	}
	logText := string(fileBytes)
	for _, name := range []string{
		"shutdown.stop_front.alpha",
		"shutdown.stop_front.beta",
		"shutdown.stop_front.gamma",
	} {
		if !strings.Contains(logText, "start  "+name) || !strings.Contains(logText, "end    "+name) {
			t.Errorf("perf log missing start/end for %q; got:\n%s", name, logText)
		}
	}
}

func TestStopLoopholesWaitsForAllHandlesBeforeGuardStack(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	shortHash := sha1Hex8(t.TempDir())
	socketsDir := filepath.Join(t.TempDir(), hostServicesDirPrefix+shortHash)
	if err := os.MkdirAll(socketsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	sock := frontSocketFile(shortHash, "slow-svc")
	if err := os.WriteFile(sock, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	defer os.Remove(sock)

	enteredSlow := make(chan struct{})
	releaseSlow := make(chan struct{})
	fastDone := make(chan struct{})
	probed := make(chan struct{}, 1)
	var stopFinished atomic.Bool

	var buf bytes.Buffer
	o := &Options{
		Stderr: &buf,
		Exec: func([]string, string, []string, time.Duration) ExecResult {
			if !stopFinished.Load() {
				t.Error("probeExistingContainer ran before all handles finished stopping")
			}
			select {
			case probed <- struct{}{}:
			default:
			}
			return ExecResult{Ran: true}
		},
	}
	fillDefaults(o)

	handles := []loopholeDaemon{
		{
			name: "slow-svc",
			stop: func() {
				close(enteredSlow)
				<-releaseSlow
				stopFinished.Store(true)
			},
		},
		{
			name: "fast-svc",
			stop: func() {
				close(fastDone)
			},
		},
	}

	done := make(chan bool, 1)
	go func() {
		done <- o.stopLoopholes(handles, socketsDir, "yolo-ws-guard0000", "podman")
	}()

	guard := time.NewTimer(5 * time.Second)
	defer guard.Stop()
	select {
	case <-enteredSlow:
	case <-guard.C:
		t.Fatal("slow handle never entered stop()")
	}
	select {
	case <-fastDone:
	case <-guard.C:
		t.Fatal("fast handle never finished stop()")
	}

	// While slow-svc is still stopping, the guard stack must not have run.
	select {
	case <-probed:
		t.Fatal("guard stack probed container before slow handle finished")
	default:
	}
	if !fileExists(sock) {
		t.Fatal("front socket was retired before slow handle finished")
	}
	if !fileExists(socketsDir) {
		t.Fatal("socketsDir was removed before slow handle finished")
	}

	close(releaseSlow)

	select {
	case <-done:
	case <-guard.C:
		t.Fatal("stopLoopholes did not finish after releasing slow handle")
	}

	select {
	case <-probed:
	default:
		t.Fatal("guard stack never probed container after handles finished")
	}
	if fileExists(sock) {
		t.Errorf("front socket %q survived stopLoopholes", sock)
	}
	if fileExists(socketsDir) {
		t.Errorf("sockets dir %q survived stopLoopholes", socketsDir)
	}
}

func TestStopLoopholesConcurrentPanicFailureAndFinalStopObserved(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	var buf bytes.Buffer
	o := &Options{Stderr: &buf}
	fillDefaults(o)

	obsFailed := false
	obsSucceeded := false

	// Barrier so all four handles are active concurrently and exercise
	// concurrent writes to o.Stderr under -race.
	ready := make(chan struct{}, 4)
	release := make(chan struct{})

	handles := []loopholeDaemon{
		{
			name: "panicker",
			stop: func() {
				ready <- struct{}{}
				<-release
				panic("boom-concurrent")
			},
			finalFailure: func() error { return nil },
		},
		{
			name: "dirty-exit",
			stop: func() {
				ready <- struct{}{}
				<-release
			},
			finalFailure:      func() error { return errors.New("lingered") },
			finalStopObserved: &obsFailed,
		},
		{
			name: "clean-exit",
			stop: func() {
				ready <- struct{}{}
				<-release
			},
			finalFailure:      func() error { return nil },
			finalStopObserved: &obsSucceeded,
		},
		{
			name: "noisy-front",
			stop: func() {
				ready <- struct{}{}
				<-release
				o.pr(o.Stderr).printf("[yellow]Warning: noisy-front simulated front warning[/yellow]")
			},
		},
	}

	done := make(chan bool, 1)
	go func() {
		done <- o.stopLoopholes(handles, "", "", "")
	}()

	guard := time.NewTimer(5 * time.Second)
	defer guard.Stop()
	for i := 0; i < len(handles); i++ {
		select {
		case <-ready:
		case <-guard.C:
			t.Fatalf("only %d/%d handles reached barrier", i, len(handles))
		}
	}
	close(release)

	var failed bool
	select {
	case failed = <-done:
	case <-guard.C:
		t.Fatal("stopLoopholes did not return")
	}

	if !failed {
		t.Error("expected harvestFailed=true when a handle panicked and another failed finalFailure")
	}
	if obsFailed {
		t.Error("expected finalStopObserved to remain false when finalFailure returned an error")
	}
	if !obsSucceeded {
		t.Error("expected finalStopObserved to be set true when finalFailure returned nil")
	}
	if o.Stderr != &buf {
		t.Error("expected o.Stderr to be restored to original writer after stopLoopholes")
	}

	got := buf.String()
	for _, want := range []string{
		"panicker",
		"boom-concurrent",
		"dirty-exit",
		"lingered",
		"noisy-front simulated front warning",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("stderr output missing %q; got:\n%s", want, got)
		}
	}
}
