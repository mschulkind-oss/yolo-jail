package gitbroker

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
	"github.com/mschulkind-oss/yolo-jail/internal/gitproto"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// pushProposalForNotes is the fixture's approved remote with one fast-forward-shaped command, the
// same proposal TestGitAccessPushAskNeverSendsCommands files.
func pushProposalForNotes(t *testing.T, f *fixture) gitproto.PushProposal {
	t.Helper()
	old := f.upstreamRef("refs/heads/main")
	f.commit("proposal")
	head := mustGit(t, f.ws, "rev-parse", "HEAD")
	return gitproto.PushProposal{Service: serviceReceivePack, URL: f.broker.bound.Repos[0],
		Commands: []gitproto.Command{{Old: old, New: head, Ref: "refs/heads/main"}}, PushOptions: []string{}}
}

// notesOf joins the prediction's notes so a test can look for the reason a call names.
func notesOf(a map[string]any) string {
	var out []string
	if list, ok := a["notes"].([]any); ok {
		for _, n := range list {
			if s, ok := n.(string); ok {
				out = append(out, s)
			}
		}
	}
	return strings.Join(out, "\n")
}

// A user config yolo cannot read withholds standing authority, and the prediction says why and
// names the host step, rather than only "one or more refs need approval".
func TestGitAccessPushPredictionNamesUnreadableAllowGit(t *testing.T) {
	f := newFixture(t, "tee")
	p := pushProposalForNotes(t, f)
	writeUserConfig(t, `{"allow": "not a table"}`)

	a := hostProposal(t, f, "evaluate", p)
	if a["verdict"] != "asks" {
		t.Fatalf("evaluate: %+v", a)
	}
	authority, _ := a["authority_error"].(string)
	if !strings.Contains(authority, "allow") {
		t.Fatalf("authority_error = %q, want the read error; prediction %+v", authority, a)
	}
	if !strings.Contains(a["rule"].(string), "withheld") {
		t.Fatalf("rule does not say authority is withheld: %q", a["rule"])
	}
	next, _ := json.Marshal(a["next"])
	if !strings.Contains(string(next), "yolo check") || !strings.Contains(string(next), "yolo stop") {
		t.Fatalf("next does not name the host step: %s", next)
	}
	if !strings.Contains(notesOf(a), "allow.git") {
		t.Fatalf("notes do not name the withheld permission: %q", notesOf(a))
	}
}

// A user config with no allow.git ceiling is not an error: the prediction carries the note that
// names the missing ceiling, and no authority_error.
func TestGitAccessPushPredictionNamesMissingAllowGitCeiling(t *testing.T) {
	// A branch grant in the workspace that the user config's allow.git does not name: the
	// ceiling is what withholds it, and the note says so.
	repo, err := gitproto.Identity(origin)
	if err != nil {
		t.Fatal(err)
	}
	f := newFixtureOpts(t, fixtureOpts{sshBody: "tee", grants: []brokerscope.Grant{{Kind: grantBranch, Repo: repo, Branch: "main"}}})
	p := pushProposalForNotes(t, f)

	a := hostProposal(t, f, "evaluate", p)
	if a["verdict"] != "asks" {
		t.Fatalf("evaluate: %+v", a)
	}
	if _, ok := a["authority_error"]; ok {
		t.Fatalf("a missing ceiling is not an unreadable config: %+v", a)
	}
	if !strings.Contains(notesOf(a), "does not allow") || !strings.Contains(notesOf(a), "allow.git") {
		t.Fatalf("notes do not name the missing ceiling: %q", notesOf(a))
	}
}

// A selected pack the pack store lacks costs no grant, but the push's prediction carries the
// note that names it and the next step, rather than dropping it.
func TestGitAccessPushPredictionCarriesSkippedPackNote(t *testing.T) {
	f := newFixture(t, "tee")
	p := pushProposalForNotes(t, f)
	body := "packs = ['git', 'rem/absent']\n\n[pack_sources.rem]\ngit = 'file:///nonexistent/yolo-test-remote'\nref = '0000000000000000000000000000000000000000'\n\n[allow.git]\nalways = ['fetch']\non_request = ['push']\n"
	if err := os.Remove(paths.UserConfigPath()); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(paths.UserConfigPath()), paths.UserConfigTOMLName), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	a := hostProposal(t, f, "evaluate", p)
	if a["verdict"] != "asks" {
		t.Fatalf("evaluate: %+v", a)
	}
	if !strings.Contains(notesOf(a), "rem/absent") {
		t.Fatalf("skipped pack note missing from prediction: %q; prediction %+v", notesOf(a), a)
	}
}

// A refusal the same unreadable user config accompanies is not an "asks": the prediction still
// carries authority_error and names the host step first. A denied push's cooldown is such a
// refusal, reached after the authority read.
func TestGitAccessPushRefusalWithUnreadableAllowGitNamesHostStep(t *testing.T) {
	f := newFixture(t, "tee")
	p := pushProposalForNotes(t, f)
	filed := hostProposal(t, f, "ask", p)
	id, ok := filed["request_id"].(string)
	if !ok {
		t.Fatalf("not filed: %+v", filed)
	}
	if _, err := ApprovalStore().Decide(id, "pending", brokerstore.Decision{Deny: true}); err != nil {
		t.Fatal(err)
	}
	writeUserConfig(t, `{"allow": "not a table"}`)

	a := hostProposal(t, f, "evaluate", p)
	if a["verdict"] != "refused" {
		t.Fatalf("evaluate: %+v", a)
	}
	if authority, _ := a["authority_error"].(string); !strings.Contains(authority, "allow") {
		t.Fatalf("authority_error = %q; prediction %+v", authority, a)
	}
	next, _ := json.Marshal(a["next"])
	if !strings.Contains(string(next), "yolo check") || !strings.Contains(string(next), "yolo stop") {
		t.Fatalf("next does not name the host step on a refusal: %s", next)
	}
}
