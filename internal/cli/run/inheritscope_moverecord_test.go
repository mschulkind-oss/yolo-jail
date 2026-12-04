package run

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/macosuser"
)

// moveRecordToAnotherWorkspace makes f's workspace look as it does after the directory moved: the
// jail name is a hash of the workspace path, so the delivery record, and the staged overlay it is
// named after, carry the OLD path's name and no record names this launch's jail.
func moveRecordToAnotherWorkspace(t *testing.T, f *inheritedRelaunchFixture) (oldRecord, newRecord string) {
	t.Helper()
	newRecord = entrypoint.InheritedDeliveryRecordPath(f.sealed)
	oldOverlay := filepath.Join(filepath.Dir(f.sealed), "moved-from-another-path")
	oldRecord = entrypoint.InheritedDeliveryRecordPath(oldOverlay)
	if err := os.Rename(newRecord, oldRecord); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(f.sealed, oldOverlay); err != nil {
		t.Fatal(err)
	}
	return oldRecord, newRecord
}

// UHP-D30 (W-UH9): a moved guest workspace relaunches. The delivery record is keyed by a jail name
// derived from the workspace path, so after a move the file yolo delivered was refused as "an
// existing user file is in the way". The record lists digests by home-relative destination and
// records no path, so a record under another name admits the same sealed, owned file.
// Red without the sibling-record fallback in inheritedStaging.readRecord.
func TestOverlayLedgerSurvivesAWorkspaceMove(t *testing.T) {
	treeLaunchHome(t, true)
	f := newInheritedRelaunchFixture(t, macosuser.ModeSelf)
	if rc, stderr, err := f.launch(); rc != 0 || err != nil || f.dispatched != 1 {
		t.Fatalf("first Run() = %d, dispatched %d, installer error %v\nstderr:\n%s", rc, f.dispatched, err, stderr)
	}
	_, newRecord := moveRecordToAnotherWorkspace(t, f)
	rc, stderr, installErr := f.launch()
	if rc != 0 || installErr != nil || f.dispatched != 2 {
		t.Fatalf("relaunch after a move = %d, dispatched %d, installer error %v\nstderr:\n%s", rc, f.dispatched, installErr, stderr)
	}
	if strings.Contains(stderr, "is in the way") {
		t.Errorf("the moved workspace's own delivery was refused:\n%s", stderr)
	}
	if fi, err := os.Lstat(newRecord); err != nil || fi.Mode().Perm() != 0o444 {
		t.Errorf("no sealed record under this launch's jail name %s: %v", newRecord, err)
	}
}

// The fallback never weakens the proof: an owner's edit that no record lists still refuses.
func TestOverlayLedgerAfterAMoveStillRefusesAnUnlistedFile(t *testing.T) {
	treeLaunchHome(t, true)
	f := newInheritedRelaunchFixture(t, macosuser.ModeSelf)
	if rc, stderr, err := f.launch(); rc != 0 || err != nil || f.dispatched != 1 {
		t.Fatalf("first Run() = %d, dispatched %d, installer error %v\nstderr:\n%s", rc, f.dispatched, err, stderr)
	}
	body, err := os.ReadFile(f.delivered)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(f.delivered); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.delivered, append(body, []byte("# owner edit\n")...), 0o444); err != nil {
		t.Fatal(err)
	}
	moveRecordToAnotherWorkspace(t, f)
	rc, stderr, _ := f.launch()
	if rc == 0 || f.dispatched != 1 || !strings.Contains(stderr, "cannot prove it is a file it delivered before") {
		t.Fatalf("relaunch over an unlisted file = %d, dispatched %d; want the owner-file refusal\n%s", rc, f.dispatched, stderr)
	}
}
