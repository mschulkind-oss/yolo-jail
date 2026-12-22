package check

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// `yolo check` judges a project's pair request (value_format = "pair", docs/reference/loophole-grants.md):
// a same-key conflict is an error naming the requests entry and the remedy, and concurrent
// valid pairs pass. Deleting the validator's call to ValidateGrantValues fails the first half.
func TestCheckJudgesProjectPairRequests(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("YOLO_VERSION", "")

	shipped := packload.EmbeddedFS()
	packload.ReleaseEmbedded()
	t.Cleanup(func() {
		packload.ReleaseEmbedded()
		packload.SetEmbeddedFS(shipped)
	})
	packload.SetEmbeddedFS(fstest.MapFS{
		"procs/pack.toml": {Data: []byte("name = \"procs\"\n\n[[loophole]]\nfrom = \"loopholes/procs\"\n")},
		"procs/loopholes/procs/loophole.toml": {Data: []byte(`name = "procs"
description = "a pair-grant fixture"
version = 1
transport = "loopback-tls"
access = "see project roles"

[host_daemon]
cmd = ["yolo", "internal", "daemon", "procs", "--socket", "{socket}"]
publishes = "socket"

[[grants]]
kind = "view"
text = "see these project roles"
valued = true
value_noun = "project:role pairs"
value_format = "pair"
`)},
	})
	cfgDir := filepath.Join(home, ".config", "yolo-jail")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	user := "packs = ['procs']\n\n[allow.procs]\non_request = ['view']\n"
	if err := os.WriteFile(filepath.Join(cfgDir, paths.UserConfigTOMLName), []byte(user), 0o644); err != nil {
		t.Fatal(err)
	}
	workspace, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	out := runCheckOverStandardWorkspaceConfig(t, workspace, paths.WorkspaceConfigTOMLName,
		"[requests.procs]\nview = [\"payments:reader\", \"payments:writer\"]\n", false)
	for _, want := range []string{"requests.procs.view", "yolo request"} {
		if !strings.Contains(out, want) {
			t.Fatalf("yolo check accepted a same-key pair; missing %q:\n%s", want, out)
		}
	}

	out = runCheckOverStandardWorkspaceConfig(t, workspace, paths.WorkspaceConfigTOMLName,
		"[requests.procs]\nview = [\"payments:writer\", \"platform:reader\"]\n", false)
	if strings.Contains(out, "requests.procs.view") {
		t.Fatalf("yolo check refused concurrent valid pairs:\n%s", out)
	}
}
