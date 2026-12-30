package run

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTagRegeneratableSetupCacheDirs(t *testing.T) {
	t.Run("podman undotted layout", func(t *testing.T) {
		wsDir := t.TempDir()
		for _, dir := range []string{
			"npm-global",
			"local/lib",
			"local/share/yolo-jail",
			"go/pkg",
			"venv-shadows",
			"ssh",
			"claude",
			"pi/agent",
			"config",
		} {
			if err := os.MkdirAll(filepath.Join(wsDir, dir), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		// Symlinked cache dir must not be followed or tagged.
		target := t.TempDir()
		if err := os.Symlink(target, filepath.Join(wsDir, "cache")); err != nil {
			t.Fatal(err)
		}

		ws, err := os.OpenRoot(wsDir)
		if err != nil {
			t.Fatal(err)
		}
		defer ws.Close()

		tagRegeneratableSetupCacheDirs(ws, "podman")

		for _, dir := range []string{"npm-global", "local/lib", "local/share/yolo-jail", "go/pkg", "venv-shadows"} {
			data, err := os.ReadFile(filepath.Join(wsDir, dir, cacheDirTagFilename))
			if err != nil {
				t.Fatalf("missing CACHEDIR.TAG in %s: %v", dir, err)
			}
			if !strings.HasPrefix(string(data), "Signature: 8a477f597d28d172789f06886806bc55") {
				t.Fatalf("unexpected CACHEDIR.TAG header in %s: %q", dir, string(data))
			}
		}
		for _, absent := range []string{"local/share/pnpm", "local/share/uv", "local/share/Trash"} {
			if _, err := os.Lstat(filepath.Join(wsDir, absent)); !os.IsNotExist(err) {
				t.Fatalf("non-existent dir %s should not be created", absent)
			}
		}
		for _, keep := range []string{"ssh", "claude", "pi/agent", "config"} {
			if _, err := os.Lstat(filepath.Join(wsDir, keep, cacheDirTagFilename)); !os.IsNotExist(err) {
				t.Fatalf("non-regeneratable dir %s should not be tagged", keep)
			}
		}
		if _, err := os.Lstat(filepath.Join(target, cacheDirTagFilename)); !os.IsNotExist(err) {
			t.Fatal("symlinked cache dir target should not be tagged")
		}

		// Idempotent: existing custom tag content is preserved.
		custom := []byte("Signature: 8a477f597d28d172789f06886806bc55\n# custom\n")
		if err := os.WriteFile(filepath.Join(wsDir, "npm-global", cacheDirTagFilename), custom, 0o644); err != nil {
			t.Fatal(err)
		}
		tagRegeneratableSetupCacheDirs(ws, "podman")
		got, err := os.ReadFile(filepath.Join(wsDir, "npm-global", cacheDirTagFilename))
		if err != nil || string(got) != string(custom) {
			t.Fatalf("idempotency failed: got %q, %v", string(got), err)
		}
	})

	t.Run("container dotted layout", func(t *testing.T) {
		wsDir := t.TempDir()
		for _, dir := range []string{".npm-global", ".local/share/yolo-jail", ".local/share/uv", "venv-shadows"} {
			if err := os.MkdirAll(filepath.Join(wsDir, dir), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		ws, err := os.OpenRoot(wsDir)
		if err != nil {
			t.Fatal(err)
		}
		defer ws.Close()

		tagRegeneratableSetupCacheDirs(ws, "container")

		for _, dir := range []string{".npm-global", ".local/share/yolo-jail", ".local/share/uv", "venv-shadows"} {
			if _, err := os.Stat(filepath.Join(wsDir, dir, cacheDirTagFilename)); err != nil {
				t.Fatalf("missing CACHEDIR.TAG in %s: %v", dir, err)
			}
		}
	})
}
