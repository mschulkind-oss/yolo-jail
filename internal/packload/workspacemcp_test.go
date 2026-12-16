package packload

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
)

func testPackWithWorkspaceMCPSources(name string, sources ...packdecl.WorkspaceMCPSource) *Pack {
	return &Pack{
		Name: name,
		Decl: &packdecl.Manifest{
			Name:                    name,
			WorkspaceMCPSourceDecls: sources,
		},
	}
}

func TestFindWorkspaceMCPCollisionsDeduplicatesSortsAndParsesJSON5(t *testing.T) {
	ws := t.TempDir()
	if err := os.MkdirAll(filepath.Join(ws, ".vscode"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(ws, ".devcontainer"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, ".mcp.json"), []byte(`{
  "mcpServers": {
    "zebra": { "command": "z" },
    "alpha": { "command": "a" },
    "unrelated": { "command": "u" }
  }
}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, ".vscode", "mcp.json"), []byte(`{
  // comment
  "servers": {
    "alpha": { "command": "vscode-a" },
  },
  "mcpServers": {
    "beta": { "command": "vscode-b" },
  },
}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, ".devcontainer", "devcontainer.json"), []byte(`{
  "customizations": {
    "vscode": {
      "mcp": {
        "servers": {
          "devsrv": { "command": "d" },
        },
      },
    },
  },
}`), 0o644); err != nil {
		t.Fatal(err)
	}

	claude := testPackWithWorkspaceMCPSources("claude",
		packdecl.WorkspaceMCPSource{Path: ".mcp.json", Keys: []string{"/mcpServers"}},
	)
	copilot := testPackWithWorkspaceMCPSources("copilot",
		packdecl.WorkspaceMCPSource{Path: ".mcp.json", Keys: []string{"/mcpServers"}},
		packdecl.WorkspaceMCPSource{Path: ".vscode/mcp.json", Keys: []string{"/servers", "/mcpServers"}},
		packdecl.WorkspaceMCPSource{Path: ".devcontainer/devcontainer.json", Keys: []string{"/customizations/vscode/mcp/servers"}},
	)

	user := jsonx.NewOrderedMap()
	user.Set("alpha", map[string]any{"command": "user-a"})
	user.Set("beta", map[string]any{"command": "user-b"})
	user.Set("zebra", map[string]any{"command": "user-z"})
	user.Set("devsrv", map[string]any{"command": "user-d"})
	user.Set("offed", "off")
	user.Set("nulled", nil)
	composed := ComposeMCPServers(user, []*Pack{claude, copilot}, "/home/agent")

	got := FindWorkspaceMCPCollisions(ws, []*Pack{claude, copilot}, composed)
	want := []WorkspaceMCPCollision{
		{Path: ".devcontainer/devcontainer.json", Server: "devsrv"},
		{Path: ".mcp.json", Server: "alpha"},
		{Path: ".mcp.json", Server: "zebra"},
		{Path: ".vscode/mcp.json", Server: "alpha"},
		{Path: ".vscode/mcp.json", Server: "beta"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("FindWorkspaceMCPCollisions() = %+v, want %+v", got, want)
	}

	formatted := FormatWorkspaceMCPCollision(WorkspaceMCPCollision{Path: ".mcp.json", Server: "alpha"})
	wantText := "mcp_servers.alpha also declared in .mcp.json; the agent's own merge order applies (usually workspace wins).\n  yolo config set mcp_servers.alpha off\n"
	if formatted != wantText {
		t.Fatalf("FormatWorkspaceMCPCollision() = %q, want %q", formatted, wantText)
	}
}

func TestFindWorkspaceMCPCollisionsSkipsOffNullMissingBrokenAndSymlinks(t *testing.T) {
	ws := t.TempDir()
	outside := t.TempDir()
	secret := filepath.Join(outside, "secret.json")
	if err := os.WriteFile(secret, []byte(`{"mcpServers":{"alpha":{"command":"x"}}}`), 0o644); err != nil {
		t.Fatal(err)
	}

	// Symlinked file
	if err := os.Symlink(secret, filepath.Join(ws, ".mcp.json")); err != nil {
		t.Fatal(err)
	}
	// Symlinked directory
	if err := os.Symlink(outside, filepath.Join(ws, ".vscode")); err != nil {
		t.Fatal(err)
	}
	// Broken JSON5 file
	if err := os.MkdirAll(filepath.Join(ws, ".pi"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, ".pi", "mcp.json"), []byte(`{not valid`), 0o644); err != nil {
		t.Fatal(err)
	}
	// FIFO (non-regular file)
	if err := unix.Mkfifo(filepath.Join(ws, "fifo.json"), 0o644); err != nil {
		t.Fatal(err)
	}

	pack := testPackWithWorkspaceMCPSources("test",
		packdecl.WorkspaceMCPSource{Path: ".mcp.json", Keys: []string{"/mcpServers"}},
		packdecl.WorkspaceMCPSource{Path: ".vscode/secret.json", Keys: []string{"/mcpServers"}},
		packdecl.WorkspaceMCPSource{Path: ".pi/mcp.json", Keys: []string{"/mcpServers"}},
		packdecl.WorkspaceMCPSource{Path: "fifo.json", Keys: []string{"/mcpServers"}},
		packdecl.WorkspaceMCPSource{Path: "missing.json", Keys: []string{"/mcpServers"}},
	)

	user := jsonx.NewOrderedMap()
	user.Set("alpha", map[string]any{"command": "user-a"})
	user.Set("disabled", "off")
	composed := ComposeMCPServers(user, []*Pack{pack}, "/home/agent")

	if got := FindWorkspaceMCPCollisions(ws, []*Pack{pack}, composed); len(got) != 0 {
		t.Fatalf("expected no collisions for symlinked/broken/fifo/missing files, got %+v", got)
	}

	// Disabled server in a real regular file is not active, so no collision.
	if err := os.Remove(filepath.Join(ws, ".mcp.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, ".mcp.json"), []byte(`{"mcpServers":{"disabled":{"command":"x"}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := FindWorkspaceMCPCollisions(ws, []*Pack{pack}, composed); len(got) != 0 {
		t.Fatalf("expected no collision for server set to off, got %+v", got)
	}
}
