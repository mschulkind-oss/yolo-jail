package packdecl

// workspacemcpsources.go is `workspace_mcp_sources`: a pack-wide declaration of the
// workspace-relative MCP config files this pack's tool reads (docs/design/workspace-mcp-sources.md
// WM-D1), so host launch preparation can disclose name collisions with canonical `mcp_servers`.

import (
	"fmt"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonptr"
)

// WorkspaceMCPSource declares one workspace-relative MCP config file a pack's tool reads and the
// RFC 6901 JSON pointer(s) in it whose object keys are MCP server names.
type WorkspaceMCPSource struct {
	Path string   `json:"path"`
	Keys []string `json:"keys"`
}

// WorkspaceMCPSources returns the pack's workspace MCP source declarations in declaration order,
// copied so a consumer cannot reach back into the manifest.
func (m *Manifest) WorkspaceMCPSources() []WorkspaceMCPSource {
	if len(m.WorkspaceMCPSourceDecls) == 0 {
		return nil
	}
	out := make([]WorkspaceMCPSource, len(m.WorkspaceMCPSourceDecls))
	for i, s := range m.WorkspaceMCPSourceDecls {
		out[i] = WorkspaceMCPSource{
			Path: s.Path,
			Keys: append([]string(nil), s.Keys...),
		}
	}
	return out
}

// validateWorkspaceMCPSources reports every structural problem with `workspace_mcp_sources`.
func (m *Manifest) validateWorkspaceMCPSources() []string {
	var problems []string
	for i, s := range m.WorkspaceMCPSourceDecls {
		label := fmt.Sprintf("workspace_mcp_sources[%d]", i)
		p := strings.TrimSpace(s.Path)
		switch {
		case p == "":
			problems = append(problems, label+".path: is required — give a workspace-relative POSIX path (e.g. \".mcp.json\")")
		case p != s.Path:
			problems = append(problems, fmt.Sprintf("%s.path: %q must not have leading or trailing whitespace", label, s.Path))
		case strings.Contains(p, "\\"):
			problems = append(problems, fmt.Sprintf("%s.path: %q must be a POSIX path using \"/\" separators", label, p))
		case p == "." || strings.HasSuffix(p, "/"):
			problems = append(problems, fmt.Sprintf("%s.path: %q must name a file, not a directory", label, p))
		default:
			problems = appendPathProblems(problems, label+".path", p)
		}
		if len(s.Keys) == 0 {
			problems = append(problems, label+".keys: is required — give at least one RFC 6901 JSON pointer (e.g. \"/mcpServers\")")
			continue
		}
		for j, ptr := range s.Keys {
			tokens, err := jsonptr.Parse(ptr)
			if err != nil || len(tokens) == 0 {
				problems = append(problems, fmt.Sprintf("%s.keys[%d]: %q must be an RFC 6901 JSON pointer starting with \"/\"", label, j, ptr))
			}
		}
	}
	return problems
}
