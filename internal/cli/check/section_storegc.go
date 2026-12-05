package check

import (
	"fmt"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/storegc"
)

// sectionStoreMaintenance reports automatic store maintenance: the scheduler's registration or
// degraded mode, protected overage, and persistent recovery failures. It is READ-ONLY: it
// measures through the CaptureSnapshot seam and reads the persisted health record, takes no
// lock and writes nothing. Every problem line carries the next step, from storegc.Conditions.
//
// An unmeasurable store is a WARN, never a pass: unknown is not healthy. A section with no
// snapshot seam is skipped silently, as the other seam-gated sections are.
func (o *Options) sectionStoreMaintenance(r *reporter) {
	if o.CaptureSnapshot == nil {
		return
	}
	now := time.Now()
	if o.Now != nil {
		now = o.Now()
	}
	path := o.StoreHealthPath
	if path == "" {
		path = paths.StoreMaintenanceHealthFile()
	}
	h, herr := storegc.HealthStore{Path: path}.Load()
	var view *storegc.View
	snap, merr := o.CaptureSnapshot()
	if merr == nil {
		v := storegc.BuildView(snap, storegc.DefaultPolicy(), now)
		view = &v
	}
	in := storegc.Inspect(h, herr, view, merr, now)

	r.sectionHeader("Store maintenance (automatic cleanup)")
	if herr != nil {
		r.warn("the store-maintenance health record is unreadable ("+in.HealthError+")",
			"Delete "+path+"; the next maintenance pass writes a fresh one.\n"+recheckLine)
	}
	if merr != nil {
		r.warn("the capture store could not be measured ("+in.MeasureError+"), so its health is unknown",
			"Check that "+paths.CapturesDir()+" is readable, then run `yolo stores` for what it holds.\n"+recheckLine)
	}
	for _, c := range storegc.Conditions(h, view) {
		if c.Severity == storegc.SeverityProblem {
			r.warn(c.Message, c.NextStep+"\n"+recheckLine)
		} else {
			r.dim(c.Message + " — " + c.NextStep)
		}
	}
	if herr == nil && merr == nil && !hasProblem(h, view) {
		msg := "store maintenance is healthy: scheduler " + string(in.Scheduler.Mode)
		if view != nil {
			msg += fmt.Sprintf(", %s protected, %s reclaimable", humanBytes(view.ProtectedBytes), humanBytes(view.CandidateBytes+view.DeferredBytes))
		}
		r.ok(msg)
		if in.Scheduler.Mode == storegc.SchedulerOptedOut || in.Scheduler.Mode == storegc.SchedulerUnknown {
			r.dim(in.SchedulerNote)
		}
	}
	r.blank()
}

func hasProblem(h storegc.Health, v *storegc.View) bool {
	for _, c := range storegc.Conditions(h, v) {
		if c.Severity == storegc.SeverityProblem {
			return true
		}
	}
	return false
}
