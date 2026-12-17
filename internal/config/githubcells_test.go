package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
)

func githubCellsShippedBroker(t *testing.T) ScopeBroker {
	t.Helper()
	dir := filepath.Join("..", "..", "packs", "github", "loopholes", "github-broker")
	decl, err := loopholedecl.LoadDir(dir)
	if err != nil {
		t.Fatalf("LoadDir(%s): %v", dir, err)
	}
	if decl.Brokered == nil || len(decl.Brokered.Cells) != 6 {
		t.Fatalf("shipped github-broker cells = %+v, want 6 cells", decl.Brokered)
	}
	readable := readableBrokerDeclaration("github", "github-broker", *decl.Brokered, nil)
	return ScopeBroker{
		Source:   decl.Brokered.Source,
		Label:    "github-broker",
		Brokered: *decl.Brokered,
		Readable: &readable,
	}
}

func githubCellsCheck(t *testing.T, userTOML, projectTOML, localTOML string) *ScopeCheck {
	t.Helper()
	workspace := repoScopeWorkspace(t, userTOML, "[remote \"origin\"]\n\turl = https://github.com/acme/app.git\n", projectTOML, localTOML)
	read, err := ReadWorkspaceForGate(workspace)
	if err != nil {
		return &ScopeCheck{Fatal: err}
	}
	broker := githubCellsShippedBroker(t)
	return NewScopeCheck(workspace, []ScopeBroker{broker}, read)
}

func TestGitHubCellsSchemaAndShippedManifest(t *testing.T) {
	broker := githubCellsShippedBroker(t)
	wantDefaults := map[string]bool{
		"comment_prs":    true,
		"comment_issues": true,
		"edit_prs":       true,
		"edit_issues":    true,
		"approve_prs":    false,
		"merge_prs":      false,
	}
	for _, c := range broker.Brokered.Cells {
		if want, ok := wantDefaults[c.Name]; !ok {
			t.Fatalf("unexpected cell %q", c.Name)
		} else if c.Default["working_set"] != want {
			t.Errorf("cell %q working_set default = %v, want %v", c.Name, c.Default["working_set"], want)
		}
	}

	rules := schemaKeyMap(ReadableSchemaKeys())
	for _, path := range []string{
		"requests.github.working_set",
		"requests.github.working_set.*",
		"requests.github.all",
		"requests.github.all.*",
		"repos.*.requests.github.working_set",
		"repos.*.requests.github.working_set.*",
		"repos.*.requests.github.all",
		"repos.*.requests.github.all.*",
	} {
		if _, ok := rules[path]; !ok {
			t.Errorf("ReadableSchemaKeys() missing %q", path)
		}
	}

	// Mixed boolean and string values parse through ReadWorkspaceForGate at both top level and repos.*.
	ws := t.TempDir()
	_ = os.MkdirAll(filepath.Join(ws, ".git"), 0o755)
	_ = os.WriteFile(filepath.Join(ws, ".git", "config"), []byte("[remote \"origin\"]\n\turl = https://github.com/acme/app.git\n"), 0o600)
	toml := `
[requests.github.working_set]
merge_prs = true
approve_prs = "ask"
[requests.github.all]
merge_prs = "ask"
approve_prs = false
[repos.infra]
repo = "github.com/acme/infra"
[repos.infra.requests.github.working_set]
merge_prs = true
[repos.infra.requests.github.all]
merge_prs = false
`
	if err := os.WriteFile(filepath.Join(ws, WorkspaceTOMLConfigName), []byte(toml), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadWorkspaceForGate(ws); err != nil {
		t.Fatalf("ReadWorkspaceForGate: %v", err)
	}
}

func TestGitHubCellsInvariantFiveFailingAndThreePassingPairs(t *testing.T) {
	user := "packs = [\"github\"]\n[allow.github]\non_request = [\"read\", \"all.merge_prs\", \"working_set.merge_prs\"]\n"

	// Five failing pairs (absent is read as "ask"; shipped defaults count).
	failing := []struct {
		name    string
		project string
		wantSub string
	}{
		{
			name:    "working_set false under all true",
			project: "[requests.github.working_set]\nmerge_prs = false\n[requests.github.all]\nmerge_prs = true\n",
			wantSub: "requests.github.all.merge_prs = true but working_set.merge_prs is not true",
		},
		{
			name:    "working_set ask under all true",
			project: "[requests.github.working_set]\nmerge_prs = \"ask\"\n[requests.github.all]\nmerge_prs = true\n",
			wantSub: "yolo request github working_set.merge_prs, or yolo request github all.merge_prs --ask",
		},
		{
			name:    "working_set absent under all true",
			project: "[requests.github.all]\nmerge_prs = true\n",
			wantSub: "requests.github.all.merge_prs = true but working_set.merge_prs is not true",
		},
		{
			name:    "working_set false under all ask",
			project: "[requests.github.working_set]\nmerge_prs = false\n[requests.github.all]\nmerge_prs = \"ask\"\n",
			wantSub: "requests.github.working_set.merge_prs = false but all.merge_prs is \"ask\"",
		},
		{
			name:    "working_set false under all absent (including shipped-default cell)",
			project: "[requests.github.working_set]\ncomment_prs = false\n",
			wantSub: "requests.github.working_set.comment_prs = false but all.comment_prs is absent (read as \"ask\")",
		},
	}
	for _, tc := range failing {
		t.Run("fail/"+tc.name, func(t *testing.T) {
			check := githubCellsCheck(t, user, tc.project, "")
			if check.Fatal == nil || !strings.Contains(check.Fatal.Error(), tc.wantSub) {
				t.Fatalf("got err=%v, want substring %q", check.Fatal, tc.wantSub)
			}
		})
	}

	// Passing pairs (including shipped default working_set.comment_issues = true with all.comment_issues = true).
	passing := []struct {
		name    string
		project string
	}{
		{"true over ask", "[requests.github.working_set]\nmerge_prs = true\n[requests.github.all]\nmerge_prs = \"ask\"\n"},
		{"ask over false", "[requests.github.working_set]\nmerge_prs = \"ask\"\n[requests.github.all]\nmerge_prs = false\n"},
		{"shipped default working_set true covers all true", "[requests.github.all]\ncomment_issues = true\n"},
	}
	for _, tc := range passing {
		t.Run("pass/"+tc.name, func(t *testing.T) {
			check := githubCellsCheck(t, user, tc.project, "")
			if check.Fatal != nil {
				t.Fatalf("unexpected fatal error: %v", check.Fatal)
			}
		})
	}

	// Per-repository pair under repos.<name>.requests.github.
	repoFail := "[repos.infra]\nrepo = \"github.com/acme/infra\"\n[repos.infra.requests.github.all]\nmerge_prs = true\n"
	check := githubCellsCheck(t, user, repoFail, "")
	if check.Fatal == nil || !strings.Contains(check.Fatal.Error(), "repos.infra.requests.github.all.merge_prs = true but working_set.merge_prs is not true") {
		t.Fatalf("repo pair invariant err = %v", check.Fatal)
	}
}

func TestGitHubCellsNakedVerbAsymmetryAndSBPReadAsk(t *testing.T) {
	user := "packs = [\"github\"]\n[allow.github]\nalways = [\"read\"]\n"

	// GW-D40: naked verb §5 text.
	check := githubCellsCheck(t, user, "[requests.github]\napprove = true\n", "")
	if check.Fatal == nil || !strings.Contains(check.Fatal.Error(), "requests.github.approve: there is no approve on its own. To approve any PR:") || !strings.Contains(check.Fatal.Error(), "yolo request github all.approve_prs") {
		t.Fatalf("naked verb err = %v", check.Fatal)
	}

	// GW-D40: *_any / *_own asymmetry.
	check = githubCellsCheck(t, user, "[requests.github]\ncomment_any = true\n", "")
	if check.Fatal == nil || !strings.Contains(check.Fatal.Error(), "there is no comment_any") || !strings.Contains(check.Fatal.Error(), "comment_issues") {
		t.Fatalf("asymmetry err = %v", check.Fatal)
	}

	// GW-D40 in allow.github.
	check = githubCellsCheck(t, "packs = [\"github\"]\n[allow.github]\non_request = [\"approve\"]\n", "", "")
	if check.Fatal == nil || !strings.Contains(check.Fatal.Error(), "there is no approve on its own") {
		t.Fatalf("allow naked verb err = %v", check.Fatal)
	}

	// SBP-D3: requests.github.read = "ask" stays accepted.
	check = githubCellsCheck(t, user, "[requests.github]\nread = \"ask\"\n", "")
	if check.Fatal != nil {
		t.Fatalf("requests.github.read = \"ask\" should stay accepted per SBP-D3, got: %v", check.Fatal)
	}
}

func TestGitHubCellsLocalOverProjectMergeAndLowering(t *testing.T) {
	// GW-D7: local merges over project per cell.
	// GW-D44: all.merge_prs in ceiling covers working_set.merge_prs.
	user := "packs = [\"github\"]\n[allow.github]\nalways = [\"read\", \"all.comment_issues\"]\non_request = [\"all.merge_prs\"]\n"
	project := "[requests.github.working_set]\nmerge_prs = \"ask\"\n[requests.github.all]\nmerge_prs = \"ask\"\n"
	local := "[requests.github.working_set]\nmerge_prs = true\n[requests.github.all]\napprove_prs = false\n"

	check := githubCellsCheck(t, user, project, local)
	if check.Fatal != nil {
		t.Fatalf("unexpected fatal: %v", check.Fatal)
	}
	if len(check.Sources) != 1 {
		t.Fatalf("sources = %#v, want 1", check.Sources)
	}
	grants := check.Sources[0].Grants
	wantGrants := []brokerscope.Grant{
		{Kind: brokerscope.KindCell, Repo: "github.com/acme/app", Cell: "working_set.merge_prs", Value: "true"},
		{Kind: brokerscope.KindCell, Repo: "github.com/acme/app", Cell: "all.merge_prs", Value: "ask"},
		{Kind: brokerscope.KindCell, Repo: "github.com/acme/app", Cell: "all.approve_prs", Value: "false"},
		{Kind: brokerscope.KindCell, Repo: "github.com/acme/app", Cell: "all.comment_issues", Value: "true"},
	}
	for _, want := range wantGrants {
		if !containsGrant(grants, want) {
			t.Errorf("missing lowered grant %s in %v", want.String(), grants)
		}
	}
	// Shipped defaults are NOT lowered when not written in config.
	if containsGrant(grants, brokerscope.Grant{Kind: brokerscope.KindCell, Repo: "github.com/acme/app", Cell: "working_set.comment_prs", Value: "true"}) {
		t.Errorf("shipped default working_set.comment_prs should not be lowered: %v", grants)
	}
}

func TestGitHubCellsNamedRepoLowersOnItsIdentityOnly(t *testing.T) {
	user := "packs = [\"github\"]\n[allow.github]\nalways = [\"read\"]\non_request = [\"all.comment_issues\"]\n"
	project := "[repos.infra]\nrepo = \"github.com/acme/infra\"\n[repos.infra.requests.github.all]\ncomment_issues = true\n"
	check := githubCellsCheck(t, user, project, "")
	if check.Fatal != nil {
		t.Fatalf("unexpected fatal: %v", check.Fatal)
	}
	grants := check.Sources[0].Grants
	want := brokerscope.Grant{Kind: brokerscope.KindCell, Repo: "github.com/acme/infra", Cell: "all.comment_issues", Value: "true"}
	if !containsGrant(grants, want) {
		t.Fatalf("missing named repo cell grant %s in %v", want.String(), grants)
	}
	if containsGrant(grants, brokerscope.Grant{Kind: brokerscope.KindCell, Repo: "github.com/acme/app", Cell: "all.comment_issues", Value: "true"}) {
		t.Fatalf("named repo cell leaked onto origin: %v", grants)
	}
}

func TestGitHubCellsTrueAboveCeilingIsSkippedAndReported(t *testing.T) {
	user := "packs = [\"github\"]\n[allow.github]\nalways = [\"read\"]\n"
	project := "[requests.github.working_set]\napprove_prs = true\n[requests.github.all]\napprove_prs = true\n"
	check := githubCellsCheck(t, user, project, "")
	if check.Fatal != nil {
		t.Fatalf("outside ceiling should skip, not fail: %v", check.Fatal)
	}
	var skipped []BrokeredSkippedRequest
	for _, s := range brokeredSkippedRequests(check.ReadableInput.Requests) {
		if s.Capability == "all.approve_prs" {
			skipped = append(skipped, s)
		}
	}
	if len(skipped) != 1 {
		t.Fatalf("skipped = %#v, want all.approve_prs", check.ReadableInput.Requests)
	}
	msg := brokeredSkippedRequestMessage(skipped[0])
	if !strings.Contains(msg, "asks to use github all.approve_prs,") || !strings.Contains(msg, "your config does not let projects ask for all.approve_prs") || !strings.Contains(msg, "yolo allow github on_request all.approve_prs") {
		t.Fatalf("unexpected yolo check skipped message:\n%s", msg)
	}
}

func TestGitHubCellsReviewRequestedTableLowersAndRespectsCeiling(t *testing.T) {
	user := "packs = [\"github\"]\n[allow.github]\nalways = [\"read\"]\non_request = [\"review_requested.comment_prs\", \"review_requested.edit_prs\"]\n"
	project := "[requests.github.review_requested]\ncomment_prs = true\nedit_prs = true\napprove_prs = true\n"
	check := githubCellsCheck(t, user, project, "")
	if check.Fatal != nil {
		t.Fatalf("unexpected fatal: %v", check.Fatal)
	}
	grants := check.Sources[0].Grants
	if !containsGrant(grants, brokerscope.Grant{Kind: brokerscope.KindCell, Repo: "github.com/acme/app", Cell: "review_requested.comment_prs", Value: "true"}) {
		t.Fatalf("missing review_requested.comment_prs grant in %v", grants)
	}
	if !containsGrant(grants, brokerscope.Grant{Kind: brokerscope.KindCell, Repo: "github.com/acme/app", Cell: "review_requested.edit_prs", Value: "true"}) {
		t.Fatalf("missing review_requested.edit_prs grant in %v", grants)
	}
	if containsGrant(grants, brokerscope.Grant{Kind: brokerscope.KindCell, Repo: "github.com/acme/app", Cell: "review_requested.approve_prs", Value: "true"}) {
		t.Fatalf("unallowed review_requested.approve_prs should not be granted: %v", grants)
	}
}

// Requesting both working_set.<cell> and all.<cell> above the ceiling advises only all.<cell>:
// the gate, yolo check and yolo config apply all print the same minimal allow commands.
func TestGitHubCellsWorkingSetOmittedWhenAllIsAdvised(t *testing.T) {
	user := "packs = [\"github\"]\n[allow.github]\nalways = [\"read\"]\n"
	project := "[requests.github.working_set]\napprove_prs = true\nmerge_prs = true\n[requests.github.all]\napprove_prs = true\nmerge_prs = true\n"
	check := githubCellsCheck(t, user, project, "")
	if check.Fatal != nil {
		t.Fatalf("outside ceiling should skip, not fail: %v", check.Fatal)
	}
	var caps []string
	for _, s := range brokeredSkippedRequests(check.ReadableInput.Requests) {
		caps = append(caps, s.Capability)
	}
	if strings.Join(caps, ",") != "all.approve_prs,all.merge_prs" {
		t.Fatalf("skipped capabilities = %v, want only all.approve_prs,all.merge_prs", caps)
	}
	for _, w := range BrokeredSkippedWarnings(check) {
		if strings.Contains(w, "working_set.") {
			t.Fatalf("warning advises working_set beside all:\n%s", w)
		}
	}
}

// Requesting working_set alone above the ceiling still advises working_set.
func TestGitHubCellsWorkingSetAloneStillAdvised(t *testing.T) {
	user := "packs = [\"github\"]\n[allow.github]\nalways = [\"read\"]\n"
	project := "[requests.github.working_set]\napprove_prs = true\n"
	check := githubCellsCheck(t, user, project, "")
	var caps []string
	for _, s := range brokeredSkippedRequests(check.ReadableInput.Requests) {
		caps = append(caps, s.Capability)
	}
	if strings.Join(caps, ",") != "working_set.approve_prs" {
		t.Fatalf("skipped capabilities = %v, want working_set.approve_prs", caps)
	}
}
