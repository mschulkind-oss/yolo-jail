//go:build linux || darwin

package run

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/ttyproxy"
)

func openDevNull(t *testing.T) *os.File {
	t.Helper()
	f, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	return f
}

// TestRelayInheritedStreamsPipesRedirectedOutputThroughTheHost pins that a non-terminal stdin with
// redirected stdout/stderr makes the proxy relay both through this process.
func TestRelayInheritedStreamsPipesRedirectedOutputThroughTheHost(t *testing.T) {
	out, err := os.Create(filepath.Join(t.TempDir(), "out"))
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	var obs ttyproxy.Observer
	relayInheritedStreams(&obs, openDevNull(t), out, out)
	if obs.Stdout == nil || obs.Stderr == nil {
		t.Fatalf("redirected stdout/stderr not relayed: %v %v", obs.Stdout, obs.Stderr)
	}
	if _, isFile := obs.Stdout.(*os.File); isFile {
		t.Fatal("the relay writer exposes the *os.File, so os/exec would pass the fd to the child")
	}
}

// TestRelayedOutputReachesTheFileThroughTheHost runs a child through the proxy with the relay and
// checks both streams land in the host-opened files.
func TestRelayedOutputReachesTheFileThroughTheHost(t *testing.T) {
	dir := t.TempDir()
	o, _ := os.Create(filepath.Join(dir, "o"))
	e, _ := os.Create(filepath.Join(dir, "e"))
	defer o.Close()
	defer e.Close()
	var obs ttyproxy.Observer
	relayInheritedStreams(&obs, openDevNull(t), o, e)
	rc, err := ttyproxy.RunWithProxyObserved([]string{"sh", "-c", "echo OUT; echo ERR >&2"}, nil, nil, obs)
	if err != nil || rc != 0 {
		t.Fatalf("rc=%d err=%v", rc, err)
	}
	for name, want := range map[string]string{"o": "OUT\n", "e": "ERR\n"} {
		b, _ := os.ReadFile(filepath.Join(dir, name))
		if string(b) != want {
			t.Errorf("%s = %q, want %q", name, b, want)
		}
	}
}

// TestRelayLeavesTerminalStdinAlone: with a terminal stdin the pty path already relays.
func TestRelayLeavesTerminalStdinAlone(t *testing.T) {
	tf, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		t.Skip("no controlling terminal")
	}
	defer tf.Close()
	var obs ttyproxy.Observer
	relayInheritedStreams(&obs, tf, openDevNull(t), openDevNull(t))
	if obs.Stdout != nil || obs.Stderr != nil {
		t.Fatal("a terminal stdin must keep the pty path")
	}
}

// TestMacosUserProxyRelaysRedirectedOutputThroughTheHost pins the call site: deleting the
// relayInheritedStreams call in runMacosUserProxy makes this fail, because the child would then
// inherit the files themselves.
func TestMacosUserProxyRelaysRedirectedOutputThroughTheHost(t *testing.T) {
	dir := t.TempDir()
	o, _ := os.Create(filepath.Join(dir, "o"))
	e, _ := os.Create(filepath.Join(dir, "e"))
	defer o.Close()
	defer e.Close()
	in := openDevNull(t)
	old := macosUserStdio
	macosUserStdio = func() (*os.File, *os.File, *os.File) { return in, o, e }
	defer func() { macosUserStdio = old }()
	// The child proves it was given pipes, not the files: a file fd would report a regular file.
	script := `echo OUT; echo ERR >&2; [ -f /dev/fd/1 ] && echo FILE >> /dev/fd/1; [ -p /dev/fd/1 ] || [ -p /proc/self/fd/1 ] || echo NOTPIPE`
	rc, err := runMacosUserProxy([]string{"sh", "-c", script}, nil, nil, func(*os.Process) {})
	if err != nil || rc != 0 {
		t.Fatalf("rc=%d err=%v", rc, err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "o"))
	if string(b) != "OUT\n" {
		t.Errorf("stdout file = %q, want the relayed %q (a child holding the file itself also adds marker lines)", b, "OUT\n")
	}
	b, _ = os.ReadFile(filepath.Join(dir, "e"))
	if string(b) != "ERR\n" {
		t.Errorf("stderr file = %q", b)
	}
}
