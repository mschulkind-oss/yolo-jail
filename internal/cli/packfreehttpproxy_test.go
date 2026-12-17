package cli

// packfreehttpproxy_test.go pins PFHP-D7 c4 at the CLI call sites: `yolo config set
// http_proxy.<name>.* --user` writes the user-scope table, a jailed `yolo config set
// http_proxy...` is refused before any target is touched, and `yolo config check` surfaces a
// missing required key and a duplicate `listen`.

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/configdoc"
	"github.com/mschulkind-oss/yolo-jail/internal/testconfig"
)

func TestPackFreeHTTPProxyConfigSetWritesUserScopeTable(t *testing.T) {
	user, ws := genericFixture(t, "[http_proxy.litellm-tts]\ntoken_file = \"~/.tok\"\nlisten = \"127.0.0.1:8320\"\n# keep user\n", configdoc.TOML, "# keep project\n")
	rc, out, errs := runConfigVerb(t, "set", "http_proxy.litellm-tts.url", "http://127.0.0.1:4000", "--user")
	if rc != 0 {
		t.Fatalf("set http_proxy.<name>.url --user rc=%d stdout=%q stderr=%q", rc, out, errs)
	}
	got := assertValidFile(t, user.Path, configdoc.TOML, "# keep user", ws.Root)
	if !strings.Contains(got, "[http_proxy.litellm-tts]") || !strings.Contains(got, `url = "http://127.0.0.1:4000"`) {
		t.Fatalf("http_proxy url not written to the user file:\n%s", got)
	}
	if project := readFile(t, ws.Path); strings.Contains(project, "http_proxy") {
		t.Fatalf("user-scope http_proxy leaked into the project file:\n%s", project)
	}
}

func TestPackFreeHTTPProxyConfigSetRefusesInAJail(t *testing.T) {
	workspaceRoot, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	user := testconfig.User(t, "packs = []\n")
	t.Setenv("HOME", user.Root)
	t.Setenv("YOLO_VERSION", "test-jail")
	t.Setenv("YOLO_WORKSPACE", workspaceRoot)
	withConfigEditCWD(t, workspaceRoot)
	before, _ := os.ReadFile(user.Path)
	for _, args := range [][]string{
		{"set", "http_proxy.litellm-tts.url", `"http://127.0.0.1:4000"`, "--user"},
		{"set", "http_proxy.litellm-tts.workspaces", `["*"]`, "--user"},
	} {
		var out, errw bytes.Buffer
		if rc := configRunW(args, &out, &errw); rc == 0 || out.Len() != 0 {
			t.Errorf("jailed user-only http_proxy edit %q rc=%d stdout=%q stderr=%q", args, rc, out.String(), errw.String())
		}
		if got, _ := os.ReadFile(user.Path); !bytes.Equal(got, before) {
			t.Fatalf("jailed http_proxy edit %q changed the user file: %q", args, got)
		}
	}
}

func TestPackFreeHTTPProxyConfigCheckSurfacesMissingKeysAndDuplicateListen(t *testing.T) {
	// A missing required key is named, with the verb that sets it.
	genericFixture(t, "[http_proxy.a]\nurl = \"http://127.0.0.1:4000\"\ntoken_file = \"~/.tok\"\n", configdoc.TOML, "")
	rc, out, errs := runConfigVerb(t, "check")
	if rc == 0 || !strings.Contains(out+errs, "http_proxy.a") || !strings.Contains(out+errs, "missing required key \"listen\"") {
		t.Fatalf("config check did not name the missing listen of http_proxy.a: rc=%d out=%q err=%q", rc, out, errs)
	}

	// Two proxies granted in this workspace on one listen address are refused, naming the
	// address (PFHP-D4 checks only the proxies active here, so both must be granted).
	genericFixture(t, "[http_proxy.b]\nurl = \"http://127.0.0.1:4001\"\ntoken_file = \"~/.tok\"\nlisten = \"127.0.0.1:8320\"\nworkspaces = [\"*\"]\n"+
		"[http_proxy.c]\nurl = \"http://127.0.0.1:4002\"\ntoken_file = \"~/.tok\"\nlisten = \"127.0.0.1:8320\"\nworkspaces = [\"*\"]\n", configdoc.TOML, "")
	rc, out, errs = runConfigVerb(t, "check")
	if rc == 0 || !strings.Contains(out+errs, "127.0.0.1:8320") || !strings.Contains(out+errs, "duplicate") {
		t.Fatalf("config check did not report the duplicate listen: rc=%d out=%q err=%q", rc, out, errs)
	}
}
