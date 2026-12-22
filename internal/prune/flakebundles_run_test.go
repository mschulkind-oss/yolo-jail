package prune

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/flakebundle"
	"github.com/mschulkind-oss/yolo-jail/internal/outfmt"
)

// TestPruneFlakeBundlesInRun is the call-site pin for `yolo prune` (BGC-D5): the flake-bundle
// section must render in text and JSON, decline when the process table cannot be read, and
// remove only the oldest generation beyond FlakeBundleKeep under --apply.
func TestPruneFlakeBundlesInRun(t *testing.T) {
	o, d := baseOpts(t)
	now := time.Now()
	o.Now = func() time.Time { return now }
	o.PackLockPath = func() string { return "" }
	noProcs := func() ([]string, bool) { return nil, true }
	o.FlakeBundleProcs = noProcs

	stable := FlakeBundleDirUnder(d)
	stage := func(age time.Duration, pid int) string {
		g, err := flakebundle.StageDir(stable, now.Add(-age), pid)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(g, "bin", "linux-amd64"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(g, "bin", "linux-amd64", "yolo"), []byte("12345"), 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := flakebundle.Activate(stable, g); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(g, now.Add(-age), now.Add(-age)); err != nil {
			t.Fatal(err)
		}
		return g
	}
	oldest := stage(48*time.Hour, 1)
	stage(24*time.Hour, 2)
	stage(12*time.Hour, 3)
	stage(6*time.Hour, 4)

	// Dry-run text names the section and the oldest generation without removing it.
	var textDry bytes.Buffer
	o.Out = &textDry
	o.Apply = false
	o.Format = ""
	if rc := Run(o); rc != 0 {
		t.Fatalf("dry-run text rc = %d:\n%s", rc, textDry.String())
	}
	if !strings.Contains(textDry.String(), "Flake bundle generations") || !strings.Contains(textDry.String(), oldest) {
		t.Errorf("dry-run text missing flake-bundle section / oldest generation:\n%s", textDry.String())
	}
	if _, err := os.Stat(oldest); err != nil {
		t.Fatalf("dry-run removed %s: %v", oldest, err)
	}

	// Dry-run JSON reports the flake_bundles row with one generation.
	var jsonDry bytes.Buffer
	o.Out = &jsonDry
	o.Format = outfmt.JSON
	if rc := Run(o); rc != 0 {
		t.Fatalf("dry-run json rc = %d:\n%s", rc, jsonDry.String())
	}
	var rep Report
	if err := json.Unmarshal(jsonDry.Bytes(), &rep); err != nil {
		t.Fatalf("json.Unmarshal: %v\n%s", err, jsonDry.String())
	}
	var row *ReportCategory
	for i := range rep.Categories {
		if rep.Categories[i].Name == "flake_bundles" {
			row = &rep.Categories[i]
			break
		}
	}
	if row == nil || row.Count != 1 || row.Bytes == 0 {
		t.Errorf("flake_bundles category = %+v, want count=1 bytes>0", row)
	}

	// Fail closed: an unreadable process table declines and removes nothing.
	o.FlakeBundleProcs = func() ([]string, bool) { return nil, false }
	var declined bytes.Buffer
	o.Out = &declined
	o.Format = ""
	o.Apply = true
	_ = Run(o)
	if !strings.Contains(declined.String(), "declining to remove flake-bundle generations") {
		t.Errorf("unreadable process table did not decline:\n%s", declined.String())
	}
	if _, err := os.Stat(oldest); err != nil {
		t.Fatalf("declined apply removed %s: %v", oldest, err)
	}

	// Apply with a readable process table removes the oldest generation only.
	o.FlakeBundleProcs = noProcs
	var applyBuf bytes.Buffer
	o.Out = &applyBuf
	if rc := Run(o); rc != 0 {
		t.Fatalf("apply rc = %d:\n%s", rc, applyBuf.String())
	}
	if _, err := os.Stat(oldest); !os.IsNotExist(err) {
		t.Errorf("oldest generation %s still exists after apply:\n%s", oldest, applyBuf.String())
	}
}
