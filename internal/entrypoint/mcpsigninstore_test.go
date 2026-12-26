package entrypoint

import (
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/agentcfg/manifest"
)

// A Linux container jail has no host keychain, so its MCP sign-ins always use the file store (MA-D20).
func TestMCPSignInStoreIsFileInEveryContainerJail(t *testing.T) {
	if got := mcpSignInStore(&Env{GNUStat: true, Vars: map[string]string{}}); got != "file" {
		t.Fatalf("container jail mcpSignInStore = %q, want file", got)
	}
}

// On host the store is the user's own `mcp_sign_in_store` (MA-D19), "agent" unless set to "file".
func TestMCPSignInStoreOnHostFollowsTheUserConfig(t *testing.T) {
	host := &Env{hostTarget: true, Vars: map[string]string{}}
	if got := mcpSignInStore(host); got != "agent" {
		t.Fatalf("host with no config mcpSignInStore = %q, want agent", got)
	}
	host.Vars[MCPSignInStoreWireEnv] = "file"
	if got := mcpSignInStore(host); got != "file" {
		t.Fatalf("host with mcp_sign_in_store file = %q, want file", got)
	}
}

// Codex pins its file-backed MCP credential store only when the store is "file".
func TestCodexDerivePinsTheFileStoreOnlyWhenSelected(t *testing.T) {
	script, s := deriveSurface(t, "codex", "codex/config")
	derive := func(store string) map[string]any {
		e := &Env{GNUStat: true, hostTarget: true, Vars: map[string]string{MCPSignInStoreWireEnv: store}}
		got, _, err := deriveComputedLayer(e, s, script, surfaceSelection{Profile: "pr"},
			map[string]map[string]any{manifest.SourceProviders: codexViaProvidersTable()})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := derive("file")["mcp_oauth_credentials_store"]; got != "file" {
		t.Errorf("store file: mcp_oauth_credentials_store = %v, want file", got)
	}
	if got, has := derive("agent")["mcp_oauth_credentials_store"]; has {
		t.Errorf("store agent: mcp_oauth_credentials_store = %v, want it absent", got)
	}
}
