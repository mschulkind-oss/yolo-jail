package check

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/hostfloor"
	"github.com/mschulkind-oss/yolo-jail/internal/hostpath"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

func TestOtherCopiesSkipsYoloManagedWrapSubtree(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	wrapDir := paths.WrapDir()
	if err := os.MkdirAll(wrapDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wrapDir, "claude"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	floor := &hostfloor.Floor{Dir: filepath.Join(home, "floor"), Home: home}
	got := floor.OtherCopies("claude", wrapDir, home, hostpath.ManagedDirs())
	if len(got) != 0 {
		t.Fatalf("OtherCopies must skip yolo's own wrap dir %s via ManagedDirs, got %v", wrapDir, got)
	}
}

func TestCompactPreviewListTruncatesLongLists(t *testing.T) {
	items := []string{"a", "b", "c", "d", "e", "f", "g", "h"}
	got := compactPreviewList(items, 3)
	if !strings.Contains(got, "a, b, c") || !strings.Contains(got, "+5 more") {
		t.Fatalf("unexpected preview: %q", got)
	}
	if short := compactPreviewList(items[:2], 3); short != "a, b" {
		t.Fatalf("unexpected short preview: %q", short)
	}
}

func TestHostServiceLivenessCompactsMultipleForeignJailsByDefault(t *testing.T) {
	livenessFixture(t)
	foreignA := "yolo-foreign-a-0badc0de"
	foreignB := "yolo-foreign-b-0badc0df"
	servicesDirFor(t, foreignA)
	servicesDirFor(t, foreignB)

	r, out := runLiveness(t, t.TempDir(), true, foreignA, foreignB)
	if r.failed != 0 {
		t.Fatalf("unexpected failure:\n%s", out)
	}
	if r.skipped != 2 {
		t.Fatalf("expected 1 compact skip row per foreign jail (skipped=2), got skipped=%d:\n%s", r.skipped, out)
	}
	if !strings.Contains(out, "3 service(s) not graded from this workspace") {
		t.Fatalf("expected compact foreign summary row:\n%s", out)
	}
}
