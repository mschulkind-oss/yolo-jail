package stores

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/hostcas"
)

func TestExternalMiseStoreRowAndInactiveLegacyDefault(t *testing.T) {
	gs, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	extMise, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// Seed bytes in both the legacy GlobalMise() under gs and the external mise_store.
	legacyMise := filepath.Join(gs, "mise")
	if err := os.MkdirAll(filepath.Join(legacyMise, "installs", "node", "20.0.0"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyMise, "installs", "node", "20.0.0", "bin"), make([]byte, 1024), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(extMise, "installs", "node", "22.0.0"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(extMise, "installs", "node", "22.0.0", "bin"), make([]byte, 4096), 0o644); err != nil {
		t.Fatal(err)
	}

	o := Options{
		InJail:            func() bool { return false },
		IsMacOS:           func() bool { return false },
		SelectedRuntime:   func() string { return "podman" },
		GlobalStorage:     func() string { return gs },
		GlobalCache:       func() string { return filepath.Join(gs, "cache") },
		SamplesDir:        func() string { return filepath.Join(gs, "store-samples") },
		MiseStore:         func() string { return extMise },
		MiseStoreExternal: true,
		Now:               func() time.Time { return time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC) },
		HostCAS:           func() []hostcas.Disposition { return nil },
		MacosUser:         func() MacosUserRoots { return MacosUserRoots{} },
		Out:               &bytes.Buffer{},
		Errs:              &bytes.Buffer{},
	}

	rep := Inventory(o)

	var extRow, legacyRow, stateRow *Store
	for i := range rep.Stores {
		s := &rep.Stores[i]
		switch s.Key {
		case "mise_store":
			extRow = s
		case "state.mise":
			legacyRow = s
		case "state":
			stateRow = s
		}
	}
	if extRow == nil {
		t.Fatalf("expected external mise_store row in report")
	}
	if extRow.Section != SectionMiseStore {
		t.Fatalf("expected section %q, got %q", SectionMiseStore, extRow.Section)
	}
	if extRow.Path != extMise {
		t.Fatalf("expected path %q, got %q", extMise, extRow.Path)
	}
	if extRow.Reclaimer.Func != "PruneUnusedMiseVersions" || extRow.Verdict != VerdictYolo {
		t.Fatalf("expected PruneUnusedMiseVersions/VerdictYolo on external row, got %+v / %v", extRow.Reclaimer, extRow.Verdict)
	}
	if extRow.Bytes < 4096 {
		t.Fatalf("expected external row bytes >= 4096, got %d", extRow.Bytes)
	}

	if legacyRow == nil {
		t.Fatalf("expected leftover state.mise row in report")
	}
	if legacyRow.Reclaimer.Func != "" || legacyRow.Verdict != VerdictHuman {
		t.Fatalf("expected inactive legacy mise/ to have no reclaimer and VerdictHuman, got %+v / %v", legacyRow.Reclaimer, legacyRow.Verdict)
	}
	if !strings.Contains(legacyRow.Note, "inactive legacy data") || !strings.Contains(legacyRow.Note, extMise) {
		t.Fatalf("expected inactive legacy note naming external path, got %q", legacyRow.Note)
	}

	// Anti-double-count: whole state dir total must NOT include the external store's 4096 bytes.
	if stateRow != nil && stateRow.Bytes >= 4096 {
		t.Fatalf("whole state dir bytes (%d) must not sum external mise_store bytes (4096)", stateRow.Bytes)
	}

	// Render text includes SectionMiseStore.
	var rendered bytes.Buffer
	o.Out = &rendered
	fillDefaults(&o)
	renderText(rep, o)
	if !strings.Contains(rendered.String(), SectionMiseStore) {
		t.Fatalf("expected rendered text to include %q:\n%s", SectionMiseStore, rendered.String())
	}
}
