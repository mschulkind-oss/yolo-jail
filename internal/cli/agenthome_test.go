package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunInternalAgentHomePrepare(t *testing.T) {
	root := t.TempDir()
	realHome := filepath.Join(root, "home")
	durable := filepath.Join(root, "durable")
	if err := os.MkdirAll(filepath.Join(realHome, ".gemini/antigravity-cli"), 0o755); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	rc := runInternalAgentHome([]string{
		"prepare",
		"--spec", `{"dir":".gemini/antigravity-cli","local_dirs":["brain"],"shared":["settings.json"]}`,
		"--bucket", "tillr",
		"--home", realHome,
		"--durable", durable,
	}, &stdout, &stderr)
	if rc != 0 {
		t.Fatalf("rc=%d stderr=%s", rc, stderr.String())
	}
	want := filepath.Join(durable, "agent-homes", "tillr")
	if strings.TrimSpace(stdout.String()) != want {
		t.Fatalf("stdout=%q, want %q", stdout.String(), want)
	}
	if _, err := os.Stat(filepath.Join(want, ".gemini/antigravity-cli/brain")); err != nil {
		t.Fatalf("brain dir missing: %v", err)
	}
}

func TestRunInternalAgentHomePrepareErrors(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if rc := runInternalAgentHome(nil, &stdout, &stderr); rc != 2 {
		t.Fatalf("expected rc=2 for missing subcommand, got %d", rc)
	}
	stderr.Reset()
	if rc := runInternalAgentHome([]string{"prepare", "--bucket", "../bad", "--spec", `{"dir":".gemini"}`}, &stdout, &stderr); rc != 1 {
		t.Fatalf("expected rc=1 for invalid bucket, got %d stderr=%s", rc, stderr.String())
	}
}
