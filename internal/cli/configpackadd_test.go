package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/configdoc"
	"github.com/mschulkind-oss/yolo-jail/internal/testconfig"
)

func TestConfigAddAndSetUnfetchedGitPack(t *testing.T) {
	project := testconfig.Workspace(t, "")
	for _, tc := range []struct {
		name      string
		userTOML  string
		args      []string
		dryRun    bool
		withClone bool
	}{
		{
			name:   "add without local dry-run",
			args:   []string{"add", "packs", `{ git = "https://example.invalid/fixture/flapboard", ref = "main" }`, "--user", "--dry-run"},
			dryRun: true,
		},
		{
			name:   "add with missing local dry-run",
			args:   []string{"add", "packs", `{ git = "https://example.invalid/fixture/flapboard", ref = "main", local = "~/code/flapboard" }`, "--user", "--dry-run"},
			dryRun: true,
		},
		{
			name:      "add with existing local dry-run",
			args:      []string{"add", "packs", `{ git = "https://example.invalid/fixture/flapboard", ref = "main", local = "~/code/flapboard" }`, "--user", "--dry-run"},
			dryRun:    true,
			withClone: true,
		},
		{
			name:     "add when active_provider already configured",
			userTOML: "packs = [\"claude\"]\n\n[active_provider]\nclaude = \"claude\"\n",
			args:     []string{"add", "packs", `{ git = "https://example.invalid/fixture/flapboard", ref = "main" }`, "--user", "--dry-run"},
			dryRun:   true,
		},
		{
			name:      "add with local writes and passes post-write config check",
			args:      []string{"add", "packs", `{ git = "https://example.invalid/fixture/flapboard", ref = "main", local = "~/code/flapboard" }`, "--user"},
			withClone: true,
		},
		{
			name:   "set unfetched git pack",
			args:   []string{"set", "packs", `[{ git = "https://example.invalid/fixture/flapboard", ref = "main" }]`, "--user", "--dry-run"},
			dryRun: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			user := testconfig.User(t, tc.userTOML)
			t.Setenv("HOME", user.Root)
			t.Setenv("YOLO_VERSION", "")
			t.Setenv("YOLO_PACK_ROOT", "")
			t.Setenv("YOLO_ALLOW_MISSING_PROGRAMS", "")
			if tc.withClone {
				if err := os.MkdirAll(filepath.Join(user.Root, "code", "flapboard"), 0o755); err != nil {
					t.Fatal(err)
				}
			}

			var out, errw bytes.Buffer
			rc := runConfigEditWithPostWriteCheck(tc.args, &out, &errw, project.Root)
			stdout, stderr := out.String(), errw.String()
			if rc != 0 {
				t.Fatalf("rc=%d, want 0\nstdout:\n%s\nstderr:\n%s", rc, stdout, stderr)
			}
			if !strings.Contains(stderr, "note:") || !strings.Contains(stderr, "unverified") {
				t.Errorf("expected unverified pack note on stderr, got:\n%s", stderr)
			}
			if strings.Contains(stderr, "or run `yolo pack install` now") {
				t.Errorf("stderr must not suggest running `yolo pack install` now before the pack is added:\n%s", stderr)
			}
			if tc.dryRun {
				if !strings.Contains(stdout, "Dry run; nothing was written.") {
					t.Errorf("expected dry-run message on stdout, got:\n%s", stdout)
				}
				got, err := os.ReadFile(user.Path)
				if err != nil {
					t.Fatal(err)
				}
				if string(got) != tc.userTOML {
					t.Errorf("dry-run modified %s:\ngot:\n%s\nwant:\n%s", user.Path, got, tc.userTOML)
				}
				return
			}
			if !strings.Contains(stdout, "Written.") {
				t.Errorf("expected Written. on stdout, got:\n%s", stdout)
			}
			after, err := os.ReadFile(user.Path)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := configdoc.Parse(after, configdoc.TOML); err != nil {
				t.Errorf("written config is invalid TOML: %v\n%s", err, after)
			}
			if !strings.Contains(string(after), "https://example.invalid/fixture/flapboard") {
				t.Errorf("written config missing added pack:\n%s", after)
			}
		})
	}
}
