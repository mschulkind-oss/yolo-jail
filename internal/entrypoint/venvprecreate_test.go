package entrypoint

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// runVenvPrecreate runs the venv script under bash with /workspace redirected to a temp dir and
// a fake `mise` on PATH that records each call. It reports whether mise was called at all.
func runVenvPrecreate(t *testing.T, files map[string]string) (miseCalled bool) {
	t.Helper()
	dir := t.TempDir()
	ws := filepath.Join(dir, "ws")
	bin := filepath.Join(dir, "bin")
	for _, d := range []string{ws, bin} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(ws, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	marker := filepath.Join(dir, "mise-called")
	fake := "#!/bin/sh\n: > " + marker + "\nexit 1\n"
	if err := os.WriteFile(filepath.Join(bin, "mise"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	script := strings.ReplaceAll(venvPrecreateScript, "/workspace", ws)
	cmd := exec.Command("bash", "-c", script)
	cmd.Env = []string{"PATH=" + bin + ":/usr/bin:/bin"}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("venv script failed: %v\n%s", err, out)
	}
	_, err := os.Stat(marker)
	return err == nil
}

// A mise file that never mentions venv starts neither mise nor Python.
func TestVenvPrecreateStartsNothingWithoutADeclaredVenv(t *testing.T) {
	if runVenvPrecreate(t, map[string]string{"mise.toml": "[tools]\nnode = \"22\"\n"}) {
		t.Fatal("mise was started for a mise file that declares no venv")
	}
}

// A mise file that declares a venv still reaches mise, so the precreate can run.
func TestVenvPrecreateStartsMiseWhenAVenvIsDeclared(t *testing.T) {
	body := "[env]\n_.python.venv = { path = \".venv\", create = true }\n"
	if !runVenvPrecreate(t, map[string]string{"mise.toml": body}) {
		t.Fatal("mise was not started for a mise file that declares a venv")
	}
}

// The escape check: a \u escape in the file is enough to keep the script going, because it may
// spell the venv key.
func TestVenvPrecreateKeepsGoingOnAUnicodeEscape(t *testing.T) {
	if !runVenvPrecreate(t, map[string]string{"mise.jail.toml": "[env]\nx = \"\\u0076env\"\n"}) {
		t.Fatal("mise was not started for a \\u escape the check must not skip")
	}
}

// No mise file at all exits before anything else, as it always has.
func TestVenvPrecreateStartsNothingWithNoMiseFile(t *testing.T) {
	if runVenvPrecreate(t, map[string]string{}) {
		t.Fatal("mise was started with no mise file in the workspace")
	}
}
