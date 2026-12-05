package ghbroker

import (
	"context"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
)

// cellresolution_test.go pins docs/design/github-write-scopes.md §4's steps through serveGH,
// with the cells in the scope file as the config lowers them (GW-D81): the table is picked
// first with no fallback (GW-D57), false refuses and files nothing, "ask" asks, true runs, an
// absent cell asks, and the stops are §5's rows.

// withCells gives the bound scope file the cell lines, beside its read grants, as the launch's
// lowering writes them.
func withCells(t *testing.T, b *Broker, cells ...[2]string) {
	t.Helper()
	grants := append([]brokerscope.Grant(nil), readAll...)
	for _, c := range cells {
		grants = append(grants, brokerscope.Grant{Kind: brokerscope.KindCell, Repo: "github.com/o/r", Cell: c[0], Value: c[1]})
	}
	if err := brokerscope.ReplaceScopeContext(context.Background(), b.authority.path, b.authority.scope, b.authority.scope.Repos, grants); err != nil {
		t.Fatal(err)
	}
}

func addMember(t *testing.T, b *Broker, kind, resource string) {
	t.Helper()
	if _, _, err := b.store.AddWorking(brokerstore.WorkingEntry{Workspace: b.workspace, Repo: "github.com/o/r", Kind: kind, Resource: resource, By: GrantCreatePR}); err != nil {
		t.Fatal(err)
	}
}

// Steps 2 and 3: a working-set item reads working_set alone. An all.approve_prs that runs does
// not reach it (GW-D57), and the stop names the working-set cell and the verbs that grant it.
func TestAWorkingSetItemReadsOnlyTheWorkingSetTable(t *testing.T) {
	b, gh := workingSetBroker(t)
	addMember(t, b, brokerstore.WorkingPR, "#7")
	withCells(t, b, [2]string{"all.approve_prs", "true"}, [2]string{"all.merge_prs", "true"})
	for _, argv := range [][]string{{"pr", "review", "7", "--approve"}, {"pr", "merge", "7", "--squash"}} {
		code, msg := serveGH(b, argv...)
		if code != ExitTempFail || gh.writes() != 0 {
			t.Fatalf("%v: all.* ran a working-set item: code %d, writes %d: %s", argv, code, gh.writes(), msg)
		}
	}
	_, msg := serveGH(b, "pr", "review", "7", "--approve")
	for _, want := range []string{"approving PR o/r#7 needs the human's approval here: working_set.approve_prs is not granted",
		"yolo allow github on_request working_set.approve_prs", "yolo request github working_set.approve_prs"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("the stop lacks %q: %s", want, msg)
		}
	}
	if len(pending(t, b)) == 0 {
		t.Fatal("an absent cell filed no request")
	}
}

// Steps 2 and 3, the other way: a working_set cell that runs does not reach an item outside the
// set, which reads all alone; the stop says to add the item.
func TestAnItemOutsideTheWorkingSetReadsOnlyTheAllTable(t *testing.T) {
	b, gh := workingSetBroker(t)
	withCells(t, b, [2]string{"working_set.approve_prs", "true"})
	code, msg := serveGH(b, "pr", "review", "40", "--approve")
	if code != ExitTempFail || gh.writes() != 0 {
		t.Fatalf("working_set ran an item outside the set: code %d, writes %d: %s", code, gh.writes(), msg)
	}
	for _, want := range []string{"approving PR o/r#40 needs the human's approval here: this workspace did not create it, and all.approve_prs is not granted",
		"yolo request github working-set 40"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("the stop lacks %q: %s", want, msg)
		}
	}
	// The shipped defaults are the working set's own: comments outside it still ask.
	if code, _ := serveGH(b, "pr", "comment", "40", "--body", "x"); code != ExitTempFail || gh.writes() != 0 {
		t.Fatalf("a shipped working_set default ran an outside comment: code %d", code)
	}
}

// Step 3, true: a working-set cell that runs, and an all cell that runs outside the set, each
// audited with its cell.
func TestATrueCellRunsAndIsAuditedWithItsPath(t *testing.T) {
	b, gh := workingSetBroker(t)
	gh.issue = false
	addMember(t, b, brokerstore.WorkingPR, "#7")
	withCells(t, b, [2]string{"working_set.approve_prs", "true"}, [2]string{"all.comment_prs", "true"}, [2]string{"all.merge_prs", "true"})
	if code, msg := serveGH(b, "pr", "review", "7", "--approve"); code != 0 || gh.writes() != 1 {
		t.Fatalf("working_set.approve_prs = true: code %d, writes %d: %s", code, gh.writes(), msg)
	}
	if ev := lastAudit(t); ev.Set != setWorkingSet || ev.Cell != "working_set.approve_prs" {
		t.Fatalf("audited as %+v", ev)
	}
	if code, msg := serveGH(b, "pr", "comment", "40", "--body", "x"); code != 0 || gh.writes() != 2 {
		t.Fatalf("all.comment_prs = true on an outside PR: code %d, writes %d: %s", code, gh.writes(), msg)
	}
	if ev := lastAudit(t); ev.Set != setCell || ev.Cell != "all.comment_prs" || ev.Grant != "all.comment_prs" {
		t.Fatalf("audited as %+v", ev)
	}
	if len(pending(t, b)) != 0 {
		t.Fatal("a cell that runs filed a request")
	}
	// Merging an outside PR under all.merge_prs runs; no entry exists to end.
	if code, msg := serveGH(b, "pr", "merge", "41", "--squash"); code != 0 || gh.writes() != 3 {
		t.Fatalf("all.merge_prs = true: code %d, writes %d: %s", code, gh.writes(), msg)
	}
	// A working-set PR under working_set.merge_prs = true runs and leaves the set.
	withCells(t, b, [2]string{"working_set.merge_prs", "true"})
	if code, msg := serveGH(b, "pr", "merge", "7", "--squash"); code != 0 || gh.writes() != 4 {
		t.Fatalf("working_set.merge_prs = true: code %d, writes %d: %s", code, gh.writes(), msg)
	}
	if ev := lastAudit(t); ev.Cell != "working_set.merge_prs" {
		t.Fatalf("the merge audited with cell %q", ev.Cell)
	}
	if _, live, err := b.store.LiveWorkingKind(b.workspace, "github.com/o/r", "#7", brokerstore.WorkingPR); err != nil || live {
		t.Fatalf("a merged PR stayed in the working set: %v %v", live, err)
	}
}

// Step 1: an issue's number reads through the item, so an `all` issue cell governs a REST
// comment whose path does not say PR or issue.
func TestAnAllIssueCellIsReadFromTheItem(t *testing.T) {
	b, gh := workingSetBroker(t)
	gh.issue = true
	withCells(t, b, [2]string{"all.comment_issues", "true"})
	if code, msg := serveGH(b, "api", "-X", "POST", "repos/o/r/issues/70/comments", "-f", "body=x"); code != 0 || gh.writes() != 1 {
		t.Fatalf("all.comment_issues on an issue: code %d, writes %d: %s", code, gh.writes(), msg)
	}
	if ev := lastAudit(t); ev.Cell != "all.comment_issues" {
		t.Fatalf("audited as %+v", ev)
	}
	// The same path on a PR is a comment_prs write, which the file does not hold.
	gh.issue = false
	if code, _ := serveGH(b, "api", "-X", "POST", "repos/o/r/issues/71/comments", "-f", "body=x"); code != ExitTempFail || gh.writes() != 1 {
		t.Fatalf("an issues/ comment on a PR ran under an issue cell: code %d", code)
	}
}

// Step 3, false: refused, nothing filed, the line to remove named. It holds against a
// working-set member's shipped default and a timed answer alike.
func TestAFalseCellRefusesWithoutFilingARequest(t *testing.T) {
	b, gh := workingSetBroker(t)
	addMember(t, b, brokerstore.WorkingPR, "#7")
	withCells(t, b, [2]string{"working_set.comment_prs", "false"}, [2]string{"all.approve_prs", "false"})
	code, msg := serveGH(b, "pr", "comment", "7", "--body", "x")
	if code != ExitNoPerm || gh.writes() != 0 || len(pending(t, b)) != 0 {
		t.Fatalf("a false cell: code %d, writes %d, pending %d: %s", code, gh.writes(), len(pending(t, b)), msg)
	}
	for _, want := range []string{"commenting on PR o/r#7 is refused here", "sets requests.github.working_set.comment_prs = false",
		"yolo config unset requests.github.working_set.comment_prs --project"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("the refusal lacks %q: %s", want, msg)
		}
	}
	code, msg = serveGH(b, "pr", "review", "40", "--approve")
	if code != ExitNoPerm || len(pending(t, b)) != 0 || !strings.Contains(msg, "approving PR o/r#40 is refused here") ||
		!strings.Contains(msg, "yolo config unset requests.github.all.approve_prs --project") {
		t.Fatalf("all.approve_prs = false: code %d, pending %d: %s", code, len(pending(t, b)), msg)
	}
}

// Step 3, "ask": asks whatever the shipped default says, and the stop names the line.
func TestAnAskCellAsksAndNamesItsLine(t *testing.T) {
	b, gh := workingSetBroker(t)
	addMember(t, b, brokerstore.WorkingPR, "#7")
	withCells(t, b, [2]string{"working_set.comment_prs", "ask"})
	code, msg := serveGH(b, "pr", "comment", "7", "--body", "x")
	if code != ExitTempFail || gh.writes() != 0 || len(pending(t, b)) != 1 {
		t.Fatalf("an ask cell: code %d, writes %d, pending %d: %s", code, gh.writes(), len(pending(t, b)), msg)
	}
	for _, want := range []string{`commenting on PR o/r#7 needs the human's approval here:`, `sets requests.github.working_set.comment_prs = "ask"`,
		"yolo config unset requests.github.working_set.comment_prs --project"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("the stop lacks %q: %s", want, msg)
		}
	}
	// The sibling shipped default still runs: the line is per cell.
	if code, msg := serveGH(b, "pr", "edit", "7", "--title", "y"); code != 0 || gh.writes() != 1 {
		t.Fatalf("edit_prs beside an ask comment_prs: code %d, writes %d: %s", code, gh.writes(), msg)
	}
}

// Step 3, absent: with no line and nothing from `always` (which the config lowers as a true
// cell), a write asks, a write on a repository with no cell at all included (§4's last case).
// The most restrictive of two lines for one cell governs.
func TestAnAbsentCellAsksAndTheMostRestrictiveLineWins(t *testing.T) {
	b, gh := workingSetBroker(t)
	if code, _ := serveGH(b, "issue", "comment", "70", "--body", "x"); code != ExitTempFail || gh.writes() != 0 {
		t.Fatalf("an absent cell ran: code %d", code)
	}
	withCells(t, b, [2]string{"all.comment_issues", "true"}, [2]string{"all.comment_issues", "ask"})
	if code, _ := serveGH(b, "issue", "comment", "70", "--body", "x"); code != ExitTempFail || gh.writes() != 0 {
		t.Fatalf("true beside ask ran: code %d", code)
	}
	// A line for another repository reaches nothing here.
	other := append([]brokerscope.Grant(nil), readAll...)
	other = append(other, brokerscope.Grant{Kind: brokerscope.KindCell, Repo: "github.com/o/other", Cell: "all.comment_issues", Value: "true"})
	if err := brokerscope.ReplaceScopeContext(context.Background(), b.authority.path, b.authority.scope, b.authority.scope.Repos, other); err != nil {
		t.Fatal(err)
	}
	if code, _ := serveGH(b, "issue", "comment", "70", "--body", "x"); code != ExitTempFail || gh.writes() != 0 {
		t.Fatalf("another repository's cell ran here: code %d", code)
	}
}

// §4: the broker reads the live scope file at each write, so a `yolo config apply` that
// changes a cell reaches the next write with no restart.
func TestACellReadsTheLiveScopeFile(t *testing.T) {
	b, gh := workingSetBroker(t)
	addMember(t, b, brokerstore.WorkingPR, "#7")
	if code, _ := serveGH(b, "pr", "comment", "7", "--body", "x"); code != 0 || gh.writes() != 1 {
		t.Fatalf("the shipped default did not run: code %d", code)
	}
	withCells(t, b, [2]string{"working_set.comment_prs", "false"})
	if code, _ := serveGH(b, "pr", "comment", "7", "--body", "x"); code != ExitNoPerm || gh.writes() != 1 {
		t.Fatalf("a cell set false after the first write did not refuse: code %d", code)
	}
	withCells(t, b)
	if code, _ := serveGH(b, "pr", "comment", "7", "--body", "x"); code != 0 || gh.writes() != 2 {
		t.Fatalf("the cell removed again did not fall back to the shipped default: code %d", code)
	}
}
