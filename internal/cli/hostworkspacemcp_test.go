package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHostLaunchDisclosesWorkspaceMCPSourceCollision(t *testing.T) {
	ws := t.TempDir()
	if err := os.WriteFile(filepath.Join(ws, ".mcp.json"), []byte(`{"mcpServers":{"alpha":{"command":"ws-a"}}}`), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := `{"packs":["claude","copilot"],"host_management":"own","mcp_servers":{"alpha":{"command":"user-a"}}}`
	rc, _, errs := hostGateRunIn(t, cfg, nil, nil, "claude", func(string) {
		t.Chdir(ws)
	})
	if rc != 0 {
		t.Fatalf("rc = %d:\n%s", rc, errs)
	}
	want := "mcp_servers.alpha also declared in .mcp.json; the agent's own merge order applies (usually workspace wins).\n  yolo config set mcp_servers.alpha off\n"
	if count := strings.Count(errs, want); count != 1 {
		t.Fatalf("errs count of .mcp.json collision = %d, want 1:\n%s", count, errs)
	}
}
