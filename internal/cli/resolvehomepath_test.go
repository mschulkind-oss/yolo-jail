package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/homepath"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

func TestResolveHomePathCLI(t *testing.T) {
	ws := t.TempDir()
	if canon, err := filepath.EvalSymlinks(ws); err == nil {
		ws = canon
	}
	ws2 := t.TempDir()
	if canon, err := filepath.EvalSymlinks(ws2); err == nil {
		ws2 = canon
	}

	unifiedTarget := filepath.Join(paths.UnifiedHome(ws), ".gemini", "antigravity-cli")
	if err := os.MkdirAll(unifiedTarget, 0o755); err != nil {
		t.Fatal(err)
	}
	podmanTarget := filepath.Join(paths.SetupHomeState(ws, "podman-self"), "gemini", "antigravity-cli")
	if err := os.MkdirAll(podmanTarget, 0o755); err != nil {
		t.Fatal(err)
	}
	ws2Local := filepath.Join(paths.SetupHomeState(ws2, "podman-self"), "local", "share", "tillr")
	if err := os.MkdirAll(ws2Local, 0o755); err != nil {
		t.Fatal(err)
	}

	t.Run("plain output", func(t *testing.T) {
		var out, errw bytes.Buffer
		rc := resolveHomePathMain([]string{"--workspace", ws, ".gemini/antigravity-cli"}, &out, &errw)
		if rc != 0 {
			t.Fatalf("rc = %d, stderr = %s", rc, errw.String())
		}
		lines := strings.Split(strings.TrimSpace(out.String()), "\n")
		if len(lines) != 2 || lines[0] != unifiedTarget || lines[1] != podmanTarget {
			t.Fatalf("lines = %#v, want [%q, %q]", lines, unifiedTarget, podmanTarget)
		}
	})

	t.Run("batched json output across workspaces and home_rels", func(t *testing.T) {
		var out, errw bytes.Buffer
		rc := resolveHomePathMain([]string{
			"--workspace=" + ws,
			"--workspace", ws2,
			"--json",
			".gemini/antigravity-cli",
			".local/share/tillr",
		}, &out, &errw)
		if rc != 0 {
			t.Fatalf("rc = %d, stderr = %s", rc, errw.String())
		}
		var got homepath.Result
		if err := json.Unmarshal(out.Bytes(), &got); err != nil {
			t.Fatalf("unmarshal json: %v\n%s", err, out.String())
		}
		if got.SchemaVersion != 1 || len(got.Paths) != 3 {
			t.Fatalf("got = %+v, want 3 paths", got)
		}
		if got.Paths[0].Workspace != ws || got.Paths[0].HomeRel != ".gemini/antigravity-cli" || got.Paths[0].HostPath != unifiedTarget {
			t.Fatalf("unexpected first entry: %+v", got.Paths[0])
		}
		if got.Paths[1].Workspace != ws || got.Paths[1].HomeRel != ".gemini/antigravity-cli" || got.Paths[1].HostPath != podmanTarget {
			t.Fatalf("unexpected second entry: %+v", got.Paths[1])
		}
		if got.Paths[2].Workspace != ws2 || got.Paths[2].HomeRel != ".local/share/tillr" || got.Paths[2].HostPath != ws2Local {
			t.Fatalf("unexpected third entry: %+v", got.Paths[2])
		}
	})

	t.Run("empty json uses non-null array", func(t *testing.T) {
		emptyWS := t.TempDir()
		var out, errw bytes.Buffer
		rc := resolveHomePathMain([]string{"--workspace", emptyWS, "--json", ".gemini/antigravity-cli"}, &out, &errw)
		if rc != 0 {
			t.Fatalf("rc = %d, stderr = %s", rc, errw.String())
		}
		if !strings.Contains(out.String(), `"paths":[]`) {
			t.Fatalf("expected non-null empty paths array, got %s", out.String())
		}
	})

	t.Run("validation errors exit 2", func(t *testing.T) {
		cases := [][]string{
			{".gemini/antigravity-cli"},
			{"--workspace", ""},
			{"--workspace", ws},
			{"--workspace", ws, "--unknown", ".gemini"},
			{"--workspace", ws, "/abs/path"},
			{"--workspace", ws, "../escape"},
		}
		for _, argv := range cases {
			var out, errw bytes.Buffer
			if rc := resolveHomePathMain(argv, &out, &errw); rc != 2 {
				t.Errorf("argv %v: rc = %d, want 2 (stderr: %s)", argv, rc, errw.String())
			}
		}
	})

	t.Run("missing workspace exits 1", func(t *testing.T) {
		var out, errw bytes.Buffer
		if rc := resolveHomePathMain([]string{"--workspace", filepath.Join(ws, "missing"), ".gemini"}, &out, &errw); rc != 1 {
			t.Fatalf("rc = %d, want 1 (stderr: %s)", rc, errw.String())
		}
	})
}
