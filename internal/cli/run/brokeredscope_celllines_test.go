package run

import (
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
)

func testCells() []loopholedecl.CallBrokerCell {
	both := []string{"working_set", "all"}
	shipped := map[string]bool{"working_set": true}
	return []loopholedecl.CallBrokerCell{
		{Name: "comment_prs", Tables: both, Default: shipped},
		{Name: "edit_issues", Tables: both, Default: shipped},
		{Name: "approve_prs", Tables: both},
		{Name: "merge_prs", Tables: both},
	}
}

// TestCellLaunchLinesOnePerRepositoryNamingWhatRunsAndAsks pins GW-D13's disclosure
// (github-write-scopes.md §5): the cells that run, with shipped defaults marked, and the cells that ask.
func TestCellLaunchLinesOnePerRepositoryNamingWhatRunsAndAsks(t *testing.T) {
	cell := func(repo, path, value string) brokerscope.Grant {
		return brokerscope.Grant{Kind: brokerscope.KindCell, Repo: repo, Cell: path, Value: value}
	}
	grants := []brokerscope.Grant{
		{Kind: brokerscope.KindRead, Repo: "github.com/acme/app"},
		{Kind: "create-pr", Repo: "github.com/acme/app"},
		cell("github.com/acme/app", "working_set.merge_prs", "true"),
		cell("github.com/acme/app", "all.comment_prs", "ask"),
		cell("github.com/acme/app", "all.approve_prs", "false"),
		cell("github.com/acme/infra", "all.edit_issues", "true"),
	}
	repos := []config.ScopeRepo{
		{Repo: "github.com/acme/app", Sources: []string{"origin"}},
		{Repo: "github.com/acme/infra", Sources: []string{"repos.infra"}},
		{Repo: "github.com/mschulkind/dotfiles", Sources: []string{"repos.dotfiles"}},
	}
	got := cellLaunchLines("github-broker", testCells(), repos, grants)
	want := []string{
		"github-broker: github.com/acme/app (origin): create-pr; working set: comment_prs runs (shipped default), edit_issues runs (shipped default), approve_prs asks, merge_prs runs; all: comment_prs asks, approve_prs is refused; every other write asks",
		"github-broker: github.com/acme/infra (repos.infra): working set: comment_prs runs (shipped default), edit_issues runs (shipped default), approve_prs asks, merge_prs asks; all: edit_issues runs; every other write asks",
		"github-broker: github.com/mschulkind/dotfiles (repos.dotfiles): working set: comment_prs runs (shipped default), edit_issues runs (shipped default), approve_prs asks, merge_prs asks; every other write asks",
	}
	if len(got) != len(want) {
		t.Fatalf("got %d lines, want %d:\n%s", len(got), len(want), strings.Join(got, "\n"))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("line %d:\n got %s\nwant %s", i, got[i], want[i])
		}
	}
}

func TestCellLaunchLinesTakeTheMostRestrictiveValueAndSkipSourcesWithoutCells(t *testing.T) {
	grants := []brokerscope.Grant{
		{Kind: brokerscope.KindCell, Repo: "github.com/acme/app", Cell: "working_set.merge_prs", Value: "true"},
		{Kind: brokerscope.KindCell, Repo: "github.com/acme/app", Cell: "working_set.merge_prs", Value: "ask"},
	}
	repos := []config.ScopeRepo{{Repo: "github.com/acme/app", Sources: []string{"origin"}}}
	got := cellLaunchLines("github-broker", testCells(), repos, grants)
	if len(got) != 1 || !strings.Contains(got[0], "merge_prs asks") || strings.Contains(got[0], "merge_prs runs") {
		t.Errorf("most restrictive value must win: %v", got)
	}
	if lines := cellLaunchLines("other", nil, repos, grants); lines != nil {
		t.Errorf("a source with no cells discloses none: %v", lines)
	}
}

// TestALaunchDisclosesTheCellsThatRunAndAsk pins the call site: the spawn's disclosure carries
// GW-D13's line for a source that declares cells, beside the scope it already names. The fixture's
// legacy manifest cannot declare cells, so the loaded loophole is given the shipped github shape.
func TestALaunchDisclosesTheCellsThatRunAndAsk(t *testing.T) {
	o, buf, _ := brokeredFixture(t)
	o.AcceptConfigChanges = true
	if !o.checkConfigChanges(gbOn(), "podman") {
		t.Fatalf("an accepted gate refused:\n%s", buf.String())
	}
	lps := o.brokeredToStart("podman", gbOn())
	if len(lps) != 1 {
		t.Fatalf("brokered loopholes = %d", len(lps))
	}
	lps[0].Brokered.Cells = testCells()
	o.writeScopeFiles("yolo-brokered-cells", lps)
	t.Cleanup(func() { o.removeScopeFile(lps[0].Name) })
	for _, part := range []string{"gb: o/r", "working set: comment_prs runs (shipped default), edit_issues runs (shipped default), approve_prs asks, merge_prs asks", "every other write asks"} {
		if !strings.Contains(buf.String(), part) {
			t.Errorf("the launch did not disclose %q:\n%s", part, buf.String())
		}
	}
}
