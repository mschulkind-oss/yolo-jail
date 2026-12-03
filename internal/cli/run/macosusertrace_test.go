package run

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/jailtrace"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/macosuser"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/tracefile"
)

func TestMacosUserRunPropagatesTraceAndIngestsStreamingSource(t *testing.T) {
	home := packHome(t)
	writeUserPacks(t, home, `[]`)
	ws, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	o := dispatchOptions(t, ws, "macos-user", &out, &errOut, nil)
	recordingOn(o)
	o.MacosUserArm = NewMacosUserArm()

	var gotTraceparent string
	var gotHomeRel string
	o.MacosUserRun = func(_ *jsonx.OrderedMap, workspace string, _, _ []string, _, _ string, overlay macosuser.HomeOverlay, _ macosuser.HostContext, _ bool, launchEnv *jsonx.OrderedMap, _ []packload.BlockedTool, _ macosuser.JailDaemons) int {
		if launchEnv != nil {
			if v, ok := launchEnv.Get(jailtrace.Env); ok {
				gotTraceparent, _ = v.(string)
			}
		}
		traceID, ok := jailtrace.TraceID(gotTraceparent)
		if !ok {
			t.Fatalf("MacosUserRun got invalid %s=%q", jailtrace.Env, gotTraceparent)
		}
		gotHomeRel, _ = paths.HomeStateRel(workspace, overlay.Sidecar)
		traceDir := filepath.Join(overlay.Sidecar, "local", "state", "yolo-jail-traces")
		if err := os.MkdirAll(traceDir, 0o755); err != nil {
			t.Fatal(err)
		}
		now := time.Now().UnixNano()
		rows := `{"t":` + itoa64(now) + `,"k":"start","name":"boot.generate_shims","pid":42}` + "\n" +
			`{"t":` + itoa64(now+int64(5*time.Millisecond)) + `,"k":"end","name":"boot.generate_shims","pid":42}` + "\n"
		if err := os.WriteFile(filepath.Join(traceDir, jailtrace.FileName(traceID)), []byte(rows), 0o644); err != nil {
			t.Fatal(err)
		}
		o.MacosUserArm.AgentStarting()
		return 0
	}

	if rc := Run(*o); rc != 0 {
		t.Fatalf("Run() = %d:\n%s", rc, errOut.String())
	}
	if gotHomeRel == "" {
		t.Fatal("expected non-empty homeRel on macos-user")
	}

	traceDir := onlyTraceDir(t)
	jailBytes, err := os.ReadFile(filepath.Join(traceDir, "jail.jsonl"))
	if err != nil {
		ents, _ := os.ReadDir(traceDir)
		diag, _ := os.ReadFile(filepath.Join(traceDir, ".diagnostic"))
		t.Fatalf("read jail.jsonl: %v (ents=%v diag=%q)", err, ents, string(diag))
	}
	if !strings.Contains(string(jailBytes), `"name":"boot.generate_shims"`) {
		t.Errorf("jail.jsonl missing ingested boot.generate_shims span:\n%s", string(jailBytes))
	}
	var foundParent bool
	var foundSpan bool
	for _, line := range strings.Split(strings.TrimSpace(string(jailBytes)), "\n") {
		var row map[string]any
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			continue
		}
		if row["k"] == "lane" {
			if p, _ := row["parent"].(string); p != "" && p == gotTraceparent[36:52] {
				foundParent = true
			}
		}
		if row["name"] == "boot.generate_shims" {
			foundSpan = true
		}
	}
	if !foundParent {
		t.Errorf("jail.jsonl lane parent did not match launch.macos_user span %q:\n%s", gotTraceparent[36:52], string(jailBytes))
	}
	if !foundSpan {
		t.Errorf("jail.jsonl missing boot.generate_shims:\n%s", string(jailBytes))
	}
}

func TestMacosUserRunStripsAmbientAndConfigTraceparentWhenRecordingOff(t *testing.T) {
	home := packHome(t)
	dir := filepath.Join(home, ".config", "yolo-jail")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	const ambient = "00-11111111111111111111111111111111-2222222222222222-01"
	cfg := `{"packs":[],"env_sources":[{"` + jailtrace.Env + `":"` + ambient + `","KEEP_ME":"1"}]}`
	if err := os.WriteFile(filepath.Join(dir, "config.jsonc"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv(jailtrace.Env, ambient)

	ws, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	o := dispatchOptions(t, ws, "macos-user", &out, &errOut, nil)
	var seenEnv *jsonx.OrderedMap
	o.MacosUserRun = fakeMacosUserRun(func(c macosUserCall) int {
		seenEnv = c.packEnv
		return 0
	})
	if rc := Run(*o); rc != 0 {
		t.Fatalf("Run() = %d:\n%s", rc, errOut.String())
	}
	if seenEnv == nil {
		t.Fatal("MacosUserRun saw nil launchEnv")
	}
	if v, ok := seenEnv.Get(jailtrace.Env); ok {
		t.Errorf("recording-off launch carried %s=%v from ambient/config env", jailtrace.Env, v)
	}
	if _, ok := seenEnv.Get("KEEP_ME"); !ok {
		t.Errorf("fixture did not compose env_sources: %v", seenEnv.Keys())
	}
}

func TestMacosUserStreamingSourceAccountUIDAndMissingMappingDegradation(t *testing.T) {
	t.Run("missing streaming trace file degrades cleanly without failing launch", func(t *testing.T) {
		home := packHome(t)
		writeUserPacks(t, home, `[]`)
		ws, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		var out, errOut bytes.Buffer
		o := dispatchOptions(t, ws, "macos-user", &out, &errOut, nil)
		recordingOn(o)
		o.MacosUserRun = fakeMacosUserRun(func(macosUserCall) int { return 0 })
		if rc := Run(*o); rc != 0 {
			t.Fatalf("Run() = %d when streaming trace missing:\n%s", rc, errOut.String())
		}
		traceDir := onlyTraceDir(t)
		if _, err := os.Stat(filepath.Join(traceDir, "jail.jsonl")); !os.IsNotExist(err) {
			t.Errorf("expected no jail.jsonl when streaming source was never created, got err=%v", err)
		}
	})

	t.Run("sandboxAccountUID controls account-mode UID admission and degrades when unavailable", func(t *testing.T) {
		orig := sandboxAccountUID
		t.Cleanup(func() { sandboxAccountUID = orig })

		sandboxAccountUID = func() (uint32, error) { return uint32(os.Geteuid()), nil }
		got := allowedSourceUIDs(registeredJailSource{Backend: "macos-user", Setup: "seatbelt-yolo-account"})
		if len(got) != 1 || got[0] != uint32(os.Geteuid()) {
			t.Errorf("allowedSourceUIDs with matching uid = %v", got)
		}

		sandboxAccountUID = func() (uint32, error) { return uint32(os.Geteuid()) + 100, nil }
		got = allowedSourceUIDs(registeredJailSource{Backend: "macos-user", Setup: "seatbelt-yolo-account"})
		if len(got) != 2 || got[1] != uint32(os.Geteuid())+100 {
			t.Errorf("allowedSourceUIDs with account uid = %v", got)
		}

		sandboxAccountUID = func() (uint32, error) { return 0, errors.New("unavailable") }
		got = allowedSourceUIDs(registeredJailSource{Backend: "macos-user", Setup: "seatbelt-yolo-account"})
		if len(got) != 1 || got[0] != uint32(os.Geteuid()) {
			t.Errorf("allowedSourceUIDs when unavailable = %v", got)
		}
	})
}

func onlyTraceDir(t *testing.T) string {
	t.Helper()
	root := paths.TracesDir()
	ents, err := os.ReadDir(root)
	if err != nil {
		t.Fatalf("read traces root %s: %v", root, err)
	}
	var dirs []string
	for _, e := range ents {
		if e.IsDir() && tracefile.IsTraceID(e.Name()) {
			dirs = append(dirs, filepath.Join(root, e.Name()))
		}
	}
	if len(dirs) != 1 {
		t.Fatalf("expected 1 trace dir in %s, got %d (%v)", root, len(dirs), dirs)
	}
	return dirs[0]
}

func itoa64(v int64) string {
	b, _ := json.Marshal(v)
	return string(b)
}
