package brokerhook

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// commandSwitch is a hook command a test changes while the runner runs, as the user config
// changes under a running broker.
type commandSwitch struct {
	mu  sync.Mutex
	cmd string
	err error
}

func (s *commandSwitch) set(cmd string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cmd, s.err = cmd, err
}

func (s *commandSwitch) read() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cmd, s.err
}

// startWithCommandFunc runs a runner whose command is read at each request, not at start.
func (f *fixture) startWithCommandFunc(t *testing.T, sw *commandSwitch, log *syncBuffer) func() {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	r := &Runner{Store: f.store, Start: "start", CommandFunc: sw.read, Interval: 5 * time.Millisecond, Log: log}
	done := make(chan struct{})
	go func() { r.Run(ctx); close(done) }()
	time.Sleep(50 * time.Millisecond) // Run reads the store once before it watches
	return func() {
		cancel()
		<-done
	}
}

// The user can change on_request while the broker runs: each request reads the command
// current when it is filed, so a request filed after the change runs the new command.
func TestTheHookCommandIsReadAtEachRequest(t *testing.T) {
	f := newFixture(t)
	out := filepath.Join(f.dir, "runs")
	var sw commandSwitch
	sw.set("echo first >>'"+out+"'", nil)
	var log syncBuffer
	stop := f.startWithCommandFunc(t, &sw, &log)
	defer stop()
	if _, err := f.store.File(f.filing); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the first command", func() bool { b, _ := os.ReadFile(out); return string(b) == "first\n" })

	sw.set("echo second >>'"+out+"'", nil)
	second := f.filing
	second.Argv = []string{"pr", "comment", "2", "--body", "hi"}
	second.StdinDigest = "digest-2"
	if _, err := f.store.File(second); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the changed command", func() bool { b, _ := os.ReadFile(out); return string(b) == "first\nsecond\n" })
}

// An empty command runs nothing for the request filed while it is empty, and a command that
// cannot be read runs nothing and is logged, while the request still waits for `yolo approve`.
func TestAnEmptyOrUnreadableCommandRunsNothing(t *testing.T) {
	f := newFixture(t)
	out := filepath.Join(f.dir, "runs")
	var sw commandSwitch
	sw.set("", nil)
	var log syncBuffer
	stop := f.startWithCommandFunc(t, &sw, &log)
	defer stop()
	if _, err := f.store.File(f.filing); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond) // ten ticks

	sw.set("", os.ErrPermission)
	unreadable := f.filing
	unreadable.Argv = []string{"pr", "comment", "2", "--body", "hi"}
	unreadable.StdinDigest = "digest-2"
	if _, err := f.store.File(unreadable); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the unreadable command to be logged", func() bool { return strings.Contains(log.String(), "on_request") })
	if b, _ := os.ReadFile(out); len(b) != 0 {
		t.Fatalf("a hook ran for %q with no command", b)
	}
}
