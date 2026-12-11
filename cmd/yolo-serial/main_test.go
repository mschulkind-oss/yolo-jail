package main

import (
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestNoArgsPrintsUsage(t *testing.T) {
	var rc int
	stdout, stderr := captureStdio(t, func() { rc = run([]string{}) })
	if rc != 2 {
		t.Errorf("run([]) = %d, want 2", rc)
	}
	if stdout != "" {
		t.Errorf("run([]) wrote to stdout: %q", stdout)
	}
	if !strings.Contains(stderr, "Usage:") {
		t.Errorf("run([]) stderr missing Usage:\n%s", stderr)
	}
}

func TestHelpFlag(t *testing.T) {
	for _, arg := range []string{"--help", "-h", "help"} {
		t.Run(arg, func(t *testing.T) {
			var rc int
			stdout, stderr := captureStdio(t, func() { rc = run([]string{arg}) })
			if rc != 0 {
				t.Errorf("run([%s]) = %d, want 0", arg, rc)
			}
			if stderr != "" {
				t.Errorf("run([%s]) wrote to stderr: %q", arg, stderr)
			}
			for _, want := range []string{"Usage:", "Examples:", "yolo-serial list", "yolo-serial read "} {
				if !strings.Contains(stdout, want) {
					t.Errorf("stdout missing %q:\n%s", want, stdout)
				}
			}
		})
	}
}

func TestUnknownSubcommand(t *testing.T) {
	rc := run([]string{"unknown-cmd"})
	if rc != 2 {
		t.Errorf("run([unknown-cmd]) = %d, want 2", rc)
	}
}

// TestOpenPty: openPty gives a PTY on the two platforms this client runs on, a container jail
// (pty_linux.go, /dev/pts/N) and the macos-user guest (pty_darwin.go, /dev/ttysNNN), and refuses
// on every other (pty_other.go). pty_darwin_test.go also carries bytes across the darwin pair.
func TestOpenPty(t *testing.T) {
	slavePrefix := map[string]string{"linux": "/dev/pts/", "darwin": "/dev/ttys"}
	master, slavePath, err := openPty()
	want, supported := slavePrefix[runtime.GOOS]
	if !supported {
		if err == nil {
			master.Close()
			t.Errorf("openPty on %s succeeded, want the unsupported-platform error", runtime.GOOS)
		}
		return
	}
	if err != nil {
		t.Fatalf("openPty failed on %s: %v", runtime.GOOS, err)
	}
	defer master.Close()
	if !strings.HasPrefix(slavePath, want) {
		t.Errorf("slavePath = %q, want %s...", slavePath, want)
	}
	// Pollable, so Close cancels a parked Read or Write (ptysignal_test.go has why). A deadline
	// is refused on a file Go does not poll.
	if err := master.SetDeadline(time.Now().Add(time.Minute)); err != nil {
		t.Errorf("the master is not pollable, so closing it cannot unblock runPty: %v", err)
	}
}
