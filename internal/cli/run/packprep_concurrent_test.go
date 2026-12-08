package run

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/macosuser"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	yoloruntime "github.com/mschulkind-oss/yolo-jail/internal/runtime"
)

// TestStagePacksPreservesPrecedenceAndWarningOrder verifies that concurrent pack
// staging in stagePacksInto preserves config precedence order and deterministic
// warning order across multiple local and embedded packs.
func TestStagePacksPreservesPrecedenceAndWarningOrder(t *testing.T) {
	home := packHome(t)
	packA := t.TempDir()
	packB := t.TempDir()
	for name, dir := range map[string]string{"alpha": packA, "beta": packB} {
		if err := os.WriteFile(filepath.Join(dir, "pack.toml"), []byte("name = \""+name+"\"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte("briefing from "+name+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// Both local packs exclude everything so both emit the 0-files-staged warning;
	// concurrent staging must still emit alpha's warning before beta's.
	writeUserPacks(t, home, `[
		{"name": "alpha", "source": "file://`+packA+`", "exclude": ["*"]},
		"claude",
		{"name": "beta", "source": "file://`+packB+`", "exclude": ["*"]}
	]`)
	ws := t.TempDir()
	var stdout, stderr bytes.Buffer
	o := &Options{Workspace: ws, Stdout: &stdout, Stderr: &stderr}
	fillDefaults(o)
	staged, ok := o.stageRunPacks(yoloruntime.FromWorkspace(ws))
	if !ok {
		t.Fatalf("stageRunPacks failed:\n%s", stderr.String())
	}
	t.Cleanup(func() { discardPackTree(yoloruntime.FromWorkspace(ws), staged.root) })

	var names []string
	for _, p := range staged.packs {
		names = append(names, p.Name)
	}
	wantOrder := []string{"alpha", "claude", "beta", "cgroup-delegate", "claude-auth", "wire-bridge", "mcp-auth"}
	if !slices.Equal(names, wantOrder) {
		t.Fatalf("staged pack order = %v, want %v", names, wantOrder)
	}

	out := stderr.String()
	alphaIdx := strings.Index(out, "pack alpha staged 0 files")
	betaIdx := strings.Index(out, "pack beta staged 0 files")
	if alphaIdx < 0 || betaIdx < 0 || alphaIdx >= betaIdx {
		t.Fatalf("expected alpha warning before beta warning in deterministic order, got:\n%s", out)
	}
}

// TestRunPreservesPerfSpansWithConcurrentPackPrep verifies that a cold launch
// with Timing enabled emits each expected perf span exactly once and delivers
// all staged packs cleanly.
func TestRunPreservesPerfSpansWithConcurrentPackPrep(t *testing.T) {
	home := hostRefreshEnv(t)
	local := t.TempDir()
	if err := os.WriteFile(filepath.Join(local, "pack.toml"), []byte("name = \"localp\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(local, "briefing"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(local, "briefing", "rules.md"), []byte("hello from localp\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeUserPacks(t, home, `["claude", "guardrails", {"name": "localp", "source": "file://`+local+`"}]`)
	ws := t.TempDir()

	var stdout, stderr bytes.Buffer
	o := dispatchOptions(t, ws, "macos-user", &stdout, &stderr, nil)
	o.Timing = true
	o.MacosUserRun = func(_ *jsonx.OrderedMap, _ string, _, _ []string, _, packRoot string, _ macosuser.HomeOverlay, _ macosuser.HostContext, _ bool, _ *jsonx.OrderedMap, _ []packload.BlockedTool, _ macosuser.JailDaemons) int {
		if _, err := os.Stat(filepath.Join(packRoot, "localp", "briefing", "rules.md")); err != nil {
			t.Errorf("localp briefing missing from staged packRoot %s: %v", packRoot, err)
		}
		return 0
	}
	if rc := Run(*o); rc != 0 {
		t.Fatalf("Run() = %d, want 0\nstdout:\n%s\nstderr:\n%s", rc, stdout.String(), stderr.String())
	}

	data, err := os.ReadFile(paths.WorkspaceLogPath(ws, HostPerfLogName))
	if err != nil {
		t.Fatal(err)
	}
	perfText := string(data)
	for _, span := range []string{"launch.probe.config", "launch.stage_packs"} {
		if n := strings.Count(perfText, "start  "+span+"\n"); n != 1 {
			t.Errorf("start  %s count = %d, want 1\nperf:\n%s", span, n, perfText)
		}
		if n := strings.Count(perfText, "end    "+span+"  dur="); n != 1 {
			t.Errorf("end    %s count = %d, want 1\nperf:\n%s", span, n, perfText)
		}
	}
}
