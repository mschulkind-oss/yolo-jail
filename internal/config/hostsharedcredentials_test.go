package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHostSharedCredentialsDefaultsFalseAndReadsUserScope(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("YOLO_VERSION", "")

	if HostSharedCredentialsEnabled() {
		t.Fatal("unset host_shared_credentials must default to false")
	}

	userCfgPath := filepath.Join(home, ".config", "yolo-jail", "config.toml")
	if err := os.MkdirAll(filepath.Dir(userCfgPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(userCfgPath, []byte("host_shared_credentials = true\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !HostSharedCredentialsEnabled() {
		t.Fatal("with user host_shared_credentials = true, want true")
	}

	if err := os.WriteFile(userCfgPath, []byte("host_shared_credentials = false\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if HostSharedCredentialsEnabled() {
		t.Fatal("with user host_shared_credentials = false, want false")
	}

	// Malformed user config fails closed.
	if err := os.WriteFile(userCfgPath, []byte("host_shared_credentials = tru\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if HostSharedCredentialsEnabled() {
		t.Fatal("malformed user config must fail closed to false")
	}
}

func TestHostSharedCredentialsIgnoresWorkspaceScope(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("YOLO_VERSION", "")

	ws := t.TempDir()
	if err := os.WriteFile(filepath.Join(ws, WorkspaceConfigName), []byte(`{"host_shared_credentials": true}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if HostSharedCredentialsEnabled() {
		t.Fatal("workspace host_shared_credentials must never enable HostSharedCredentialsEnabled")
	}
}

func TestValidateHostSharedCredentialsWorkspaceScopeRefusedNamingFlag(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("YOLO_VERSION", "")

	ws := t.TempDir()
	body := `{"host_shared_credentials": true}`
	if err := os.WriteFile(filepath.Join(ws, WorkspaceConfigName), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	errs, _ := ValidateConfig(decode(t, body), ws, nil)
	var matched string
	for _, e := range errs {
		if strings.HasPrefix(e, "config.host_shared_credentials: only your own config can set this") {
			matched = e
			break
		}
	}
	if matched == "" {
		t.Fatalf("ValidateConfig did not refuse workspace host_shared_credentials: %v", errs)
	}
	if !strings.Contains(matched, "yolo config set host_shared_credentials true --user") {
		t.Errorf("refusal must name the --user fix, got: %q", matched)
	}
}

func TestValidateHostSharedCredentialsTypeCheck(t *testing.T) {
	ws := t.TempDir()
	var errs []string
	validateHostSharedCredentials(decode(t, `{"host_shared_credentials": "yes"}`), ws, &errs)
	if len(errs) == 0 {
		t.Fatal("want type error for string host_shared_credentials")
	}
	for _, text := range []string{`{"host_shared_credentials": null}`, `{"host_shared_credentials": true}`, `{}`} {
		var e2 []string
		validateHostSharedCredentials(decode(t, text), ws, &e2)
		if len(e2) != 0 {
			t.Errorf("%s: unexpected errors %v", text, e2)
		}
	}
}

func TestHostSharedCredentialsIsAKnownKey(t *testing.T) {
	if _, known := knownTopLevelConfigKeys[HostSharedCredentialsKey]; !known {
		t.Error("host_shared_credentials is not in knownTopLevelConfigKeys")
	}
}
