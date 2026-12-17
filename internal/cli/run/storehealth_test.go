package run

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/prune"
	"github.com/mschulkind-oss/yolo-jail/internal/storegc"
)

func healthOptions(t *testing.T) (*Options, *strings.Builder, *time.Time) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("YOLO_VERSION", "")
	var errb strings.Builder
	o := &Options{Stderr: &errb, Workspace: t.TempDir()}
	fillDefaults(o)
	o.Stderr = &errb
	o.Getenv = func(string) string { return "" }
	o.FreeSpace = ampleFreeSpace
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	o.Now = func() time.Time { return now }
	return o, &errb, &now
}

// ampleFreeSpace is the free-space seam the unit tests inject: a 100 GiB filesystem with 50 GiB
// free, far above the 2.0 GiB admission floor, so the outcome never depends on live /tmp headroom.
func ampleFreeSpace(string) storegc.FreeSpace {
	return storegc.FreeSpace{Known: true, Available: 50 * storegc.GiB, Capacity: 100 * storegc.GiB}
}

// TestInjectedFreeSpaceDecidesTheAdmissionNotice pins the seam end to end: a low injected
// reading refuses new cache admissions and the launch says so, while ample injected space
// stays quiet. It fails if recordStoreHealth stops reading o.FreeSpace.
func TestInjectedFreeSpaceDecidesTheAdmissionNotice(t *testing.T) {
	low := func(string) storegc.FreeSpace {
		return storegc.FreeSpace{Known: true, Available: 1 * storegc.GiB, Capacity: 100 * storegc.GiB}
	}
	pass := func(o *Options) {
		o.maintainStores(func(prune.Guard) []storegc.Authority {
			return []storegc.Authority{plainFamily(storegc.FamilyEmbeddedTrees, func() {})}
		})
	}

	o, errb, _ := healthOptions(t)
	o.FreeSpace = low
	pass(o)
	o.noteStoreHealth()
	if got := errb.String(); !strings.Contains(got, "new cache admissions are refused") || !strings.Contains(got, "free disk space") {
		t.Fatalf("low injected free space did not refuse admissions: %q", got)
	}

	quiet, qerrb, _ := healthOptions(t)
	quiet.FreeSpace = ampleFreeSpace
	pass(quiet)
	quiet.noteStoreHealth()
	if qerrb.Len() != 0 {
		t.Fatalf("ample injected free space printed a notice: %q", qerrb.String())
	}
}

func TestAPassRecordsHealthAndStaysQuietWhenItSucceeds(t *testing.T) {
	o, errb, _ := healthOptions(t)
	o.maintainStores(func(prune.Guard) []storegc.Authority {
		return []storegc.Authority{plainFamily(storegc.FamilyEmbeddedTrees, func() {})}
	})
	h, err := storeHealth().Load()
	if err != nil || h.LastAttempt.IsZero() || h.Families[storegc.FamilyEmbeddedTrees].Verdict != "done" {
		t.Fatalf("the pass did not record its outcome: %+v %v", h, err)
	}
	o.noteStoreHealth()
	if errb.Len() != 0 {
		t.Fatalf("routine success wrote to the launch terminal: %q", errb.String())
	}
}

func TestPersistentRecoveryFailureIsNoticedOncePerIntervalWithANextStep(t *testing.T) {
	o, errb, now := healthOptions(t)
	run := func() {
		o.maintainStores(func(prune.Guard) []storegc.Authority {
			return []storegc.Authority{o.runtimeFamily("podman", storegc.FamilyImages, func() {})}
		})
	}
	o.Exec = func([]string, string, []string, time.Duration) ExecResult { return ExecResult{Ran: false} }
	for i := 0; i < storegc.PersistentFailureThreshold; i++ {
		run()
		o.noteStoreHealth()
		if i < storegc.PersistentFailureThreshold-1 && errb.Len() != 0 {
			t.Fatalf("a transient failure was announced on pass %d: %q", i, errb.String())
		}
	}
	got := errb.String()
	if !strings.Contains(got, "runtime-images cleanup has failed") || !strings.Contains(got, "yolo prune") {
		t.Fatalf("persistent failure notice = %q", got)
	}
	errb.Reset()
	o.noteStoreHealth()
	*now = now.Add(time.Hour)
	o.noteStoreHealth()
	if errb.Len() != 0 {
		t.Fatalf("an unchanged condition repeated inside the interval: %q", errb.String())
	}
	*now = now.Add(storegc.NoticeInterval)
	o.noteStoreHealth()
	if !strings.Contains(errb.String(), "runtime-images") {
		t.Fatal("a persisting condition must re-announce after the interval")
	}
}

func TestAdmissionRefusalAndPressureNoticesComeFromTheRecordedPass(t *testing.T) {
	o, errb, _ := healthOptions(t)
	h := storegc.Health{Scheduler: storegc.SchedulerState{Mode: storegc.SchedulerActive}}
	v := storegc.View{Admission: storegc.RefusalFreeSpace, AdmissionMessage: "free disk space is low", AdmissionNextStep: "Free disk space and retry"}
	h.Record(storegc.Report{}, &v, o.Now())
	if err := storeHealth().Save(h); err != nil {
		t.Fatal(err)
	}
	o.noteStoreHealth()
	if got := errb.String(); !strings.Contains(got, "new cache admissions are refused") || !strings.Contains(got, "Free disk space and retry") {
		t.Fatalf("admission refusal notice = %q", got)
	}
}

func TestStoreHealthIsRecordedAndAnnouncedByRealCallSites(t *testing.T) {
	for file, want := range map[string]struct {
		needle string
		min    int
	}{
		"storefamilies.go": {"o.recordStoreHealth(rep)", 1},
		"run.go":           {"o.noteStoreHealth()", 3},
	} {
		src, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if n := strings.Count(string(src), want.needle); n < want.min {
			t.Errorf("%s calls %s %d times, want at least %d", file, want.needle, n, want.min)
		}
	}
	_ = paths.StoreMaintenanceHealthFile
}

func TestNoteStoreHealthIsInertInAJail(t *testing.T) {
	o, errb, _ := healthOptions(t)
	h := storegc.Health{Scheduler: storegc.SchedulerState{Mode: storegc.SchedulerDegraded}}
	if err := storeHealth().Save(h); err != nil {
		t.Fatal(err)
	}
	o.Getenv = func(k string) string {
		if k == "YOLO_VERSION" {
			return "jail"
		}
		return ""
	}
	o.noteStoreHealth()
	if errb.Len() != 0 {
		t.Fatalf("a jail printed a host notice: %q", errb.String())
	}
}
