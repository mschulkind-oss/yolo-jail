package run

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/storegc"
)

// slotCapFixture is a host with one cache file old enough to purge. Its injected clock is frozen
// in 1970, so the slot's pass deadline (clock + budget) is long past in real time, while the
// cache walks' own 60 s budget (measured on the real clock) is not: only a walk capped to the
// pass deadline stops early.
func slotCapFixture(t *testing.T) (o *Options, old string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	o = goldenOptions(t.TempDir(), home)
	o.Now = func() time.Time { return time.Unix(0, 0) }
	o.HousekeepingBudget = time.Hour
	old = filepath.Join(paths.GlobalStorage(), "cache", "uv", "old")
	if err := os.MkdirAll(filepath.Dir(old), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(old, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-60 * 24 * time.Hour)
	if err := os.Chtimes(old, past, past); err != nil {
		t.Fatal(err)
	}
	return o, old
}

// TestTheMacosUserSlotStopsACacheWalkAtThePassDeadline pins runMacosUserHousekeeping's
// measureAndPurgeCache step to HousekeepingSlotBudget: the walk stops at the pass deadline, not at
// cacheWalkBudget, so it deletes nothing past it, reports partial and leaves the class due.
func TestTheMacosUserSlotStopsACacheWalkAtThePassDeadline(t *testing.T) {
	o, old := slotCapFixture(t)
	var c reclaimConsent
	c.grant(cachePurgeClass, true)
	o.runMacosUserHousekeeping(c)
	if _, err := os.Stat(old); err != nil {
		t.Errorf("the walk deleted past the slot deadline: %v", err)
	}
	if m := LastOfferMeasurement(cachePurgeClass); !m.Partial {
		t.Errorf("measurement not partial: a walk cut by the slot deadline must say so (%+v)", m)
	}
	if due, _ := o.classDebounce("cache"); !due {
		t.Error("a cut walk stamped its debounce")
	}
}

// TestTheContainerSlotStopsACacheWalkAtThePassDeadline is the same pin for runStorePass.
func TestTheContainerSlotStopsACacheWalkAtThePassDeadline(t *testing.T) {
	o, old := slotCapFixture(t)
	var c reclaimConsent
	c.grant(cachePurgeClass, true)
	o.runStorePass("", c, "yolo-test")
	if _, err := os.Stat(old); err != nil {
		t.Errorf("the walk deleted past the slot deadline: %v", err)
	}
	if due, _ := o.classDebounce("cache"); !due {
		t.Error("a cut walk stamped its debounce")
	}
}

// TestSlotCapsAreNoOpsOutsideASlotStep: yolo prune and single-class callers keep their own budget,
// and a spent slot never turns into the "unbounded" zero budget.
func TestSlotCapsAreNoOpsOutsideASlotStep(t *testing.T) {
	o := goldenOptions(t.TempDir(), t.TempDir())
	d := time.Now().Add(time.Minute)
	if got := o.capToSlot(d); !got.Equal(d) {
		t.Errorf("capToSlot outside a step moved the deadline: %v", got)
	}
	coord := storegc.New(o.Now)
	coord.Policy.Budget.Runtime = time.Second
	p := coord.NewPass()
	o.slotStep(p)(func() {
		if got := o.capBudgetToSlot(time.Hour); got <= 0 || got > time.Second {
			t.Errorf("capBudgetToSlot inside a step = %v, want (0, 1s]", got)
		}
		if got := o.capToSlot(o.Now().Add(time.Hour)); !got.Equal(p.Deadline()) {
			t.Errorf("capToSlot = %v, want the pass deadline %v", got, p.Deadline())
		}
	})
	if got := o.capToSlot(d); !got.Equal(d) {
		t.Error("the slot deadline outlived its step")
	}
}

// TestTheContainerSlotDefersTheMiseSweepWhenTheSlotIsSpent pins measureAndPurgeMiseVersions' slot
// check at its production call site: with the pass deadline past, the sweep records nothing and
// stamps nothing (so a later launch measures), where an ample slot records a measurement.
func TestTheContainerSlotDefersTheMiseSweepWhenTheSlotIsSpent(t *testing.T) {
	for _, tc := range []struct {
		name   string
		budget time.Duration
		want   bool // the sweep ran
	}{{"spent", 300 * time.Millisecond, false}, {"ample", time.Hour, true}} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv(autoReapOptOutEnv, "")
			o := goldenOptions(t.TempDir(), home)
			o.IsMacOS = false
			o.resolvedMiseStore = t.TempDir()
			o.HousekeepingBudget = tc.budget
			if err := os.MkdirAll(filepath.Join(o.resolvedMiseStore, "installs"), 0o755); err != nil {
				t.Fatal(err)
			}
			RecordOfferMeasurement(miseVersionsClass, offerMeasurement{})
			var c reclaimConsent
			o.runStorePass("", c, "yolo-test")
			ran := !LastOfferMeasurement(miseVersionsClass).When.IsZero()
			if ran != tc.want {
				t.Errorf("sweep ran = %v, want %v", ran, tc.want)
			}
			if due, _ := o.classDebounce("mise-versions"); !tc.want && !due {
				t.Error("a deferred sweep stamped its debounce")
			}
		})
	}
}
