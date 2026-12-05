package stores

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/storegc"
)

func gcSnapshot(now time.Time) storegc.Snapshot {
	old := now.Add(-90 * 24 * time.Hour)
	e := func(k string, n int64, f func(*storegc.Entry)) storegc.Entry {
		x := storegc.Entry{Key: k, Kind: storegc.KindComplete, Size: storegc.KnownSize(n), Reconstructible: true, LastUse: old, LastUseKnown: true}
		if f != nil {
			f(&x)
		}
		return x
	}
	return storegc.Snapshot{
		Entries: []storegc.Entry{
			e("stale", 300, nil),
			e("pinned", 500, func(x *storegc.Entry) { x.Pinned = true }),
			{Key: "mystery", Kind: storegc.KindComplete, Size: storegc.UnknownSize()},
		},
		Free: storegc.FreeSpace{Known: true, Available: 40 * storegc.GiB, Capacity: 100 * storegc.GiB},
	}
}

func maintenanceOptions(t *testing.T, h *storegc.Health, snapErr error) (Options, *bytes.Buffer) {
	t.Helper()
	o, _ := testOptions(t)
	var out bytes.Buffer
	o.Out = &out
	o.NoRecord = true
	health := filepath.Join(t.TempDir(), "health.json")
	if h != nil {
		if err := (storegc.HealthStore{Path: health}).Save(*h); err != nil {
			t.Fatal(err)
		}
	}
	o.HealthPath = func() string { return health }
	o.CaptureSnapshot = func() (storegc.Snapshot, error) {
		if snapErr != nil {
			return storegc.Snapshot{}, snapErr
		}
		return gcSnapshot(o.Now()), nil
	}
	return o, &out
}

func TestStoresJSONReportsMaintenanceFields(t *testing.T) {
	probe, _ := testOptions(t)
	now := probe.Now()
	h := storegc.Health{
		Scheduler:    storegc.SchedulerState{Mode: storegc.SchedulerDegraded, Detail: "no systemd --user"},
		LastAttempt:  now.Add(-2 * time.Hour),
		NextAttempt:  now.Add(time.Hour),
		BacklogSince: now.Add(-5 * time.Hour),
		RootReleases: 4, LastRootRelease: now.Add(-time.Hour),
		FreeHistory: []storegc.FreeObservation{{At: now.Add(-3 * time.Hour), Available: 10}, {At: now.Add(-time.Hour), Available: 25}},
	}
	o, out := maintenanceOptions(t, &h, nil)
	o.JSON = true
	if rc := Run(o); rc != 0 {
		t.Fatalf("rc = %d", rc)
	}
	var doc struct {
		Maintenance map[string]any `json:"maintenance"`
	}
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	m := doc.Maintenance
	view := m["view"].(map[string]any)
	if view["candidate_bytes"].(float64) != 300 || view["protected_bytes"].(float64) != 500 ||
		view["unknown_entries"].(float64) != 1 || view["deferred_bytes"].(float64) != 0 {
		t.Fatalf("view = %v", view)
	}
	if m["scheduler"].(map[string]any)["mode"] != "degraded" {
		t.Fatalf("scheduler = %v", m["scheduler"])
	}
	if m["backlog_age_seconds"].(float64) != 5*3600 || m["root_releases"].(float64) != 4 || m["free_change_bytes"].(float64) != 15 {
		t.Fatalf("maintenance = %v", m)
	}
	for _, k := range []string{"last_attempt", "next_attempt", "last_root_release", "free_history", "conditions"} {
		if m[k] == nil {
			t.Errorf("JSON lacks %s", k)
		}
	}
}

func TestStoresTextReportsMaintenanceSection(t *testing.T) {
	probe, _ := testOptions(t)
	now := probe.Now()
	h := storegc.Health{Scheduler: storegc.SchedulerState{Mode: storegc.SchedulerOptedOut}, LastAttempt: now.Add(-time.Hour)}
	o, out := maintenanceOptions(t, &h, nil)
	Run(o)
	text := out.String()
	for _, want := range []string{"capture store maintenance", "candidate: 300 B", "deferred: 0 B", "protected: 500 B",
		"durable pins: 500 B in 1 keys", "unknown: 1 object", "backlog age: none waiting", "scheduler: opted-out",
		"next attempt: not scheduled", "image-root releases: 0 released"} {
		if !strings.Contains(text, want) {
			t.Errorf("text lacks %q:\n%s", want, text)
		}
	}
}

func TestStoresReportsUnmeasuredStoreAsUnknownAndNeverMutates(t *testing.T) {
	o, out := maintenanceOptions(t, nil, os.ErrPermission)
	healthPath := o.HealthPath()
	Run(o)
	if !strings.Contains(out.String(), "capture store: unknown") {
		t.Fatalf("an unmeasured store must read unknown:\n%s", out.String())
	}
	if _, err := os.Stat(healthPath); !os.IsNotExist(err) {
		t.Fatalf("yolo stores wrote the health record: %v", err)
	}
}

func TestStoresOmitsMaintenanceWithoutASnapshotSeam(t *testing.T) {
	o, _ := testOptions(t)
	var out bytes.Buffer
	o.Out, o.NoRecord = &out, true
	Run(o)
	if strings.Contains(out.String(), "capture store maintenance") {
		t.Fatal("section printed with no seam")
	}
}
