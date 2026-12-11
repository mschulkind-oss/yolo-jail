package stores

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/miseuse"
	"github.com/mschulkind-oss/yolo-jail/internal/prune"
)

// TestTheMiseRowNamesItsReclaimerAndWhatItWouldDo: the shared tool store was listed as reclaimed
// by nothing (disk-footprint.md "The shared mise tool store"). Since OQ-DF4 it has a reclaimer, and the row says
// what that reclaimer would remove right now — judged the way `yolo prune` judges — or why it
// cannot judge yet. In a jail it promises nothing: the store there is the host's.
func TestTheMiseRowNamesItsReclaimerAndWhatItWouldDo(t *testing.T) {
	o, state := testOptions(t)
	now := time.Now().Add(2 * miseuse.Window) // the fixture's directories are made now
	o.Now = func() time.Time { return now }
	o.IsMacOS = func() bool { return false } // a Linux host: the state dir's mise/ is the store
	o.Exec = func(argv []string, _ time.Duration) prune.ProbeResult {
		return prune.ProbeResult{Ran: true} // the runtime answers: nothing runs
	}
	store := filepath.Join(state, "mise")
	writeFile(t, filepath.Join(store, "installs", "node", "20.1.0", "bin", "node"), 1000)
	writeFile(t, filepath.Join(store, "installs", "node", "22.5.0", "bin", "node"), 1000)
	if err := miseuse.Write(store, miseuse.NewName(), miseuse.Record{
		Workspace: "/home/u/code/a", Recorded: now.Add(-time.Hour), Installs: []string{"node/22.5.0"},
	}); err != nil {
		t.Fatal(err)
	}

	// No host launch has started the record's clock yet: nothing is judged, and the row says so.
	row := storeByKey(t, Inventory(o), "state.mise")
	if row.Reclaimer.Func != "PruneUnusedMiseVersions" || row.Verdict != VerdictYolo {
		t.Fatalf("the mise row reports reclaimer %q / verdict %q", row.Reclaimer.Func, row.Verdict)
	}
	if !strings.Contains(row.Note, "nothing judged yet") {
		t.Errorf("a store whose record is an hour old should say it is not judged yet: %q", row.Note)
	}

	since := now.Add(-miseuse.Window - 24*time.Hour).UTC().Format(time.RFC3339)
	if err := os.WriteFile(filepath.Join(store, miseuse.DirName, miseuse.SinceName), []byte(since), 0o644); err != nil {
		t.Fatal(err)
	}
	row = storeByKey(t, Inventory(o), "state.mise")
	if !strings.Contains(row.Note, "1000 B is in 1 tool version(s) no jail has used for 30 days") {
		t.Errorf("the row does not say what its reclaimer would remove: %q", row.Note)
	}
	if _, err := os.Stat(filepath.Join(store, "installs", "node", "20.1.0")); err != nil {
		t.Fatal("yolo stores removed a version; it must never mutate a store")
	}

	// A removal whose delete failed left a hidden directory: the row counts it and says what
	// finishes it, and does not finish it itself.
	leftover := filepath.Join(store, "installs", "node", ".yolo-reclaim-18.0.0.1")
	writeFile(t, filepath.Join(leftover, "bin", "node"), 700)
	row = storeByKey(t, Inventory(o), "state.mise")
	if !strings.Contains(row.Note, "700 B is left by 1 interrupted removal(s)") {
		t.Errorf("the row does not count what an interrupted removal left: %q", row.Note)
	}
	if _, err := os.Stat(leftover); err != nil {
		t.Fatal("yolo stores finished a removal; it must never mutate a store")
	}
	if err := os.RemoveAll(leftover); err != nil {
		t.Fatal(err)
	}

	o.IsMacOS = func() bool { return true }
	row = storeByKey(t, Inventory(o), "state.mise")
	if row.Reclaimer.Func != "" || !strings.Contains(row.Note, "container VM") {
		t.Errorf("on a Mac the row claims reclaimer %q (note %q); the jails there keep the store in the VM", row.Reclaimer.Func, row.Note)
	}

	o.IsMacOS = func() bool { return false }
	o.InJail = func() bool { return true }
	row = storeByKey(t, Inventory(o), "state.mise")
	if row.Reclaimer.Func != "" || !strings.Contains(row.Note, "/mise") {
		t.Errorf("in a jail the row claims reclaimer %q (note %q); the store there is the host's", row.Reclaimer.Func, row.Note)
	}
}

// TestRunAsYouMiseStoreIsInventoriedAndPrunable: under seatbelt-self the tool store
// (<GlobalStorage>/macos-user/.yolo/mise) is the user's own, so on a Mac it gets a row whose
// reclaimer is the unused-versions sweep, not the sandbox-account decline. Without a run-as-you
// store (the account mode) there is no such row.
func TestRunAsYouMiseStoreIsInventoriedAndPrunable(t *testing.T) {
	o, state := testOptions(t)
	now := time.Now().Add(2 * miseuse.Window)
	o.Now = func() time.Time { return now }
	o.IsMacOS = func() bool { return true }
	o.Exec = func(argv []string, _ time.Duration) prune.ProbeResult {
		return prune.ProbeResult{Ran: true}
	}
	store := filepath.Join(state, "macos-user", ".yolo", "mise")
	writeFile(t, filepath.Join(store, "installs", "node", "20.1.0", "bin", "node"), 1000)
	writeFile(t, filepath.Join(store, "installs", "node", "22.5.0", "bin", "node"), 1000)
	if err := miseuse.Write(store, miseuse.NewName(), miseuse.Record{
		Workspace: "/Users/u/code/a", Recorded: now.Add(-time.Hour), Installs: []string{"node/22.5.0"},
	}); err != nil {
		t.Fatal(err)
	}
	since := now.Add(-miseuse.Window - 24*time.Hour).UTC().Format(time.RFC3339)
	if err := os.WriteFile(filepath.Join(store, miseuse.DirName, miseuse.SinceName), []byte(since), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, s := range Inventory(o).Stores {
		if s.Key == "mise_store.run-as-you" {
			t.Fatal("a row appeared with no run-as-you store selected")
		}
	}

	o.RunAsYouMiseStore = func() string { return store }
	row := storeByKey(t, Inventory(o), "mise_store.run-as-you")
	if row.Reclaimer.Func != "PruneUnusedMiseVersions" || row.Verdict != VerdictYolo {
		t.Fatalf("run-as-you mise row has reclaimer %q / verdict %q", row.Reclaimer.Func, row.Verdict)
	}
	if row.Reclaimer.Trigger != "yolo prune --apply" || strings.Contains(row.Note, "a launch offers") {
		t.Errorf("the row promises a sweep that never reaches this store: %q / %q", row.Reclaimer.Trigger, row.Note)
	}
	if !strings.Contains(row.Note, "1000 B is in 1 tool version(s) no jail has used for 30 days") {
		t.Errorf("the row does not inventory the unused version: %q", row.Note)
	}
	if _, err := os.Stat(filepath.Join(store, "installs", "node", "20.1.0")); err != nil {
		t.Fatal("yolo stores removed a version")
	}
}
