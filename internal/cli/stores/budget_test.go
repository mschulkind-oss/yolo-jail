package stores

import (
	"path/filepath"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/storegc"
)

const gib = int64(1) << 30

// TestEvaluateBudgetCoversEverySizingState pins SB-D3 and SB-D6: a partial walk never reads
// "under", an unknown size is never zero, and an absent store is under any budget.
//
// MUTATION: make SizingPartial fall through to "under" and the partial-below case fails.
func TestEvaluateBudgetCoversEverySizingState(t *testing.T) {
	const limit = 10
	for _, tc := range []struct {
		name   string
		sizing Sizing
		bytes  int64
		want   StoreBudget
	}{
		{"measured under", SizingMeasured, 5, StoreBudget{LimitBytes: limit, Status: "under", OverBytes: 0}},
		{"measured over", SizingMeasured, 15, StoreBudget{LimitBytes: limit, Status: "over", OverBytes: 5}},
		{"partial lower bound over", SizingPartial, 15, StoreBudget{LimitBytes: limit, Status: "over", OverBytes: 5}},
		{"partial below budget is unknown, never under", SizingPartial, 5, StoreBudget{LimitBytes: limit, Status: "unknown", OverBytes: 0}},
		{"unknown is unknown, never zero", SizingUnknown, 0, StoreBudget{LimitBytes: limit, Status: "unknown", OverBytes: 0}},
		{"absent is under", SizingAbsent, 0, StoreBudget{LimitBytes: limit, Status: "under", OverBytes: 0}},
		{"cached over keeps the rule", SizingCached, 15, StoreBudget{LimitBytes: limit, Status: "over", OverBytes: 5}},
		{"cached under keeps the rule", SizingCached, 5, StoreBudget{LimitBytes: limit, Status: "under", OverBytes: 0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := EvaluateBudget(tc.sizing, tc.bytes, limit); got != tc.want {
				t.Errorf("EvaluateBudget(%s, %d, %d) = %+v, want %+v", tc.sizing, tc.bytes, limit, got, tc.want)
			}
		})
	}
}

// TestBudgetKeyBeatsName pins the match order: an exact Store.Key wins, and Store.Name is the
// convenience fallback only when no key matches.
//
// MUTATION: swap the two lookups in budgetFor and the first case fails.
func TestBudgetKeyBeatsName(t *testing.T) {
	s := Store{Key: "alias.pants-lmdb-store", Name: "pants/lmdb_store"}
	for _, tc := range []struct {
		name    string
		budgets map[string]int64
		want    int64
		wantOK  bool
	}{
		{"key beats name", map[string]int64{"alias.pants-lmdb-store": 1, "pants/lmdb_store": 2}, 1, true},
		{"name is the fallback", map[string]int64{"pants/lmdb_store": 2}, 2, true},
		{"no match", map[string]int64{"cache.npm": 3}, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := budgetFor(s, tc.budgets)
			if got != tc.want || ok != tc.wantOK {
				t.Errorf("budgetFor = (%d, %v), want (%d, %v)", got, ok, tc.want, tc.wantOK)
			}
		})
	}
}

// TestAttachBudgetsCountsOnlyOverBudgetStores pins the JSON contract: a budget is attached only
// to a budgeted store, and over_budget_count counts the "over" statuses and nothing else.
func TestAttachBudgetsCountsOnlyOverBudgetStores(t *testing.T) {
	rep := Report{Stores: []Store{
		{Key: "cache.npm", Name: "cache/npm", Sizing: SizingMeasured, Bytes: 20 * gib},
		{Key: "cache.uv", Name: "cache/uv", Sizing: SizingMeasured, Bytes: 1 * gib},
		{Key: "cache.pip", Name: "cache/pip", Sizing: SizingPartial, Bytes: 50 * gib},
	}}
	attachBudgets(&rep, map[string]int64{"cache.npm": 10 * gib, "cache.uv": 5 * gib, "cache.pip": 10 * gib})

	if rep.OverBudgetCount != 2 {
		t.Errorf("OverBudgetCount = %d, want 2 (npm measured over, pip partial over)", rep.OverBudgetCount)
	}
	if b := rep.Stores[1].Budget; b == nil || b.Status != "under" {
		t.Errorf("uv budget = %+v, want under", b)
	}
	if rep.Stores[0].Budget == nil || rep.Stores[0].Budget.OverBytes != 10*gib {
		t.Errorf("npm budget = %+v, want over by 10 GiB", rep.Stores[0].Budget)
	}

	bare := Report{Stores: []Store{{Key: "cache.npm", Sizing: SizingMeasured, Bytes: gib}}}
	attachBudgets(&bare, nil)
	if bare.Stores[0].Budget != nil || bare.OverBudgetCount != 0 {
		t.Errorf("no budgets configured must attach nothing: %+v / %d", bare.Stores[0].Budget, bare.OverBudgetCount)
	}
}

// TestDeviceIDAgreesWithFreeSpaceOnAnAncestor pins the one-filesystem rule: a path that does not
// exist yet is described by its nearest existing ancestor, for both the device and the free space.
func TestDeviceIDAgreesWithFreeSpaceOnAnAncestor(t *testing.T) {
	existing := t.TempDir()
	missing := filepath.Join(existing, "not", "yet", "made")
	if got, want := DeviceIDOf(missing), DeviceIDOf(existing); got != want {
		t.Errorf("DeviceIDOf(missing) = %d, want the ancestor's %d", got, want)
	}
	if DeviceIDOf("") != 0 {
		t.Error("DeviceIDOf(\"\") must be 0, not the working directory's device")
	}
}

// TestStatFilesystemCombinesTheTwoAnswers pins the pure combiner sb4 calls, and that a nil
// FreeSpace seam reads as unknown headroom rather than as zero bytes free.
func TestStatFilesystemCombinesTheTwoAnswers(t *testing.T) {
	obs := StatFilesystem("/x", storegc.FreeSpace{Known: true, Available: 3 * gib, Capacity: 100 * gib}, 42)
	if !obs.Known || obs.Available != 3*gib || obs.Capacity != 100*gib || obs.DeviceID != 42 || obs.Path != "/x" {
		t.Errorf("StatFilesystem = %+v", obs)
	}
	unknown := StatFilesystem("/x", storegc.FreeSpace{}, 42)
	if unknown.Known || unknown.Available != 0 {
		t.Errorf("unknown free space must stay unknown: %+v", unknown)
	}
}

// TestHeadroomFloorDefaultsToThePressureThreshold pins SB-D8's floor: the storegc threshold of
// the filesystem's capacity, unless [stores].headroom_floor overrides it.
func TestHeadroomFloorDefaultsToThePressureThreshold(t *testing.T) {
	state := t.TempDir()
	free := func(dir string) storegc.FreeSpace {
		return storegc.FreeSpace{Known: true, Available: 3 * gib, Capacity: 100 * gib}
	}
	dev := func(string) uint64 { return 7 }

	o, _ := testOptions(t)
	o.GlobalStorage = func() string { return state }
	o.GlobalCache = func() string { return filepath.Join(state, "cache") }
	o.FreeSpace = free
	o.DeviceID = dev

	rep := Inventory(o)
	if !rep.LowHeadroom {
		t.Errorf("3 GiB free of 100 GiB is below the 5 GiB default floor; LowHeadroom = false")
	}
	if len(rep.Headroom) != 1 {
		t.Errorf("two roots on one device must dedupe to one filesystem; got %d entries", len(rep.Headroom))
	} else if rep.Headroom[0].FloorBytes != 5*gib || !rep.Headroom[0].LowHeadroom || rep.Headroom[0].Sizing != "measured" {
		t.Errorf("headroom = %+v, want floor 5 GiB, low, measured", rep.Headroom[0])
	}

	o.StoresConfig.HeadroomFloorSet = true
	o.StoresConfig.HeadroomFloor = 2 * gib
	rep = Inventory(o)
	if rep.LowHeadroom || rep.Headroom[0].FloorBytes != 2*gib {
		t.Errorf("an explicit 2 GiB floor must replace the default: %+v low=%v", rep.Headroom[0], rep.LowHeadroom)
	}

	o.FreeSpace = nil
	rep = Inventory(o)
	if rep.LowHeadroom || len(rep.Headroom) == 0 || rep.Headroom[0].Sizing != "unknown" {
		t.Errorf("a nil FreeSpace seam must read as unknown headroom: %+v", rep.Headroom)
	}
}
