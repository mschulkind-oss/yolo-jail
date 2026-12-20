package run

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/hostfloor"
	"github.com/mschulkind-oss/yolo-jail/internal/hostlease"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/storegc"
)

// hostfloordeselect_test.go pins the automatic store-GC call site of the deselection pass
// (reapHostFloor, FamilyHostFloor): an incomplete selection declines as VerdictUnknown and removes
// nothing, and a complete one removes what no selection keeps.

func TestReapHostFloorDeclinesWhenTheSelectionIsIncomplete(t *testing.T) {
	orig := hostfloor.DeselectionDefault
	hostfloor.DeselectionDefault = func(string) (*hostfloor.Floor, []hostfloor.Program, error) {
		return nil, nil, errors.New("a selected pack did not resolve")
	}
	t.Cleanup(func() { hostfloor.DeselectionDefault = orig })

	dir := paths.HostFloorDir()
	launcher := filepath.Join(dir, "bin", "oldtool")
	if err := os.MkdirAll(filepath.Dir(launcher), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(launcher, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Outside a jail: the family's own in-jail skip is not what this test is about.
	o := &Options{Now: time.Now, Getenv: func(k string) string {
		if k == "YOLO_VERSION" {
			return ""
		}
		return os.Getenv(k)
	}}
	res := o.reapHostFloor()
	if res.Verdict != storegc.VerdictUnknown {
		t.Fatalf("verdict = %v (%s), want VerdictUnknown", res.Verdict, res.Reason)
	}
	if _, err := os.Stat(launcher); err != nil {
		t.Fatal("a declined selection removed the deselected launcher")
	}
}

// layVersion writes a complete install directory for a version, dated age before now, and leases it
// when leased: the shape a host launch leaves (prune's floorVersion fixture, unexported there).
func layVersion(t *testing.T, floor, name string, leased bool, now time.Time, age time.Duration) string {
	t.Helper()
	dir := filepath.Join(floor, "programs", "pi", name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(dir, ".yolo-floor-complete")
	if err := os.WriteFile(marker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	stamp := now.Add(-age)
	if err := os.Chtimes(marker, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	if leased {
		if err := hostlease.Create(dir); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// TestStoreGCReclaimsOnlyUnheldSupersededHostFloorVersions pins the automatic call site of the
// lease-gated reclaim (reapHostFloor, FamilyHostFloor): among superseded versions the two newest
// stay, a version a live host session holds stays, and an older unheld one is reclaimed. No record
// is laid down, so the deselection pass has no served program to weigh; the selection is empty
// and the floor's entries are the versions alone.
func TestStoreGCReclaimsOnlyUnheldSupersededHostFloorVersions(t *testing.T) {
	orig := hostfloor.DeselectionDefault
	hostfloor.DeselectionDefault = func(dir string) (*hostfloor.Floor, []hostfloor.Program, error) {
		return &hostfloor.Floor{Dir: dir}, nil, nil
	}
	t.Cleanup(func() { hostfloor.DeselectionDefault = orig })

	floor := paths.HostFloorDir()
	now := time.Now()
	v6 := layVersion(t, floor, "v6", true, now, 0)
	v5 := layVersion(t, floor, "v5", true, now, time.Hour)
	v4 := layVersion(t, floor, "v4", true, now, 2*time.Hour)
	held := layVersion(t, floor, "v3", true, now, 3*time.Hour)
	old := layVersion(t, floor, "v2", true, now, 4*time.Hour)
	lease, err := hostlease.Acquire(held)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()

	o := &Options{Now: func() time.Time { return now }, Getenv: func(k string) string {
		if k == "YOLO_VERSION" {
			return ""
		}
		return os.Getenv(k)
	}}
	if res := o.reapHostFloor(); res.Verdict != storegc.VerdictDone {
		t.Fatalf("verdict = %v (%s), want done", res.Verdict, res.Reason)
	}
	for name, dir := range map[string]string{"newest": v6, "second": v5, "held": held} {
		if _, err := os.Stat(dir); err != nil {
			t.Errorf("%s version was reclaimed: %v", name, err)
		}
	}
	for name, dir := range map[string]string{"third": v4, "old": old} {
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Errorf("%s unheld superseded version survived the automatic reclaim", name)
		}
	}
}

// A complete selection that keeps nothing of the floor: automatic store GC (reapHostFloor) removes
// the deselected launcher through the same seam, and is not a decline.
func TestReapHostFloorRemovesWhatACompleteSelectionDrops(t *testing.T) {
	orig := hostfloor.DeselectionDefault
	hostfloor.DeselectionDefault = func(dir string) (*hostfloor.Floor, []hostfloor.Program, error) {
		return &hostfloor.Floor{Dir: dir}, nil, nil
	}
	t.Cleanup(func() { hostfloor.DeselectionDefault = orig })
	// The host-floor debounce stamp is shared by every test in this process: an earlier pass that
	// completed would make this one Skipped ("debounced") and leave the launcher in place.
	stamp := HousekeepingStampPath("host-floor")
	_ = os.Remove(stamp)
	t.Cleanup(func() { _ = os.Remove(stamp) })

	dir := paths.HostFloorDir()
	launcher := filepath.Join(dir, "bin", "oldtool")
	record := filepath.Join(dir, "records", "oldtool.json")
	for _, p := range []string{launcher, record} {
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	o := &Options{Now: time.Now, Getenv: func(k string) string {
		if k == "YOLO_VERSION" {
			return ""
		}
		return os.Getenv(k)
	}}
	res := o.reapHostFloor()
	if res.Verdict == storegc.VerdictUnknown {
		t.Fatalf("a complete selection declined: %s", res.Reason)
	}
	for _, p := range []string{launcher, record} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("store GC left %s", p)
		}
	}
}
