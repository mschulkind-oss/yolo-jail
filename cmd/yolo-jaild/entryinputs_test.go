package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/supervisor"
	"github.com/mschulkind-oss/yolo-jail/internal/testtmp"
)

const snapshotID = "0123456789abcdef"

func writeSnapshot(t *testing.T, home string) {
	t.Helper()
	body := "export DEF=${DEF:-'it'\\''s'}\n" + entrypoint.EntryChannelSectionHeader + "\n"
	for _, k := range entrypoint.WireTables() {
		body += "export " + k + "='{}'\n"
	}
	body += "export SHARED='entry'\nexport YOLO_SERVICE_OPEN_TOKEN='" + strings.Repeat("cd", 32) + "'\n" +
		entrypoint.ScopedCallerTokenRecord("YOLO_SERVICE_FIX_TOKEN", strings.Repeat("ab", 32))
	dir := filepath.Join(home, entrypoint.SessionSnapshotDirRel(snapshotID))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{"yolo-user-env.sh": body, "pi.sh": "export AGENT_ONLY='secret'\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestReadEntryInputs(t *testing.T) {
	home := t.TempDir()
	writeSnapshot(t, home)
	in, err := readEntryInputs(home, snapshotID)
	if err != nil {
		t.Fatal(err)
	}
	if in.Exports["SHARED"] != "entry" || in.Defaults["DEF"] != "it's" || len(in.Defaults) != 1 {
		t.Errorf("inputs = %+v", in)
	}
	if in.Tokens["YOLO_SERVICE_FIX_TOKEN"] != strings.Repeat("ab", 32) || in.Tokens["YOLO_SERVICE_OPEN_TOKEN"] == "" {
		t.Errorf("tokens = %v", in.Tokens)
	}
	if _, leaked := in.Exports["AGENT_ONLY"]; leaked {
		t.Error("an agent's own file was read")
	}

	path := filepath.Join(home, entrypoint.SessionSnapshotDirRel(snapshotID), "yolo-user-env.sh")
	if err := os.Rename(path, path+".real"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path+".real", path); err != nil {
		t.Fatal(err)
	}
	for name, id := range map[string]string{"a link": snapshotID, "a path": "../../x", "absent": "ffffffffffffffff", "no shared file": ""} {
		if _, err := readEntryInputs(home, id); err == nil {
			t.Errorf("%s was read", name)
		}
	}
}

// THE TWO SUBCOMMANDS TOGETHER, through run: `supervise` holds the addition and reads the snapshot
// with readEntryInputs, and `supervise-control` is what asks it to.
func TestSuperviseAddsADaemonFromAnEntrySnapshot(t *testing.T) {
	home, out := t.TempDir(), filepath.Join(t.TempDir(), "env")
	writeSnapshot(t, home)
	dir, err := os.MkdirTemp(testtmp.ShortDir(), "yj")
	if err != nil {
		t.Fatal(err)
	}
	old := supervisor.ControlDir
	supervisor.ControlDir = filepath.Join(dir, "s")
	t.Cleanup(func() { supervisor.ControlDir = old; os.RemoveAll(dir) })
	t.Setenv("HOME", home)
	t.Setenv("JAIL_HOME", home)
	t.Setenv("YOLO_JAIL_DAEMONS", "")
	t.Setenv(paths.LaunchIDEnv, "launch-1")
	additions, _ := json.Marshal([]map[string]any{{"name": "fix", "caller_token": true,
		"cmd": []string{"/bin/sh", "-c", `env > "$0"; echo ready fix >&3; exec sleep 300`, out}}})
	t.Setenv(paths.JailDaemonAdditionsEnv, string(additions))

	done := make(chan int, 1)
	go func() { done <- run([]string{"supervise"}) }()
	for !supervisor.ControlAnswers() {
		select {
		case rc := <-done:
			t.Fatalf("supervise returned %d with an eligible addition", rc)
		case <-time.After(time.Millisecond):
		}
	}
	ask := func(req supervisor.ControlRequest) supervisor.ControlReply {
		t.Helper()
		req.Version, req.Instance = supervisor.ControlVersion, "launch-1"
		body, _ := json.Marshal(req)
		oldIn, oldOut := os.Stdin, os.Stdout
		defer func() { os.Stdin, os.Stdout = oldIn, oldOut }()
		inR, inW, _ := os.Pipe()
		outR, outW, _ := os.Pipe()
		_, _ = inW.Write(body)
		inW.Close()
		os.Stdin, os.Stdout = inR, outW
		rc := run([]string{"supervise-control"})
		outW.Close()
		got, _ := io.ReadAll(outR)
		inR.Close()
		outR.Close()
		var reply supervisor.ControlReply
		if err := json.NewDecoder(bytes.NewReader(got)).Decode(&reply); err != nil || rc != 0 {
			t.Fatalf("%s: rc %d, %s", body, rc, got)
		}
		return reply
	}
	handle := ask(supervisor.ControlRequest{Op: supervisor.OpPrepare, RequestID: "r", Daemons: []string{"fix"}}).Handle
	ask(supervisor.ControlRequest{Op: supervisor.OpCommit, Handle: handle, Snapshot: snapshotID})
	env, _ := os.ReadFile(out)
	// Never print the environment: it holds whatever the machine running the test exports.
	for want, present := range map[string]bool{"SHARED=entry\n": true,
		"YOLO_SERVICE_FIX_TOKEN=" + strings.Repeat("ab", 32) + "\n": true,
		"AGENT_ONLY=": false, "YOLO_SERVICE_OPEN_TOKEN=": false} {
		if strings.Contains(string(env), want) != present {
			t.Errorf("the daemon's environment: %q present = %v, want %v", want, !present, present)
		}
	}
	if err := syscall.Kill(syscall.Getpid(), syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	<-done
}
