package decider

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

const idA = "r-0123456789abcdef0123456789abcdef"

// fakeYolo writes an executable POSIX script standing in for yolo. body runs after the argv is
// recorded into argv.txt, cwd into cwd.txt and the environment into env.txt, all in dir.
func fakeYolo(t *testing.T, body string) (bin, dir string) {
	t.Helper()
	dir = t.TempDir()
	bin = filepath.Join(dir, "yolo")
	script := `#!/bin/sh
for a in "$@"; do printf '%s\n' "$a"; done > "` + dir + `/argv.txt"
pwd > "` + dir + `/cwd.txt"
env > "` + dir + `/env.txt"
` + body + "\n"
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return bin, dir
}

func readLines(t *testing.T, path string) []string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimRight(string(b), "\n"), "\n")
}

// T18: each exit code 0 to 6 maps to its own outcome, with exactly one invocation each.
func TestExitCodesMapOnceEach_T18(t *testing.T) {
	for code := 0; code <= 6; code++ {
		bin, dir := fakeYolo(t, fmt.Sprintf("echo 'said %d' >&2\nexit %d", code, code))
		r := &Runner{Yolo: bin, Home: t.TempDir()}
		out := r.Decide(context.Background(), idA, "allow-once", nil)
		if out.Kind != "exit" || out.Exit != code {
			t.Fatalf("exit %d: got %+v", code, out)
		}
		if out.Message != fmt.Sprintf("said %d", code) {
			t.Fatalf("exit %d message %q", code, out.Message)
		}
		if n := len(readLines(t, filepath.Join(dir, "argv.txt"))); n != 2 {
			t.Fatalf("exit %d: argv has %d lines, want 2 (approve, id)", code, n)
		}
	}
}

// T18: a hang past the timeout is reported as timeout (outcome unknown), and the process group
// is killed, so a grandchild the fake started does not survive.
func TestTimeoutKillsTheWholeProcessGroup_T18(t *testing.T) {
	bin, dir := fakeYolo(t, "sleep 300 &\necho $! > \"$(dirname \"$0\")/child.pid\"\nwait")
	pidFile := filepath.Join(dir, "child.pid")
	r := &Runner{Yolo: bin, Home: t.TempDir(), Timeout: time.Hour}
	// The timeout is driven from the grandchild's pid file, not a timer race: once the pid is
	// written the child is running, so cancelling the caller's context takes the same kill path.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		for {
			if data, err := os.ReadFile(pidFile); err == nil && len(strings.TrimSpace(string(data))) > 0 {
				cancel()
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()
	out := r.Decide(ctx, idA, "allow-once", nil)
	if out.Kind != "timeout" {
		t.Fatalf("got %+v, want timeout", out)
	}
	if !strings.Contains(out.Message, "outcome is unknown") {
		t.Fatalf("timeout message %q does not say the outcome is unknown", out.Message)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(readLines(t, pidFile)[0]))
	if err != nil {
		t.Fatal(err)
	}
	// Killed children are reaped by init, not by us, so a live pid is a zombie or a runner:
	// poll briefly for the signal-0 probe to fail.
	deadline := time.Now().Add(10 * time.Second)
	for syscall.Kill(pid, 0) == nil {
		if time.Now().After(deadline) {
			t.Fatalf("grandchild %d survived the timeout", pid)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// T19: direct argv, the user's home as cwd, and YOLO_REQUEST_ID stripped from the child.
func TestDirectArgvHomeCwdAndNoRequestIDEnv_T19(t *testing.T) {
	t.Setenv("YOLO_REQUEST_ID", idA)
	home := t.TempDir()
	bin, dir := fakeYolo(t, "exit 0")
	r := &Runner{Yolo: bin, Home: home}
	if out := r.Decide(context.Background(), idA, "allow-once", nil); out.Kind != "exit" || out.Exit != 0 {
		t.Fatalf("allow: %+v", out)
	}
	if got := readLines(t, filepath.Join(dir, "argv.txt")); strings.Join(got, " ") != "approve "+idA {
		t.Fatalf("allow argv %q", got)
	}
	cwd := readLines(t, filepath.Join(dir, "cwd.txt"))[0]
	wantHome, _ := filepath.EvalSymlinks(home)
	gotCwd, _ := filepath.EvalSymlinks(cwd)
	if gotCwd != wantHome {
		t.Fatalf("cwd %q, want home %q", gotCwd, wantHome)
	}
	for _, kv := range readLines(t, filepath.Join(dir, "env.txt")) {
		if strings.HasPrefix(kv, "YOLO_REQUEST_ID=") {
			t.Fatalf("child env carries %q", kv)
		}
	}

	note := "--json" // a note beginning with a dash must stay one --note= value
	if out := r.Decide(context.Background(), idA, "deny", &note); out.Kind != "exit" {
		t.Fatalf("deny: %+v", out)
	}
	want := []string{"approve", idA, "--deny", "--note=--json"}
	if got := readLines(t, filepath.Join(dir, "argv.txt")); strings.Join(got, "\x00") != strings.Join(want, "\x00") {
		t.Fatalf("deny argv %q, want %q", got, want)
	}
}

func TestChildEnvDropsOnlyTheRequestID(t *testing.T) {
	got := childEnv([]string{"A=1", "YOLO_REQUEST_ID=x", "YOLO_REQUEST_IDX=2", "YOLO_REQUEST_ID"})
	if strings.Join(got, ",") != "A=1,YOLO_REQUEST_IDX=2" {
		t.Fatalf("childEnv %q", got)
	}
}

func TestLimitWriterKeepsAtMostTheBound(t *testing.T) {
	w := &limitWriter{w: new(bytes.Buffer), n: 4}
	n, err := w.Write([]byte("abcdefgh"))
	if n != 8 || err != nil || w.w.String() != "abcd" {
		t.Fatalf("n=%d err=%v kept=%q", n, err, w.w.String())
	}
}
