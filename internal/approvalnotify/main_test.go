package approvalnotify

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerhook"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
)

type processBus struct {
	*fakeBus
	events net.Conn
}

func (b *processBus) Notify(c context.Context, o string, n Notification) (uint32, error) {
	id, err := b.fakeBus.Notify(c, o, n)
	fmt.Fprintln(b.events, "ready")
	return id, err
}
func (b *processBus) CloseNotification(c context.Context, o string, id uint32) error {
	err := b.fakeBus.CloseNotification(c, o, id)
	fmt.Fprintln(b.events, "withdraw", id)
	return err
}
func (b *processBus) Close() error { fmt.Fprintln(b.events, "connection-close"); return nil }

// The fake transport exists only in this test process. It drives the production
// entry, including signal.NotifyContext, without adding a test-only CLI verb.
func TestApprovalNotifyEntryProcess(t *testing.T) {
	if os.Getenv("YOLO_TEST_NOTIFIER_SOCKET") == "" {
		return
	}
	c, err := net.Dial("unix", os.Getenv("YOLO_TEST_NOTIFIER_SOCKET"))
	if err != nil {
		os.Exit(20)
	}
	defer c.Close()
	b := &processBus{fakeBus: &fakeBus{owner: ":1.7", caps: []string{"actions"}, signals: make(chan *dbus.Signal, 8), posted: make(chan Notification, 8), lost: make(chan struct{})}, events: c}
	rc := entry(nil, os.Stdin, os.Stderr, os.Getenv, "linux", false, func(context.Context, string) (Bus, error) { return b, nil })
	os.Exit(rc)
}

// sunPathMax is the longest AF_UNIX path that binds on the tighter platform: darwin's sun_path
// is 104 bytes including the NUL. macTMPDIRLen is the length of macOS's $TMPDIR.
const (
	sunPathMax   = 103
	macTMPDIRLen = 48
)

// processSocketDir mints the events socket directory under TMPDIR without the test name:
// t.TempDir() appends the test name, which overflows sun_path under a macOS-length TMPDIR.
func processSocketDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp(os.TempDir(), "yj-an-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}
func processListener(t *testing.T) (net.Listener, string) {
	t.Helper()
	path := filepath.Join(processSocketDir(t), "events.sock")
	if len(path) > sunPathMax {
		t.Fatalf("socket path is %d bytes, over the %d-byte sun_path limit: %s; set TMPDIR shorter", len(path), sunPathMax, path)
	}
	l, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	return l, path
}

// TestProcessSocketBindsUnderAMacLengthTMPDIR pins the helper under the TMPDIR length the
// darwin runner has, on every platform, so a Linux run reproduces the darwin bind failure.
func TestProcessSocketBindsUnderAMacLengthTMPDIR(t *testing.T) {
	base, err := os.MkdirTemp(os.TempDir(), "yj-tmp-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(base) })
	dir := base
	if pad := macTMPDIRLen - len(base) - 1; pad > 0 {
		dir = filepath.Join(base, strings.Repeat("t", pad))
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("TMPDIR", dir)
	_, path := processListener(t)
	if !strings.HasPrefix(path, dir+string(filepath.Separator)) {
		t.Fatalf("socket %s is not under TMPDIR %s", path, dir)
	}
}
func acceptEvents(t *testing.T, l net.Listener) (net.Conn, *bufio.Reader) {
	t.Helper()
	l.(*net.UnixListener).SetDeadline(time.Now().Add(30 * time.Second))
	c, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	c.SetDeadline(time.Now().Add(30 * time.Second))
	t.Cleanup(func() { c.Close() })
	return c, bufio.NewReader(c)
}
func expectEvent(t *testing.T, r *bufio.Reader, want string) {
	t.Helper()
	line, err := r.ReadString('\n')
	if err != nil || strings.TrimSpace(line) != want {
		t.Fatalf("event=%q want=%q err=%v", line, want, err)
	}
}
func TestMainHandlesSIGINTAndSIGTERM(t *testing.T) {
	for _, sig := range []os.Signal{os.Interrupt, syscall.SIGTERM} {
		t.Run(sig.String(), func(t *testing.T) {
			l, path := processListener(t)
			exe, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			f := newNotifierFixture(t)
			input, _ := json.Marshal(f.event)
			cmd := exec.Command(exe, "-test.run=^TestApprovalNotifyEntryProcess$")
			cmd.Env = append(os.Environ(), "YOLO_TEST_NOTIFIER_SOCKET="+path, "YOLO_BIN="+exe, "DBUS_SESSION_BUS_ADDRESS=unix:path=/fixture")
			cmd.Stdin = bytes.NewReader(input)
			var out bytes.Buffer
			cmd.Stderr = &out
			if err = cmd.Start(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { cmd.Process.Kill() })
			_, r := acceptEvents(t, l)
			expectEvent(t, r, "ready")
			if err = cmd.Process.Signal(sig); err != nil {
				t.Fatal(err)
			}
			expectEvent(t, r, "withdraw 41")
			expectEvent(t, r, "connection-close")
			if err = cmd.Wait(); err != nil {
				t.Fatalf("process: %v %s", err, out.String())
			}
		})
	}
}
func TestBrokerHookStopsTheNotifierWhenRequestLeavesPending(t *testing.T) {
	for _, why := range []string{"decided", "expiry", "jail-ended"} {
		t.Run(why, func(t *testing.T) {
			l, path := processListener(t)
			t.Setenv("YOLO_TEST_NOTIFIER_SOCKET", path)
			t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path=/fixture")
			exe, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			var skew atomic.Int64
			s := &brokerstore.Store{Dir: filepath.Join(t.TempDir(), "store"), Source: "github", Now: func() time.Time { return time.Now().Add(time.Duration(skew.Load())) }, Revalidate: func(q brokerstore.Request) (brokerstore.Policy, error) { return q.Policy, nil }}
			q, err := s.File(brokerstore.Request{Jail: "jail", Start: "start", Workspace: "/fixture", Argv: []string{"pr", "comment", "1"}, Repo: "o/r", Set: "read-write", Policy: brokerstore.Policy{Window: time.Minute, MaxWindow: time.Hour, Uses: 1}, StdinDigest: "stdin"})
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			runner := &brokerhook.Runner{Store: s, Start: "start", Command: "exec " + shquote.Join([]string{exe, "-test.run=^TestApprovalNotifyEntryProcess$"}), Bin: exe, Dir: t.TempDir(), Interval: time.Millisecond}
			done := make(chan struct{})
			go func() { runner.Run(ctx); close(done) }()
			defer func() {
				cancel()
				select {
				case <-done:
				case <-time.After(30 * time.Second):
					t.Error("hook failed to stop")
				}
			}()
			_, r := acceptEvents(t, l)
			expectEvent(t, r, "ready")
			switch why {
			case "decided":
				_, err = s.Decide(q.ID, "pending", brokerstore.Decision{Deny: true})
			case "expiry":
				skew.Store(int64(time.Hour))
				_, _, err = s.List()
			case "jail-ended":
				err = s.End("jail", "start")
			}
			if err != nil {
				t.Fatal(err)
			}
			expectEvent(t, r, "withdraw 41")
			expectEvent(t, r, "connection-close")
		})
	}
}
func TestEntryRejectsInvalidEnvironmentAndInput(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"unsupported-os", "in-jail", "missing-bin", "relative-bin", "not-executable", "oversized-input", "wrong-schema", "trailing-json"} {
		t.Run(kind, func(t *testing.T) {
			f := newNotifierFixture(t)
			data, _ := json.Marshal(f.event)
			bin := exe
			goos := "linux"
			inJail := false
			switch kind {
			case "unsupported-os":
				goos = "windows"
			case "in-jail":
				inJail = true
			case "missing-bin":
				bin = ""
			case "relative-bin":
				bin = "yolo"
			case "not-executable":
				bin = filepath.Join(t.TempDir(), "not-executable")
				os.WriteFile(bin, []byte("x"), 0600)
			case "oversized-input":
				data = bytes.Repeat([]byte("x"), 128*1024+1)
			case "wrong-schema":
				data = []byte(`{"schema":2}`)
			case "trailing-json":
				data = append(data, []byte(`{}`)...)
			}
			called := false
			var diagnostic bytes.Buffer
			rc := entry(nil, bytes.NewReader(data), &diagnostic, func(k string) string {
				if k == "YOLO_BIN" {
					return bin
				}
				return "unix:path=/fixture"
			}, goos, inJail, func(context.Context, string) (Bus, error) { called = true; return f.bus, nil })
			if rc == 0 || called || !strings.Contains(diagnostic.String(), "host `yolo approve`") {
				t.Fatalf("rc=%d dialed=%v err=%s", rc, called, &diagnostic)
			}
		})
	}
}

// TestDecisionInterruptsAnInFlightCLIRatherThanKillingIt pins the cancellation signal: the
// fixture traps SIGINT and reports it, which a SIGKILL could never do.
func TestDecisionInterruptsAnInFlightCLIRatherThanKillingIt(t *testing.T) {
	dir := t.TempDir()
	ready := filepath.Join(dir, "ready")
	if err := syscall.Mkfifo(ready, 0o600); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "approve")
	script := "#!/bin/sh\ntrap 'kill $! 2>/dev/null; printf interrupted; exit 7' INT\nsleep 30 </dev/null >/dev/null 2>&1 &\nprintf 'ready\n' > \"$1\"\nwait\n"
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	type result struct {
		status int
		out    string
		err    error
	}
	done := make(chan result, 1)
	go func() {
		status, out, err := Decision(ctx, bin, []string{ready})
		done <- result{status, out, err}
	}()
	// The script opens the fifo for writing only after its trap is installed.
	r, err := os.Open(ready)
	if err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(r).ReadString('\n')
	r.Close()
	if err != nil || strings.TrimSpace(line) != "ready" {
		t.Fatalf("fixture not ready: %q %v", line, err)
	}
	cancel()
	select {
	case got := <-done:
		if got.err != nil || got.status != 7 || !strings.Contains(got.out, "interrupted") {
			t.Fatalf("status=%d out=%q err=%v; want the CLI interrupted and exiting 7", got.status, got.out, got.err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("Decision did not return after cancellation")
	}
}
func TestDecisionBoundsOutputAndReportsStartFailure(t *testing.T) {
	_, _, err := Decision(context.Background(), "/does/not/exist", []string{"approve"})
	if err == nil {
		t.Fatal("start failure lost")
	}
	b := &boundedOutput{}
	n, err := io.Copy(b, strings.NewReader(strings.Repeat("x", textLimit*10)))
	if err != nil || n != textLimit*10 || len(b.data) != textLimit {
		t.Fatalf("drain=%d retained=%d err=%v", n, len(b.data), err)
	}
}

// No test that drives entry with a fake bus may spawn a real guardian: it would exec YOLO_BIN,
// which is the test binary.
func init() {
	startGuard = func(string, string) func(string, uint32) (func(), error) { return nil }
}
