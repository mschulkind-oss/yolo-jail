package cli

import (
	"bytes"
	"os"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/testconfig"
)

// pairPacks is a grant-declaring fixture pack whose one valued kind takes `<project>:<role>`
// pairs (value_format = "pair"), the shape fbp1 validates.
var pairPacks = fstest.MapFS{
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
}

// pairDeclaration is the fixture pack's grant declaration as the gate and `yolo request` read it.
func pairDeclaration() config.LoopholeGrantDeclaration {
	return config.LoopholeGrantDeclaration{Pack: "procs", Loophole: "procs", Grants: []loopholedecl.Grant{
		{Kind: "view", Text: "see these project roles", Valued: true, ValueNoun: "project:role pairs", ValueFormat: "pair"}}}
}

// newPairVerbFixture is a host workspace whose user config selects the pair fixture pack and
// allows projects to ask for its view kind (`on_request`), with project as the workspace file.
func newPairVerbFixture(t *testing.T, project string) testconfig.Fixture {
	t.Helper()
	shipped := packload.EmbeddedFS()
	packload.ReleaseEmbedded()
	t.Cleanup(func() {
		packload.ReleaseEmbedded()
		packload.SetEmbeddedFS(shipped)
	})
	packload.SetEmbeddedFS(pairPacks)
	ws := testconfig.Workspace(t, project)
	user := testconfig.User(t, "packs = [\"procs\"]\n\n[allow.procs]\non_request = [\"view\"]\n")
	t.Setenv("HOME", user.Root)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("YOLO_VERSION", "")
	t.Setenv("YOLO_WORKSPACE", "")
	t.Setenv("YOLO_HOST_DIR", "")
	loopholes.ResetPackModules()
	t.Cleanup(loopholes.ResetPackModules)
	withConfigEditCWD(t, ws.Root)
	return ws
}

// `yolo request procs view <pairs>` refuses a malformed, duplicate, or same-key pair through the
// verb, naming the <ValueNoun> example, and writes no project config.
func TestRequestVerbRefusesBadPairsBeforeWriting(t *testing.T) {
	ws := newPairVerbFixture(t, "")
	for name, values := range map[string][]string{
		"malformed": {"payments"},
		"same key":  {"payments:reader", "payments:writer"},
		"duplicate": {"payments:writer", "payments:writer"},
	} {
		before := readFile(t, ws.Path)
		args := append([]string{"request", "procs", "view"}, values...)
		rc, out, errs := captureStd(t, func() int { return registry["request"](args) })
		if rc == 0 {
			t.Fatalf("%s pairs %v were accepted; stdout=%q", name, values, out)
		}
		if !strings.Contains(errs, "project:role pairs") {
			t.Fatalf("%s refusal lacks the <ValueNoun> example: %q", name, errs)
		}
		if readFile(t, ws.Path) != before {
			t.Fatalf("%s refusal changed %s", name, ws.Path)
		}
	}
}

// Concurrent valid pairs are written by `yolo request` and reach the gate's grant reader as
// requested, admitted kind=value rows: the success path of the same verb.
func TestRequestVerbWritesConcurrentValidPairs(t *testing.T) {
	ws := newPairVerbFixture(t, "")
	rc, out, errs := captureStd(t, func() int {
		return registry["request"]([]string{"request", "procs", "view", "payments:writer", "platform:reader"})
	})
	if rc != 0 {
		t.Fatalf("valid pairs refused rc=%d stdout=%q stderr=%q", rc, out, errs)
	}
	got := readFile(t, ws.Path)
	if !strings.Contains(got, "payments:writer") || !strings.Contains(got, "platform:reader") {
		t.Fatalf("project config lacks both pairs:\n%s", got)
	}
	read, err := config.ReadWorkspaceForGate(ws.Root)
	if err != nil {
		t.Fatal(err)
	}
	check := config.WithLoopholeGrants(nil, ws.Root, read, []config.GateLoophole{{Pack: "procs", Loophole: "procs",
		Grants: pairDeclaration().Grants}})
	if check != nil && check.Fatal != nil {
		t.Fatalf("the gate refused the request it just wrote: %v", check.Fatal)
	}
	if !config.LoopholeRequestAdmitted(ws.Root, pairDeclaration(), "view") {
		t.Fatal("the gate does not admit the written pair request")
	}
}

// `yolo config check` reads a bad pair in the project's [requests] as an error naming the entry
// and the `yolo request` remedy, and passes the concurrent valid pair.
func TestConfigCheckRejectsBadPairsAndAcceptsValidOnes(t *testing.T) {
	ws := newPairVerbFixture(t, "")
	write := func(body string) {
		if err := os.WriteFile(ws.Path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("[requests.procs]\nview = [\"payments:reader\", \"payments:writer\"]\n")
	var out, errs bytes.Buffer
	if rc := configRunW([]string{"check"}, &out, &errs); rc == 0 || !strings.Contains(out.String()+errs.String(), "requests.procs.view") {
		t.Fatalf("config check accepted same-key pairs (rc=%d):\n%s%s", rc, out.String(), errs.String())
	}
	write("[requests.procs]\nview = [\"payments:writer\", \"platform:reader\"]\n")
	out.Reset()
	errs.Reset()
	if rc := configRunW([]string{"check"}, &out, &errs); rc != 0 || strings.Contains(out.String(), "project:role pairs") {
		t.Fatalf("config check refused concurrent valid pairs (rc=%d):\n%s%s", rc, out.String(), errs.String())
	}
}
