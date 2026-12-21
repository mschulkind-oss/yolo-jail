package config

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// mcpServerUserConfig writes a user config holding the given [allow.mcp_servers] body (the levels)
// under a fresh HOME, and returns a workspace path inside it.
func mcpServerUserConfig(t *testing.T, allowBody string) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	body := allowBody
	path := paths.UserConfigDisplayPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(home, "ws")
}

// TestMCPServerGrantDefaultOff pins the default: with no [allow.mcp_servers] and no approval, a
// legacy once-server the workspace requests is granted to nothing.
func TestMCPServerGrantDefaultOff(t *testing.T) {
	ws := mcpServerUserConfig(t, "")
	userCfg, err := UserScopeConfig(false, func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	wsCfg := decode(t, `{"requests":{"mcp_servers":["srv-a"]}}`)
	if err := CheckMCPServerGrant(ws, userCfg, wsCfg, "srv-a"); err == nil {
		t.Fatal("srv-a granted with no user permit; grants must be default-off")
	}
}

// TestMCPServerGrantAlways pins that an `always` ceiling grants a server to any workspace without
// a request or approval.
func TestMCPServerGrantAlways(t *testing.T) {
	ws := mcpServerUserConfig(t, "[allow.mcp_servers]\nalways = [\"srv-a\"]\n")
	userCfg, err := UserScopeConfig(false, func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	if err := CheckMCPServerGrant(ws, userCfg, nil, "srv-a"); err != nil {
		t.Fatalf("always-permitted srv-a not granted: %v", err)
	}
}

// TestMCPServerGrantOnRequestNeedsGateApproval pins that on_request + a workspace request is pending
// until the gate records approval, and that the grant is then the host's record, not the request.
func TestMCPServerGrantOnRequestNeedsGateApproval(t *testing.T) {
	ws := mcpServerUserConfig(t, "[allow.mcp_servers]\non_request = [\"srv-a\"]\n")
	if err := os.MkdirAll(ws, 0o700); err != nil {
		t.Fatal(err)
	}
	userCfg, err := UserScopeConfig(false, func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	wsCfg := decode(t, `{"requests":{"mcp_servers":["srv-a"]}}`)
	if err := CheckMCPServerGrant(ws, userCfg, wsCfg, "srv-a"); err == nil {
		t.Fatal("srv-a granted before the gate approved it")
	}
	if err := RecordApproval(ws, wsCfg, nil); err != nil {
		t.Fatalf("RecordApproval: %v", err)
	}
	approved, err := ReadApprovedMCPServers(ws)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(approved, []string{"srv-a"}) {
		t.Fatalf("approved = %v, want [srv-a]", approved)
	}
	if err := CheckMCPServerGrant(ws, userCfg, wsCfg, "srv-a"); err != nil {
		t.Fatalf("srv-a not granted after gate approval: %v", err)
	}
}

// TestMCPServerGrantNeverWins pins that a `never` entry overrides an `always` for the same server.
func TestMCPServerGrantNeverWins(t *testing.T) {
	ws := mcpServerUserConfig(t, "[allow.mcp_servers]\nalways = [\"srv-a\"]\nnever = [\"srv-a\"]\n")
	userCfg, err := UserScopeConfig(false, func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	if err := CheckMCPServerGrant(ws, userCfg, nil, "srv-a"); err == nil {
		t.Fatal("srv-a granted despite a never entry")
	}
}

// TestMCPServerGrantTwoWorkspacesIsolated pins that approving a server for workspace A never grants
// it to workspace B: each workspace's record is its own.
func TestMCPServerGrantTwoWorkspacesIsolated(t *testing.T) {
	wsA := mcpServerUserConfig(t, "[allow.mcp_servers]\non_request = [\"srv-a\"]\n")
	wsB := filepath.Join(filepath.Dir(wsA), "other")
	for _, ws := range []string{wsA, wsB} {
		if err := os.MkdirAll(ws, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	userCfg, err := UserScopeConfig(false, func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	wsCfg := decode(t, `{"requests":{"mcp_servers":["srv-a"]}}`)
	if err := RecordApproval(wsA, wsCfg, nil); err != nil {
		t.Fatalf("RecordApproval A: %v", err)
	}
	if err := CheckMCPServerGrant(wsA, userCfg, wsCfg, "srv-a"); err != nil {
		t.Fatalf("workspace A not granted after approval: %v", err)
	}
	if err := CheckMCPServerGrant(wsB, userCfg, wsCfg, "srv-a"); err == nil {
		t.Fatal("workspace B granted srv-a from workspace A's approval")
	}
}
