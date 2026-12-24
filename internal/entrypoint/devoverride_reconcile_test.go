package entrypoint

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// writeDevOverrideFile writes raw bytes as the record file name under home's dev-override dir.
func writeDevOverrideFile(t *testing.T, home, name string, data []byte) {
	t.Helper()
	dir := DevOverrideDir(home)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestPlanDevOverrideReconcileKeepsPrunesAndWarns pins the planner's partition: a matching record is kept,
// an ineligible bin or a changed owner is pruned, and a record that does not parse is corrupt, never pruned.
func TestPlanDevOverrideReconcileKeepsPrunesAndWarns(t *testing.T) {
	at := time.Unix(0, 0)
	keep := NewDevOverrideRecord("keepme", "fork-pack", "/bin/sh", at)
	ownerChanged := NewDevOverrideRecord("moved", "old-pack", "/bin/sh", at)
	gone := NewDevOverrideRecord("gone", "fork-pack", "/bin/sh", at)
	entries := []DevOverrideDiskEntry{
		{File: "keepme.json", Data: marshalRecord(t, keep)},
		{File: "moved.json", Data: marshalRecord(t, ownerChanged)},
		{File: "gone.json", Data: marshalRecord(t, gone)},
		{File: "bad.json", Data: []byte("{not json")},
	}
	plan := PlanDevOverrideReconcile(entries, map[string]string{"keepme": "fork-pack", "moved": "new-pack"})

	if len(plan.Keep) != 1 || plan.Keep[0].Bin != "keepme" {
		t.Fatalf("keep = %+v, want keepme only", plan.Keep)
	}
	reasons := map[string]DevOverridePruneReason{}
	for _, p := range plan.Prune {
		reasons[p.Bin] = p.Reason
	}
	if reasons["gone"] != DevOverridePruneNotEligible || reasons["moved"] != DevOverridePruneOwnerChanged || len(reasons) != 2 {
		t.Fatalf("prune reasons = %v, want gone not-eligible and moved owner-changed", reasons)
	}
	if len(plan.Corrupt) != 1 || plan.Corrupt[0].File != "bad.json" {
		t.Fatalf("corrupt = %+v, want bad.json", plan.Corrupt)
	}
}

func marshalRecord(t *testing.T, rec DevOverrideRecord) []byte {
	t.Helper()
	var buf bytes.Buffer
	buf.WriteString(`{"version":1,"bin":"` + rec.Bin + `","owner_pack":"` + rec.OwnerPack +
		`","target":"` + rec.Target + `","set_at":"` + rec.SetAt + `"}`)
	return buf.Bytes()
}

// TestReconcileDevOverridesPrunesAndKeepsCorrupt pins the effectful side: pruned records are removed, a kept
// record stays, and a corrupt record is warned about and left in place.
func TestReconcileDevOverridesPrunesAndKeepsCorrupt(t *testing.T) {
	home := t.TempDir()
	var stderr bytes.Buffer
	e := &Env{Home: home, Vars: map[string]string{}, Stderr: &stderr}
	at := time.Unix(0, 0)
	if err := WriteDevOverrideAtomic(home, NewDevOverrideRecord("keepme", "fork-pack", "/bin/sh", at)); err != nil {
		t.Fatal(err)
	}
	if err := WriteDevOverrideAtomic(home, NewDevOverrideRecord("gone", "fork-pack", "/bin/sh", at)); err != nil {
		t.Fatal(err)
	}
	writeDevOverrideFile(t, home, "bad.json", []byte("{not json"))

	if err := ReconcileDevOverrides(e, map[string]string{"keepme": "fork-pack"}); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadDevOverrideFile(home, "keepme"); err != nil {
		t.Fatalf("kept record was removed: %v", err)
	}
	if _, err := ReadDevOverrideFile(home, "gone"); err == nil {
		t.Fatal("ineligible record survived reconcile")
	}
	if _, err := os.Stat(filepath.Join(DevOverrideDir(home), "bad.json")); err != nil {
		t.Fatalf("corrupt record was deleted: %v", err)
	}
	if !strings.Contains(stderr.String(), "yolo programs override clear bad") {
		t.Fatalf("corrupt record not warned about with the clear verb: %q", stderr.String())
	}
}

// TestGenerateAgentLaunchersReconcilesDevOverrides pins the call site: a boot that writes source launchers
// prunes a record for a bin no selected pack builds from source, and keeps one for a bin that is built.
func TestGenerateAgentLaunchersReconcilesDevOverrides(t *testing.T) {
	home := t.TempDir()
	e := NewEnv(map[string]string{
		"JAIL_HOME": home, "YOLO_WORKSPACE": filepath.Join(home, "ws"),
		"YOLO_PACK_ROOT": forkPackTree(t), CapturesDirEnv: t.TempDir(),
	})
	var stderr bytes.Buffer
	e.Stderr = &stderr
	eligible, err := EligibleSourcePrograms(e)
	if err != nil {
		t.Fatal(err)
	}
	owner, ok := eligible["pi"]
	if !ok {
		t.Fatalf("forkPackTree builds no source program pi: %v", eligible)
	}
	at := time.Unix(0, 0)
	if err := WriteDevOverrideAtomic(home, NewDevOverrideRecord("pi", owner, "/bin/sh", at)); err != nil {
		t.Fatal(err)
	}
	if err := WriteDevOverrideAtomic(home, NewDevOverrideRecord("nosuch", owner, "/bin/sh", at)); err != nil {
		t.Fatal(err)
	}
	if err := GenerateAgentLaunchers(e); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadDevOverrideFile(home, "pi"); err != nil {
		t.Fatalf("record for the built bin pi was pruned at boot: %v", err)
	}
	if _, err := ReadDevOverrideFile(home, "nosuch"); err == nil {
		t.Fatal("record for an unbuilt bin survived GenerateAgentLaunchers")
	}
}
