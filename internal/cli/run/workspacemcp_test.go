package run

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

func TestMacosUserLaunchDisclosesWorkspaceMCPSourceCollision(t *testing.T) {
	o, stderr, seen := overrideNativeLaunch(t, `
packs = ["claude", "copilot"]

[mcp_servers.alpha]
command = "user-a"
`, shellWith(nil))
	o.Args = []string{"claude"}
	o.ProfileName = ""
	if err := os.MkdirAll(filepath.Join(o.Workspace, ".vscode"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(o.Workspace, ".mcp.json"), []byte(`{"mcpServers":{"alpha":{"command":"ws-a"}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(o.Workspace, ".vscode", "mcp.json"), []byte(`// comment
{"servers":{"alpha":{"command":"ws-b"},},}`), 0o644); err != nil {
		t.Fatal(err)
	}

	rc := Run(*o)
	if rc != 0 || !seen.reached {
		t.Fatalf("Run() = %d (reached=%v)\nstderr:\n%s", rc, seen.reached, stderr.String())
	}

	wantMCP := "mcp_servers.alpha also declared in .mcp.json; the agent's own merge order applies (usually workspace wins).\n  yolo config set mcp_servers.alpha off\n"
	wantVSCode := "mcp_servers.alpha also declared in .vscode/mcp.json; the agent's own merge order applies (usually workspace wins).\n  yolo config set mcp_servers.alpha off\n"
	got := stderr.String()
	if count := strings.Count(got, wantMCP); count != 1 {
		t.Fatalf("stderr count of .mcp.json collision = %d, want 1 (deduplicated across claude & copilot):\n%s", count, got)
	}
	if count := strings.Count(got, wantVSCode); count != 1 {
		t.Fatalf("stderr count of .vscode/mcp.json collision = %d, want 1:\n%s", count, got)
	}

	launchLog, err := os.ReadFile(paths.FindWorkspaceLog(o.Workspace, LaunchLogName))
	if err != nil {
		t.Fatalf("read launch.log: %v", err)
	}
	if !strings.Contains(string(launchLog), wantMCP) || !strings.Contains(string(launchLog), wantVSCode) {
		t.Fatalf("launch.log missing collision disclosure:\n%s", string(launchLog))
	}
}

func TestContainerFreshLaunchDisclosesWorkspaceMCPSourceCollision(t *testing.T) {
	home := packHome(t)
	writeUserConfigTOML(t, home, `
packs = ["claude", "copilot"]

[mcp_servers.alpha]
command = "user-a"
`)
	ws := t.TempDir()
	if err := os.WriteFile(filepath.Join(ws, ".mcp.json"), []byte(`{"mcpServers":{"alpha":{"command":"ws-a"}}}`), 0o644); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	var execRec [][]string
	o := dispatchOptions(t, ws, "podman", &stdout, &stderr, &execRec)
	o.Args = []string{"claude"}
	o.Exec = func(argv []string, _ string, _ []string, _ time.Duration) ExecResult {
		execRec = append(execRec, argv)
		return ExecResult{Ran: true, RC: 0}
	}

	rc := Run(*o)
	want := "mcp_servers.alpha also declared in .mcp.json; the agent's own merge order applies (usually workspace wins).\n  yolo config set mcp_servers.alpha off\n"
	if count := strings.Count(stderr.String(), want); count != 1 {
		t.Fatalf("Run() = %d, stderr count of .mcp.json collision = %d, want 1:\n%s", rc, count, stderr.String())
	}
}
