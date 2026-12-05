package config

import (
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
)

// TestCellGateNoteWords pins the gate's plain-words line for each value of a cell
// (github-write-scopes.md §1, §5), including OQ-GW5's auto-merge sentences.
func TestCellGateNoteWords(t *testing.T) {
	cell := func(path, value string) brokerscope.Grant {
		return brokerscope.Grant{Kind: brokerscope.KindCell, Repo: "github.com/acme/app", Cell: path, Value: value}
	}
	for _, tc := range []struct {
		g    brokerscope.Grant
		want string
	}{
		{cell("working_set.approve_prs", "true"), "may approve PRs among the items the agent created unasked; an approval can complete an auto-merge a human armed and, where branch protection requires a review, is that review"},
		{cell("all.edit_prs", "true"), "may edit PRs anywhere in the repository unasked; readying a draft can complete an auto-merge a human armed"},
		{cell("working_set.merge_prs", "true"), "may merge PRs among the items the agent created unasked"},
		{cell("all.comment_issues", "ask"), "comment on issues anywhere in the repository asks each time"},
		{cell("all.approve_prs", "false"), "approve PRs anywhere in the repository is refused"},
		{brokerscope.Grant{Kind: brokerscope.KindRead, Repo: "github.com/acme/app"}, ""},
	} {
		if got := CellGateNote(tc.g); got != tc.want {
			t.Errorf("CellGateNote(%s) = %q, want %q", tc.g.String(), got, tc.want)
		}
	}
	// An ask or a refusal does not claim an approval can complete anything.
	if got := CellGateNote(cell("all.approve_prs", "ask")); strings.Contains(got, "auto-merge") {
		t.Errorf("an asking approval must not carry the auto-merge sentence: %q", got)
	}
}

// TestProduceReadableGateInputRendersCellGateLines proves the producer attaches the lines to
// the grants it emits, and that the gate's grant block shows them.
func TestProduceReadableGateInputRendersCellGateLines(t *testing.T) {
	user := "packs = [\"github\"]\n[allow.github]\nalways = [\"read\"]\non_request = [\"working_set.approve_prs\", \"all.approve_prs\", \"all.edit_prs\", \"working_set.edit_prs\"]\n"
	project := "[requests.github.working_set]\napprove_prs = true\n[requests.github.all]\napprove_prs = true\nedit_prs = true\ncomment_prs = \"ask\"\n"
	check := githubCellsCheck(t, user, project, "")
	if check.Fatal != nil {
		t.Fatalf("unexpected fatal: %v", check.Fatal)
	}
	var gate *ReadableGateSource
	for i := range check.ReadableInput.Sources {
		gate = &check.ReadableInput.Sources[i]
	}
	if gate == nil {
		t.Fatalf("no gate source in %#v", check.ReadableInput)
	}
	key := brokerscope.Grant{Kind: brokerscope.KindCell, Repo: "github.com/acme/app", Cell: "working_set.approve_prs", Value: "true"}.String()
	if got := gate.GrantNotes[key]; !strings.Contains(got, "an approval can complete an auto-merge a human armed") {
		t.Errorf("producer note for %s = %q", key, got)
	}
	askKey := brokerscope.Grant{Kind: brokerscope.KindCell, Repo: "github.com/acme/app", Cell: "all.comment_prs", Value: "ask"}.String()
	if got := gate.GrantNotes[askKey]; got != "comment on PRs anywhere in the repository asks each time" {
		t.Errorf("producer note for %s = %q", askKey, got)
	}
	lines, _, _ := grantBlock(check.Sources[0], nil)
	joined := strings.Join(lines, "\n")
	for _, want := range []string{
		"cell github.com/acme/app working_set.approve_prs=true",
		"may approve PRs among the items the agent created unasked; an approval can complete an auto-merge a human armed",
		"may edit PRs anywhere in the repository unasked; readying a draft can complete an auto-merge a human armed",
		"comment on PRs anywhere in the repository asks each time",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("gate grant block lacks %q:\n%s", want, joined)
		}
	}
}
