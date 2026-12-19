package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEligibleSource(t *testing.T) {
	for _, tc := range []struct {
		path string
		want bool
	}{
		{"internal/cli/main.go", true},
		{"main.go", true},
		{"internal/cli/testdata/x.go", false},
		{"vendor/foo/foo.go", false},
		{".hidden/x.go", false},
		{"internal/_priv/x.go", false},
		{"internal/cli/_gen.go", false},
	} {
		if got := eligibleSource(tc.path); got != tc.want {
			t.Errorf("eligibleSource(%q) = %v, want %v", tc.path, got, tc.want)
		}
	}
}

func TestPartitionTestsLPT(t *testing.T) {
	tests := []string{"TestA", "TestB", "TestC", "TestD"}
	table := map[string]int{"TestA": 100, "TestB": 80, "TestC": 30, "TestD": 20}
	bins := partitionTests(tests, table, 2)
	if len(bins) != 2 {
		t.Fatalf("len(bins) = %d, want 2", len(bins))
	}
	seen := map[string]int{}
	for _, b := range bins {
		for _, name := range b {
			seen[name]++
		}
	}
	for _, name := range tests {
		if seen[name] != 1 {
			t.Errorf("test %s appeared %d times", name, seen[name])
		}
	}
}

func TestLeakGateCatchesAndCleansLeftover(t *testing.T) {
	var out, errb bytes.Buffer
	rc := runLeakGateCmd([]string{"sh", "-c", "mkdir -p \"$TMPDIR/leaked_dir\""}, &out, &errb)
	if rc == 0 {
		t.Fatalf("expected non-zero exit on TMPDIR leak")
	}
	if !strings.Contains(errb.String(), "TMPDIR LEAK") || !strings.Contains(errb.String(), "leaked_dir") {
		t.Fatalf("expected TMPDIR LEAK message naming leaked_dir, got:\n%s", errb.String())
	}

	out.Reset()
	errb.Reset()
	rc = runLeakGateCmd([]string{"sh", "-c", "true"}, &out, &errb)
	if rc != 0 {
		t.Fatalf("expected exit 0 on clean command, got %d (%s)", rc, errb.String())
	}
}

func TestSelectAffected(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "pkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "pkg", "pkg.go"), []byte("package pkg\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mode, _ := selectAffected(root, []string{"docs/readme.md"})
	if mode != "skip" {
		t.Errorf("docs-only change mode = %q, want skip", mode)
	}
	mode, _ = selectAffected(root, []string{"go.mod"})
	if mode != "all" {
		t.Errorf("go.mod change mode = %q, want all", mode)
	}
}
