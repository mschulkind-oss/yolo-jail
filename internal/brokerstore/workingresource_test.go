package brokerstore

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func pr(ws string, n string) WorkingEntry {
	return WorkingEntry{Workspace: ws, Repo: "github.com/o/r", Kind: WorkingPR, Resource: "#" + n, By: "create-pr"}
}

// TestWorkingGitHubKindsLastingAndTimed pins which GitHub kinds may join the working set for
// good: a PR or an issue may, and a merge, a creation or a repository-level write needs an
// expiry; an unknown kind is refused.
func TestWorkingGitHubKindsLastingAndTimed(t *testing.T) {
	s, now := workingFixture(t)
	for _, k := range []string{WorkingPR, WorkingIssue} {
		if _, added, err := s.AddWorking(WorkingEntry{Workspace: "/ws", Repo: "github.com/o/r", Kind: k, Resource: "#" + k, By: "human"}); err != nil || !added {
			t.Fatalf("lasting %s: %v %v", k, added, err)
		}
	}
	for _, k := range []string{WorkingMerge, WorkingCreatePR, WorkingCreateIssue, WorkingRepo} {
		e := WorkingEntry{Workspace: "/ws", Repo: "github.com/o/r", Kind: k, Resource: "#9", By: "human"}
		if _, _, err := s.AddWorking(e); err == nil {
			t.Errorf("a lasting %s entry was recorded", k)
		}
		e.Expires = now.Add(15 * time.Minute)
		if _, added, err := s.AddWorking(e); err != nil || !added {
			t.Errorf("timed %s: %v %v", k, added, err)
		}
	}
	if _, _, err := s.AddWorking(WorkingEntry{Workspace: "/ws", Repo: "github.com/o/r", Kind: "deploy", Resource: "#1", By: "human"}); err == nil {
		t.Error("an unknown kind was recorded")
	}
}

// TestWorkingUpsertKeepsKindsApart pins that a timed merge grant on a PR is its own entry, not
// the PR's lasting one returned back: the same resource under two kinds is two records.
func TestWorkingUpsertKeepsKindsApart(t *testing.T) {
	s, now := workingFixture(t)
	p, _, err := s.AddWorking(pr("/ws", "32"))
	if err != nil {
		t.Fatal(err)
	}
	m, added, err := s.AddWorking(WorkingEntry{Workspace: "/ws", Repo: "github.com/o/r", Kind: WorkingMerge, Resource: "#32",
		By: "human", Expires: now.Add(time.Hour)})
	if err != nil || !added || m.ID == p.ID {
		t.Fatalf("merge entry %+v added %v %v (want a new entry beside %s)", m, added, err, p.ID)
	}
	got, ok, err := s.LiveWorkingKind("/ws", "github.com/o/r", "#32", WorkingMerge)
	if err != nil || !ok || got.ID != m.ID {
		t.Fatalf("live merge %+v %v %v", got, ok, err)
	}
	got, ok, err = s.LiveWorkingKind("/ws", "github.com/o/r", "#32", WorkingPR, WorkingIssue)
	if err != nil || !ok || got.ID != p.ID {
		t.Fatalf("live PR %+v %v %v", got, ok, err)
	}
	if _, ok, _ := s.LiveWorkingKind("/ws", "github.com/o/r", "#33", WorkingPR); ok {
		t.Fatal("another number was covered")
	}
	*now = now.Add(2 * time.Hour)
	if _, ok, _ := s.LiveWorkingKind("/ws", "github.com/o/r", "#32", WorkingMerge); ok {
		t.Fatal("an expired merge grant still covered")
	}
}

// TestDispatchWorkingGatesAndRevokes pins the one-transaction write: no live entry runs
// nothing, a refusing gate runs nothing, and a revoked entry no longer covers.
func TestDispatchWorkingGatesAndRevokes(t *testing.T) {
	s, _ := workingFixture(t)
	ctx := context.Background()
	ran := 0
	dispatch := func(WorkingEntry) error { ran++; return nil }
	ok := func(WorkingEntry) error { return nil }
	if _, found, err := s.DispatchWorkingContext(ctx, "/ws", "github.com/o/r", "#5", []string{WorkingPR}, ok, dispatch); err != nil || found || ran != 0 {
		t.Fatalf("no entry: found %v err %v ran %d", found, err, ran)
	}
	e, _, err := s.AddWorking(pr("/ws", "5"))
	if err != nil {
		t.Fatal(err)
	}
	denied := errors.New("authority withdrawn")
	if _, _, err := s.DispatchWorkingContext(ctx, "/ws", "github.com/o/r", "#5", []string{WorkingPR},
		func(WorkingEntry) error { return denied }, dispatch); !errors.Is(err, denied) || ran != 0 {
		t.Fatalf("refusing gate: err %v ran %d", err, ran)
	}
	got, found, err := s.DispatchWorkingContext(ctx, "/ws", "github.com/o/r", "#5", []string{WorkingPR}, ok, dispatch)
	if err != nil || !found || got.ID != e.ID || ran != 1 {
		t.Fatalf("covered: %+v found %v err %v ran %d", got, found, err, ran)
	}
	if _, _, err := s.DispatchWorkingContext(ctx, "/ws", "github.com/o/r", "#5", []string{WorkingIssue}, ok, dispatch); err != nil || ran != 1 {
		t.Fatalf("another kind covered: err %v ran %d", err, ran)
	}
	if _, err := s.RevokeIn(e.ID, ""); err != nil {
		t.Fatal(err)
	}
	if _, found, _ := s.DispatchWorkingContext(ctx, "/ws", "github.com/o/r", "#5", []string{WorkingPR}, ok, dispatch); found || ran != 1 {
		t.Fatalf("revoked entry covered: found %v ran %d", found, ran)
	}
	if _, _, err := s.DispatchWorkingContext(ctx, "/ws", "github.com/o/r", "#5", []string{WorkingPR}, nil, dispatch); err == nil {
		t.Fatal("a write with no gate was accepted")
	}
}

// TestEndWorkingResourceEndsTheMergedPR pins that a merge ends the PR's lasting entry and its
// timed grants of the named kinds, and leaves other resources and workspaces.
func TestEndWorkingResourceEndsTheMergedPR(t *testing.T) {
	s, now := workingFixture(t)
	for _, e := range []WorkingEntry{pr("/ws", "7"), pr("/ws", "8"), pr("/other", "7"),
		{Workspace: "/ws", Repo: "github.com/o/r", Kind: WorkingMerge, Resource: "#7", By: "human", Expires: now.Add(time.Hour)}} {
		if _, _, err := s.AddWorking(e); err != nil {
			t.Fatal(err)
		}
	}
	n, err := s.EndWorkingResource("/ws", "github.com/o/r", "#7", EndMerged, WorkingPR, WorkingIssue, WorkingMerge)
	if err != nil || n != 2 {
		t.Fatalf("ended %d %v (want the PR and its merge grant)", n, err)
	}
	all, _ := s.Working()
	for _, w := range all {
		ended := !w.Live()
		want := w.Workspace == "/ws" && w.Resource == "#7"
		if ended != want {
			t.Errorf("entry %+v ended %v, want %v", w, ended, want)
		}
		if ended && w.EndReason != EndMerged {
			t.Errorf("entry %+v ended as %q", w, w.EndReason)
		}
	}
	if _, err := s.EndWorkingResource("/ws", "github.com/o/r", "#8", "expired", WorkingPR); err == nil {
		t.Error("an unknown end reason was accepted")
	}
}

// TestCellKindsAreTimedAndKeepOlderKindsReadable pins GW-D10: a cell-keyed kind is timed only,
// an unknown cell is refused, and a WorkingApprove record written before cell kinds is still read.
func TestCellKindsAreTimedAndKeepOlderKindsReadable(t *testing.T) {
	s, now := workingFixture(t)
	e := WorkingEntry{Workspace: "/ws", Repo: "github.com/o/r", Kind: CellKind("comment_prs"), Resource: "#9", By: "human"}
	if _, _, err := s.AddWorking(e); err == nil {
		t.Error("a lasting cell entry was recorded")
	}
	e.Expires = now.Add(15 * time.Minute)
	if _, added, err := s.AddWorking(e); err != nil || !added {
		t.Fatalf("timed cell entry: %v %v", added, err)
	}
	if _, _, err := s.AddWorking(WorkingEntry{Workspace: "/ws", Repo: "github.com/o/r", Kind: WorkingCellPrefix + "Bad Cell",
		Resource: "#9", By: "human", Expires: now.Add(time.Minute)}); err == nil {
		t.Error("a malformed cell name was recorded")
	}
	if !IsCellKind(CellKind("merge_prs")) || IsCellKind("cell:") || IsCellKind(WorkingApprove) {
		t.Error("IsCellKind misreads a kind")
	}
	// The cell keeps its own record beside another cell's on the same item.
	other := e
	other.Kind = CellKind("edit_prs")
	if got, added, err := s.AddWorking(other); err != nil || !added {
		t.Fatalf("second cell: %+v %v %v", got, added, err)
	}
	if _, ok, _ := s.LiveWorkingKind("/ws", "github.com/o/r", "#9", CellKind("comment_prs")); !ok {
		t.Error("comment_prs entry not live")
	}
	if _, ok, _ := s.LiveWorkingKind("/ws", "github.com/o/r", "#9", CellKind("merge_prs")); ok {
		t.Error("an unrecorded cell read as live")
	}
	// A WorkingApprove timed record from Task 1 is still accepted and read as it was.
	a, added, err := s.AddWorking(WorkingEntry{Workspace: "/ws", Repo: "github.com/o/r", Kind: WorkingApprove, Resource: "#9",
		By: "human", Expires: now.Add(time.Hour)})
	if err != nil || !added {
		t.Fatalf("WorkingApprove: %v %v", added, err)
	}
	if got, ok, _ := s.LiveWorkingKind("/ws", "github.com/o/r", "#9", WorkingApprove); !ok || got.ID != a.ID || got.Kind != WorkingApprove {
		t.Fatalf("WorkingApprove read back as %+v %v", got, ok)
	}
}

// TestEndWorkingResourceEndsAClosedItem pins that a close ends the item's lasting entry as
// EndClosed (OQ-GW10), and that the id-keyed EndWorking accepts the same reason.
func TestEndWorkingResourceEndsAClosedItem(t *testing.T) {
	s, _ := workingFixture(t)
	for _, e := range []WorkingEntry{pr("/ws", "7"), pr("/ws", "8")} {
		if _, _, err := s.AddWorking(e); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := s.EndWorkingResource("/ws", "github.com/o/r", "#7", EndClosed, WorkingPR, WorkingIssue); err != nil || n != 1 {
		t.Fatalf("ended %d %v", n, err)
	}
	all, _ := s.Working()
	for _, w := range all {
		switch {
		case w.Resource == "#7" && (w.Live() || w.EndReason != EndClosed):
			t.Errorf("closed item's entry %+v", w)
		case w.Resource == "#8" && !w.Live():
			t.Errorf("another item's entry ended: %+v", w)
		}
	}
	if err := s.EndWorking(all[1].ID, EndClosed); err != nil {
		t.Errorf("EndWorking refused EndClosed: %v", err)
	}
}

// TestWorkingResourceKindIsLastingOnly pins that a `resource:<type>` entry is recorded only as
// lasting, and that ResourceKindType leaves every other kind unchanged.
func TestWorkingResourceKindIsLastingOnly(t *testing.T) {
	s, now := workingFixture(t)
	e := WorkingEntry{Workspace: "/ws", Repo: "circleci", Kind: WorkingResourcePrefix + "pipeline", Resource: "p1", By: "cell:trigger"}
	if _, added, err := s.AddWorking(e); err != nil || !added {
		t.Fatalf("lasting resource entry: %v %v", added, err)
	}
	e.Resource, e.Expires = "p2", now.Add(time.Hour)
	if _, _, err := s.AddWorking(e); err == nil {
		t.Error("a timed resource entry was recorded")
	}
	e.Kind, e.Expires = WorkingResourcePrefix+"Bad Type", time.Time{}
	if _, _, err := s.AddWorking(e); err == nil {
		t.Error("an invalid resource type was recorded")
	}
	if ResourceKindType("resource:pipeline") != "pipeline" || ResourceKindType(WorkingPR) != WorkingPR || ResourceKindType("resource:") != "resource:" {
		t.Error("ResourceKindType normalized the wrong kinds")
	}
}

// TestInspectWorkingSetReadsOnlyWorkingNeverGrants pins the follow read: live lasting entries
// of one workspace come back, and a store whose grants/ is unreadable still answers.
func TestInspectWorkingSetReadsOnlyWorkingNeverGrants(t *testing.T) {
	s, now := workingFixture(t)
	if _, _, err := s.AddWorking(branch("/ws", "refs/heads/first")); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(s.Dir, "working")); err != nil {
		t.Fatal(err)
	}
	if got, _, err := InspectWorkingSetContext(context.Background(), s.Dir, "/ws"); err != nil || len(got) != 0 {
		t.Fatalf("missing working/: %v %v", got, err)
	}
	for _, e := range []WorkingEntry{
		branch("/ws", "refs/heads/agent/x"),
		branch("/other", "refs/heads/agent/y"),
		{Workspace: "/ws", Repo: "git", Kind: WorkingTag, Resource: "refs/tags/t", By: "human", Expires: now.Add(time.Hour)},
		{Workspace: "/ws", Repo: "git", Kind: WorkingCallPrefix + "push", Resource: "r", By: "human", Expires: now.Add(time.Hour)},
	} {
		if _, _, err := s.AddWorking(e); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.EndWorkingResource("/ws", "github.com/o/r", "refs/heads/gone", EndGone, WorkingBranch); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(s.Dir, "grants"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.Dir, "grants", "not-a-valid-name.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, _, err := InspectWorkingSetContext(context.Background(), s.Dir, "/ws")
	if err != nil || len(got) != 1 || got[0].Resource != "refs/heads/agent/x" {
		t.Fatalf("got %+v, %v (want only the lasting branch of /ws, and no read of grants/)", got, err)
	}
}

func TestEndWorkingResourceAuditsAtMostOnce(t *testing.T) {
	s, now := workingFixture(t)
	type auditedEvent struct {
		event, id, workspace, kind, resource, reason string
	}
	var events []auditedEvent
	s.Audit = func(_ context.Context, ev string, q Request, g Grant) error {
		events = append(events, auditedEvent{
			event:     ev,
			id:        g.ID,
			workspace: g.Workspace,
			kind:      g.Kind,
			resource:  g.Resource,
			reason:    g.EndReason,
		})
		return nil
	}
	pr, _, err := s.AddWorking(WorkingEntry{Workspace: "/ws", Repo: "github.com/o/r", Kind: WorkingPR, Resource: "#12", By: "human"})
	if err != nil {
		t.Fatal(err)
	}
	merge, _, err := s.AddWorking(WorkingEntry{Workspace: "/ws", Repo: "github.com/o/r", Kind: WorkingMerge, Resource: "#12", By: "human", Expires: now.Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if n, err := s.EndWorkingResource("/ws", "github.com/o/r", "#12", EndMerged, WorkingPR, WorkingMerge); err != nil || n != 2 {
		t.Fatalf("EndWorkingResource: n=%d err=%v", n, err)
	}
	// Repeating EndWorkingResource emits no duplicate working-set-ended events.
	if n, err := s.EndWorkingResource("/ws", "github.com/o/r", "#12", EndMerged, WorkingPR, WorkingMerge); err != nil || n != 0 {
		t.Fatalf("repeat EndWorkingResource: n=%d err=%v", n, err)
	}
	var ended []auditedEvent
	for _, ev := range events {
		if ev.event == "working-set-ended" {
			ended = append(ended, ev)
		}
	}
	want := map[string]auditedEvent{
		pr.ID:    {event: "working-set-ended", id: pr.ID, workspace: "/ws", kind: WorkingPR, resource: "#12", reason: EndMerged},
		merge.ID: {event: "working-set-ended", id: merge.ID, workspace: "/ws", kind: WorkingMerge, resource: "#12", reason: EndMerged},
	}
	if len(ended) != len(want) {
		t.Fatalf("working-set-ended events = %+v, want %+v", ended, want)
	}
	for _, got := range ended {
		w, ok := want[got.id]
		if !ok || got != w {
			t.Errorf("unexpected working-set-ended = %+v, want %+v", got, w)
		}
		delete(want, got.id)
	}
}
