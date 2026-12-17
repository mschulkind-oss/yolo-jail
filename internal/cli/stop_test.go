package cli

// stop_test.go pins `yolo stop`'s core: idempotence (the property the
// stop-then-launch series depends on — its first half must never fail on
// "nothing to stop"), the graceful-stop argv, and the two backends that are
// not container jails.

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/perf"
	"github.com/mschulkind-oss/yolo-jail/internal/runtime"
)

// stopRun records the commands it is asked to run and answers from a script:
// each entry is one invocation's (stdout, rc); ran is true unless the entry is
// the literal "-".
type stopRun struct {
	calls [][]string
	stats []string // per-call canned stdout; rc = 0 unless the entry starts "!"
}

func (s *stopRun) run(argv []string, _ time.Duration) (string, bool, int) {
	s.calls = append(s.calls, argv)
	if len(s.stats) == 0 {
		return "", false, 1
	}
	next := s.stats[0]
	s.stats = s.stats[1:]
	if next == "-" {
		return "", false, 1
	}
	if strings.HasPrefix(next, "!") {
		return next[1:], true, 1
	}
	return next, true, 0
}

func TestStopJail(t *testing.T) {
	// A stop records why before it stops (run.RecordJailStop), under the machine's storage.
	t.Setenv("HOME", t.TempDir())
	t.Run("the stop records why before it stops", func(t *testing.T) {
		cname := runtime.FromWorkspace("/ws")
		record := filepath.Join(paths.GlobalStorage(), "owners", cname+".stopped")
		var atStop []byte
		s := &stopRun{stats: []string{"true\n", "", "!Error: no such container"}}
		run := func(argv []string, _ time.Duration) (string, bool, int) {
			if len(argv) > 1 && argv[1] == "stop" {
				atStop, _ = os.ReadFile(record)
			}
			return s.run(argv, stopRuntimeCommandTimeout)
		}
		var out, err bytes.Buffer
		if rc := stopJail(&out, &err, "/ws", runtime.FromWorkspace("/ws"), "podman", run, nil, false); rc != 0 {
			t.Fatalf("rc=%d, err=%s", rc, err.String())
		}
		if !strings.Contains(string(atStop), "`yolo stop` (pid ") {
			t.Errorf("at the stop the record held %q, want yolo stop's reason", atStop)
		}
	})
	t.Run("running jail is stopped gracefully", func(t *testing.T) {
		var out, err bytes.Buffer
		s := &stopRun{stats: []string{"true\n", "", "!Error: no such container"}}
		if rc := stopJail(&out, &err, "/ws", runtime.FromWorkspace("/ws"), "podman", s.run, nil, false); rc != 0 {
			t.Fatalf("rc=%d, err=%s", rc, err.String())
		}
		cname := runtime.FromWorkspace("/ws")
		want := []string{"podman", "stop", "-t", strconv.Itoa(run.TeardownStopTimeoutSeconds), cname}
		if len(s.calls) < 2 || !slices.Equal(s.calls[1], want) {
			t.Errorf("the stop argv must be exactly '%v': %v", want, s.calls)
		}
		if !strings.Contains(out.String(), "Stopped "+cname) {
			t.Errorf("the stop must say what it stopped:\n%s", out.String())
		}
	})
	t.Run("nothing running is success — stop is idempotent", func(t *testing.T) {
		var out, err bytes.Buffer
		s := &stopRun{stats: []string{"false\n", "!Error: no such container"}}
		if rc := stopJail(&out, &err, "/ws", runtime.FromWorkspace("/ws"), "podman", s.run, nil, false); rc != 0 {
			t.Fatalf("a stopped jail must be success, rc=%d", rc)
		}
		for _, c := range s.calls {
			if len(c) > 1 && c[1] == "stop" {
				t.Errorf("nothing to stop issued a stop command: %v", c)
			}
		}
		if !strings.Contains(out.String(), "No jail running") {
			t.Errorf("the no-op must say so:\n%s", out.String())
		}
	})
	t.Run("no container at all is success too", func(t *testing.T) {
		var out, err bytes.Buffer
		s := &stopRun{stats: []string{"!Error: no such container", "!Error: no such container", "!Error: no such container"}}
		if rc := stopJail(&out, &err, "/ws", runtime.FromWorkspace("/ws"), "podman", s.run, nil, false); rc != 0 {
			t.Fatalf("an absent container must be success, rc=%d", rc)
		}
		if !strings.Contains(out.String(), "No jail running") {
			t.Errorf("the no-op must say so:\n%s", out.String())
		}
	})
	// The stop's failure is judged by a re-probe, and this script runs out before it: a probe
	// that cannot be run is not proof the container is gone (JL-P3), so the stop stays a failure.
	t.Run("a failed stop the probe cannot answer for is a failure", func(t *testing.T) {
		var out, err bytes.Buffer
		s := &stopRun{stats: []string{"true\n", "!stopped with an error"}}
		if rc := stopJail(&out, &err, "/ws", runtime.FromWorkspace("/ws"), "podman", s.run, nil, false); rc != 1 {
			t.Fatalf("a failed stop must fail, rc=%d", rc)
		}
	})
	t.Run("macos-user has nothing to stop", func(t *testing.T) {
		var out, err bytes.Buffer
		s := &stopRun{}
		if rc := stopJail(&out, &err, "/ws", runtime.FromWorkspace("/ws"), "macos-user", s.run, nil, false); rc != 0 {
			t.Fatalf("rc=%d", rc)
		}
		if len(s.calls) != 0 || !strings.Contains(out.String(), "no persistent jail") {
			t.Errorf("macos-user must be answered, not probed:\n%s", out.String())
		}
	})
	t.Run("no runtime is a failure", func(t *testing.T) {
		var out, err bytes.Buffer
		if rc := stopJail(&out, &err, "/ws", runtime.FromWorkspace("/ws"), "", (&stopRun{}).run, nil, false); rc != 1 {
			t.Fatalf("rc=%d", rc)
		}
	})
}

// The stop-arm span pins: with a collector installed, inspect and stop land as
// spans (in the file, in order); with none, nothing is written. Deleting
// either span call site in stopJail fails this.
func TestStopJailEmitsTimingSpans(t *testing.T) {
	ws := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	s := &stopRun{stats: []string{"true", "", "!Error: no such container"}}
	p := perf.New(time.Now)
	rc := stopJail(&strings.Builder{}, &strings.Builder{}, ws, runtime.FromWorkspace(ws), "podman", s.run, p, false)
	if rc != 0 {
		t.Fatalf("rc = %d", rc)
	}
	var report strings.Builder
	p.Report(&report, time.Now())
	for _, want := range []string{"stop.inspect", "stop.stop_container"} {
		if !strings.Contains(report.String(), want) {
			t.Errorf("stop report missing %q; got:\n%s", want, report.String())
		}
	}
}

// D12 AT STOP'S DOOR, both arms, through the real handler. `yolo stop` has no
// --timing of its own, so its recording gate is the env opt-ins — which is
// exactly the "always on in a shell profile" shape that must NOT print. Only a
// --verbose / -v typed on this invocation gets the table; either way the run
// block lands in <ws>/.yolo/host-perf.log.
//
// Deleting the `explicitVerbose()` conjunct from runStop fails the quiet half;
// deleting the report block fails the loud half. The backend is pinned to
// macos-user so the handler needs no container runtime and spawns nothing.
func TestStopReportsTimingOnlyWhenAskedOnThisInvocation(t *testing.T) {
	cases := []struct {
		name  string
		typed bool
	}{
		{"an exported YOLO_TIMING records in silence", false},
		{"a typed -v prints the report", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ws := t.TempDir()
			t.Chdir(ws)
			t.Setenv("HOME", t.TempDir())
			t.Setenv("YOLO_SETUP", "seatbelt-yolo-account")
			t.Setenv(paths.TimingEnv, "1")
			t.Setenv(paths.VerboseEnv, "")
			resetVerboseFlagTyped(t)
			if tc.typed {
				// The front door's own strip is what sets the signal — never the
				// test, or the wiring under test would be the thing stubbed out.
				applyVerboseFlag([]string{"-v"})
			}

			var rc int
			_, stderr := captureBoth(t, func() { rc = runStop([]string{"stop"}) })
			if rc != 0 {
				t.Fatalf("runStop = %d, want 0 (macos-user has no jail to stop)", rc)
			}
			if got := strings.Contains(stderr, "yolo stop timing:"); got != tc.typed {
				t.Errorf("report printed = %v, want %v; stderr:\n%s", got, tc.typed, stderr)
			}
			// The recording half holds in BOTH arms: the file is the point.
			if _, err := os.Stat(filepath.Join(ws, ".yolo", "logs", run.HostPerfLogName)); err != nil {
				t.Errorf("stop recorded no %s: %v", run.HostPerfLogName, err)
			}
		})
	}
}

// TestStopSkipsTheTrailingExistenceProbeOnlyAfterALiveKeepersCleanDrain (CBT-D8): a keeper that was
// alive before the stop and ended with no start record has proven the container gone (its
// confirmGone asked), so `yolo stop` does not ask the runtime again. A jail with no keeper, a
// keeper that left its record (an unkept jail), and a forced stop all keep the trailing probe.
func TestStopSkipsTheTrailingExistenceProbeOnlyAfterALiveKeepersCleanDrain(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	savedFinish, savedAlive, savedDrained := finishStop, keeperAlive, keeperDrainedClean
	t.Cleanup(func() { finishStop, keeperAlive, keeperDrainedClean = savedFinish, savedAlive, savedDrained })
	finishStop = func(_, _ io.Writer, _, _, _ string, _ int64, _ func(string, string, string), _ bool) int { return 0 }
	cname := runtime.FromWorkspace("/ws")
	for _, tc := range []struct {
		name           string
		alive, clean   bool
		force          bool
		wantRuntimeOps int // runtime commands: inspect, stop, and the trailing probe when it runs
	}{
		{"clean drain of a live keeper", true, true, false, 2},
		{"unkept jail: the keeper left its record", true, false, false, 3},
		{"no keeper held the jail", false, true, false, 3},
		{"forced stop", true, true, true, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			keeperAlive = func(string) bool { return tc.alive }
			keeperDrainedClean = func(string) bool { return tc.clean }
			s := &stopRun{stats: []string{"true\n", "", "!Error: no such container"}}
			var out, errb bytes.Buffer
			if rc := stopJail(&out, &errb, "/ws", cname, "podman", s.run, nil, tc.force); rc != 0 {
				t.Fatalf("rc=%d, err=%s", rc, errb.String())
			}
			if len(s.calls) != tc.wantRuntimeOps {
				t.Errorf("the stop ran %d runtime commands %q, want %d", len(s.calls), s.calls, tc.wantRuntimeOps)
			}
			if !strings.Contains(out.String(), "Stopped "+cname) {
				t.Errorf("the stop did not say it stopped:\n%s", out.String())
			}
		})
	}
}

// TestStopGraceIsTwoSecondsAndForceIsZero (CBT-D7): the runtime's stop gets the shared 2 s grace, and
// --force none.
func TestStopGraceIsTwoSecondsAndForceIsZero(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if stopRuntimeStopTimeoutSeconds != 2 || run.TeardownStopTimeoutSeconds != 2 {
		t.Fatalf("the stop grace is %d/%d, want 2", stopRuntimeStopTimeoutSeconds, run.TeardownStopTimeoutSeconds)
	}
	savedFinish := finishStop
	t.Cleanup(func() { finishStop = savedFinish })
	finishStop = func(_, _ io.Writer, _, _, _ string, _ int64, _ func(string, string, string), _ bool) int { return 0 }
	for _, force := range []bool{false, true} {
		s := &stopRun{stats: []string{"true\n", "", "!Error: no such container"}}
		var out, errb bytes.Buffer
		stopJail(&out, &errb, "/ws", runtime.FromWorkspace("/ws"), "podman", s.run, nil, force)
		want := "2"
		if force {
			want = "0"
		}
		var stop []string
		for _, c := range s.calls {
			if len(c) > 1 && c[1] == "stop" {
				stop = c
			}
		}
		if i := slices.Index(stop, "-t"); i < 0 || stop[i+1] != want {
			t.Errorf("force=%t: the runtime stop was %q, want -t %s", force, stop, want)
		}
	}
}

// TestAStopWithNoJailReportsAParkedLockHolder pins the call site: a stop that finds no running jail
// probes the workspace's launch lock without blocking and names an active holder (PID, command,
// phase, TTY, the next step), so a launch or apply parked in another terminal is visible at once.
// With no holder, the stop says only that no jail is running.
func TestAStopWithNoJailReportsAParkedLockHolder(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cname := runtime.FromWorkspace("/ws")
	noJail := func(s *stopRun) *stopRun {
		s.stats = []string{"false\n", "!Error: no such container"}
		return s
	}

	t.Run("a held lock is named, with the way to end it", func(t *testing.T) {
		release := run.AcquireWorkspaceLockFor("/ws", cname, nil, nil)
		defer release()
		var out, errb bytes.Buffer
		s := noJail(&stopRun{})
		if rc := stopJail(&out, &errb, "/ws", cname, "podman", s.run, nil, false); rc != 0 {
			t.Fatalf("rc=%d, stderr:\n%s", rc, errb.String())
		}
		pid := strconv.Itoa(os.Getpid())
		for _, want := range []string{"holds this workspace's lock", "pid " + pid, "kill " + pid, "No jail running"} {
			if !strings.Contains(out.String(), want) {
				t.Errorf("stop with a parked holder lacks %q:\n%s", want, out.String())
			}
		}
	})

	t.Run("a free lock reports nothing extra", func(t *testing.T) {
		release := run.AcquireWorkspaceLockFor("/ws", cname, nil, nil)
		release()
		var out, errb bytes.Buffer
		s := noJail(&stopRun{})
		if rc := stopJail(&out, &errb, "/ws", cname, "podman", s.run, nil, false); rc != 0 {
			t.Fatalf("rc=%d, stderr:\n%s", rc, errb.String())
		}
		if strings.Contains(out.String(), "holds this workspace's lock") {
			t.Errorf("a released lock was reported as held:\n%s", out.String())
		}
		if !strings.Contains(out.String(), "No jail running") {
			t.Errorf("the no-op must say so:\n%s", out.String())
		}
	})
}
