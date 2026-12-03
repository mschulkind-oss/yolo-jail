package entrypoint

// hostlistprune_test.go pins PruneHostListEntries (PK-D2): what it withdraws, what it leaves,
// and its postures. The home is a t.TempDir(); the insert record is constructed directly, as
// hostoverlayprune_test.go constructs its provenance record.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

func listPruneHome(t *testing.T, settings, listRecord, provenance string) string {
	t.Helper()
	home := t.TempDir()
	writeHostFile(t, filepath.Join(home, ".acme", "settings.json"), settings)
	dir := filepath.Join(home, ".local", "share", "yolo-jail", "host-provenance")
	writeHostFile(t, filepath.Join(dir, "acme-settings.list-record.json"), listRecord)
	if provenance != "" {
		writeHostFile(t, filepath.Join(dir, "acme-settings.provenance"), provenance)
	}
	return home
}

const listPruneRecord = `{"/packages":{"inserted":["npm:dropped"],"declined":[]}}`

func readListPruneRecord(t *testing.T, home string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(home, ".local", "share", "yolo-jail",
		"host-provenance", "acme-settings.list-record.json"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestPruneHostListEntriesRefusesNilActiveSet(t *testing.T) {
	home := listPruneHome(t, `{"packages":["npm:dropped"]}`, listPruneRecord, "")
	out, err := PruneHostListEntries([]*packload.Pack{overlayPrunePack(t)}, nil, home, false)
	if err == nil || len(out) != 0 {
		t.Fatalf("want a refusal, got out=%+v err=%v", out, err)
	}
	if !strings.Contains(settingsBytes(t, home), "npm:dropped") {
		t.Errorf("a refused prune wrote the file:\n%s", settingsBytes(t, home))
	}
}

func TestPruneHostListEntriesWithdrawsOnlyInsertedEntries(t *testing.T) {
	home := listPruneHome(t, "{\n  \"packages\": [\"npm:mine\", \"npm:dropped\"],\n  \"keep\": 1\n}\n",
		listPruneRecord, "")
	out, err := PruneHostListEntries([]*packload.Pack{overlayPrunePack(t)},
		map[string]bool{}, home, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 1 || out[0].Surface != "acme/settings" || out[0].Pointer != "/packages" ||
		out[0].Entry != `"npm:dropped"` || out[0].Pack != "acme" || out[0].Action != "removed" {
		t.Fatalf("report = %+v", out)
	}
	got := settingsBytes(t, home)
	if strings.Contains(got, "npm:dropped") || !strings.Contains(got, "npm:mine") ||
		!strings.Contains(got, `"keep"`) {
		t.Errorf("want only the inserted entry withdrawn:\n%s", got)
	}
	// Second run: nothing left, because the record was cleared.
	if strings.Contains(readListPruneRecord(t, home), "npm:dropped") {
		t.Errorf("the insert record still names the withdrawn entry:\n%s", readListPruneRecord(t, home))
	}
	again, err := PruneHostListEntries([]*packload.Pack{overlayPrunePack(t)},
		map[string]bool{}, home, false)
	if err != nil || len(again) != 0 {
		t.Errorf("second run: out=%+v err=%v, want nothing", again, err)
	}
}

func TestPruneHostListEntriesSkipsAnActiveOwner(t *testing.T) {
	home := listPruneHome(t, `{"packages":["npm:dropped"]}`, listPruneRecord, "")
	out, err := PruneHostListEntries([]*packload.Pack{overlayPrunePack(t)},
		map[string]bool{"acme": true}, home, false)
	if err != nil || len(out) != 0 {
		t.Fatalf("out=%+v err=%v, want nothing for a live owner", out, err)
	}
	if !strings.Contains(settingsBytes(t, home), "npm:dropped") {
		t.Errorf("a live owner's entry was removed:\n%s", settingsBytes(t, home))
	}
}

func TestPruneHostListEntriesObserveWritesNothing(t *testing.T) {
	home := listPruneHome(t, `{"packages":["npm:dropped"]}`, listPruneRecord, "")
	out, err := PruneHostListEntries([]*packload.Pack{overlayPrunePack(t)},
		map[string]bool{}, home, true)
	if err != nil || len(out) != 1 || out[0].Action != "would remove" {
		t.Fatalf("out=%+v err=%v", out, err)
	}
	if !strings.Contains(settingsBytes(t, home), "npm:dropped") ||
		readListPruneRecord(t, home) != listPruneRecord {
		t.Errorf("observe wrote something:\n%s\n%s", settingsBytes(t, home), readListPruneRecord(t, home))
	}
}

// A key only the list step created goes once emptied, and leaves the provenance record.
func TestPruneHostListEntriesDeletesAnEmptiedConfigListKey(t *testing.T) {
	home := listPruneHome(t, `{"packages":["npm:dropped"],"keep":1}`, listPruneRecord,
		"packages\tconfig-list\nkeep\thost\n")
	if _, err := PruneHostListEntries([]*packload.Pack{overlayPrunePack(t)},
		map[string]bool{}, home, false); err != nil {
		t.Fatal(err)
	}
	if got := settingsBytes(t, home); strings.Contains(got, "packages") || !strings.Contains(got, "keep") {
		t.Errorf("want the emptied config-list key deleted and the rest kept:\n%s", got)
	}
	prov, err := os.ReadFile(filepath.Join(home, ".local", "share", "yolo-jail",
		"host-provenance", "acme-settings.provenance"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(prov), "packages") || !strings.Contains(string(prov), "keep") {
		t.Errorf("provenance = %q", prov)
	}
}
