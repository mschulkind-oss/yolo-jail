package entrypoint

import (
	"bytes"
	"errors"
	"io/fs"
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

// TestReconcileDevOverridesNoticesKeptRecordWithStaleTarget pins c2: a kept record gets a boot notice naming
// its target and the clear verb, and a target that no longer exists does not change that it is kept.
func TestReconcileDevOverridesNoticesKeptRecordWithStaleTarget(t *testing.T) {
	home := t.TempDir()
	var stderr bytes.Buffer
	e := &Env{Home: home, Vars: map[string]string{}, Stderr: &stderr}
	stale := filepath.Join(home, "no-such-build", "pi")
	if err := WriteDevOverrideAtomic(home, NewDevOverrideRecord("keepme", "fork-pack", stale, time.Unix(0, 0))); err != nil {
		t.Fatal(err)
	}
	if err := ReconcileDevOverrides(e, map[string]string{"keepme": "fork-pack"}); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadDevOverrideFile(home, "keepme"); err != nil {
		t.Fatalf("kept record with a stale target was removed: %v", err)
	}
	if !strings.Contains(stderr.String(), stale) || !strings.Contains(stderr.String(), "yolo programs override clear keepme") {
		t.Fatalf("kept record has no notice naming its target and the clear verb: %q", stderr.String())
	}
}

// TestReconcileDevOverridesLeavesRecordChangedAfterPlanning pins c5: a record replaced between planning and
// pruning is left in place, with its new bytes, and a warning says so.
func TestReconcileDevOverridesLeavesRecordChangedAfterPlanning(t *testing.T) {
	home := t.TempDir()
	var stderr bytes.Buffer
	e := &Env{Home: home, Vars: map[string]string{}, Stderr: &stderr}
	at := time.Unix(0, 0)
	if err := WriteDevOverrideAtomic(home, NewDevOverrideRecord("gone", "fork-pack", "/bin/sh", at)); err != nil {
		t.Fatal(err)
	}
	replaced := NewDevOverrideRecord("gone", "fork-pack", "/bin/true", at)
	err := reconcileDevOverrides(e, map[string]string{}, func() {
		if werr := WriteDevOverrideAtomic(home, replaced); werr != nil {
			t.Fatal(werr)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := ReadDevOverrideFile(home, "gone")
	if err != nil {
		t.Fatalf("record replaced after planning was pruned: %v", err)
	}
	if got.Target != "/bin/true" {
		t.Fatalf("record target = %q, want the replacement /bin/true", got.Target)
	}
	if !strings.Contains(stderr.String(), "changed while yolo reconciled it") {
		t.Fatalf("no warning for the record left in place: %q", stderr.String())
	}
}

// TestGenerateAgentLaunchersPrunesRecordOfReplacedOwnerPack pins c3 through the boot: pack A's fork declares
// source-built bin pi, then pack B replaces A with the same bin; A's record is gone and a notice says why.
func TestGenerateAgentLaunchersPrunesRecordOfReplacedOwnerPack(t *testing.T) {
	home := t.TempDir()
	forkTree := func(fork string) string {
		root := t.TempDir()
		write := func(dir, manifest string) {
			if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, dir, "pack.json"), []byte(manifest), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		write("pi", `{"name":"pi","contributes":[{"kind":"program","bin":"pi","via":"npm","package":"pi-coding-agent"}]}`)
		write(fork, `{"name":"`+fork+`","contributes":[{"kind":"program","bin":"pi","via":"source",
			"fork_of":"pi","source":"git+https://example.invalid/pi-fork?ref=main","build":"make install",
			"produces":[".local/bin/pi"]}]}`)
		return root
	}
	boot := func(root string) (*Env, *bytes.Buffer) {
		var stderr bytes.Buffer
		e := NewEnv(map[string]string{
			"JAIL_HOME": home, "YOLO_WORKSPACE": filepath.Join(home, "ws"),
			"YOLO_PACK_ROOT": root, CapturesDirEnv: t.TempDir(),
		})
		e.Stderr = &stderr
		return e, &stderr
	}
	eA, _ := boot(forkTree("pi-a"))
	eligibleA, err := EligibleSourcePrograms(eA)
	if err != nil {
		t.Fatal(err)
	}
	if eligibleA["pi"] != "pi-a" {
		t.Fatalf("owner of pi under pack A = %q, want pi-a", eligibleA["pi"])
	}
	if err := WriteDevOverrideAtomic(home, NewDevOverrideRecord("pi", "pi-a", "/bin/sh", time.Unix(0, 0))); err != nil {
		t.Fatal(err)
	}
	eB, stderr := boot(forkTree("pi-b"))
	if err := GenerateAgentLaunchers(eB); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadDevOverrideFile(home, "pi"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("record of replaced pack A survived the boot under pack B: err=%v", err)
	}
	if !strings.Contains(stderr.String(), "owner pack changed") {
		t.Fatalf("no boot notice for the pruned record: %q", stderr.String())
	}
}
