package stores

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/durable"
)

func TestWorkspaceStateStoresAccounting(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ws := filepath.Join(base, "proj")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}

	// 1. .yolo/durable
	durDir, err := durable.Ensure(ws)
	if err != nil {
		t.Fatal(err)
	}
	durFile := filepath.Join(durDir, "scratch", "dump.bin")
	if err := os.MkdirAll(filepath.Dir(durFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(durFile, make([]byte, 1234), 0o644); err != nil {
		t.Fatal(err)
	}

	// 2. .yolo/setups/podman-self/home
	setupFile := filepath.Join(ws, ".yolo", "setups", "podman-self", "home", "state.dat")
	if err := os.MkdirAll(filepath.Dir(setupFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(setupFile, make([]byte, 2345), 0o644); err != nil {
		t.Fatal(err)
	}

	// 3. .yolo/unified-home/.cache
	uhFile := filepath.Join(ws, ".yolo", "unified-home", ".cache", "blob.dat")
	if err := os.MkdirAll(filepath.Dir(uhFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(uhFile, make([]byte, 3456), 0o644); err != nil {
		t.Fatal(err)
	}

	now := time.Date(2026, 3, 11, 12, 0, 0, 0, time.UTC)
	oldTime := now.Add(-45 * 24 * time.Hour)
	_ = os.Chtimes(setupFile, oldTime, oldTime)
	_ = os.Chtimes(uhFile, oldTime, oldTime)

	// No running container is required when o.Workspace is set.
	o, _ := testOptions(t)
	o.Workspace = ws
	o.Now = func() time.Time { return now }
	o.Age = true
	o.AgeDays = 30
	o.NoRecord = true

	rep := Inventory(o)

	durRow := storeByKey(t, rep, "durable."+shortHash(ws))
	if durRow.Section != SectionDurable || durRow.Sizing != SizingMeasured || durRow.Bytes != 1234 || durRow.Verdict != VerdictHuman {
		t.Errorf("durable row = %+v", durRow)
	}

	setupsRow := storeByKey(t, rep, "setups."+shortHash(ws))
	if setupsRow.Section != SectionSetups || setupsRow.Sizing != SizingMeasured || setupsRow.Bytes != 2345 ||
		setupsRow.Files != 1 || setupsRow.Count != 1 || setupsRow.CountLabel != "setups" ||
		setupsRow.Verdict != VerdictHuman || setupsRow.Dead == nil || setupsRow.Dead.Bytes != 2345 {
		t.Errorf("setups row = %+v", setupsRow)
	}

	uhRow := storeByKey(t, rep, "unifiedhome."+shortHash(ws))
	if uhRow.Section != SectionUnifiedHome || uhRow.Sizing != SizingMeasured || uhRow.Bytes != 3456 ||
		uhRow.Files != 1 || uhRow.Verdict != VerdictHuman || uhRow.Dead == nil || uhRow.Dead.Bytes != 3456 {
		t.Errorf("unified-home row = %+v", uhRow)
	}

	// Verify human rendering includes all three sections.
	var textOut strings.Builder
	o.Out = &textOut
	renderText(rep, o)
	for _, want := range []string{SectionDurable, SectionSetups, SectionUnifiedHome, "proj/.yolo/durable", "proj/.yolo/setups", "proj/.yolo/unified-home"} {
		if !strings.Contains(textOut.String(), want) {
			t.Errorf("human output missing %q:\n%s", want, textOut.String())
		}
	}

	// Verify JSON rendering includes all three rows with exact byte counts.
	var jsonOut bytes.Buffer
	o.Out = &jsonOut
	o.JSON = true
	if rc := Run(o); rc != 0 {
		t.Fatalf("Run(JSON) rc = %d", rc)
	}
	var decoded Report
	if err := json.Unmarshal(jsonOut.Bytes(), &decoded); err != nil {
		t.Fatalf("json.Unmarshal: %v\n%s", err, jsonOut.String())
	}
	if storeByKey(t, decoded, "durable."+shortHash(ws)).Bytes != 1234 {
		t.Errorf("JSON durable bytes mismatch")
	}
	if storeByKey(t, decoded, "setups."+shortHash(ws)).Bytes != 2345 {
		t.Errorf("JSON setups bytes mismatch")
	}
	if storeByKey(t, decoded, "unifiedhome."+shortHash(ws)).Bytes != 3456 {
		t.Errorf("JSON unified-home bytes mismatch")
	}
}

func TestWorkspaceStateStoresDoNotFollowSymlinks(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ws := filepath.Join(base, "proj")
	outside := filepath.Join(base, "outside")
	for _, d := range []string{filepath.Join(ws, ".yolo"), outside} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	outsideFile := filepath.Join(outside, "secret.bin")
	if err := os.WriteFile(outsideFile, make([]byte, 9999), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. Symlink at .yolo/setups -> SizingUnknown, 0 bytes.
	if err := os.Symlink(outside, filepath.Join(ws, ".yolo", "setups")); err != nil {
		t.Fatal(err)
	}
	// 2. Real .yolo/unified-home containing a symlink to outsideFile -> external bytes NOT counted.
	uhDir := filepath.Join(ws, ".yolo", "unified-home")
	if err := os.MkdirAll(uhDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(uhDir, "real.bin"), make([]byte, 100), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideFile, filepath.Join(uhDir, "escape-link")); err != nil {
		t.Fatal(err)
	}

	o, _ := testOptions(t)
	o.Workspace = ws
	rep := Inventory(o)

	setupsRow := storeByKey(t, rep, "setups."+shortHash(ws))
	if setupsRow.Sizing != SizingUnknown || setupsRow.Bytes != 0 {
		t.Errorf("symlinked .yolo/setups should be SizingUnknown/0B, got %+v", setupsRow)
	}

	uhRow := storeByKey(t, rep, "unifiedhome."+shortHash(ws))
	if uhRow.Sizing != SizingMeasured || uhRow.Bytes != 100 {
		t.Errorf("unified-home with internal symlink should count only 100B, got %+v", uhRow)
	}
}
