package run

// readypipe_test.go pins the readiness pipe at its call sites: one of yolo's own daemons wakes the
// wait through it, another program never gets it, and a pipe that ends early leaves the other ways
// of looking in place.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/hostservice"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/testtmp"
	"github.com/mschulkind-oss/yolo-jail/internal/testutil"
)

// noServicePathWatch is a host with no filesystem watch, where a wait holding a readiness pipe has
// only the pipe to wake it.
func noServicePathWatch(t *testing.T) {
	t.Helper()
	saved := watchServicePath
	watchServicePath = func(string) pathWatcher { return nil }
	t.Cleanup(func() { watchServicePath = saved })
}

// recordReadyEnv is shell text that records the two readiness variables in $OUT.
const recordReadyEnv = `printf '%s|%s' "$` + hostservice.ReadyFDEnv + `" "$` + hostservice.ReadyPathEnv + `" > "$OUT"`

// startRecorded starts a service whose command is argv with $OUT set, and returns what it recorded.
func startRecorded(t *testing.T, f *supervisedFixture, name string, argv []any) (fd, path string) {
	t.Helper()
	out := filepath.Join(t.TempDir(), "ready-env")
	spec, env := jsonx.NewOrderedMap(), jsonx.NewOrderedMap()
	env.Set("OUT", out)
	spec.Set("command", argv)
	spec.Set("env", env)
	h, ok := f.o.startExternalService(name, spec, t.TempDir(), "", "", nil)
	if !ok {
		t.Fatalf("the service never came up:\n%s", f.terminal.String())
	}
	defer h.stop()
	raw, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	fd, path, _ = strings.Cut(string(raw), "|")
	return fd, path
}

// The daemon here writes its socket path and then the byte, and nothing else can wake the wait.
func TestAnInternalDaemonWakesTheWaitThroughItsPipe(t *testing.T) {
	f := newSupervisedFixture(t)
	noServicePathWatch(t)
	pin := fixturePin(t, []byte("#!/bin/sh\n"+recordReadyEnv+"\n: > \"$4\"\neval \"printf x >&$"+hostservice.ReadyFDEnv+"\"\nexec sleep 30\n"))
	f.o.helperPin = &pin
	fd, path := startRecorded(t, f, "internal", []any{"yolo", "internal", "daemon", "probe", "{socket}"})
	if fd == "" || !strings.HasSuffix(path, "internal.sock") {
		t.Errorf("the daemon was handed descriptor %q for path %q, want the pipe and its own socket", fd, path)
	}
}

// Another program is never handed the pipe, even where this process's own environment names one.
func TestAnExternalCommandGetsNoReadyPipe(t *testing.T) {
	f := newSupervisedFixture(t)
	t.Setenv(hostservice.ReadyFDEnv, "7")
	t.Setenv(hostservice.ReadyPathEnv, "/outer.sock")
	fd, path := startRecorded(t, f, "external", []any{"sh", "-c", recordReadyEnv + `; : > "$1"; exec sleep 30`, "x", "{socket}"})
	if fd != "" || path != "" {
		t.Errorf("an external command was handed descriptor %q and path %q", fd, path)
	}
}

func TestOnlyYolosOwnDaemonCommandIsInternal(t *testing.T) {
	for _, c := range []struct {
		argv []any
		want bool
	}{
		{[]any{"yolo", "internal", "daemon", "journal", "--socket"}, true},
		{[]any{"yolo", "internal", "daemon"}, false},
		{[]any{"yolo", "host-run", "daemon", "x"}, false},
		{[]any{"/opt/yolo", "internal", "daemon", "journal"}, false},
		{[]any{"sh", "-c", "yolo internal daemon journal", "x"}, false},
		{nil, false},
	} {
		if got := isInternalDaemonCommand(c.argv); got != c.want {
			t.Errorf("isInternalDaemonCommand(%v) = %v, want %v", c.argv, got, c.want)
		}
	}
}

// The real binary's pack-upgrade daemon, through its real spawn: with no watch, its own signal is
// what ends the wait.
func TestThePackUpgradeDoorwayComesUpOnItsDaemonsSignal(t *testing.T) {
	f := newSupervisedFixture(t)
	noServicePathWatch(t)
	saved := packUpgradeDoorwayOffByDefault
	packUpgradeDoorwayOffByDefault = false
	t.Cleanup(func() { packUpgradeDoorwayOffByDefault = saved })
	pin := fixturePin(t, []byte("#!/bin/sh\nexec '"+filepath.Join(testutil.YoloBinaryDir(t), "yolo")+"' \"$@\"\n"))
	f.o.helperPin = &pin
	f.o.Workspace = t.TempDir()
	sockets, err := os.MkdirTemp(testtmp.ShortDir(), "pu")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockets) })
	h, ok := f.o.startPackUpgradeDoorway("yolo-doorway", "podman", jsonx.NewOrderedMap(), sockets, t.TempDir(), t.TempDir(), t.TempDir())
	if !ok {
		t.Fatalf("the doorway never came up:\n%s", f.terminal.String())
	}
	h.stop()
}

// A pipe that ends, or signals, before the service is reachable hands the wait back to its recheck,
// or a host with no watch would stall to the deadline.
func TestAReadyPipeThatEndsEarlyFallsBackToLooking(t *testing.T) {
	noServicePathWatch(t)
	for name, notify := range map[string]func(chan struct{}){
		"closed":   func(c chan struct{}) { close(c) },
		"signaled": func(c chan struct{}) { c <- struct{}{} },
	} {
		t.Run(name, func(t *testing.T) {
			c := make(chan struct{}, 1)
			notify(c)
			probes := 0
			// Unreachable at the first look and at the notification's; reachable at the one after.
			reachable := func() bool { probes++; return probes >= 3 }
			o := &Options{}
			if failure := o.waitServiceReadyUntilWithEvents(time.Now().Add(time.Minute), "/awaited.sock", c,
				reachable, nil, nil, nil, time.Minute); failure != "" {
				t.Fatalf("the wait failed after %d looks: %s", probes, failure)
			}
			if probes != 3 {
				t.Errorf("the service was looked for %d times, want 3", probes)
			}
		})
	}
}

// A clean placement answer is kept for that argv alone, and a refusal is never kept.
func TestDaemonPlacementIsRememberedOnlyWhenClean(t *testing.T) {
	f := newSupervisedFixture(t)
	f.o.Workspace = t.TempDir()
	clean := []string{"/usr/bin/true", "--socket", "/x.sock"}
	bad := []string{filepath.Join(f.o.Workspace, "daemon.sh")}
	for range 2 {
		if probs := f.o.daemonPlacementProblems("svc", clean); len(probs) != 0 {
			t.Fatalf("a clean argv was refused: %v", probs)
		}
		if probs := f.o.daemonPlacementProblems("svc", bad); len(probs) == 0 {
			t.Fatal("a daemon in the workspace was allowed")
		}
	}
	if len(f.o.placementClean) != 1 {
		t.Errorf("%d answers are remembered, want the clean one alone: %v", len(f.o.placementClean), f.o.placementClean)
	}
}

// An internal daemon that signals its pipe and exits without creating its socket is not reported
// ready. It exits non-zero, which ends the wait at once: a clean exit is kept waiting on as a
// possible daemonizing wrapper, so only the failing exit, not the deadline, may end it here.
func TestAnInternalDaemonThatExitsWithoutItsSocketIsNotReady(t *testing.T) {
	f := newSupervisedFixture(t)
	noServicePathWatch(t)
	f.o.ServiceReadyTimeout = time.Minute
	pin := fixturePin(t, []byte("#!/bin/sh\neval \"printf x >&$"+hostservice.ReadyFDEnv+"\"\nexit 1\n"))
	f.o.helperPin = &pin
	spec := jsonx.NewOrderedMap()
	spec.Set("command", []any{"yolo", "internal", "daemon", "probe", "{socket}"})
	sockets := t.TempDir()
	h, ok := f.o.startExternalService("internal", spec, sockets, "", "", nil)
	if ok {
		h.stop()
		t.Fatalf("a daemon that never created its socket was reported ready:\n%s", f.terminal.String())
	}
	if _, err := os.Stat(filepath.Join(sockets, "internal.sock")); err == nil {
		t.Fatal("the fixture created the socket it must not")
	}
}
