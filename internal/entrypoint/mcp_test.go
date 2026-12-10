package entrypoint

import (
	"bytes"
	"strings"
	"testing"
)

func TestLoadMCPServersMissingEnvNoticeMentionsOptOut(t *testing.T) {
	var stderr bytes.Buffer
	e := NewEnv(map[string]string{
		"JAIL_HOME": t.TempDir(),
		"YOLO_MCP_SERVERS": `{
			"agentcore-web-search": {
				"command": "agentcore-mcp",
				"requires_env": ["AGENTCORE_WEB_SEARCH_GATEWAY"]
			}
		}`,
	})
	e.Stderr = &stderr

	servers := e.LoadMCPServers()
	if _, ok := servers.Get("agentcore-web-search"); ok {
		t.Fatalf("expected agentcore-web-search to be skipped when AGENTCORE_WEB_SEARCH_GATEWAY is unset")
	}

	got := stderr.String()
	for _, want := range []string{
		"Warning: yolo left out the MCP server 'agentcore-web-search', because AGENTCORE_WEB_SEARCH_GATEWAY is not set.",
		"yolo config add env.files <file> --user",
		"yolo config set mcp_servers.agentcore-web-search off --user",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("skip notice missing %q\ngot: %q", want, got)
		}
	}
}

func TestLoadMCPTablesMissingEnvNoticeMentionsOptOut(t *testing.T) {
	var stderr bytes.Buffer
	e := NewEnv(map[string]string{
		"JAIL_HOME": t.TempDir(),
		"YOLO_MCP_SERVERS": `{
			"tavily": {
				"command": "tavily-mcp",
				"requires_env": ["TAVILY_API_KEY"]
			}
		}`,
	})
	e.Stderr = &stderr

	tables := loadMCPTables(e)
	if _, ok := tables.shared.Get("tavily"); ok {
		t.Fatalf("expected tavily to be skipped when TAVILY_API_KEY is unset")
	}

	got := stderr.String()
	for _, want := range []string{
		"Warning: yolo left out the MCP server 'tavily', because TAVILY_API_KEY is not set.",
		"yolo config add env.files <file> --user",
		"yolo config set mcp_servers.tavily off --user",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("skip notice missing %q\ngot: %q", want, got)
		}
	}
}
