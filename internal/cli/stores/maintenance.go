package stores

import (
	"fmt"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/storegc"
)

// maintenanceInspection is the READ-ONLY store-maintenance section: one measurement of the
// capture store through the injected snapshot seam, and the persisted health record. It takes
// no lock and writes nothing; a store that cannot be measured is reported unknown.
func maintenanceInspection(o Options) *storegc.Inspection {
	if o.CaptureSnapshot == nil {
		return nil
	}
	now := o.Now()
	hs := storegc.HealthStore{Path: o.HealthFile()}
	h, herr := hs.Load()
	var view *storegc.View
	snap, err := o.CaptureSnapshot()
	if err == nil {
		v := storegc.BuildView(snap, storegc.DefaultPolicy(), now)
		view = &v
	}
	in := storegc.Inspect(h, herr, view, err, now)
	return &in
}

// HealthFile is the health record this run reads.
func (o Options) HealthFile() string {
	if o.HealthPath != nil {
		return o.HealthPath()
	}
	return paths.StoreMaintenanceHealthFile()
}

func bytesCell(n int64) string {
	switch {
	case n >= storegc.GiB:
		return fmt.Sprintf("%.1f GiB", float64(n)/float64(storegc.GiB))
	case n >= storegc.MiB:
		return fmt.Sprintf("%.1f MiB", float64(n)/float64(storegc.MiB))
	}
	return fmt.Sprintf("%d B", n)
}

func timeCell(t *time.Time, none string) string {
	if t == nil {
		return none
	}
	return t.Format("2006-01-02 15:04:05 MST")
}

// renderMaintenance writes the section's lines.
func renderMaintenance(p printer, in *storegc.Inspection) {
	p.line("")
	p.line("[bold]capture store maintenance[/bold]  [dim](logical bytes; free space is observed separately)[/dim]")
	if in.HealthError != "" {
		p.line("  [yellow]health record unreadable:[/yellow] " + in.HealthError +
			" — delete that file; the next maintenance pass writes a fresh one")
	}
	if !in.Measured {
		p.line("  capture store: [yellow]unknown[/yellow] — it could not be measured (" + in.MeasureError +
			"). Run `yolo check` for the cause")
	} else {
		v := in.View
		exact := ""
		if !v.Exact {
			exact = " (lower bound: some sizes are partial or unknown)"
		}
		p.line(fmt.Sprintf("  total: %s%s", bytesCell(v.CaptureBytes), exact))
		p.line(fmt.Sprintf("  candidate: %s   the next pass would retire this", bytesCell(v.CandidateBytes)))
		p.line(fmt.Sprintf("  deferred: %s   eligible, left for a later pass by the pass budget", bytesCell(v.DeferredBytes)))
		p.line(fmt.Sprintf("  protected: %s   held by readers, pins and legacy entries (durable pins: %s in %d keys)",
			bytesCell(v.ProtectedBytes), bytesCell(v.PinnedBytes), v.PinnedKeys))
		p.line(fmt.Sprintf("  unknown: %d object(s) of unknown size, never counted as zero", v.UnknownEntries))
		if v.Free.Known {
			p.line(fmt.Sprintf("  free space: %s of %s", bytesCell(v.Free.Available), bytesCell(v.Free.Capacity)))
		}
	}
	age := "none waiting"
	if in.BacklogAgeSeconds > 0 {
		age = (time.Duration(in.BacklogAgeSeconds) * time.Second).String()
	}
	p.line("  backlog age: " + age)
	p.line(fmt.Sprintf("  scheduler: [bold]%s[/bold] — %s", in.Scheduler.Mode, in.SchedulerNote))
	last := timeCell(in.LastAttempt, "never")
	if in.LastDeferred {
		last += " (deferred: another pass held the lock)"
	}
	p.line("  last attempt: " + last)
	p.line("  next attempt: " + timeCell(in.NextAttempt, "not scheduled"))
	rel := fmt.Sprintf("%d released", in.RootReleases)
	if in.LastRootRelease != nil {
		rel += ", last " + timeCell(in.LastRootRelease, "")
	}
	p.line("  image-root releases: " + rel)
	if n := len(in.FreeHistory); n > 0 {
		var parts []string
		for _, f := range in.FreeHistory {
			parts = append(parts, bytesCell(f.Available))
		}
		change := ""
		if n >= 2 {
			sign := "+"
			c := in.FreeChange
			if c < 0 {
				sign, c = "-", -c
			}
			change = fmt.Sprintf("; last change %s%s", sign, bytesCell(c))
		}
		p.line("  observed free space: " + strings.Join(parts, " → ") + change)
	}
	for _, c := range in.Conditions {
		p.line("  [yellow]" + c.Message + "[/yellow]")
		p.line("    next: " + c.NextStep)
	}
}
