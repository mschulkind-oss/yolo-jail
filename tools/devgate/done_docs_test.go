package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// A docs-only change must plan selective checks, never the full gate.
func TestPlanSelectiveDoneDocsOnlyStaysSelective(t *testing.T) {
	entries := []changedEntry{
		{status: "M", path: "docs/reference/x.md", oldM: "100644", newM: "100644"},
		{status: "M", path: "userguide/guides/y.md", oldM: "100644", newM: "100644"},
	}
	steps, full := planSelectiveDone(t.TempDir(), entries)
	if len(full) > 0 {
		t.Fatalf("docs-only change escalated to the full gate: %v", full)
	}
	if len(steps) == 0 {
		t.Fatal("docs-only change planned no selective check")
	}
}

// docsOnlySteps must refuse a range that changes Go code, so the full gate still runs for it.
func TestDocsOnlyStepsRefusesACodeChange(t *testing.T) {
	root := t.TempDir()
	run := func(args ...string) {
		cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("init", "-q")
	write := func(name, body string) {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("README.md", "a\n")
	run("add", "-A")
	run("commit", "-q", "-m", "base")
	write("x/x.go", "package x\n")
	run("add", "-A")
	run("commit", "-q", "-m", "code")
	if _, ok := docsOnlySteps(root); ok {
		t.Fatal("a code change was planned as docs-only, which would skip the full gate")
	}
}
