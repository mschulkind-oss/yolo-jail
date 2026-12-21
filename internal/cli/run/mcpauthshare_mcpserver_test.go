package run

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

// mcpServerOnceInput is a launch whose user config holds one legacy sign_in = "once" server with no
// auth_service, granted to the workspace only through granted.
func mcpServerOnceInput(t *testing.T, granted []string) LaunchInputContext {
	t.Helper()
	userAny, err := jsonx.Decode([]byte(`{"legacy-srv": {"url": "https://mcp.example.test/legacy", "sign_in": "once"}}`))
	if err != nil {
		t.Fatal(err)
	}
	userMap := userAny.(*jsonx.OrderedMap)
	effectiveMap := packload.ComposeMCPServers(userMap, nil, "/home/agent")
	return LaunchInputContext{
		Container:           "jail-test",
		Workspace:           t.TempDir(),
		Runtime:             "podman",
		MCPProven:           true,
		EffectiveMCPServers: effectiveMap,
		UserOnlyMCPServers:  userMap,
		MCPScopes:           packload.MCPServerScopes(effectiveMap, userMap),
		GrantedMCPServers:   granted,
	}
}

// TestOnceServerMCPGrantDefaultOffWithholds pins GS-D5 / OQ-GS2: a plain once-server with no
// mcp_servers grant is withheld from the share and named, not shared.
func TestOnceServerMCPGrantDefaultOffWithholds(t *testing.T) {
	once, _, withheldMCP, err := onceServersAndWithheldOf(mcpServerOnceInput(t, nil))
	if err != nil {
		t.Fatal(err)
	}
	if len(once) != 0 {
		t.Fatalf("default-off once = %+v, want none shared", once)
	}
	if !slices.Equal(withheldMCP, []string{"legacy-srv"}) {
		t.Fatalf("withheldMCP = %v, want [legacy-srv]", withheldMCP)
	}
}

// TestOnceServerMCPGrantGrantedIsShared pins that a granted once-server is shared and not withheld.
func TestOnceServerMCPGrantGrantedIsShared(t *testing.T) {
	once, _, withheldMCP, err := onceServersAndWithheldOf(mcpServerOnceInput(t, []string{"legacy-srv"}))
	if err != nil {
		t.Fatal(err)
	}
	if len(withheldMCP) != 0 {
		t.Fatalf("withheldMCP = %v, want none for a granted server", withheldMCP)
	}
	if len(once) != 1 || once[0].Name != "legacy-srv" {
		t.Fatalf("once = %+v, want legacy-srv shared", once)
	}
}

// TestWithheldOnceServerNoticeSaysCredentialIsSharedButUseIsPerWorkspace pins the launch
// disclosure's distinction: the sign-in credential is machine-wide, permission to use it is per
// workspace, and the notice names the exact next-step verbs.
func TestWithheldOnceServerNoticeSaysCredentialIsSharedButUseIsPerWorkspace(t *testing.T) {
	in := mcpServerOnceInput(t, nil)
	data, err := mcpShareFromPacks(in, nil)
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	(&Options{Stderr: &stderr}).noteMCPAuthShare(in, data)
	out := stderr.String()
	for _, want := range []string{
		"MCP server 'legacy-srv'",
		"withheld from this launch (default-off)",
		"one credential shared by every jail on this machine",
		"only after it is granted",
		"yolo request mcp_servers legacy-srv",
		"yolo allow mcp_servers on_request legacy-srv",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("withheld notice %q lacks %q", out, want)
		}
	}
}
