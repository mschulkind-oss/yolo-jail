package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateConfigReportsSelectedPackLoadFailureWithoutUnknownAllowance(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		allow                string
		want                 string
		onlyFailedPackScoped bool
	}{
		{name: "pack table", allow: `"broken":{"setting":"value"}`},
		{name: "scoped vocabulary only in failed pack", allow: `"broken":{"never":[]},"other":{}`, want: "allow.other names no declared broker source or pack", onlyFailedPackScoped: true},
		{name: "pack tombstone", allow: `"broken":"off"`},
		{name: "unknown after failed pack", allow: `"broken":{},"other":{}`, want: "allow.other names no declared broker source or pack"},
		{name: "unknown before failed pack", allow: `"other":{},"broken":{}`, want: "allow.other names no declared broker source or pack"},
		{name: "malformed failed pack allowance", allow: `"broken":42`, want: "allow.broken: expected a table"},
		{name: "unrelated broker error", allow: `"broken":{},"git":{"always":42}`, want: "allow.git.always"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := useProfileKeysHome(t)
			t.Setenv("YOLO_VERSION", "")
			root := filepath.Join(t.TempDir(), "broken")
			// A directory in place of the manifest produces a real I/O failure, even
			// when tests run as root. The entry still lowers as a selected local pack.
			manifest := filepath.Join(root, "pack.toml")
			if err := os.MkdirAll(manifest, 0o700); err != nil {
				t.Fatal(err)
			}
			marker := `,"github":{"never":[]}`
			if tc.onlyFailedPackScoped {
				marker = ""
			}
			body := fmt.Sprintf(`{"packs":[%q,"git","github"],"allow":{%s%s},"unrelated_typo":true}`, root, tc.allow, marker)
			dir := filepath.Join(home, ".config", "yolo-jail")
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "config.jsonc"), []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			resolution, _, err := UserScopeSelectedPackResolution()
			if err != nil || len(resolution.Unresolved) != 1 || resolution.Unresolved[0].Entry.Name != "broken" {
				t.Fatalf("fixture must fail to load the selected pack: %+v, %v", resolution, err)
			}
			loadError := resolution.Unresolved[0].Err.Error()
			if !strings.Contains(loadError, manifest) || !strings.Contains(loadError, "directory") {
				t.Fatalf("expected manifest I/O error, got %q", loadError)
			}
			cfg, err := LoadReadableUserScopeConfig(true, func(string) {})
			if err != nil {
				t.Fatal(err)
			}
			errs, _ := ValidateConfig(cfg, t.TempDir(), nil)
			joined := strings.Join(errs, "\n")
			for _, want := range []string{loadError, "unrelated_typo", tc.want} {
				if want != "" && !strings.Contains(joined, want) {
					t.Errorf("missing diagnostic %q: %s", want, joined)
				}
			}
			if strings.Contains(joined, "allow.broken names no declared broker source or pack") {
				t.Errorf("misleading unknown-pack diagnostic: %s", joined)
			}
		})
	}
}

func TestValidateConfigInsideJailIgnoresHostLocalPackAbsence(t *testing.T) {
	home := useProfileKeysHome(t)
	t.Setenv("YOLO_VERSION", "test")
	missing := filepath.Join(home, "host-only-dotfiles", "house-rules")
	body := fmt.Sprintf(`{"packs":[%q,"git"],"allow":{"house-rules":{"setting":"value"}}}`, missing)
	dir := filepath.Join(home, ".config", "yolo-jail")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.jsonc"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadReadableUserScopeConfig(true, func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	errs, _ := ValidateConfig(cfg, t.TempDir(), nil)
	if len(errs) != 0 {
		t.Fatalf("inside a jail, missing host-local pack should not fail config validation; got: %s", strings.Join(errs, "\n"))
	}
}
