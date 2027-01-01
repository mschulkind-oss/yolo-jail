package provision

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// runStepWithFakeMise runs one step under sh with a fake `mise` on PATH that logs its argv, and
// returns the exit code and the logged calls.
func runStepWithFakeMise(t *testing.T, step string) (int, string) {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(dir, "calls")
	fake := filepath.Join(dir, "mise")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\necho \"$*\" >> "+log+"\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", "-c", step)
	cmd.Env = []string{"PATH=" + dir + ":" + os.Getenv("PATH"), "HOME=" + dir}
	err := cmd.Run()
	rc := 0
	if ee, ok := err.(*exec.ExitError); ok {
		rc = ee.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	calls, _ := os.ReadFile(log)
	return rc, string(calls)
}

// TestSkippedMiseStepCallsNoMise: the proven form of the mise step calls mise not at all, and the
// real step still does.
func TestSkippedMiseStepCallsNoMise(t *testing.T) {
	if rc, calls := runStepWithFakeMise(t, SkippedStep("mise_install")); rc != 0 || calls != "" {
		t.Fatalf("skipped mise step: rc=%d calls=%q, want rc=0 and no calls", rc, calls)
	}
	if rc, calls := runStepWithFakeMise(t, StepMiseInstall); rc != 0 || !strings.Contains(calls, "install") {
		t.Fatalf("real mise step: rc=%d calls=%q, want mise install to run", rc, calls)
	}
}

// TestSkippedBootstrapStepNeverRunsTheScript: the proven form does not execute the bootstrap
// script, and the real step does (the script is absent here, so the real step fails).
func TestSkippedBootstrapStepNeverRunsTheScript(t *testing.T) {
	if rc, _ := runStepWithFakeMise(t, SkippedStep("bootstrap")); rc != 0 {
		t.Fatalf("skipped bootstrap step exited %d, want 0", rc)
	}
	if rc, _ := runStepWithFakeMise(t, StepRunBootstrap); rc == 0 {
		t.Fatal("real bootstrap step exited 0 with no bootstrap script present; it must run")
	}
}
