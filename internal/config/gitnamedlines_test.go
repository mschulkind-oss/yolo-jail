package config

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
)

func gitNamedShippedBroker(t *testing.T) ScopeBroker {
	t.Helper()
	decl, err := loopholedecl.LoadDir(filepath.Join("..", "..", "packs", "git", "loopholes", "git-broker"))
	if err != nil {
		t.Fatal(err)
	}
	readable := readableBrokerDeclaration("git", "git-broker", *decl.Brokered, nil)
	return ScopeBroker{Source: decl.Brokered.Source, Label: "git-broker", RemoteHost: decl.Brokered.RemoteHost, Brokered: *decl.Brokered, Readable: &readable}
}

const gitNamedRemotes = "[remote \"origin\"]\n\turl = https://github.com/acme/app.git\n[remote \"upstream\"]\n\turl = https://github.com/acme/up.git\n"

func gitNamedCheck(t *testing.T, user, project string) *ScopeCheck {
	t.Helper()
	workspace := repoScopeWorkspace(t, user, gitNamedRemotes, project, "")
	read, err := ReadWorkspaceForGate(workspace)
	if err != nil {
		return &ScopeCheck{Fatal: err}
	}
	return NewScopeCheck(workspace, []ScopeBroker{gitNamedShippedBroker(t)}, read)
}

func gitNamedGrants(t *testing.T, check *ScopeCheck) []brokerscope.Grant {
	t.Helper()
	if check.Fatal != nil {
		t.Fatalf("unexpected fatal: %v", check.Fatal)
	}
	for _, s := range check.Sources {
		if s.Source == "git" {
			return s.Grants
		}
	}
	t.Fatalf("no git source in %+v", check.Sources)
	return nil
}

const gitNamedUser = "packs = [\"git\"]\n[allow.git]\nalways = [\"fetch\"]\non_request = [\"push\", \"push_tags\", \"new_branches\"]\n"

// A Git line under a name lowers on that name's identity and on no remote (GW-D76, GW-D77).
func TestGitLineUnderANameLowersOnItsIdentityOnly(t *testing.T) {
	project := "[repos.infra]\nrepo = \"github.com/acme/infra\"\n[repos.infra.requests]\npush = [\"main\"]\npush_tags = [\"v*\"]\nnew_branches = true\n"
	grants := gitNamedGrants(t, gitNamedCheck(t, gitNamedUser, project))
	for _, want := range []brokerscope.Grant{
		brokerscope.RefGrant("branch", "github.com/acme/infra", "main"),
		brokerscope.RefGrant("tag", "github.com/acme/infra", "v*"),
		brokerscope.Grant{Kind: "create-branch", Repo: "github.com/acme/infra"},
	} {
		if !containsGrant(grants, want) {
			t.Errorf("missing %s in %v", want.String(), grants)
		}
	}
	for _, g := range grants {
		if g.Kind == "read" || g.Repo == "github.com/acme/infra" {
			continue
		}
		t.Errorf("a named Git line leaked a grant onto another repository: %s", g.String())
	}
}

// [repos.origin.requests] Git lines mean origin alone, while [requests.git] still means every remote.
func TestGitLinesUnderOriginMeanOriginAlone(t *testing.T) {
	named := gitNamedGrants(t, gitNamedCheck(t, gitNamedUser, "[repos.origin.requests]\npush = [\"main\"]\n"))
	if !containsGrant(named, brokerscope.RefGrant("branch", "github.com/acme/app", "main")) {
		t.Fatalf("origin's line did not lower on origin: %v", named)
	}
	if containsGrant(named, brokerscope.RefGrant("branch", "github.com/acme/up", "main")) {
		t.Fatalf("origin's line reached upstream: %v", named)
	}
	every := gitNamedGrants(t, gitNamedCheck(t, gitNamedUser, "[requests.git]\npush = [\"main\"]\n"))
	for _, repo := range []string{"github.com/acme/app", "github.com/acme/up"} {
		if !containsGrant(every, brokerscope.RefGrant("branch", repo, "main")) {
			t.Errorf("[requests.git] push missing on %s: %v", repo, every)
		}
	}
}

// A named table with no repo line takes the clone's remote of that name.
func TestGitLineUnderARemoteNameLowersOnThatRemote(t *testing.T) {
	grants := gitNamedGrants(t, gitNamedCheck(t, gitNamedUser, "[repos.upstream.requests]\npush = [\"main\"]\n"))
	if !containsGrant(grants, brokerscope.RefGrant("branch", "github.com/acme/up", "main")) || containsGrant(grants, brokerscope.RefGrant("branch", "github.com/acme/app", "main")) {
		t.Fatalf("grants = %v", grants)
	}
}

// A `.git` subtable is refused with the direct form, and the old "not built yet" text is gone.
func TestGitSubtableUnderANameIsRefusedWithTheDirectForm(t *testing.T) {
	check := gitNamedCheck(t, gitNamedUser, "[repos.infra]\nrepo = \"github.com/acme/infra\"\n[repos.infra.requests.git]\npush = [\"main\"]\n")
	if check.Fatal == nil || strings.Contains(check.Fatal.Error(), "not built yet") || !strings.Contains(check.Fatal.Error(), "directly under [repos.infra.requests]") {
		t.Fatalf("fatal = %v", check.Fatal)
	}
}

// A user [repos.<name>.allow] holding Git's tokens meets a request by identity; a line above the
// ceiling is skipped and reported.
func TestUserNamedAllowTakesGitTokensAndMeetsRequestsByIdentity(t *testing.T) {
	user := "packs = [\"git\"]\n[allow.git]\nalways = [\"fetch\"]\n[repos.infra]\nrepo = \"github.com/acme/infra\"\n[repos.infra.allow]\nalways = [\"fetch\"]\non_request = [\"push\"]\n"
	project := "[repos.infra]\nrepo = \"github.com/acme/infra\"\n[repos.infra.requests]\npush = [\"main\"]\npush_tags = [\"v1\"]\n"
	check := gitNamedCheck(t, user, project)
	grants := gitNamedGrants(t, check)
	if !containsGrant(grants, brokerscope.RefGrant("branch", "github.com/acme/infra", "main")) {
		t.Fatalf("push under the user's named ceiling is missing: %v", grants)
	}
	if containsGrant(grants, brokerscope.RefGrant("tag", "github.com/acme/infra", "v1")) {
		t.Fatalf("push_tags above the ceiling lowered: %v", grants)
	}
	skipped := false
	for _, s := range brokeredSkippedRequests(check.ReadableInput.Requests) {
		skipped = skipped || s.Capability == "push_tags"
	}
	if !skipped {
		t.Fatalf("push_tags above the ceiling was not reported: %+v", check.ReadableInput.Requests)
	}
	// The ceiling names infra: a request for another name finds none.
	other := gitNamedGrants(t, gitNamedCheck(t, user, "[repos.upstream.requests]\npush = [\"main\"]\n"))
	if containsGrant(other, brokerscope.RefGrant("branch", "github.com/acme/up", "main")) {
		t.Fatalf("infra's ceiling admitted upstream: %v", other)
	}
}

// The gate shows a named Git line under the git broker's scope with its key and its file.
func TestGateShowsANamedGitLineWithItsKeyAndFile(t *testing.T) {
	project := "[repos.infra]\nrepo = \"github.com/acme/infra\"\n[repos.infra.requests]\npush = [\"main\"]\n"
	check := gitNamedCheck(t, gitNamedUser, project)
	if check.Fatal != nil {
		t.Fatal(check.Fatal)
	}
	var lines []string
	for _, s := range check.Sources {
		if s.Source == "git" {
			lines = sourceCardLines(s)
		}
	}
	joined := strings.Join(lines, "\n")
	for _, want := range []string{"github.com/acme/infra", "main", "repos.infra.requests.push", "yolo-jail.toml"} {
		if !strings.Contains(joined, want) {
			t.Errorf("gate grant block lacks %q:\n%s", want, joined)
		}
	}
	if strings.Contains(joined, "github.com/acme/app main") {
		t.Errorf("gate shows the named line on origin:\n%s", joined)
	}
}

// sourceCardLines is one source's typed change, every grant added, rendered as the gate shows it
// (FormatScopeChangeSet): the card's text lines, which name the grants and their notes.
func sourceCardLines(s ScopeSource) []string {
	cs := &ScopeChangeSet{Brokers: []BrokerScopeChange{brokerScopeChange(s, nil, nil, true, nil, nil, false, nil)}}
	var lines []string
	for _, l := range FormatScopeChangeSet(cs, ScopeFormatOptions{}) {
		lines = append(lines, l.Text)
	}
	return lines
}
