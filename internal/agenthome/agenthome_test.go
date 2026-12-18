package agenthome

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
)

func TestValidateBucket(t *testing.T) {
	for _, ok := range []string{"tillr", "eval-1", "a.b_c", "A"} {
		if err := ValidateBucket(ok); err != nil {
			t.Errorf("ValidateBucket(%q) = %v, want nil", ok, err)
		}
	}
	for _, bad := range []string{"", ".", "..", ".hidden", "-dash", "a/b", "a b", strings.Repeat("x", 65)} {
		if err := ValidateBucket(bad); err == nil {
			t.Errorf("ValidateBucket(%q) = nil, want error", bad)
		}
	}
}

func TestPrepareIdempotentAndPreservesLocalState(t *testing.T) {
	root := t.TempDir()
	realHome := filepath.Join(root, "real-home")
	durable := filepath.Join(root, "durable")
	if err := os.MkdirAll(filepath.Join(realHome, ".gemini/antigravity-cli"), 0o755); err != nil {
		t.Fatal(err)
	}

	spec := packdecl.IsolatedHome{
		Dir:        ".gemini/antigravity-cli",
		LocalDirs:  []string{"brain", "conversations"},
		Shared:     []string{"antigravity-oauth-token", "settings.json"},
		SharedHome: []string{".gemini/config"},
	}

	bucketDir, err := Prepare(realHome, durable, "tillr", spec)
	if err != nil {
		t.Fatalf("Prepare 1: %v", err)
	}
	wantDir := filepath.Join(durable, "agent-homes", "tillr")
	if bucketDir != wantDir {
		t.Fatalf("bucketDir = %q, want %q", bucketDir, wantDir)
	}

	// Verify symlinks
	checks := map[string]string{
		filepath.Join(bucketDir, ".local/bin"):                                      filepath.Join(realHome, ".local/bin"),
		filepath.Join(bucketDir, ".local/state/yolo"):                               filepath.Join(realHome, ".local/state/yolo"),
		filepath.Join(bucketDir, ".gemini/config"):                                  filepath.Join(realHome, ".gemini/config"),
		filepath.Join(bucketDir, ".gemini/antigravity-cli/antigravity-oauth-token"): filepath.Join(realHome, ".gemini/antigravity-cli/antigravity-oauth-token"),
		filepath.Join(bucketDir, ".gemini/antigravity-cli/settings.json"):           filepath.Join(realHome, ".gemini/antigravity-cli/settings.json"),
	}
	for link, wantTarget := range checks {
		got, err := os.Readlink(link)
		if err != nil {
			t.Fatalf("Readlink(%q): %v", link, err)
		}
		if got != wantTarget {
			t.Errorf("Readlink(%q) = %q, want %q", link, got, wantTarget)
		}
	}

	// Seed a local conversation file and verify second Prepare preserves it.
	convFile := filepath.Join(bucketDir, ".gemini/antigravity-cli/conversations/c1.pb")
	if err := os.WriteFile(convFile, []byte("keep-me"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Prepare(realHome, durable, "tillr", spec); err != nil {
		t.Fatalf("Prepare 2: %v", err)
	}
	got, err := os.ReadFile(convFile)
	if err != nil || string(got) != "keep-me" {
		t.Fatalf("conversation file not preserved: got=%q err=%v", got, err)
	}
}

func TestPrepareRefusesNonSymlinkClobber(t *testing.T) {
	root := t.TempDir()
	realHome := filepath.Join(root, "real-home")
	durable := filepath.Join(root, "durable")
	bucketShared := filepath.Join(durable, "agent-homes", "tillr", ".gemini/antigravity-cli/settings.json")
	if err := os.MkdirAll(filepath.Dir(bucketShared), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bucketShared, []byte("real-file"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := Prepare(realHome, durable, "tillr", packdecl.IsolatedHome{
		Dir:    ".gemini/antigravity-cli",
		Shared: []string{"settings.json"},
	})
	if err == nil || !strings.Contains(err.Error(), "non-symlink") {
		t.Fatalf("expected non-symlink refusal, got %v", err)
	}
}
