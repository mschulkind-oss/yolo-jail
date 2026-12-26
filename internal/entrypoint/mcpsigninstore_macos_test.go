package entrypoint

import "testing"

// A macos-user sandbox (BSD stat, not a container, not a host launch) takes the user's store: "agent"
// by default and "file" only when the launch hands it "file" (MA-D19, MA-D20).
func TestMCPSignInStoreOnMacosUserFollowsTheUserConfig(t *testing.T) {
	mac := &Env{GNUStat: false, hostTarget: false, Vars: map[string]string{}}
	if got := mcpSignInStore(mac); got != "agent" {
		t.Fatalf("macos-user with no config mcpSignInStore = %q, want agent", got)
	}
	mac.Vars[MCPSignInStoreWireEnv] = "agent"
	if got := mcpSignInStore(mac); got != "agent" {
		t.Fatalf("macos-user with mcp_sign_in_store agent = %q, want agent", got)
	}
	mac.Vars[MCPSignInStoreWireEnv] = "file"
	if got := mcpSignInStore(mac); got != "file" {
		t.Fatalf("macos-user with mcp_sign_in_store file = %q, want file", got)
	}
}
