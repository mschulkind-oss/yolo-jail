package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

func miseStoreUserHome(t *testing.T, tomlContent string) string {
	t.Helper()
	home := evalTempDir(t)
	t.Setenv("HOME", home)
	t.Setenv("YOLO_VERSION", "")
	if tomlContent != "" {
		write(t, filepath.Join(home, ".config", "yolo-jail", "config.toml"), tomlContent)
	}
	return home
}

func TestLoadMiseStoreUnset(t *testing.T) {
	miseStoreUserHome(t, `packs = []`+"\n")
	got, err := LoadMiseStore(nil)
	if err != nil {
		t.Fatalf("LoadMiseStore: %v", err)
	}
	if got.Set || got.Canonical != "" {
		t.Fatalf("got %+v, want unset", got)
	}
}

func TestLoadMiseStoreValidAndTildeAndSpaces(t *testing.T) {
	home := miseStoreUserHome(t, "")
	target := mkdir(t, filepath.Join(home, "external drive", "yolo mise"))
	write(t, filepath.Join(home, ".config", "yolo-jail", "config.toml"),
		`mise_store = "~/external drive/yolo mise"`+"\n")

	got, err := LoadMiseStore(nil)
	if err != nil {
		t.Fatalf("LoadMiseStore: %v", err)
	}
	if !got.Set || got.Canonical != target {
		t.Fatalf("got %+v, want Set=true Canonical=%q", got, target)
	}
}

func TestLoadMiseStoreResolvesSymlinkCanonical(t *testing.T) {
	home := miseStoreUserHome(t, "")
	realDir := mkdir(t, filepath.Join(evalTempDir(t), "real-mise"))
	link := filepath.Join(home, "mise-link")
	if err := os.Symlink(realDir, link); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(home, ".config", "yolo-jail", "config.toml"),
		`mise_store = "`+link+`"`+"\n")

	got, err := LoadMiseStore(nil)
	if err != nil {
		t.Fatalf("LoadMiseStore: %v", err)
	}
	if !got.Set || got.Canonical != realDir {
		t.Fatalf("got %+v, want canonical %q", got, realDir)
	}
}

func TestLoadMiseStoreRefusesInvalidValues(t *testing.T) {
	home := miseStoreUserHome(t, "")
	parent := evalTempDir(t)
	fileTarget := filepath.Join(parent, "regular-file")
	write(t, fileTarget, "not a dir")
	danglingLink := filepath.Join(parent, "dangling")
	if err := os.Symlink(filepath.Join(parent, "does-not-exist"), danglingLink); err != nil {
		t.Fatal(err)
	}
	loopA := filepath.Join(parent, "loopA")
	loopB := filepath.Join(parent, "loopB")
	if err := os.Symlink(loopB, loopA); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(loopA, loopB); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name      string
		toml      string
		wantSub   string
		skipUnset bool // TOML schema parser rejects wrong types before ValidateMiseStoreValue
	}{
		{"empty", `mise_store = ""`, "must not be empty", false},
		{"whitespace", `mise_store = "   "`, "must not be empty", false},
		{"non-string", `mise_store = 42`, "expected a string", true},
		{"relative", `mise_store = "relative/mise"`, "must be an absolute host path", false},
		{"tilde-user", `mise_store = "~otheruser/mise"`, "must be an absolute host path", false},
		{"colon", `mise_store = "` + filepath.Join(parent, "bad:colon") + `"`, "must not contain ':'", false},
		{"missing", `mise_store = "` + filepath.Join(parent, "missing-dir") + `"`, "does not exist", false},
		{"dangling-symlink", `mise_store = "` + danglingLink + `"`, "does not exist", false},
		{"symlink-loop", `mise_store = "` + loopA + `"`, "cannot resolve", false},
		{"non-directory", `mise_store = "` + fileTarget + `"`, "is not a directory", false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			write(t, filepath.Join(home, ".config", "yolo-jail", "config.toml"), tc.toml+"\n")
			_, err := LoadMiseStore(nil)
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.wantSub)
			}
			if !strings.Contains(err.Error(), tc.wantSub) {
				t.Errorf("error %q does not contain %q", err.Error(), tc.wantSub)
			}
			if !tc.skipUnset && !strings.Contains(err.Error(), "yolo config unset --user mise_store") {
				t.Errorf("error %q missing next step `yolo config unset --user mise_store`", err.Error())
			}
		})
	}
	// Also test ValidateMiseStoreValue directly with a non-string (e.g. JSONC).
	if _, err := ValidateMiseStoreValue(42, "", false); err == nil || !strings.Contains(err.Error(), "yolo config unset --user mise_store") {
		t.Errorf("ValidateMiseStoreValue(42) = %v, want refusal with unset next step", err)
	}
}

func TestLoadMiseStoreRefusesBoundariesAndHostMiseDir(t *testing.T) {
	home := miseStoreUserHome(t, "")
	globalMise := mkdir(t, paths.GlobalMise())
	stateSub := mkdir(t, filepath.Join(paths.GlobalStorage(), "other"))
	cfgDir := mkdir(t, filepath.Join(home, ".config", "yolo-jail"))
	hostMise := mkdir(t, filepath.Join(home, ".local", "share", "mise"))
	hostMiseChild := mkdir(t, filepath.Join(hostMise, "installs"))

	cases := []struct {
		name    string
		target  string
		wantSub string
	}{
		{"home", home, "home directory"},
		{"config-dir", cfgDir, "user config directory"},
		{"state-dir", paths.GlobalStorage(), "state directory"},
		{"state-sub", stateSub, "state directory"},
		{"explicit-global-mise", globalMise, "yolo config unset --user mise_store"},
		{"host-mise", hostMise, "host's own mise data directory"},
		{"host-mise-child", hostMiseChild, "host's own mise data directory"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			write(t, filepath.Join(home, ".config", "yolo-jail", "config.toml"),
				`mise_store = "`+tc.target+`"`+"\n")
			_, err := LoadMiseStore(nil)
			if err == nil {
				t.Fatalf("expected boundary refusal for %s, got nil", tc.target)
			}
			if !strings.Contains(err.Error(), tc.wantSub) {
				t.Errorf("error %q does not contain %q", err.Error(), tc.wantSub)
			}
		})
	}
}

func TestLoadMiseStoreStrictParseErrorOnMalformedUserConfig(t *testing.T) {
	home := miseStoreUserHome(t, "")
	write(t, filepath.Join(home, ".config", "yolo-jail", "config.toml"), "mise_store = [unterminated\n")
	if _, err := LoadMiseStore(nil); err == nil {
		t.Fatal("expected parse error on malformed user config, got nil")
	}
}

func TestLoadMiseStoreInJailShortCircuits(t *testing.T) {
	home := miseStoreUserHome(t, `mise_store = "/definitely-not-here/mise"`+"\n")
	_ = home
	t.Setenv("YOLO_VERSION", "0.99.0")
	got, err := LoadMiseStore(nil)
	if err != nil {
		t.Fatalf("in-jail LoadMiseStore must be inert, got error: %v", err)
	}
	if got.Set || got.Canonical != "" {
		t.Fatalf("in-jail LoadMiseStore got %+v, want unset", got)
	}
}

func TestValidateMiseStoreWorkspaceScopeAndOverlap(t *testing.T) {
	home := miseStoreUserHome(t, "")
	ws := mkdir(t, filepath.Join(home, "proj"))
	wsSub := mkdir(t, filepath.Join(ws, "mise-here"))
	ext := mkdir(t, filepath.Join(evalTempDir(t), "ext-mise"))

	// Workspace-scope refusal (TOML loader refuses at parse time).
	write(t, filepath.Join(ws, "yolo-jail.toml"), `mise_store = "`+ext+`"`+"\n")
	if _, err := LoadConfig(ws, false, nil); err == nil || !strings.Contains(err.Error(), "only your own config can set this") {
		t.Errorf("expected TOML workspace-scope refusal, got err=%v", err)
	}

	// Workspace-local refusal (TOML loader refuses at parse time).
	if err := os.Remove(filepath.Join(ws, "yolo-jail.toml")); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(ws, "yolo-jail.local.toml"), `mise_store = "`+ext+`"`+"\n")
	if _, err := LoadConfig(ws, false, nil); err == nil || !strings.Contains(err.Error(), "only your own config can set this") {
		t.Errorf("expected TOML workspace-local scope refusal, got err=%v", err)
	}

	// Legacy JSONC workspace-scope refusal (ValidateConfig enforces defense-in-depth).
	if err := os.Remove(filepath.Join(ws, "yolo-jail.local.toml")); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(ws, WorkspaceConfigName), `{"mise_store": "`+ext+`"}`)
	merged, err := LoadConfig(ws, false, nil)
	if err != nil {
		t.Fatalf("LoadConfig JSONC: %v", err)
	}
	errs, _ := ValidateConfig(merged, ws, nil)
	joined := strings.Join(errs, "\n")
	if !strings.Contains(joined, "config.mise_store: only your own config can set this") {
		t.Errorf("expected JSONC workspace-scope refusal, got errs=%v", errs)
	}

	// User-scope mise_store overlapping workspace (inside workspace).
	if err := os.Remove(filepath.Join(ws, WorkspaceConfigName)); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(home, ".config", "yolo-jail", "config.toml"), `mise_store = "`+wsSub+`"`+"\n")
	merged, err = LoadConfig(ws, false, nil)
	if err != nil {
		t.Fatalf("LoadConfig user overlap: %v", err)
	}
	errs, _ = ValidateConfig(merged, ws, nil)
	joined = strings.Join(errs, "\n")
	if !strings.Contains(joined, "inside the workspace") {
		t.Errorf("expected workspace-overlap refusal, got errs=%v", errs)
	}

	// User-scope mise_store containing workspace.
	wsChild := mkdir(t, filepath.Join(ext, "nested-ws"))
	write(t, filepath.Join(home, ".config", "yolo-jail", "config.toml"), `mise_store = "`+ext+`"`+"\n")
	merged, err = LoadConfig(wsChild, false, nil)
	if err != nil {
		t.Fatalf("LoadConfig user contains ws: %v", err)
	}
	errs, _ = ValidateConfig(merged, wsChild, nil)
	joined = strings.Join(errs, "\n")
	if !strings.Contains(joined, "contains the workspace") {
		t.Errorf("expected contains-workspace refusal, got errs=%v", errs)
	}
}

func TestValidateMiseStoreInJailSkipsHostStat(t *testing.T) {
	home := miseStoreUserHome(t, `mise_store = "/host-only/nonexistent-in-jail"`+"\n")
	ws := mkdir(t, filepath.Join(home, "proj"))
	t.Setenv("YOLO_VERSION", "0.99.0")

	cfg, err := LoadConfig(ws, false, nil)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	errs, _ := ValidateConfig(cfg, ws, nil)
	for _, e := range errs {
		if strings.Contains(e, "mise_store") {
			t.Errorf("in-jail validation should not stat host mise_store, got error: %s", e)
		}
	}
}
