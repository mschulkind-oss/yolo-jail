package footer_test

import (
	"os"
	"path/filepath"
	"testing"
)

// A yolo launcher installed outside /.yolo/bin/launch must still be skipped, so the plugin test
// never runs yolo's config-refusing wrapper.
func TestFindRealClaudeSkipsALauncherByContentNotPath(t *testing.T) {
	launcher := filepath.Join(t.TempDir(), "claude")
	script := "#!/usr/bin/env bash\nexec \"$HOME/.yolo/bin/launch/claude\" \"$@\"\n"
	if err := os.WriteFile(launcher, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	real := filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(real, []byte("\x7fELF"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", filepath.Dir(launcher)+string(os.PathListSeparator)+filepath.Dir(real))
	got, ok := findRealClaude()
	if !ok || got != real {
		t.Fatalf("findRealClaude() = %q, %v; want the real binary %q", got, ok, real)
	}
}
