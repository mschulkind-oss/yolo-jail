package stores

import (
	"fmt"
	"sort"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/storegc"
)

// HeadroomTopN is how many stores a low-headroom warning names per filesystem (SB-D8).
const HeadroomTopN = 5

// Notes a low-headroom warning carries beside its stores. They are the words the warning prints, so
// the planner owns them and every renderer shows the same sentence.
const (
	NoteNoSizes      = "no store sizes available — run yolo stores to identify the largest stores"
	NotePartialProbe = "partial probe — run yolo stores for a complete inventory"
	// NoteUnattributed discloses the stores the planner could not place on a filesystem: a store
	// with device 0 (container images, Nix outputs) is never guessed onto one.
	NoteUnattributed = "excluding container images and Nix outputs (no per-filesystem device); run yolo stores to inspect all stores"
)

// HeadroomWarningPlan is what the housekeeping slot records and the next launch shows (SB-D8). It
// is pure data: PlanHeadroomWarning builds it from observations and snapshot entries, and nothing
// in it names a command the warning does not show.
type HeadroomWarningPlan struct {
	// Active is true when at least one filesystem is under its floor. An inactive plan is the
	// signal to remove a stale warning file.
	Active      bool                 `json:"active"`
	MeasuredAt  time.Time            `json:"measured_at"`
	Filesystems []HeadroomFilesystem `json:"filesystems,omitempty"`
	// ExcludedUnattributed is true when a store with a known size was left out because it has no
	// device to attribute it to. Disclosure carries the sentence a renderer prints in that case.
	ExcludedUnattributed bool   `json:"excluded_unattributed,omitempty"`
	Disclosure           string `json:"disclosure,omitempty"`
}

// HeadroomFilesystem is one low-headroom filesystem with its largest stores.
type HeadroomFilesystem struct {
	Path           string          `json:"path"`
	DeviceID       uint64          `json:"device_id"`
	AvailableBytes int64           `json:"available_bytes"`
	CapacityBytes  int64           `json:"capacity_bytes"`
	FloorBytes     int64           `json:"floor_bytes"`
	Notes          []string        `json:"notes,omitempty"`
	Stores         []HeadroomStore `json:"stores,omitempty"`
}

// HeadroomStore is one store named by a warning. Sizing is the honest label: "measured", "partial",
// or "cached <YYYY-MM-DD>" for a fresh-snapshot size.
type HeadroomStore struct {
	Key            string       `json:"key"`
	Name           string       `json:"name"`
	Bytes          int64        `json:"bytes"`
	Sizing         string       `json:"sizing"`
	Owner          string       `json:"owner"`
	ReclaimCommand string       `json:"reclaim_command,omitempty"`
	Budget         *StoreBudget `json:"budget,omitempty"`
}

// PlanHeadroomWarning decides which filesystems are under their floor and names each one's largest
// stores. It is pure: every reading comes in as an argument.
//
// The floor is floorOverride when the user set [stores].headroom_floor, else
// storegc.DefaultPolicy().FreeThreshold(capacity). An aggregate row, an unknown or absent size, and
// a store with no device never rank: the first would count its own leaves twice, the second is no
// number, and the third has no filesystem to be on.
func PlanHeadroomWarning(fsObs []FSObservation, entries []SnapshotEntry, budgets map[string]int64, floorOverride *int64, now time.Time) HeadroomWarningPlan {
	plan := HeadroomWarningPlan{MeasuredAt: now}
	for _, fs := range fsObs {
		if !fs.Known {
			continue // unknown headroom is never low headroom
		}
		floor := storegc.DefaultPolicy().FreeThreshold(fs.Capacity)
		if floorOverride != nil {
			floor = *floorOverride
		}
		if fs.Available >= floor {
			continue
		}
		hf := HeadroomFilesystem{Path: fs.Path, DeviceID: fs.DeviceID, AvailableBytes: fs.Available,
			CapacityBytes: fs.Capacity, FloorBytes: floor}

		var on []SnapshotEntry
		unattributed := false
		for _, e := range entries {
			if e.Aggregate || e.Sizing == SizingUnknown || e.Sizing == SizingAbsent {
				continue
			}
			if e.DeviceID == 0 {
				if e.Bytes > 0 {
					unattributed = true
				}
				continue
			}
			if e.DeviceID == fs.DeviceID {
				on = append(on, e)
			}
		}
		if unattributed {
			plan.ExcludedUnattributed = true
			plan.Disclosure = NoteUnattributed
		}
		sort.SliceStable(on, func(i, j int) bool {
			if on[i].Bytes != on[j].Bytes {
				return on[i].Bytes > on[j].Bytes
			}
			return on[i].Key < on[j].Key
		})
		if len(on) > HeadroomTopN {
			on = on[:HeadroomTopN]
		}
		if len(on) == 0 {
			hf.Notes = append(hf.Notes, NoteNoSizes)
		}
		partial := false
		for _, e := range on {
			if e.Sizing == SizingPartial {
				partial = true
			}
			hf.Stores = append(hf.Stores, headroomStore(e, budgets))
		}
		if partial {
			hf.Notes = append(hf.Notes, NotePartialProbe)
		}
		plan.Filesystems = append(plan.Filesystems, hf)
	}
	plan.Active = len(plan.Filesystems) > 0
	return plan
}

// headroomStore is one ranked entry as a warning shows it, with the budget status when one matches.
func headroomStore(e SnapshotEntry, budgets map[string]int64) HeadroomStore {
	hs := HeadroomStore{Key: e.Key, Name: e.Name, Bytes: e.Bytes, Sizing: string(e.Sizing),
		Owner: e.Owner, ReclaimCommand: e.ReclaimCommand}
	if e.Sizing == SizingCached {
		hs.Sizing = fmt.Sprintf("cached %s", e.MeasuredAt.UTC().Format("2006-01-02"))
	}
	if limit, ok := budgetFor(Store{Key: e.Key, Name: e.Name}, budgets); ok {
		b := EvaluateBudget(e.Sizing, e.Bytes, limit)
		hs.Budget = &b
	}
	return hs
}

// MeasureBounded sizes one store for the housekeeping slot's on-trigger probe: the same bounded,
// lstat-based walk `yolo stores` uses, with no age accounting. budget is the most time it may take;
// a walk that runs out reports Partial, a lower bound. An absent store returns os.ErrNotExist.
func MeasureBounded(root string, budget time.Duration, now func() time.Time) (WalkResult, error) {
	return walkTree(root, time.Time{}, budget, now)
}
