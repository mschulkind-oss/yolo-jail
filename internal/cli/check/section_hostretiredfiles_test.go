package check

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/hostfloor/floortest"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
)

// section_hostretiredfiles_test.go pins docs/reference/mcp-configuration.md MC-D1's host-side
// leftover retireIfMatchesRender warning. TestEverySectionIsWired pins the call from Check().

func shippedPiPack(t *testing.T) *packload.Pack {
	t.Helper()
	for _, p := range packload.Embedded() {
		if p.Name == "pi" {
			return p
		}
	}
	t.Fatal("shipped pack pi not found in embedded packs")
	return nil
}

func TestSectionHostRetiredFilesWarnsOnLeftoverWithExactRm(t *testing.T) {
	home := floortest.ResolvedTemp(t)
	t.Setenv("HOME", home)
	t.Setenv("YOLO_VERSION", "")
	os.Unsetenv("YOLO_VERSION")

	leftover := filepath.Join(home, ".pi", "agent", "mcp-adapter.json")
	if err := os.MkdirAll(filepath.Dir(leftover), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(leftover, []byte(`{"mcpServers":{}}`), 0o644); err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	r := newReporter(&buf, false)
	o := &Options{
		Getenv:             func(string) string { return "" },
		selectedPacks:      []*packload.Pack{shippedPiPack(t)},
		selectedPacksKnown: true,
	}
	o.sectionHostRetiredFiles(r)
	got := buf.String()

	if r.warned != 1 || r.failed != 0 {
		t.Fatalf("warned=%d failed=%d, want 1/0:\n%s", r.warned, r.failed, got)
	}
	for _, want := range []string{
		"Leftover files from older yolo versions",
		leftover,
		"pi/mcp",
		"~/.pi/agent/mcp.json",
		"rm " + shquote.Quote(leftover),
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in output:\n%s", want, got)
		}
	}
}

func TestSectionHostRetiredFilesUsesLstatWithoutFollowingSymlinks(t *testing.T) {
	home := floortest.ResolvedTemp(t)
	t.Setenv("HOME", home)
	t.Setenv("YOLO_VERSION", "")
	os.Unsetenv("YOLO_VERSION")

	leftover := filepath.Join(home, ".pi", "agent", "mcp-adapter.json")
	if err := os.MkdirAll(filepath.Dir(leftover), 0o755); err != nil {
		t.Fatal(err)
	}
	// A dangling symlink does not exist to os.Stat, only to os.Lstat.
	if err := os.Symlink(filepath.Join(home, "nonexistent-target.json"), leftover); err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	r := newReporter(&buf, false)
	o := &Options{
		Getenv:             func(string) string { return "" },
		selectedPacks:      []*packload.Pack{shippedPiPack(t)},
		selectedPacksKnown: true,
	}
	o.sectionHostRetiredFiles(r)
	got := buf.String()

	if r.warned != 1 {
		t.Fatalf("dangling symlink at %s should be detected via lstat, got warned=%d:\n%s", leftover, r.warned, got)
	}
	if !strings.Contains(got, "rm "+shquote.Quote(leftover)) {
		t.Errorf("missing exact rm command in output:\n%s", got)
	}
}

func TestSectionHostRetiredFilesSilentWhenAbsentOrInJail(t *testing.T) {
	home := floortest.ResolvedTemp(t)
	t.Setenv("HOME", home)
	t.Setenv("YOLO_VERSION", "")
	os.Unsetenv("YOLO_VERSION")

	// 1. Absent file: silent.
	var buf bytes.Buffer
	r := newReporter(&buf, false)
	o := &Options{
		Getenv:             func(string) string { return "" },
		selectedPacks:      []*packload.Pack{shippedPiPack(t)},
		selectedPacksKnown: true,
	}
	o.sectionHostRetiredFiles(r)
	if buf.Len() != 0 || r.warned != 0 {
		t.Fatalf("expected silent when absent, got warned=%d:\n%s", r.warned, buf.String())
	}

	// Create the leftover file for the remaining guards.
	leftover := filepath.Join(home, ".pi", "agent", "mcp-adapter.json")
	if err := os.MkdirAll(filepath.Dir(leftover), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(leftover, []byte(`{}`), 0o644); err != nil {
		t.Fatal(err)
	}

	// 2. In a jail: silent.
	buf.Reset()
	r = newReporter(&buf, false)
	oInJail := &Options{
		Getenv: func(k string) string {
			if k == "YOLO_VERSION" {
				return "0.20.1"
			}
			return ""
		},
		selectedPacks:      []*packload.Pack{shippedPiPack(t)},
		selectedPacksKnown: true,
	}
	oInJail.sectionHostRetiredFiles(r)
	if buf.Len() != 0 || r.warned != 0 {
		t.Fatalf("expected silent in a jail, got warned=%d:\n%s", r.warned, buf.String())
	}

	// 3. Packs unknown: silent.
	buf.Reset()
	r = newReporter(&buf, false)
	oUnknown := &Options{
		Getenv:             func(string) string { return "" },
		selectedPacks:      []*packload.Pack{shippedPiPack(t)},
		selectedPacksKnown: false,
	}
	oUnknown.sectionHostRetiredFiles(r)
	if buf.Len() != 0 || r.warned != 0 {
		t.Fatalf("expected silent when selectedPacksKnown=false, got warned=%d:\n%s", r.warned, buf.String())
	}
}
