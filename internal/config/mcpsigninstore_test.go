package config

import (
	"path/filepath"
	"strings"
	"testing"
)

// mcp_sign_in_store defaults to "agent" and is user-scope only (MA-D19).
func TestMCPSignInStoreDefaultsAgentAndRefusesWorkspaceScope(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("YOLO_VERSION", "")
	if got := MCPSignInStore(); got != MCPSignInStoreAgent {
		t.Fatalf("MCPSignInStore with no user config = %q, want agent", got)
	}

	ws := t.TempDir()
	write(t, filepath.Join(ws, WorkspaceConfigName), `{"mcp_sign_in_store": "file"}`)
	errs, _ := ValidateConfig(decode(t, `{"mcp_sign_in_store": "file"}`), ws, nil)
	joined := strings.Join(errs, "\n")
	if !strings.Contains(joined, "yolo config set mcp_sign_in_store file --user") {
		t.Errorf("ValidateConfig errors = %q, want the --user verb named", joined)
	}
}
