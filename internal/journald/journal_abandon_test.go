package journald

import (
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
	"github.com/mschulkind-oss/yolo-jail/internal/svcendpoint"
	"github.com/mschulkind-oss/yolo-jail/internal/testtmp"
)

// AN ABANDONED `yolo-journalctl -f` STOPS ITS `journalctl`. A followed unit that logs
// nothing gives the raw pump nothing to write, so a failed write cannot be what notices
// the client left — the same reason the macos-log filter watches its connection
// (TestAnAbandonedUserScopeStreamTerminatesItsLog). The raw pump used to rely on a write
// alone, which left a quiet unit's `journalctl -f` running on the host for good.
func TestAnAbandonedFollowTerminatesItsJournalctl(t *testing.T) {
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "pid")
	script := "#!/bin/sh\necho $$ > " + shquote.Quote(pidFile) + "\nexec sleep 300\n"
	if err := os.WriteFile(filepath.Join(dir, "journalctl"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	policy := grantedPolicy(t, ModeFull)
	server, client := net.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		handleConn(server, policy)
	}()
	// net.Pipe is unbuffered, so the header must be written while handleConn reads it;
	// the daemon then writes nothing until the child does, and this fake prints nothing.
	if _, err := client.Write([]byte(`{"args":["-f"]}` + "\n")); err != nil {
		t.Fatal(err)
	}
	var pid int
	for deadline := time.Now().Add(10 * time.Second); pid == 0 && time.Now().Before(deadline); {
		if b, err := os.ReadFile(pidFile); err == nil {
			pid, _ = strconv.Atoi(strings.TrimSpace(string(b)))
		}
		time.Sleep(20 * time.Millisecond)
	}
	if pid == 0 {
		t.Fatal("the fake journalctl never started")
	}
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
	// Hang up. Closing the pipe also fails the exit-frame write that follows, so the
	// handler cannot block on it.
	_ = client.Close()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the bridge kept serving a `journalctl -f` whose client had gone")
	}
	if err := syscall.Kill(pid, 0); err == nil {
		t.Errorf("the abandoned follow's journalctl (pid %d) is still running", pid)
	}
}

func TestJournalMainExitsOnSIGTERMWhenIdle(t *testing.T) {
	dir, err := os.MkdirTemp(testtmp.ShortDir(), "yj-jterm-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "journal.sock")
	grantFile := grantedFile(t, "journal", ModeUser)

	done := make(chan int, 1)
	go func() {
		done <- journalMain([]string{"--socket", sock, "--settings", grantFile}, signalStop)
	}()

	waitForUnixSocket(t, sock)
	if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}

	select {
	case rc := <-done:
		if rc != 0 {
			t.Fatalf("journalMain rc = %d, want 0", rc)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("journalMain did not exit promptly on SIGTERM when idle")
	}
}

func TestJournalMainExitsOnSIGTERMWithActiveStreamAndIdleConn(t *testing.T) {
	dir, err := os.MkdirTemp(testtmp.ShortDir(), "yj-jterm-active-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "journal.sock")
	endpoint := filepath.Join(dir, "journal.endpoint")
	grantFile := grantedFile(t, "journal", ModeFull)

	pidFile := filepath.Join(dir, "pid")
	script := "#!/bin/sh\necho $$ > " + shquote.Quote(pidFile) + "\nexec sleep 300\n"
	if err := os.WriteFile(filepath.Join(dir, "journalctl"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	done := make(chan int, 1)
	go func() {
		done <- journalMain([]string{"--socket", sock, "--settings", grantFile}, signalStop)
	}()
	waitForUnixSocket(t, sock)

	frontStop := make(chan struct{})
	frontDone := make(chan struct{})
	go func() {
		_ = svcendpoint.ServeFront(endpoint, "127.0.0.1", sock, frontStop)
		close(frontDone)
	}()
	t.Cleanup(func() {
		close(frontStop)
		<-frontDone
	})
	waitForPublishedEndpoint(t, endpoint)

	idleConn, err := dialUnix(sock)
	if err != nil {
		t.Fatalf("dial idle unix conn: %v", err)
	}
	t.Cleanup(func() { _ = idleConn.Close() })

	streamConn, err := svcendpoint.DialLocal(endpoint, 5*time.Second)
	if err != nil {
		t.Fatalf("dial endpoint: %v", err)
	}
	t.Cleanup(func() { _ = streamConn.Close() })
	if _, err := streamConn.Write([]byte(`{"args":["-f"]}` + "\n")); err != nil {
		t.Fatal(err)
	}

	var pid int
	for deadline := time.Now().Add(10 * time.Second); pid == 0 && time.Now().Before(deadline); {
		if b, err := os.ReadFile(pidFile); err == nil {
			pid, _ = strconv.Atoi(strings.TrimSpace(string(b)))
		}
		time.Sleep(10 * time.Millisecond)
	}
	if pid == 0 {
		t.Fatal("the fake journalctl never started")
	}
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })

	if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}

	select {
	case rc := <-done:
		if rc != 0 {
			t.Fatalf("journalMain rc = %d, want 0", rc)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("journalMain did not exit promptly on SIGTERM with active stream and idle conn")
	}

	if err := syscall.Kill(pid, 0); err == nil {
		t.Errorf("journalctl child (pid %d) is still running after journalMain exited", pid)
	}
}
