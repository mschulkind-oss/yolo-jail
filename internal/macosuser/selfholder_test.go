package macosuser

import (
	"os"
	"slices"
	"testing"
	"time"
)

// selfholder_test.go pins the run-as-you mode's holder proof end to end, from process-table rows
// through the classifier to the holders: a uid and a late start alone hold nothing.

const (
	shLaunch = 9000
	shTree   = "/Users/Shared/yolo-staged/packs/yolo-a.1"
)

func selfHolders(c guestProcClassifier, launch int, anchor time.Time, rows []guestProcRow) []int {
	var out []int
	for _, h := range packTreeHolders(c.classify(rows), launch, nil, anchor, shTree) {
		out = append(out, h.PID)
	}
	slices.Sort(out)
	return out
}

func TestSelfModeHoldersAreTheLaunchsTreeAndOpenTreeHolders(t *testing.T) {
	anchor := time.Unix(50, 0) // gpRow starts its processes at 100: after the reservation
	envDir := "/Users/Shared/yolo-staged/env"
	marker := SandboxEnvFileEnv + "=" + envDir + "/yolo-a.env"
	// hidden is a live process whose environment macOS does not give.
	hidden := func(pid, ppid int, open ...string) guestProcRow {
		r := gpRow(pid, ppid, gpYou)
		r.EnvKnown, r.Alive, r.Open = false, true, open
		return r
	}
	opener := func(r guestProcRow, open ...string) guestProcRow { r.Open = open; return r }
	rows := []guestProcRow{
		gpRow(shLaunch, 1, gpYou),
		// Unrelated processes of yours, all started after the reservation.
		hidden(10, 1),               // mdworker_shared
		hidden(11, 1),               // your terminal's shell
		hidden(12, 11),              // and a command in it
		gpRow(13, 1, gpYou, "CI=1"), // a CI job
		opener(gpRow(14, 13, gpYou), shTree+"0/x"), // open in a tree whose name this one prefixes
		// The launch's own sandbox tree.
		hidden(20, shLaunch),              // a platform binary the launch started
		gpRow(21, 20, gpYou, "PATH=/bin"), // its child, env dropped
		gpRow(22, 1, gpYou, marker),       // detached, still marked
		hidden(23, 22),                    // a platform child of it
		// Tied to nothing but what they have open in the tree.
		hidden(30, 1, shTree),
		opener(gpRow(31, 1, gpYou, "TERM=x"), shTree+"/mod/run.sh"),
	}
	c := guestProcClassifier{self: true, selfUID: gpYou, launcher: shLaunch, markerDir: envDir}
	if got, want := selfHolders(c, shLaunch, anchor, rows), []int{20, 21, 22, 23, 30, 31}; !slices.Equal(got, want) {
		t.Errorf("the launch's holders = %v, want %v", got, want)
	}
	// The reaper and prune launched nothing: what has lost both ancestor and marker holds only
	// by what it has open.
	c.launcher = os.Getpid()
	if got, want := selfHolders(c, 0, anchor, rows), []int{22, 23, 30, 31}; !slices.Equal(got, want) {
		t.Errorf("a later reader's holders = %v, want %v", got, want)
	}
}

func TestAccountModeHoldersAreStillByUIDAndStart(t *testing.T) {
	old := gpRow(21, 1, gpAccount)
	old.Start = time.Unix(10, 0)
	rows := []guestProcRow{gpRow(20, 1, gpAccount), old, gpRow(30, 1, gpYou)}
	c := guestProcClassifier{account: gpAccount, accountKnown: true}
	if got, want := selfHolders(c, 0, time.Unix(50, 0), rows), []int{20}; !slices.Equal(got, want) {
		t.Errorf("account mode's holders = %v, want %v", got, want)
	}
}
