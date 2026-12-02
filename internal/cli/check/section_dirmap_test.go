package check

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/dirmap"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

func TestSectionAgentDirectoriesReportsFindingsAndNeverTouchesSeenRecord(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))

	agentDir := filepath.Join(home, ".pi", "agent")
	if err := os.MkdirAll(filepath.Join(agentDir, "mantle"), 0o755); err != nil {
		t.Fatal(err)
	}
	dotfiles := filepath.Join(home, ".dotfiles", "pi")
	for _, name := range []string{"settings.json", "models-store.json", "npm"} {
		if err := os.Symlink(filepath.Join(dotfiles, name), filepath.Join(agentDir, name)); err != nil {
			t.Fatal(err)
		}
	}

	var buf bytes.Buffer
	r := newReporter(&buf, false)
	o := &Options{
		Getenv:             func(string) string { return "" },
		selectedPacks:      []*packload.Pack{shippedPiPack(t)},
		selectedPacksKnown: true,
	}
	o.sectionAgentDirectories(r)
	got := buf.String()

	if r.failed != 0 {
		t.Fatalf("map findings must never fail check (AM-D24), got failed=%d:\n%s", r.failed, got)
	}
	if r.warned < 4 {
		t.Fatalf("expected at least 4 WARN rows (3 dangling + mantle), got warned=%d:\n%s", r.warned, got)
	}
	for _, want := range []string{"Agent directories", "settings.json", "models-store.json", "npm", "mantle"} {
		if !strings.Contains(got, want) {
			t.Errorf("check output missing %q:\n%s", want, got)
		}
	}
	// yolo check must NEVER write the host seen record (§4.5).
	if _, err := os.Stat(dirmap.SeenRecordPath()); !os.IsNotExist(err) {
		t.Fatalf("yolo check must not create the seen record %s", dirmap.SeenRecordPath())
	}
}

func TestSectionAgentDirectoriesInJailReportsMantleOnly(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	agentDir := filepath.Join(home, ".pi", "agent")
	if err := os.MkdirAll(filepath.Join(agentDir, "mantle"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(agentDir, "APPEND_SYSTEM.md"), nil, 0o700); err != nil {
		t.Fatal(err)
	}
	// Laid auth.json link (dangling by design) -> must NOT warn.
	if err := os.Symlink("../../.pi-shared-credentials/auth.json", filepath.Join(agentDir, "auth.json")); err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	r := newReporter(&buf, false)
	o := &Options{
		Getenv: func(k string) string {
			if k == "YOLO_VERSION" {
				return "test"
			}
			return ""
		},
		selectedPacks:      []*packload.Pack{shippedPiPack(t)},
		selectedPacksKnown: true,
	}
	o.sectionAgentDirectories(r)
	got := buf.String()

	if r.failed != 0 || r.warned != 1 {
		t.Fatalf("in-jail check want failed=0 warned=1 (mantle only), got failed=%d warned=%d:\n%s", r.failed, r.warned, got)
	}
	if !strings.Contains(got, "mantle") {
		t.Fatalf("expected mantle in output:\n%s", got)
	}
}
