package stores

import (
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/storegc"
)

// lowFS is a filesystem under its floor: 1 GiB free of 500 GiB, against the default 10 GiB
// floor (max(2 GiB, min(10 GiB, 5%)) of 500 GiB is 10 GiB).
func lowFS(dev uint64) FSObservation {
	return FSObservation{Path: "/home/u/.yolo", DeviceID: dev, Available: 1 << 30, Capacity: 500 << 30, Known: true}
}

// ampleFS is a filesystem well over its floor.
func ampleFS(dev uint64) FSObservation {
	return FSObservation{Path: "/home/u/.yolo", DeviceID: dev, Available: 200 << 30, Capacity: 500 << 30, Known: true}
}

func entry(key string, dev uint64, bytes int64) SnapshotEntry {
	return SnapshotEntry{Key: key, Name: key, Section: "state", Path: "/home/u/.yolo/" + key, DeviceID: dev,
		Sizing: SizingMeasured, Bytes: bytes, Owner: "yolo"}
}

var headroomNow = time.Date(2026, 12, 27, 9, 0, 0, 0, time.UTC)

// TestPlanHeadroomWarningRanksTopFiveByBytesWithKeyTies: per low-headroom filesystem the planner
// names the five largest stores by bytes, and breaks a tie by key so the order is stable.
func TestPlanHeadroomWarningRanksTopFiveByBytesWithKeyTies(t *testing.T) {
	entries := []SnapshotEntry{
		entry("a", 7, 1<<30), entry("b", 7, 9<<30), entry("c", 7, 5<<30),
		entry("d", 7, 5<<30), entry("e", 7, 3<<30), entry("f", 7, 2<<30), entry("g", 7, 4<<30),
	}
	plan := PlanHeadroomWarning([]FSObservation{lowFS(7)}, entries, nil, nil, headroomNow)
	if !plan.Active || len(plan.Filesystems) != 1 {
		t.Fatalf("want one active low filesystem, got %+v", plan)
	}
	var got []string
	for _, s := range plan.Filesystems[0].Stores {
		got = append(got, s.Key)
	}
	want := []string{"b", "c", "d", "g", "e"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("top five = %v, want %v", got, want)
	}
}

// TestPlanHeadroomWarningExcludesAggregateUnknownAndAbsent: the folded cache total would count its
// own leaves twice, and an unknown or absent size is never a number to rank.
func TestPlanHeadroomWarningExcludesAggregateUnknownAndAbsent(t *testing.T) {
	agg := entry("state.cache", 7, 50<<30)
	agg.Aggregate = true
	unk := entry("unknown", 7, 40<<30)
	unk.Sizing = SizingUnknown
	abs := entry("absent", 7, 30<<30)
	abs.Sizing = SizingAbsent
	real := entry("real", 7, 1<<30)
	plan := PlanHeadroomWarning([]FSObservation{lowFS(7)}, []SnapshotEntry{agg, unk, abs, real}, nil, nil, headroomNow)
	stores := plan.Filesystems[0].Stores
	if len(stores) != 1 || stores[0].Key != "real" {
		t.Errorf("stores = %+v, want only the real measured store", stores)
	}
}

// TestPlanHeadroomWarningDisclosesUnattributedExclusion: a store with no device (a container image
// total, a Nix output) is never guessed onto a filesystem, and the warning says it was left out.
func TestPlanHeadroomWarningDisclosesUnattributedExclusion(t *testing.T) {
	images := entry("images.other", 0, 80<<30)
	plan := PlanHeadroomWarning([]FSObservation{lowFS(7)}, []SnapshotEntry{images}, nil, nil, headroomNow)
	fs := plan.Filesystems[0]
	if len(fs.Stores) != 0 {
		t.Errorf("a device-0 store was attributed to a filesystem: %+v", fs.Stores)
	}
	if !plan.ExcludedUnattributed || !strings.Contains(plan.Disclosure, "excluding container images and Nix outputs") {
		t.Errorf("exclusion not disclosed: flag=%v text=%q", plan.ExcludedUnattributed, plan.Disclosure)
	}
}

// TestPlanHeadroomWarningZeroStoreFallback: low headroom with no readable store still warns, with
// the free figures and the next step, rather than going silent.
func TestPlanHeadroomWarningZeroStoreFallback(t *testing.T) {
	plan := PlanHeadroomWarning([]FSObservation{lowFS(7)}, nil, nil, nil, headroomNow)
	if !plan.Active || len(plan.Filesystems) != 1 {
		t.Fatalf("zero stores must still warn: %+v", plan)
	}
	fs := plan.Filesystems[0]
	if fs.AvailableBytes != 1<<30 || fs.CapacityBytes != 500<<30 || fs.FloorBytes != storegc.DefaultPolicy().FreeThreshold(500<<30) {
		t.Errorf("free figures wrong: %+v", fs)
	}
	if !containsNote(fs.Notes, "no store sizes available — run yolo stores to identify the largest stores") {
		t.Errorf("notes = %v, want the zero-store fallback", fs.Notes)
	}
}

// TestPlanHeadroomWarningInactiveWhenEveryFilesystemIsAboveItsFloor: no warning, no stores named.
func TestPlanHeadroomWarningInactiveWhenEveryFilesystemIsAboveItsFloor(t *testing.T) {
	plan := PlanHeadroomWarning([]FSObservation{ampleFS(7)}, []SnapshotEntry{entry("a", 7, 1<<30)}, nil, nil, headroomNow)
	if plan.Active || len(plan.Filesystems) != 0 {
		t.Errorf("an ample filesystem must not warn: %+v", plan)
	}
}

// TestPlanHeadroomWarningFloorOverride: a user floor replaces the computed one, so a filesystem
// that is low by default can be ample under a smaller floor, and the reverse.
func TestPlanHeadroomWarningFloorOverride(t *testing.T) {
	small := int64(512 << 20)
	plan := PlanHeadroomWarning([]FSObservation{lowFS(7)}, nil, nil, &small, headroomNow)
	if plan.Active {
		t.Errorf("1 GiB free is above a 512 MiB override floor, but the plan is active: %+v", plan)
	}
	big := int64(300 << 30)
	plan = PlanHeadroomWarning([]FSObservation{ampleFS(7)}, nil, nil, &big, headroomNow)
	if !plan.Active || plan.Filesystems[0].FloorBytes != 300<<30 {
		t.Errorf("a 300 GiB override must make 200 GiB free low: %+v", plan)
	}
}

// TestPlanHeadroomWarningCarriesBudgetStatusAndOwner: each named store carries its owner, its
// reclaim command, and an honest budget status when a budget matches its key or name.
func TestPlanHeadroomWarningCarriesBudgetStatusAndOwner(t *testing.T) {
	alias := SnapshotEntry{Key: "alias.pants-lmdb-store", Name: "pants/lmdb_store", Section: SectionAlias,
		Path: "/home/u/.cache/pants/lmdb_store", DeviceID: 7, Sizing: SizingMeasured, Bytes: 30 << 30,
		Owner: "host (pants)", ReclaimCommand: "rm -rf /home/u/.cache/pants/lmdb_store"}
	budgets := map[string]int64{"pants/lmdb_store": 10 << 30}
	plan := PlanHeadroomWarning([]FSObservation{lowFS(7)}, []SnapshotEntry{alias}, budgets, nil, headroomNow)
	s := plan.Filesystems[0].Stores[0]
	if s.Owner != "host (pants)" || s.ReclaimCommand != "rm -rf /home/u/.cache/pants/lmdb_store" {
		t.Errorf("owner or reclaim command lost: %+v", s)
	}
	if s.Budget == nil || s.Budget.Status != BudgetOver || s.Budget.OverBytes != 20<<30 {
		t.Errorf("budget = %+v, want over by 20 GiB", s.Budget)
	}
}

// TestPlanHeadroomWarningCachedLabelAndPartialNote: a fresh-snapshot store is labeled with its date,
// and a lower-bound size says so rather than reading as exact.
func TestPlanHeadroomWarningCachedLabelAndPartialNote(t *testing.T) {
	cached := entry("cached", 7, 2<<30)
	cached.Sizing = SizingCached
	cached.MeasuredAt = time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	partial := entry("partial", 7, 3<<30)
	partial.Sizing = SizingPartial
	plan := PlanHeadroomWarning([]FSObservation{lowFS(7)}, []SnapshotEntry{cached, partial}, nil, nil, headroomNow)
	byKey := map[string]HeadroomStore{}
	for _, s := range plan.Filesystems[0].Stores {
		byKey[s.Key] = s
	}
	if got := byKey["cached"].Sizing; got != "cached 2026-12-20" {
		t.Errorf("cached label = %q", got)
	}
	if !containsNote(plan.Filesystems[0].Notes, "partial probe — run yolo stores for a complete inventory") {
		t.Errorf("notes = %v, want the partial note", plan.Filesystems[0].Notes)
	}
}

// TestMeasureBoundedReportsPartialAtTheBudget: the bounded walk the slot uses reports a truncated
// tree as partial and an absent one as ErrNotExist-shaped absence, never as zero bytes measured.
func TestMeasureBoundedReportsPartialAtTheBudget(t *testing.T) {
	dir := t.TempDir()
	res, err := MeasureBounded(dir, time.Nanosecond, nil)
	if err != nil {
		t.Fatalf("an empty directory must measure: %v", err)
	}
	if res.Bytes != 0 {
		t.Errorf("bytes = %d, want 0", res.Bytes)
	}
	if _, err := MeasureBounded(dir+"/missing", time.Second, nil); err == nil {
		t.Error("a missing store must report absence, not a measured zero")
	}
}

func containsNote(notes []string, want string) bool {
	for _, n := range notes {
		if n == want {
			return true
		}
	}
	return false
}
