package configmigrate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMigrateWorkspaceIncludesLocalFile(t *testing.T) {
	t.Run("symlinked local file", func(t *testing.T) {
		home := env(t)
		ws := filepath.Join(home, "ws")
		userDir := filepath.Join(home, ".config", "yolo-jail")
		write(t, filepath.Join(userDir, "config.toml"), "")

		targetFile := filepath.Join(ws, "swarf", ".links", "yolo-jail.local.jsonc")
		const localBody = "{\n  \"mise_tools\": {\"lua\": \"5.4.9\"}\n}\n"
		write(t, targetFile, localBody)
		if err := os.Symlink(targetFile, filepath.Join(ws, "yolo-jail.local.jsonc")); err != nil {
			t.Fatal(err)
		}
		write(t, filepath.Join(ws, "yolo-jail.jsonc"), "{\n  \"include_if_found\": [\"yolo-jail.local.jsonc\"]\n}\n")

		req := Request{UserConfigDir: userDir, Workspace: ws}
		g, err := Discover(req)
		if err != nil {
			t.Fatalf("Discover: %v", err)
		}
		if old := g.Old(); len(old) != 2 {
			t.Fatalf("len(g.Old()) = %d, want 2", len(old))
		}
		if n := strings.Count(LinkWarning(g.Linked()), "yolo-jail.local.jsonc is a link"); n != 1 {
			t.Fatalf("LinkWarning repeated symlink notice %d times, want 1", n)
		}

		p, err := Plan(g)
		if err != nil {
			t.Fatalf("Plan: %v", err)
		}
		if !p.Equal {
			t.Fatalf("Plan.Equal = false, differences: %+v", p.Differences)
		}
		if _, err := Apply(p, ApplyOptions{}); err != nil {
			t.Fatalf("Apply: %v", err)
		}

		tomlBytes, err := os.ReadFile(filepath.Join(ws, "yolo-jail.toml"))
		if err != nil {
			t.Fatalf("read yolo-jail.toml: %v", err)
		}
		if !strings.Contains(string(tomlBytes), "yolo-jail.local.toml") {
			t.Fatalf("yolo-jail.toml did not respell include to yolo-jail.local.toml:\n%s", tomlBytes)
		}
		if !exists(filepath.Join(ws, "yolo-jail.local.toml")) {
			t.Fatal("yolo-jail.local.toml was not written")
		}
		gotTarget, err := os.ReadFile(targetFile)
		if err != nil {
			t.Fatalf("read symlink target: %v", err)
		}
		if string(gotTarget) != localBody {
			t.Fatalf("symlink target was modified: %q", gotTarget)
		}
	})

	t.Run("regular local file", func(t *testing.T) {
		home := env(t)
		ws := filepath.Join(home, "ws")
		userDir := filepath.Join(home, ".config", "yolo-jail")
		write(t, filepath.Join(userDir, "config.toml"), "")

		write(t, filepath.Join(ws, "yolo-jail.local.jsonc"), "{\n  \"mise_tools\": {\"lua\": \"5.4.9\"}\n}\n")
		write(t, filepath.Join(ws, "yolo-jail.jsonc"), "{\n  \"include_if_found\": [\"yolo-jail.local.jsonc\"]\n}\n")

		req := Request{UserConfigDir: userDir, Workspace: ws}
		g, err := Discover(req)
		if err != nil {
			t.Fatalf("Discover: %v", err)
		}
		if old := g.Old(); len(old) != 2 {
			t.Fatalf("len(g.Old()) = %d, want 2", len(old))
		}
		p, err := Plan(g)
		if err != nil {
			t.Fatalf("Plan: %v", err)
		}
		if !p.Equal {
			t.Fatalf("Plan.Equal = false, differences: %+v", p.Differences)
		}
		if _, err := Apply(p, ApplyOptions{}); err != nil {
			t.Fatalf("Apply: %v", err)
		}
	})

	t.Run("user config.d fragment also included by config.toml", func(t *testing.T) {
		home := env(t)
		userDir := filepath.Join(home, ".config", "yolo-jail")
		write(t, filepath.Join(userDir, "config.toml"), "include_if_found = [\"config.d/extra.toml\"]\n")
		write(t, filepath.Join(userDir, "config.d", "extra.toml"), "# fragment\n")

		g, err := Discover(Request{UserConfigDir: userDir})
		if err != nil {
			t.Fatalf("Discover: %v", err)
		}
		if len(g.Files) != 2 {
			t.Fatalf("len(g.Files) = %d, want 2 (config.toml + deduplicated config.d/extra.toml)", len(g.Files))
		}
	})
}
