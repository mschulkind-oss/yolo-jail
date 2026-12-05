package cli

import (
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/configdoc"
	"github.com/mschulkind-oss/yolo-jail/internal/testconfig"
)

// genericFixture points HOME at a user config holding userText and the cwd at a workspace
// holding project (in format), the fresh-config state every advice line naming the generic
// verbs meets (OQ-RC10).
func genericFixture(t *testing.T, userText string, format configdoc.Format, project string) (user, ws testconfig.Fixture) {
	t.Helper()
	ws = testconfig.WorkspaceFormat(t, format, project)
	user = testconfig.User(t, userText)
	t.Setenv("HOME", user.Root)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("YOLO_VERSION", "")
	t.Setenv("YOLO_WORKSPACE", "")
	t.Setenv("YOLO_HOST_DIR", "")
	withConfigEditCWD(t, ws.Root)
	return user, ws
}

func runConfigVerb(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	return captureStd(t, func() int { return registry["config"](append([]string{"config"}, args...)) })
}

func assertValidFile(t *testing.T, path string, format configdoc.Format, comment, ws string) string {
	t.Helper()
	got := readFile(t, path)
	if _, err := configdoc.Parse([]byte(got), format); err != nil {
		t.Fatalf("%s no longer parses: %v\n%s", path, err, got)
	}
	if !strings.Contains(got, comment) {
		t.Fatalf("%s lost its comment %q:\n%s", path, comment, got)
	}
	if errs := launchErrors(t, ws); len(errs) != 0 {
		t.Fatalf("launch validation rejects the written file: %v\n%s", errs, got)
	}
	return got
}

func TestConfigSetAddsAMissingScalarToTheUserFile(t *testing.T) {
	user, ws := genericFixture(t, "# keep user\n", configdoc.TOML, "# keep project\n")
	rc, out, errs := runConfigVerb(t, "set", "update_check", "false", "--user")
	assertPublicPostWriteCheck(t, rc, out, errs)
	if !strings.Contains(out, "Written") {
		t.Fatalf("nothing written: rc=%d stdout=%q stderr=%q", rc, out, errs)
	}
	got := assertValidFile(t, user.Path, configdoc.TOML, "# keep user", ws.Root)
	if !strings.Contains(got, "update_check = false") {
		t.Fatalf("value not written:\n%s", got)
	}
}

func TestConfigSetAddsAMissingNestedKeyInAProjectTOML(t *testing.T) {
	_, ws := genericFixture(t, "", configdoc.TOML, "# keep project\n")
	rc, out, errs := runConfigVerb(t, "set", "network.mode", "bridge")
	assertPublicPostWriteCheck(t, rc, out, errs)
	if !strings.Contains(out, "Written") {
		t.Fatalf("nothing written: rc=%d stdout=%q stderr=%q", rc, out, errs)
	}
	got := assertValidFile(t, ws.Path, configdoc.TOML, "# keep project", ws.Root)
	if !strings.Contains(got, "[network]") || !strings.Contains(got, `mode = "bridge"`) {
		t.Fatalf("nested key not written:\n%s", got)
	}
}

func TestConfigSetAddsAMissingNestedKeyInAProjectJSONC(t *testing.T) {
	_, ws := genericFixture(t, "", configdoc.JSONC, "{\n  // keep project\n}\n")
	rc, out, errs := runConfigVerb(t, "set", "network.mode", "bridge")
	assertPublicPostWriteCheck(t, rc, out, errs)
	if !strings.Contains(out, "Written") {
		t.Fatalf("nothing written: rc=%d stdout=%q stderr=%q", rc, out, errs)
	}
	got := assertValidFile(t, ws.Path, configdoc.JSONC, "// keep project", ws.Root)
	if !strings.Contains(got, `"mode": "bridge"`) {
		t.Fatalf("nested key not written:\n%s", got)
	}
}

func TestConfigAddCreatesAMissingList(t *testing.T) {
	_, ws := genericFixture(t, "", configdoc.TOML, "# keep project\n")
	rc, out, errs := runConfigVerb(t, "add", "install.nix", "ripgrep")
	assertPublicPostWriteCheck(t, rc, out, errs)
	if !strings.Contains(out, "Written") {
		t.Fatalf("nothing written: rc=%d stdout=%q stderr=%q", rc, out, errs)
	}
	got := assertValidFile(t, ws.Path, configdoc.TOML, "# keep project", ws.Root)
	if !strings.Contains(got, "ripgrep") {
		t.Fatalf("item not written:\n%s", got)
	}
	// A second add appends to the list the first one created.
	rc, out, errs = runConfigVerb(t, "add", "install.nix", "fd")
	assertPublicPostWriteCheck(t, rc, out, errs)
	got = assertValidFile(t, ws.Path, configdoc.TOML, "# keep project", ws.Root)
	if !strings.Contains(got, "ripgrep") || !strings.Contains(got, "fd") {
		t.Fatalf("list lost an item:\n%s", got)
	}
}

// A refused `yolo config set|add` exits non-zero, names what it refused and leaves the file
// byte-for-byte as it was. One table for what were three tests of the same shape.
func TestConfigVerbRefusalsNameTheKeyAndWriteNothing(t *testing.T) {
	for _, tc := range []struct {
		name, file string
		argv, want []string
	}{
		{"the renamed packages key names its replacement", "# keep project\n",
			[]string{"add", "packages", "ripgrep"}, []string{"install.nix"}},
		{"a key under a non-table parent names the next step", "# keep project\nnetwork = \"bridge\"\n",
			[]string{"set", "network.mode", "bridge"}, []string{"network", "yolo check"}},
		{"an unknown key is named", "# keep project\n",
			[]string{"set", "bogus.key", "1"}, []string{"bogus.key"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, ws := genericFixture(t, "", configdoc.TOML, tc.file)
			rc, _, errs := runConfigVerb(t, tc.argv...)
			if rc == 0 {
				t.Fatalf("%v succeeded; want a refusal", tc.argv)
			}
			for _, w := range tc.want {
				if !strings.Contains(errs, w) {
					t.Errorf("the refusal does not name %q: %q", w, errs)
				}
			}
			if got := readFile(t, ws.Path); got != tc.file {
				t.Fatalf("a refusal changed the file:\n%s", got)
			}
		})
	}
}

// The command a writable-mount refusal names must work on a user config with no [allow.mounts].
func TestConfigAddCreatesTheAllowMountsCeilingInTheUserFile(t *testing.T) {
	user, ws := genericFixture(t, "# keep user\n", configdoc.TOML, "# keep project\n")
	rc, out, errs := runConfigVerb(t, "add", "allow.mounts.on_request", "write", "--user")
	assertPublicPostWriteCheck(t, rc, out, errs)
	got := assertValidFile(t, user.Path, configdoc.TOML, "# keep user", ws.Root)
	if !strings.Contains(got, "[allow.mounts]") || !strings.Contains(got, `on_request = ["write"]`) {
		t.Fatalf("ceiling not written:\n%s", got)
	}
}
