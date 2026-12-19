package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateName(t *testing.T) {
	for _, valid := range []string{"yolo", "yolo-dev", "yolo_stable"} {
		if got, err := validateName(valid); err != nil || got != valid {
			t.Fatalf("validateName(%q) = (%q, %v), want (%q, nil)", valid, got, err, valid)
		}
	}
	for _, bad := range []string{"", ".", "..", "a/b", "-flag", "yolo.test", "bad\x01name"} {
		if _, err := validateName(bad); err == nil {
			t.Fatalf("validateName(%q) succeeded, want error", bad)
		}
	}
}

func TestClassifySlot(t *testing.T) {
	tmp := t.TempDir()
	repo := filepath.Join(tmp, "repo")
	otherRepo := filepath.Join(tmp, "other-repo")
	for _, r := range []string{repo, otherRepo} {
		if err := os.MkdirAll(filepath.Join(r, "scripts"), 0o755); err != nil {
			t.Fatal(err)
		}
		wrapper := filepath.Join(r, "scripts", "dev-wrapper.sh")
		if err := os.WriteFile(wrapper, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	// absent
	if kind, _ := classifySlot(filepath.Join(tmp, "missing"), repo); kind != "absent" {
		t.Fatalf("absent slot kind = %q, want absent", kind)
	}

	// dev link
	devLink := filepath.Join(tmp, "yolo-dev")
	if err := os.Symlink(filepath.Join(repo, "scripts", "dev-wrapper.sh"), devLink); err != nil {
		t.Fatal(err)
	}
	if kind, _ := classifySlot(devLink, repo); kind != "dev" {
		t.Fatalf("dev link kind = %q, want dev", kind)
	}

	// other-dev link
	if kind, _ := classifySlot(devLink, otherRepo); kind != "other-dev" {
		t.Fatalf("other-dev link kind = %q, want other-dev", kind)
	}

	// dangling link
	dangling := filepath.Join(tmp, "dangling")
	if err := os.Symlink(filepath.Join(tmp, "nope"), dangling); err != nil {
		t.Fatal(err)
	}
	if kind, _ := classifySlot(dangling, repo); kind != "dangling" {
		t.Fatalf("dangling link kind = %q, want dangling", kind)
	}

	// foreign file
	foreign := filepath.Join(tmp, "foreign")
	if err := os.WriteFile(foreign, []byte("#!/bin/sh\necho hi\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if kind, _ := classifySlot(foreign, repo); kind != "foreign" {
		t.Fatalf("foreign file kind = %q, want foreign", kind)
	}

	// legacy python script
	legacy := filepath.Join(tmp, "yolo")
	if err := os.WriteFile(legacy, []byte("#!/usr/bin/env python3\nimport yolo_jail\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if kind, _ := classifySlot(legacy, repo); kind != "legacy" {
		t.Fatalf("legacy python script kind = %q, want legacy", kind)
	}

	// real Go binary matching yoloMain
	fakeMod := filepath.Join(tmp, "fakemod")
	if err := os.MkdirAll(filepath.Join(fakeMod, "cmd", "yolo"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fakeMod, "go.mod"), []byte("module github.com/mschulkind-oss/yolo-jail\n\ngo 1.22\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fakeMod, "cmd", "yolo", "main.go"), []byte("package main\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fakeBin := filepath.Join(tmp, "yolo-real")
	cmd := exec.Command("go", "build", "-o", fakeBin, "./cmd/yolo")
	cmd.Dir = fakeMod
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOTOOLCHAIN=local", "GOFLAGS=-mod=mod")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build fake yolo: %v\n%s", err, out)
	}
	if kind, _ := classifySlot(fakeBin, repo); kind != "deployed" {
		t.Fatalf("real yolo binary kind = %q, want deployed", kind)
	}
}

func TestDeployDevAtomicAndRefusals(t *testing.T) {
	tmp := t.TempDir()
	repo := filepath.Join(tmp, "repo")
	otherRepo := filepath.Join(tmp, "other")
	gobin := filepath.Join(tmp, "bin")
	for _, r := range []string{repo, otherRepo} {
		if err := os.MkdirAll(filepath.Join(r, "scripts"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(r, "scripts", "dev-wrapper.sh"), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(gobin, 0o755); err != nil {
		t.Fatal(err)
	}

	slot, err := slotDeployDev(repo, gobin, "yolo")
	if err != nil {
		t.Fatalf("slotDeployDev: %v", err)
	}
	target, err := os.Readlink(slot)
	if err != nil {
		t.Fatalf("Readlink: %v", err)
	}
	if !strings.HasSuffix(target, "/scripts/dev-wrapper.sh") {
		t.Fatalf("unexpected dev symlink target %q", target)
	}

	// Refuse other-dev
	if _, err := slotDeployDev(otherRepo, gobin, "yolo"); err == nil {
		t.Fatal("expected slotDeployDev from otherRepo to refuse")
	}

	// Refuse foreign
	foreign := filepath.Join(gobin, "foreign")
	if err := os.WriteFile(foreign, []byte("foreign\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := slotDeployDev(repo, gobin, "foreign"); err == nil {
		t.Fatal("expected slotDeployDev over foreign file to refuse")
	}
}

func TestSnapshotIdentityDeterministic(t *testing.T) {
	tmp := t.TempDir()
	a := filepath.Join(tmp, "a")
	b := filepath.Join(tmp, "b")
	for _, dir := range []string{a, b} {
		if err := os.MkdirAll(filepath.Join(dir, "cmd"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "cmd", "main.go"), []byte("package main\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	idA, err := snapshotIdentity(a)
	if err != nil {
		t.Fatal(err)
	}
	idB, err := snapshotIdentity(b)
	if err != nil {
		t.Fatal(err)
	}
	if idA == "" || idA != idB {
		t.Fatalf("snapshotIdentity mismatch: %q vs %q", idA, idB)
	}
	// Changing executable bit changes identity
	if err := os.Chmod(filepath.Join(b, "cmd", "main.go"), 0o755); err != nil {
		t.Fatal(err)
	}
	idBExec, err := snapshotIdentity(b)
	if err != nil {
		t.Fatal(err)
	}
	if idBExec == idA {
		t.Fatal("snapshotIdentity ignored executable bit")
	}
}

func TestRefreshHerdrProvenance(t *testing.T) {
	tmp := t.TempDir()
	entries := []struct {
		rel     string
		content string
	}{
		{"files/pi/herdr-agent-state.ts", "// HERDR_INTEGRATION_VERSION=2\n"},
		{"files/omp/herdr-omp-agent-state.ts", "// HERDR_INTEGRATION_VERSION=2\n"},
		{"files/claude/herdr-agent-state.sh", "# HERDR_INTEGRATION_VERSION=2\n"},
		{"files/codex/herdr-agent-state.sh", "# HERDR_INTEGRATION_VERSION=2\n"},
		{"files/copilot/herdr-agent-state.sh", "# HERDR_INTEGRATION_VERSION=2\n"},
		{"files/opencode/plugins/herdr-agent-state.js", "// HERDR_INTEGRATION_VERSION=2\n"},
		{"files/opencode/herdr-tui-session.js", "// HERDR_INTEGRATION_VERSION=2\n"},
		{"files/opencode/herdr-opencode/tui.js", "// HERDR_INTEGRATION_VERSION=2\n"},
		{"files/agy/herdr-agent-state.sh", "# HERDR_INTEGRATION_VERSION=2\n"},
	}
	for _, e := range entries {
		p := filepath.Join(tmp, filepath.FromSlash(e.rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(e.content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	provPath := filepath.Join(tmp, "provenance.json")
	oldSumBytes := sha256.Sum256([]byte("// HERDR_INTEGRATION_VERSION=1\n"))
	oldSum := hex.EncodeToString(oldSumBytes[:])
	seed := herdrProvenance{
		Upstream:  "herdr",
		Tag:       "v0.1.0",
		Version:   "0.1.0",
		MarkerKey: "HERDR_INTEGRATION_VERSION=",
		Files: map[string]herdrFileEntry{
			"files/pi/herdr-agent-state.ts": {
				Agent:  "pi",
				Into:   ".pi/agent/extensions/herdr-agent-state.ts",
				SHA256: oldSum,
				Marker: 1,
			},
		},
	}
	seedBytes, _ := json.Marshal(seed)
	if err := os.WriteFile(provPath, seedBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	if err := refreshHerdrProvenance(tmp, provPath, "0.2.0"); err != nil {
		t.Fatalf("refreshHerdrProvenance: %v", err)
	}
	raw, err := os.ReadFile(provPath)
	if err != nil {
		t.Fatal(err)
	}
	var got herdrProvenance
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.Tag != "v0.2.0" || len(got.Files) != len(entries) {
		t.Fatalf("unexpected provenance: %+v", got)
	}
	if got.Files["files/pi/herdr-agent-state.ts"].PristineOlder[oldSum] != "v0.1.0 (v1)" {
		t.Fatalf("pristine_older not preserved: %+v", got.Files["files/pi/herdr-agent-state.ts"])
	}
}
