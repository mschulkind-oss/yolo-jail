package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestForbidHostEnabled(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("YOLO_VERSION", "")

	if ForbidHostEnabled() {
		t.Fatal("unset forbid_host must default to false")
	}

	cfgDir := filepath.Join(home, ".config", "yolo-jail")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	userCfgPath := filepath.Join(cfgDir, "config.toml")
	if err := os.WriteFile(userCfgPath, []byte("forbid_host = true\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !ForbidHostEnabled() {
		t.Fatal("with user forbid_host = true, want true")
	}
	if err := os.WriteFile(userCfgPath, []byte("forbid_host = false\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if ForbidHostEnabled() {
		t.Fatal("with user forbid_host = false, want false")
	}
	// Malformed user config fails closed (false).
	if err := os.WriteFile(userCfgPath, []byte("forbid_host = tru\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if ForbidHostEnabled() {
		t.Fatal("malformed user config must fail closed to false")
	}
}

func TestForbidHostWorkspaceScopeRefused(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("YOLO_VERSION", "")

	ws := t.TempDir()
	body := `{"forbid_host": true}`
	if err := os.WriteFile(filepath.Join(ws, WorkspaceConfigName), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	errs, _ := ValidateConfig(decode(t, body), ws, nil)
	var matched string
	for _, e := range errs {
		if strings.HasPrefix(e, "config.forbid_host: only your own config can set this") {
			matched = e
		}
	}
	if matched == "" {
		t.Fatalf("ValidateConfig did not refuse workspace forbid_host: %v", errs)
	}
	if !strings.Contains(matched, "yolo config set forbid_host true --user") {
		t.Errorf("refusal does not name user-scope verb: %s", matched)
	}
}

func TestValidateForbidHostTypeCheck(t *testing.T) {
	ws := t.TempDir()
	var errs []string
	validateForbidHost(decode(t, `{"forbid_host": "yes"}`), ws, &errs)
	if len(errs) == 0 {
		t.Fatal("want type error for string forbid_host")
	}
	for _, text := range []string{`{"forbid_host": null}`, `{"forbid_host": true}`, `{}`} {
		var e2 []string
		validateForbidHost(decode(t, text), ws, &e2)
		if len(e2) != 0 {
			t.Errorf("unexpected error for %s: %v", text, e2)
		}
	}
}
