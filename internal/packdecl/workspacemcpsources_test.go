package packdecl

import (
	"reflect"
	"strings"
	"testing"
)

func TestWorkspaceMCPSourcesDecodeAndCopy(t *testing.T) {
	m, problems := DecodeTOML([]byte(`
name = "t"
workspace_mcp_sources = [
  { path = ".mcp.json", keys = ["/mcpServers"] },
  { path = ".vscode/mcp.json", keys = ["/servers", "/mcpServers"] },
]
`))
	if len(problems) > 0 {
		t.Fatalf("unexpected problems: %v", problems)
	}
	want := []WorkspaceMCPSource{
		{Path: ".mcp.json", Keys: []string{"/mcpServers"}},
		{Path: ".vscode/mcp.json", Keys: []string{"/servers", "/mcpServers"}},
	}
	got := m.WorkspaceMCPSources()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("WorkspaceMCPSources() = %+v, want %+v", got, want)
	}
	got[0].Keys[0] = "/mutated"
	if m.WorkspaceMCPSources()[0].Keys[0] != "/mcpServers" {
		t.Fatal("WorkspaceMCPSources() aliased the manifest")
	}
}

func TestWorkspaceMCPSourcesValidation(t *testing.T) {
	cases := []struct {
		name string
		body string
		want string
	}{
		{
			name: "missing path",
			body: `{"name":"t","workspace_mcp_sources":[{"keys":["/mcpServers"]}]}`,
			want: "workspace_mcp_sources[0].path: is required",
		},
		{
			name: "absolute path",
			body: `{"name":"t","workspace_mcp_sources":[{"path":"/etc/mcp.json","keys":["/mcpServers"]}]}`,
			want: "workspace_mcp_sources[0].path: must be relative",
		},
		{
			name: "dotdot segment",
			body: `{"name":"t","workspace_mcp_sources":[{"path":"../mcp.json","keys":["/mcpServers"]}]}`,
			want: `workspace_mcp_sources[0].path: must not contain ".."`,
		},
		{
			name: "nested dotdot segment",
			body: `{"name":"t","workspace_mcp_sources":[{"path":".vscode/../../mcp.json","keys":["/mcpServers"]}]}`,
			want: `workspace_mcp_sources[0].path: must not contain ".."`,
		},
		{
			name: "missing keys",
			body: `{"name":"t","workspace_mcp_sources":[{"path":".mcp.json"}]}`,
			want: "workspace_mcp_sources[0].keys: is required",
		},
		{
			name: "empty keys",
			body: `{"name":"t","workspace_mcp_sources":[{"path":".mcp.json","keys":[]}]}`,
			want: "workspace_mcp_sources[0].keys: is required",
		},
		{
			name: "empty pointer",
			body: `{"name":"t","workspace_mcp_sources":[{"path":".mcp.json","keys":[""]}]}`,
			want: `workspace_mcp_sources[0].keys[0]: "" must be an RFC 6901 JSON pointer starting with "/"`,
		},
		{
			name: "non-pointer key",
			body: `{"name":"t","workspace_mcp_sources":[{"path":".mcp.json","keys":["mcpServers"]}]}`,
			want: `workspace_mcp_sources[0].keys[0]: "mcpServers" must be an RFC 6901 JSON pointer starting with "/"`,
		},
		{
			name: "invalid escape pointer",
			body: `{"name":"t","workspace_mcp_sources":[{"path":".mcp.json","keys":["/a~2b"]}]}`,
			want: `workspace_mcp_sources[0].keys[0]: "/a~2b" must be an RFC 6901 JSON pointer starting with "/"`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, problems := Decode([]byte(tc.body))
			for _, p := range problems {
				if strings.Contains(p, tc.want) {
					return
				}
			}
			t.Fatalf("problems = %v, want substring %q", problems, tc.want)
		})
	}
}
