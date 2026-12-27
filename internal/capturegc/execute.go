package capturegc

import (
	"context"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/capture"
	"github.com/mschulkind-oss/yolo-jail/internal/storegc"
)

// Report says what one GC-D3 retention pass retired.
type Report struct {
	Plan storegc.Plan
	// Retired lists the keys whose retirement was authorized and begun or finished.
	Retired []string
	// Bytes is the known logical bytes of the retired keys.
	Bytes int64
	// Skipped counts planned keys the guarded protocol declined (protected, pinned or busy).
	Skipped int
}

// Plan is the read-only half of Execute: the GC-D3 plan plus the keys it would skip because
// they are protected. Nothing is removed.
func Plan(store *capture.Store, pol storegc.Policy, now time.Time, protected func() (map[string]bool, error)) (Report, error) {
	return PlanWithFree(store, pol, now, protected, ObservedFreeSpace)
}

// PlanWithFree is Plan with the free-space observation injected (see ExecuteWithFree).
func PlanWithFree(store *capture.Store, pol storegc.Policy, now time.Time, protected func() (map[string]bool, error), free func(string) storegc.FreeSpace) (Report, error) {
	if free == nil {
		free = ObservedFreeSpace
	}
	rep, _, err := plan(store, pol, now, protected, free)
	return rep, err
}

func retirable(a storegc.Action) bool {
	return a.Kind == storegc.ActionRetire && a.Key != "" && a.Reason != storegc.ReasonDeadStaging
}

func plan(store *capture.Store, pol storegc.Policy, now time.Time, protected func() (map[string]bool, error), free func(string) storegc.FreeSpace) (Report, map[string]bool, error) {
	var rep Report
	snap, err := MeasureWithFree(store, free)
	if err != nil {
		return rep, nil, err
	}
	prot := map[string]bool{}
	if protected != nil {
		if prot, err = protected(); err != nil {
			return rep, nil, err
		}
	}
	// Protection is marked before PlanPass: its retirement-start budget caps the plan, so a
	// protected key left in the plan would use a start that an unprotected candidate needs.
	rep.Plan = storegc.PlanPass(withProtection(snap, prot), pol, now)
	// Skipped counts the candidates protection removed: the unprotected plan's retirable keys
	// that are protected.
	for _, a := range storegc.PlanPass(snap, pol, now).Actions {
		if retirable(a) && prot[a.Key] {
			rep.Skipped++
		}
	}
	return rep, prot, nil
}

// withProtection returns snap with every entry whose key is in prot marked Protected.
func withProtection(snap storegc.Snapshot, prot map[string]bool) storegc.Snapshot {
	entries := make([]storegc.Entry, len(snap.Entries))
	for i, e := range snap.Entries {
		e.Protected = e.Protected || prot[e.Key]
		entries[i] = e
	}
	snap.Entries = entries
	return snap
}

// Execute plans one bounded GC-D3 pass over store with pol at now (storegc.PlanPass, pure)
// and retires each planned capture key through the guarded retirement protocol
// (automatic-store-gc.md P3/P5): the family authority, not the plan, decides. protected
// supplies handed, lazy and good-build keys the plan cannot see (nil means none); an error
// from it retains every entry (P1). Staging is measured but never planned for retirement
// here, because nothing proves it dead.
func Execute(store *capture.Store, pol storegc.Policy, now time.Time, protected func() (map[string]bool, error)) (Report, error) {
	return ExecuteWithFree(store, pol, now, protected, ObservedFreeSpace)
}

// ExecuteWithFree is Execute with the free-space observation injected (see MeasureWithFree);
// a nil free means ObservedFreeSpace. A test passes a fixed reading so the retention outcome
// does not depend on the host's live headroom.
func ExecuteWithFree(store *capture.Store, pol storegc.Policy, now time.Time, protected func() (map[string]bool, error), free func(string) storegc.FreeSpace) (Report, error) {
	if free == nil {
		free = ObservedFreeSpace
	}
	rep, prot, err := plan(store, pol, now, protected, free)
	if err != nil {
		return rep, err
	}
	starts := 0
	for _, a := range rep.Plan.Actions {
		if !retirable(a) {
			continue
		}
		if prot[a.Key] { // unreachable after withProtection; kept as the guard before a retirement
			continue
		}
		if starts >= pol.Budget.RetirementStarts {
			break
		}
		starts++
		res, err := store.RetireEntryBudgeted(context.Background(), a.Key, capture.RetireOptions{
			Budget: pol.Budget.FSOps, ProtectedKeys: protected,
		})
		if err != nil {
			return rep, err
		}
		if !res.Authorized {
			rep.Skipped++
			continue
		}
		rep.Retired = append(rep.Retired, a.Key)
		rep.Bytes += a.Bytes
	}
	return rep, nil
}
