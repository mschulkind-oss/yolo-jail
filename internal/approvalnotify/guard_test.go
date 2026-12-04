package approvalnotify

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"

	"github.com/godbus/dbus/v5"
)

// guardFixture runs the guardian against a fake bus; the returned writer stands for the
// notifier's end of the pipe, and the channel carries the guardian's exit status.
func guardFixture(t *testing.T, bus *fakeBus) (io.WriteCloser, <-chan int, *bytes.Buffer) {
	t.Helper()
	r, w := io.Pipe()
	done := make(chan int, 1)
	var errout bytes.Buffer
	go func() {
		done <- guardRun(context.Background(), r, &errout, "unix:path=/private/bus", func(context.Context, string) (Bus, error) { return bus, nil })
	}()
	return w, done, &errout
}
func newGuardBus() *fakeBus {
	return &fakeBus{owner: ":1.7", signals: make(chan *dbus.Signal), lost: make(chan struct{})}
}

// The notifier's death closes the pipe with no release byte, however it died; the guardian
// then closes the notification by id. The test waits on the guardian's exit, not a clock.
func TestGuardClosesTheNotificationWhenTheNotifierDies(t *testing.T) {
	bus := newGuardBus()
	w, done, errout := guardFixture(t, bus)
	io.WriteString(w, ":1.7 41\n")
	w.Close()
	if rc := <-done; rc != 0 {
		t.Fatalf("guard exited %d: %s", rc, errout)
	}
	if !reflect.DeepEqual(bus.closed, []uint32{41}) {
		t.Fatalf("closed %v", bus.closed)
	}
}

func TestGuardDoesNothingAfterARelease(t *testing.T) {
	bus := newGuardBus()
	w, done, _ := guardFixture(t, bus)
	io.WriteString(w, ":1.7 41\nr")
	w.Close()
	if rc := <-done; rc != 0 || len(bus.closed) != 0 {
		t.Fatalf("rc=%d closed=%v", rc, bus.closed)
	}
}

func TestGuardNeverClosesAReplacementDaemonsID(t *testing.T) {
	bus := newGuardBus()
	bus.owner = ":1.9"
	w, done, _ := guardFixture(t, bus)
	io.WriteString(w, ":1.7 41\n")
	w.Close()
	if rc := <-done; rc != 0 || len(bus.closed) != 0 {
		t.Fatalf("rc=%d closed=%v", rc, bus.closed)
	}
}

func TestGuardRefusesAMalformedHandoff(t *testing.T) {
	for _, in := range []string{"", "41\n", ":1.7 0\n", ":1.7 x\n", "1.7 41\n", ":1.7 41 9\n"} {
		bus := newGuardBus()
		w, done, _ := guardFixture(t, bus)
		io.WriteString(w, in)
		w.Close()
		if rc := <-done; rc == 0 || len(bus.closed) != 0 {
			t.Fatalf("%q: rc=%d closed=%v", in, rc, bus.closed)
		}
	}
}

// Run must hand the id it learned to the guard, and release it only once it has closed the
// notification itself. Deleting the Guard call in Run fails this test.
func TestRunGuardsTheIssuedIDAndReleasesAfterWithdraw(t *testing.T) {
	f := newNotifierFixture(t)
	var events []string
	f.deps.Guard = func(owner string, id uint32) (func(), error) {
		events = append(events, "guard "+owner+" "+string(rune('0'+id%10)))
		return func() { events = append(events, "release") }, nil
	}
	f.bus.duringNotify = func() { f.cancel() }
	f.start()
	f.waitDone()
	want := []string{"guard :1.7 1", "release"}
	if !reflect.DeepEqual(events, want) || !reflect.DeepEqual(f.bus.closed, []uint32{41}) {
		t.Fatalf("events=%v closed=%v", events, f.bus.closed)
	}
}

func TestRunWithoutCoverWithdrawsAndFails(t *testing.T) {
	f := newNotifierFixture(t)
	f.deps.Guard = func(string, uint32) (func(), error) { return nil, io.ErrClosedPipe }
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	err := Run(ctx, f.event, f.deps)
	if err == nil || !strings.Contains(err.Error(), "guard") || !reflect.DeepEqual(f.bus.closed, []uint32{41}) {
		t.Fatalf("err=%v closed=%v", err, f.bus.closed)
	}
}

// The production spawn must hand the guardian the id on stdin, in a session of its own, and
// signal the release on stdin. A fifo-writing stand-in for yolo lets the test read until the
// guardian's stdin ends, an event.
func TestSpawnGuardHandsOverTheIDAndRelease(t *testing.T) {
	dir := processSocketDir(t)
	fifo := filepath.Join(dir, "out")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "yolo")
	script := "#!/bin/sh\n[ \"$1 $2\" = \"internal " + GuardVerb + "\" ] || exit 3\nps -o sid= -p $$ | tr -d ' ' > " + fifo + ".sid 2>/dev/null\ncat > " + fifo + "\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	release, err := spawnGuard(bin, "unix:path=/x", ":1.7", 41)
	if err != nil {
		t.Fatal(err)
	}
	release()
	got, err := os.ReadFile(fifo)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != ":1.7 41\nr" {
		t.Fatalf("guardian read %q", got)
	}
}
