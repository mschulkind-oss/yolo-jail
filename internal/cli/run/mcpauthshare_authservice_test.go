package run

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/mcpauth"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

func TestMCPAuthShareAuthServiceDefaultOffAndApproved(t *testing.T) {
	userAny, err := jsonx.Decode([]byte(`{
		"example-drive": {
			"url": "https://mcp.example.test/mcp",
			"auth_service": "example-drive-oauth"
		}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	userMap := userAny.(*jsonx.OrderedMap)
	effectiveMap := packload.ComposeMCPServers(userMap, nil, "/home/agent")

	// ComposeMCPServers must strip auth_service before derive.lua renders agent configs.
	rawEffective, _ := effectiveMap.Get("example-drive")
	if effObj, ok := rawEffective.(*jsonx.OrderedMap); !ok {
		t.Fatalf("expected OrderedMap, got %T", rawEffective)
	} else if _, leaked := effObj.Get("auth_service"); leaked {
		t.Fatal("ComposeMCPServers must strip auth_service before derive.lua renders agent configs")
	}

	packDir := filepath.Join(t.TempDir(), "packs")
	inDenied := LaunchInputContext{
		Container:           "jail-test",
		Workspace:           t.TempDir(),
		Runtime:             "podman",
		PackTree:            packDir,
		MCPProven:           true,
		EffectiveMCPServers: effectiveMap,
		UserOnlyMCPServers:  userMap,
		MCPScopes:           packload.MCPServerScopes(effectiveMap, userMap),
		GrantedAuthServices: nil, // default-off
	}
	data, err := mcpShareFromPacks(inDenied, nil)
	if err != nil {
		t.Fatalf("mcpShareFromPacks(denied): %v", err)
	}
	var shareDenied mcpauth.Share
	if err := json.Unmarshal(data, &shareDenied); err != nil {
		t.Fatal(err)
	}
	if len(shareDenied.Once) != 0 {
		t.Fatalf("default-off share.Once = %+v, want empty", shareDenied.Once)
	}
	if len(shareDenied.WithheldAuthServices) != 1 || shareDenied.WithheldAuthServices[0].Service != "example-drive-oauth" {
		t.Fatalf("WithheldAuthServices = %+v, want example-drive-oauth", shareDenied.WithheldAuthServices)
	}

	var stderr bytes.Buffer
	(&Options{Stderr: &stderr}).noteMCPAuthShare(inDenied, data)
	if !strings.Contains(stderr.String(), "withheld from this launch (default-off)") ||
		!strings.Contains(stderr.String(), "yolo request auth_services example-drive-oauth") {
		t.Fatalf("expected non-suppressible withheld disclosure, got:\n%s", stderr.String())
	}

	// Approved workspace: server is included in share.Once with AuthService set.
	inAllowed := inDenied
	inAllowed.GrantedAuthServices = []string{"example-drive-oauth"}
	dataAllowed, err := mcpShareFromPacks(inAllowed, nil)
	if err != nil {
		t.Fatalf("mcpShareFromPacks(allowed): %v", err)
	}
	var shareAllowed mcpauth.Share
	if err := json.Unmarshal(dataAllowed, &shareAllowed); err != nil {
		t.Fatal(err)
	}
	if len(shareAllowed.Once) != 1 || shareAllowed.Once[0].Name != "example-drive" || shareAllowed.Once[0].AuthService != "example-drive-oauth" {
		t.Fatalf("allowed share.Once = %+v, want example-drive with AuthService", shareAllowed.Once)
	}
	if len(shareAllowed.WithheldAuthServices) != 0 {
		t.Fatalf("allowed WithheldAuthServices = %+v, want empty", shareAllowed.WithheldAuthServices)
	}
}
