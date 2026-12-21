package run

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/mcpauth"
)

// TestGrantedAuthServiceOnHeaderlessBackendIsDisclosed pins GS-D2: a granted auth_service MCP
// server on a backend without the MCP header route gets a launch line naming the limitation, and
// the line is printed through the notice call site on every launch.
func TestGrantedAuthServiceOnHeaderlessBackendIsDisclosed(t *testing.T) {
	userAny, err := jsonx.Decode([]byte(`{"example-drive": {"url": "https://mcp.example.test/mcp", "auth_service": "example-drive-oauth"}}`))
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	in := LaunchInputContext{
		Runtime:             "container",
		PackTree:            filepath.Join(t.TempDir(), "packs"),
		UserOnlyMCPServers:  userAny.(*jsonx.OrderedMap),
		GrantedAuthServices: []string{"example-drive-oauth"},
	}
	data, err := json.Marshal(mcpauth.Share{Version: 1, Jail: "jail-test", Workspace: t.TempDir(), WrittenAt: time.Now().UTC()})
	if err != nil {
		t.Fatal(err)
	}
	o := &Options{Stderr: &stderr}
	o.noteMCPAuthShare(in, data)
	out := stderr.String()
	if !strings.Contains(out, "MCP server 'example-drive'") || !strings.Contains(out, "no MCP header route") {
		t.Fatalf("granted auth_service on a headerless backend was not disclosed: %q", out)
	}

	stderr.Reset()
	in.GrantedAuthServices = nil
	o.noteMCPAuthShare(in, data)
	if strings.Contains(stderr.String(), "no MCP header route") {
		t.Fatalf("ungranted auth_service must not be disclosed as wired-off: %q", stderr.String())
	}
}
