package run

import (
	"io"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/runtime"
)

// TestMiseCutoverListsAgainBeforeRefusing pins that a jail the shared listing names cannot refuse the
// launch once it has ended: the cutover check lists again before it refuses. A jail still running
// against another store refuses as before, and so does one the runtime can no longer be asked about.
func TestMiseCutoverListsAgainBeforeRefusing(t *testing.T) {
	for _, tc := range []struct {
		name        string
		ps          ExecResult
		wantRefusal bool
	}{
		{name: "ended since the listing", ps: ExecResult{Ran: true}},
		{name: "still running", ps: ExecResult{Ran: true, Stdout: "yolo-other running\n"}, wantRefusal: true},
		{name: "runtime no longer answers", ps: ExecResult{Ran: true, RC: 125}, wantRefusal: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			packHome(t)
			lists := 0
			o := &Options{
				Workspace: t.TempDir(),
				Getenv:    func(string) string { return "" },
				Now:       time.Now,
				Stdout:    discardBuf(),
				Stderr:    io.Discard,
			}
			fillDefaults(o)
			o.IsMacOS = false
			o.Exec = func(argv []string, _ string, _ []string, _ time.Duration) ExecResult {
				switch argv[1] {
				case "ps":
					lists++
					return tc.ps
				case "inspect":
					return ExecResult{Ran: true, Stdout: `[{"Destination":"/mise","Source":"/elsewhere/mise","Type":"bind"}]`}
				}
				return ExecResult{Ran: true}
			}
			shared := runtime.LiveSet{Names: map[string]struct{}{"yolo-other": {}}, Known: true}
			_, err := o.resolveLaunchMiseStoreWithLive("podman", printer{}, shared, true)
			if refused := err != nil; refused != tc.wantRefusal {
				t.Errorf("resolve mise store err = %v, want a refusal: %v", err, tc.wantRefusal)
			}
			if lists != 1 {
				t.Errorf("the runtime was listed %d times before the answer, want 1", lists)
			}
		})
	}
}
