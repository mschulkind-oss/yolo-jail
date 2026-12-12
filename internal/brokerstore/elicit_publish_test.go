package brokerstore

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/approvalwait"
	"github.com/mschulkind-oss/yolo-jail/internal/jailhistory"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// An elicitation's answer goes to its caller, never to the jail-readable record directory or
// the jail history, even on a store that publishes. A host grant filed on the same store does
// publish, so the silence is the elicitation guard and not a store that cannot publish.
func TestElicitationIsNeverPublishedToTheJail(t *testing.T) {
	ws := recordWorkspace(t)
	s := &Store{Dir: t.TempDir(), Source: "github", Revalidate: unchangedPolicy, PublishRecords: true,
		PublishFailed: func(_ Request, err error) { t.Errorf("publish failed: %v", err) }}

	f := formFiling()
	f.Workspace = ws
	q, err := s.FileElicitation(context.Background(), f)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DecideElicitation(q.ID, ElicitDecision{Action: ActionDecline}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(paths.WorkspaceStateDir(ws), approvalwait.DirName, q.ID+".json")); !os.IsNotExist(err) {
		t.Errorf("an elicitation record was published (stat err %v)", err)
	}
	if res, err := jailhistory.Read(ws); err != nil || len(res.Events) != 0 {
		t.Fatalf("an elicitation wrote jail history: %+v %v", res, err)
	}

	in := spendOrFileRequest()
	in.Workspace = ws
	g, err := s.File(in)
	if err != nil {
		t.Fatal(err)
	}
	if rec := readPublished(t, ws, g.ID); rec.State != approvalwait.StatePending {
		t.Errorf("control: host grant record %+v", rec)
	}
	if res, err := jailhistory.Read(ws); err != nil || len(res.Events) == 0 {
		t.Errorf("control: a host grant wrote no history: %+v %v", res, err)
	}
}
