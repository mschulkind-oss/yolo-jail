package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

func TestNoteHostOmittedWorkspacePacks(t *testing.T) {
	home := t.TempDir()
	ws := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("YOLO_VERSION", "")

	cfgDir := filepath.Join(home, ".config", "yolo-jail")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, paths.UserConfigTOMLName), []byte("packs = ['guardrails']\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, paths.WorkspaceConfigTOMLName), []byte("packs = ['guardrails', 'chrome-devtools']\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	orig, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(ws); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(orig) })

	var buf bytes.Buffer
	noteHostOmittedWorkspacePacks(&buf)
	got := buf.String()

	if strings.Contains(got, "guardrails") {
		t.Errorf("user-selected pack guardrails should not be reported as omitted:\n%s", got)
	}
	for _, want := range []string{
		"yolo host: pack chrome-devtools (from yolo-jail.toml) is omitted at the host",
		"yolo pack add chrome-devtools",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("omission notice missing %q:\n%s", want, got)
		}
	}
}
