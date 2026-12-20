package prune

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// TestYoloPruneReclaimsAnInterruptedHostFloorInstallAndNothingElse pins the `yolo prune` call
// site: an install directory with no completion marker is reported on a line of its own and
// removed under --apply, while a COMPLETE install beside it — the agent `yolo host` runs — is
// never touched. Delete the PruneHostFloor call in Run and this fails.
func TestYoloPruneReclaimsAnInterruptedHostFloorInstallAndNothingElse(t *testing.T) {
	o, gs := baseOpts(t)
	programs := filepath.Join(gs, hostFloorLeaf, "programs", "claude")
	torn := filepath.Join(programs, "20260929T120000.000000000Z-111")
	whole := filepath.Join(programs, "20260929T110000.000000000Z-222")
	records := filepath.Join(gs, hostFloorLeaf, "records")
	must(t, os.MkdirAll(torn, 0o700))
	must(t, os.WriteFile(filepath.Join(torn, "half-written"), []byte("12345"), 0o600))
	must(t, os.MkdirAll(whole, 0o700))
	must(t, os.WriteFile(filepath.Join(whole, ".yolo-floor-complete"), nil, 0o600))
	must(t, os.MkdirAll(records, 0o700))
	must(t, os.WriteFile(filepath.Join(records, "claude.json"), []byte(`{"dir":"`+whole+`"}`), 0o600))

	var buf bytes.Buffer
	o.Out = &buf
	Run(o)
	want := "  would remove: " + FmtBytes(5) + " across 1 interrupted install(s) in host-floor/"
	if !hasLine(&buf, want) {
		t.Errorf("missing %q in:\n%s", want, buf.String())
	}
	if _, err := os.Stat(torn); err != nil {
		t.Fatal("the dry run removed the interrupted install")
	}
	o.Apply = true
	buf.Reset()
	Run(o)
	if _, err := os.Stat(torn); !os.IsNotExist(err) {
		t.Errorf("--apply left the interrupted install in place:\n%s", buf.String())
	}
	if _, err := os.Stat(whole); err != nil {
		t.Errorf("prune removed a complete floor install: %v", err)
	}
}

// TestYoloPruneReportsAndDeletesRetainedHostFloorVersionsWithWarning pins the `yolo prune` call
// site for retained older host-floor program versions: dry run reports them with the
// running-session warning and keeps disk untouched; --apply deletes only the unserved older
// versions while keeping the serving version named by records/<bin>.json.
func TestYoloPruneReportsAndDeletesRetainedHostFloorVersionsWithWarning(t *testing.T) {
	o, gs := baseOpts(t)
	floorDir := filepath.Join(gs, hostFloorLeaf)
	programs := filepath.Join(floorDir, "programs", "claude")
	records := filepath.Join(floorDir, "records")
	older := filepath.Join(programs, "20260929T110000.000000000Z-111")
	current := filepath.Join(programs, "20260929T120000.000000000Z-222")
	for _, d := range []string{older, current, records} {
		must(t, os.MkdirAll(d, 0o700))
	}
	must(t, os.WriteFile(filepath.Join(older, ".yolo-floor-complete"), nil, 0o600))
	must(t, os.WriteFile(filepath.Join(older, "bin"), []byte("1234567890"), 0o600))
	must(t, os.WriteFile(filepath.Join(current, ".yolo-floor-complete"), nil, 0o600))
	must(t, os.WriteFile(filepath.Join(current, "bin"), []byte("current"), 0o600))
	must(t, os.WriteFile(filepath.Join(records, "claude.json"), []byte(`{"dir":"`+current+`"}`), 0o600))

	var buf bytes.Buffer
	o.Out = &buf
	if rc := Run(o); rc != 0 {
		t.Fatalf("dry run rc = %d:\n%s", rc, buf.String())
	}
	wantWarn := "  Warning: a running host session may still read these bytes; automatic lease-gated reclaim removes superseded versions no host session holds a lease on, and `yolo prune --apply` can reclaim more of them, never one a host session holds a lease on"
	wantLine := "  would remove: " + FmtBytes(10) + " across 1 older program version(s) in host-floor/"
	if !hasLine(&buf, wantWarn) {
		t.Errorf("missing running-session warning %q in:\n%s", wantWarn, buf.String())
	}
	if !hasLine(&buf, wantLine) {
		t.Errorf("missing %q in:\n%s", wantLine, buf.String())
	}
	if _, err := os.Stat(older); err != nil {
		t.Fatal("the dry run removed the retained older version")
	}

	o.Apply = true
	buf.Reset()
	if rc := Run(o); rc != 0 {
		t.Fatalf("--apply rc = %d:\n%s", rc, buf.String())
	}
	wantApplied := "  removed: " + FmtBytes(10) + " across 1 older program version(s) in host-floor/"
	if !hasLine(&buf, wantWarn) || !hasLine(&buf, wantApplied) {
		t.Errorf("missing warning or removed line in:\n%s", buf.String())
	}
	if _, err := os.Stat(older); !os.IsNotExist(err) {
		t.Errorf("--apply left the retained older version in place:\n%s", buf.String())
	}
	if _, err := os.Stat(current); err != nil {
		t.Errorf("--apply removed the serving floor version: %v", err)
	}
}
