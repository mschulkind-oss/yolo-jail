package cli

import (
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/hostfloor"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
)

// TestFloorStatusesAnswerInProgramOrderAndAgreeWithSerialReads pins floorStatuses' contract:
// the side-by-side reads come back at their program's index, each equal to the serial
// floor.Status of that program, so the apply's rows print in the declared order. Run under
// -race it also covers the reads' independence.
func TestFloorStatusesAnswerInProgramOrderAndAgreeWithSerialReads(t *testing.T) {
	floor := &hostfloor.Floor{Dir: t.TempDir(), GOOS: "linux", GOARCH: "amd64",
		Include: func(string) bool { return false }}
	var progs []hostfloor.Program
	for _, bin := range []string{"zeta", "alpha", "mid", "beta", "omega", "gamma", "delta"} {
		progs = append(progs, hostfloor.Program{Pack: "p-" + bin,
			Install: packdecl.Install{Kind: packdecl.InstallKindSource, Bin: bin}})
	}
	got := floorStatuses(floor, progs)
	if len(got) != len(progs) {
		t.Fatalf("got %d statuses for %d programs", len(got), len(progs))
	}
	for i, p := range progs {
		if got[i].Program.Bin() != p.Bin() {
			t.Errorf("status %d is for %s, want %s", i, got[i].Program.Bin(), p.Bin())
		}
		want := floor.Status(p)
		if got[i].Disposition != want.Disposition || got[i].Reason != want.Reason || got[i].Launcher != want.Launcher {
			t.Errorf("%s: parallel read %+v differs from serial %+v", p.Bin(), got[i], want)
		}
	}
}
