package run

import (
	"os"
	"strconv"
	"testing"
)

// A container's start record is written after its owner-PID file, which the orphan reaper reads
// to find the jail's owner. The keeper makes the owners folder once for both writes; this pins
// that the owner-PID file is already in place when the start record is written, at the keeper's
// real call site (keeper.go), and that the record itself is still written.
func TestAContainersStartRecordFollowsItsOwnerPIDFile(t *testing.T) {
	previous := writeKeeperStartRecord
	var f *keeperFixture
	var wrote, ownerFirst bool
	writeKeeperStartRecord = func(key string, rec keeperRecord) error {
		wrote = true
		raw, err := os.ReadFile(ownerPIDFile(f.cname))
		ownerFirst = err == nil && string(raw) == strconv.Itoa(os.Getpid())+"\n"
		return previous(key, rec)
	}
	t.Cleanup(func() { writeKeeperStartRecord = previous })
	f = startKeeperFixture(t, true, nil)
	f.relay()
	f.wait()
	if !wrote {
		t.Fatal("the keeper never wrote its start record")
	}
	if !ownerFirst {
		t.Fatal("the keeper wrote its start record before its owner-PID file named it")
	}
}
