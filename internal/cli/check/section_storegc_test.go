package check

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/storegc"
)

func storeGCOptions(t *testing.T, h *storegc.Health, snap storegc.Snapshot, snapErr error) *Options {
	t.Helper()
	path := filepath.Join(t.TempDir(), "health.json")
	if h != nil {
		if err := (storegc.HealthStore{Path: path}).Save(*h); err != nil {
			t.Fatal(err)
		}
	}
	return &Options{
		Now:             func() time.Time { return updatesNow },
		StoreHealthPath: path,
		CaptureSnapshot: func() (storegc.Snapshot, error) { return snap, snapErr },
	}
}

func runStoreGCSection(o *Options) string {
	var buf bytes.Buffer
	o.sectionStoreMaintenance(newReporter(&buf, false))
	return buf.String()
}

func gcEntry(key string, n int64, pinned bool) storegc.Entry {
	return storegc.Entry{Key: key, Kind: storegc.KindComplete, Size: storegc.KnownSize(n), Reconstructible: true,
		Pinned: pinned, LastUse: updatesNow, LastUseKnown: true}
}

func TestSectionStoreMaintenance(t *testing.T) {
	healthy := storegc.Health{Scheduler: storegc.SchedulerState{Mode: storegc.SchedulerActive}}
	over := storegc.Snapshot{Entries: []storegc.Entry{gcEntry("big", 25*storegc.GiB, true)}}
	cases := []struct {
		name string
		opts *Options
		want []string
	}{
		{"healthy", storeGCOptions(t, &healthy, storegc.Snapshot{}, nil),
			[]string{"[PASS] store maintenance is healthy: scheduler active"}},
		{"degraded scheduler", storeGCOptions(t, &storegc.Health{Scheduler: storegc.SchedulerState{Mode: storegc.SchedulerDegraded, Detail: "no systemd --user"}}, storegc.Snapshot{}, nil),
			[]string{"[WARN] the user-level maintenance scheduler is unavailable", "no systemd --user", "yolo update", "yolo check` again"}},
		{"protected overage", storeGCOptions(t, &healthy, over, nil),
			[]string{"[WARN] the capture store is over its limit with 25.0 GiB protected", "yolo capture unpin <key>", "yolo stores"}},
		{"persistent failure", storeGCOptions(t, &storegc.Health{Scheduler: healthy.Scheduler,
			Families: map[storegc.Family]storegc.FamilyHealth{storegc.FamilyImages: {Verdict: "unknown", Reason: "no runtime", Failures: 4}}}, storegc.Snapshot{}, nil),
			[]string{"[WARN] runtime-images cleanup has failed 4 passes in a row", "no runtime", "yolo prune"}},
		{"unmeasurable", storeGCOptions(t, &healthy, storegc.Snapshot{}, errors.New("permission denied")),
			[]string{"[WARN] the capture store could not be measured (permission denied)", "yolo stores"}},
		{"opted out is not a problem", storeGCOptions(t, &storegc.Health{Scheduler: storegc.SchedulerState{Mode: storegc.SchedulerOptedOut}}, storegc.Snapshot{}, nil),
			[]string{"[PASS] store maintenance is healthy: scheduler opted-out", "scheduling is off by your choice"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := runStoreGCSection(tc.opts)
			for _, w := range tc.want {
				if !strings.Contains(got, w) {
					t.Errorf("output lacks %q:\n%s", w, got)
				}
			}
		})
	}
}

func TestSectionStoreMaintenanceReportsAnUnreadableRecordAndNeverWrites(t *testing.T) {
	o := storeGCOptions(t, nil, storegc.Snapshot{}, nil)
	if err := os.WriteFile(o.StoreHealthPath, []byte("{bad"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := runStoreGCSection(o)
	if !strings.Contains(got, "[WARN] the store-maintenance health record is unreadable") || !strings.Contains(got, "Delete "+o.StoreHealthPath) {
		t.Fatalf("output:\n%s", got)
	}
	if data, _ := os.ReadFile(o.StoreHealthPath); string(data) != "{bad" {
		t.Fatalf("the section rewrote the record: %q", data)
	}
}

func TestSectionStoreMaintenanceIsSkippedWithoutASeam(t *testing.T) {
	if got := runStoreGCSection(&Options{}); got != "" {
		t.Fatalf("no seam must print nothing, got %q", got)
	}
}
