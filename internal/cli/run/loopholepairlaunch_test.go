package run

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// A LAUNCH REFUSES A WORKSPACE'S MALFORMED `[requests.<pack>.<kind>]` PAIRS AT THE CONFIG-CHANGE
// GATE it runs before starting: brokeredScopeCheck (the launch's own scope collector) feeds
// config.PrepareWorkspaceApproval, which reads the pair grant's request through
// config.ResolveLoopholeGrants. A malformed, duplicate, or same-key conflicting pair is refused,
// naming the entry and the `yolo request` remedy; concurrent valid pairs pass. Removing the
// validator's call from ResolveLoopholeGrants fails the refusal half.
func TestLaunchGateRefusesMalformedPairRequests(t *testing.T) {
	withEmbeddedFS(t, fstest.MapFS{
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
	home := packHome(t)
	writeUserConfigTOML(t, home, "packs = [\"procs\"]\n\n[allow.procs]\non_request = [\"view\"]\n")
	var procs *packload.Pack
	for _, p := range packload.Embedded() {
		if p.Name == "procs" {
			procs = p
		}
	}
	if procs == nil {
		t.Fatal("the procs fixture pack did not load")
	}
	restore := loopholes.SnapshotPackModules()
	t.Cleanup(restore)
	loopholes.SetPackModules(packLoopholeModules([]*packload.Pack{procs}))

	// launchGate runs the launch's own gate over a workspace's requests and returns its refusal.
	launchGate := func(values string) error {
		ws := t.TempDir()
		if err := os.WriteFile(filepath.Join(ws, paths.WorkspaceConfigTOMLName),
			[]byte("[requests.procs]\nview = "+values+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		cfg, err := config.LoadConfig(ws, true, func(string) {})
		if err != nil {
			return err
		}
		read, err := config.ReadWorkspaceForGate(ws)
		if err != nil {
			t.Fatal(err)
		}
		o := goldenOptions(ws, home)
		_, _, _, _, err = config.PrepareWorkspaceApproval(ws, read, o.brokeredScopeCheck("podman", cfg, read), false, true, nil, nil)
		return err
	}

	for name, values := range map[string]string{
		"malformed":   `["payments"]`,
		"duplicate":   `["payments:writer", "payments:writer"]`,
		"same key":    `["payments:reader", "payments:writer"]`,
		"extra colon": `["a:b:c"]`,
	} {
		err := launchGate(values)
		if err == nil {
			t.Fatalf("%s pairs %s were accepted at the launch gate", name, values)
		}
		if !strings.Contains(err.Error(), "requests.procs.view") || !strings.Contains(err.Error(), "yolo request") {
			t.Fatalf("%s refusal does not name the entry and remedy: %v", name, err)
		}
	}
	if err := launchGate(`["payments:writer", "platform:reader"]`); err != nil {
		t.Fatalf("concurrent valid pairs refused at the launch gate: %v", err)
	}
}
