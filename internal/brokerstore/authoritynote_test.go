package brokerstore

import (
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/jailhistory"
)

// RecordAuthorityNote writes the exact cause to the workspace's history once per distinct
// reason, and a recovery re-arms it (BSR-D3).
func TestRecordAuthorityNoteWritesEachDistinctCauseOnce(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	ws := t.TempDir()
	RecordAuthorityNote(ws, "L-1", "git", "boom: bad toml", "run `yolo check`")
	RecordAuthorityNote(ws, "L-1", "git", "boom: bad toml", "run `yolo check`")
	RecordAuthorityNote(ws, "L-1", "git", "other: cause", "run `yolo check`")
	RecordAuthorityNote(ws, "L-1", "git", "", "")
	RecordAuthorityNote(ws, "L-1", "git", "other: cause", "run `yolo check`")
	res, err := jailhistory.Read(ws)
	if err != nil {
		t.Fatal(err)
	}
	var reasons []string
	for _, ev := range res.Events {
		if ev.Kind == jailhistory.KindCallRefused && ev.Source == "git" && ev.Next != "" {
			reasons = append(reasons, ev.Reason)
		}
	}
	if got := strings.Join(reasons, "|"); got != "boom: bad toml|other: cause|other: cause" {
		t.Fatalf("recorded reasons = %q", got)
	}
}
