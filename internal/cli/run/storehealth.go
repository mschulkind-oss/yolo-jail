package run

import (
	"github.com/mschulkind-oss/yolo-jail/internal/capture"
	"github.com/mschulkind-oss/yolo-jail/internal/capturegc"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/storegc"
)

// storehealth.go is the run-side half of store-maintenance health: the pass records what it
// found, and a launch announces what is wrong, rate-limited, before the container takes the
// terminal. A pass that went fine records and says nothing: routine success is quiet, and the
// slot itself never writes to a terminal (it runs after the container owns both streams).

// storeHealth is the record's store.
func storeHealth() storegc.HealthStore {
	return storegc.HealthStore{Path: paths.StoreMaintenanceHealthFile()}
}

// recordStoreHealth folds one finished pass into the persisted record. The capture store is
// measured read-only (no lock wait); an unmeasurable store leaves the measured fields alone.
// A failure to write is noted in housekeeping.log, never shown and never fatal. In a jail it
// does nothing: the record describes the host's stores.
func (o *Options) recordStoreHealth(rep storegc.Report) {
	if o.inJail() {
		return
	}
	hs := storeHealth()
	h, err := hs.Load()
	if err != nil {
		o.housekeepingNote("store maintenance: %v; starting a fresh record", err)
		h = storegc.Health{}
	}
	var view *storegc.View
	free := o.FreeSpace
	if free == nil {
		free = capturegc.ObservedFreeSpace
	}
	if snap, merr := capturegc.MeasureWithFree(&capture.Store{Dir: paths.CapturesDir()}, free); merr == nil {
		v := storegc.BuildView(snap, storegc.DefaultPolicy(), o.Now())
		view = &v
	}
	h.Record(rep, view, o.Now())
	if err := hs.Save(h); err != nil {
		o.housekeepingNote("store maintenance: could not record health: %v", err)
	}
}

// noteStoreHealth prints the rate-limited store-maintenance notices to stderr at a launch
// boundary, each with its safe next step. Nothing prints when nothing is wrong, and an
// unchanged condition is not repeated inside storegc.NoticeInterval. It reads the record the
// last pass wrote and never measures the store, so it costs a small file read.
func (o *Options) noteStoreHealth() {
	if o.inJail() {
		return
	}
	hs := storeHealth()
	h, err := hs.Load()
	if err != nil {
		return // the pass reports an unreadable record; a launch never fails on it
	}
	due, changed := storegc.DueNotices(&h, h.PendingConditions(), o.Now())
	if changed {
		if err := hs.Save(h); err != nil {
			o.housekeepingNote("store maintenance: could not record notices: %v", err)
		}
	}
	if len(due) == 0 {
		return
	}
	out := o.pr(o.Stderr)
	for _, n := range due {
		out.print("[yellow]" + n.Text() + "[/yellow]")
	}
}
