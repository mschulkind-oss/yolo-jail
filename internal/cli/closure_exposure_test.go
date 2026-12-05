package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestApplySealedCatchesLocalTOMLAndDisclosesReadsHost(t *testing.T) {
	home, repo := withHomeAndCwd(t)
	cfgDir := filepath.Join(home, ".config", "yolo-jail")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(cfgDir, "config.toml"), "host_management = \"none\"\npacks = [\"claude\"]\n")
	writeFile(t, filepath.Join(repo, "yolo-jail.local.toml"), "[install]\nnix = [\"ripgrep\"]\n")

	var out, errw bytes.Buffer
	rc := applyMain([]string{"--sealed"}, &out, &errw, false, nil)
	if rc != 1 {
		t.Fatalf("apply --sealed with yolo-jail.local.toml rc = %d, want 1; out=%s err=%s", rc, out.String(), errw.String())
	}
	if !strings.Contains(out.String(), "yolo-jail.local.toml") {
		t.Errorf("expected refusal naming yolo-jail.local.toml, got:\n%s", out.String())
	}
	if !strings.Contains(out.String(), "declared readsHost:") || !strings.Contains(out.String(), "claude/settings") {
		t.Errorf("expected declared readsHost disclosure for claude/settings, got:\n%s", out.String())
	}

	// Remove the local file -> sealed succeeds and still discloses readsHost.
	if err := os.Remove(filepath.Join(repo, "yolo-jail.local.toml")); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errw.Reset()
	rc = applyMain([]string{"--sealed"}, &out, &errw, false, nil)
	if rc != 0 {
		t.Fatalf("apply --sealed without local file rc = %d, want 0; out=%s err=%s", rc, out.String(), errw.String())
	}
	if !strings.Contains(out.String(), "sealed") || !strings.Contains(out.String(), "declared readsHost:") {
		t.Errorf("expected sealed + declared readsHost disclosure, got:\n%s", out.String())
	}
}

func TestUnsealedApplyPrintsOpenClosureSummary(t *testing.T) {
	_, repo := withHomeAndCwd(t)
	writeFile(t, filepath.Join(repo, "yolo-jail.local.toml"), "[install]\nnix = [\"fd\"]\n")

	var out, errw bytes.Buffer
	rc := applyMain([]string{"--dry-run"}, &out, &errw, false, nil)
	if rc != 0 {
		t.Fatalf("apply --dry-run rc = %d, want 0; err=%s", rc, errw.String())
	}
	if !strings.Contains(out.String(), "undeclared inputs:") || !strings.Contains(out.String(), "yolo-jail.local.toml") {
		t.Errorf("expected open closure summary naming yolo-jail.local.toml, got:\n%s", out.String())
	}
}

func TestDescribeNetworkReadsHostAndExposure(t *testing.T) {
	home, repo := withHomeAndCwd(t)
	cfgDir := filepath.Join(home, ".config", "yolo-jail")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(cfgDir, "config.toml"), "packs = [\"claude\"]\n")
	writeFile(t, filepath.Join(repo, "yolo-jail.toml"), "workspace_readonly = true\n")

	// Default describe includes network and declared readsHost surfaces.
	var out, errw bytes.Buffer
	if rc := describeMain(nil, &out, &errw, false); rc != 0 {
		t.Fatalf("describe rc = %d: %s", rc, errw.String())
	}
	if !strings.Contains(out.String(), "network") || !strings.Contains(out.String(), "outbound: unrestricted") {
		t.Errorf("describe should include directional network row:\n%s", out.String())
	}
	if !strings.Contains(out.String(), "host reads") || !strings.Contains(out.String(), "claude/settings") {
		t.Errorf("describe should disclose declared readsHost surfaces:\n%s", out.String())
	}

	// describe --exposure prints concrete nouns.
	out.Reset()
	errw.Reset()
	if rc := describeMain([]string{"--exposure"}, &out, &errw, false); rc != 0 {
		t.Fatalf("describe --exposure rc = %d: %s", rc, errw.String())
	}
	for _, want := range []string{
		"CAN REACH",
		"read-only (workspace_readonly = true)",
		"claude/settings",
		"outbound: unrestricted",
		"CANNOT REACH",
		"~/.ssh, ~/.aws, ~/.config/gh",
		"ESCALATION AVAILABLE TO THE USER",
		"yolo host -- <cmd>",
		"host-runs.log",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("describe --exposure missing %q:\n%s", want, out.String())
		}
	}

	// With forbid_host = true, escalation section reports refusal.
	writeFile(t, filepath.Join(cfgDir, "config.toml"), "packs = [\"claude\"]\nforbid_host = true\n")
	out.Reset()
	errw.Reset()
	if rc := describeMain([]string{"--exposure"}, &out, &errw, false); rc != 0 {
		t.Fatalf("describe --exposure (forbid_host) rc = %d: %s", rc, errw.String())
	}
	if !strings.Contains(out.String(), "refused (user config sets forbid_host = true") {
		t.Errorf("expected forbid_host notice in exposure escalation block:\n%s", out.String())
	}
}
