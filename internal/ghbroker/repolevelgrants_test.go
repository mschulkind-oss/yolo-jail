package ghbroker

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
)

type repoGrantFake struct {
	mu      sync.Mutex
	ran     [][]string
	apiJSON map[string]string
	boards  string
}

func (f *repoGrantFake) execute(_ context.Context, argv []string, _ []byte, out, _ func([]byte)) RunResult {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ran = append(f.ran, append([]string(nil), argv...))
	if len(argv) == 2 && argv[0] == "api" {
		if body, ok := f.apiJSON[argv[1]]; ok {
			out([]byte(body))
			return RunResult{}
		}
		return RunResult{Exit: 1}
	}
	if len(argv) >= 2 && argv[0] == "project" && argv[1] == "list" && f.boards != "" {
		out([]byte(f.boards))
		return RunResult{Exit: 0}
	}
	return RunResult{}
}

func (f *repoGrantFake) writes() [][]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out [][]string
	for _, a := range f.ran {
		if (len(a) == 2 && a[0] == "api") || (len(a) >= 2 && a[0] == "project" && a[1] == "list") {
			continue
		}
		out = append(out, a)
	}
	return out
}

func repoLevelBroker(t *testing.T, gh *repoGrantFake, grants []brokerscope.Grant, onRequest string) *Broker {
	t.Helper()
	b, _ := windowFixture(t)
	grantRuns(t, b, onRequest, grants...)
	b.execute = gh.execute
	return b
}

func TestDispatchRefsWidensRunsToMatchingBranchesOnly(t *testing.T) {
	gh := &repoGrantFake{
		apiJSON: map[string]string{"repos/o/r": `{"default_branch":"main"}`},
	}
	b := repoLevelBroker(t, gh, []brokerscope.Grant{
		{Kind: brokerscope.KindRead, Repo: "github.com/o/r"},
		{Kind: GrantRuns, Repo: "github.com/o/r", Workflow: "nightly.yml"},
		{Kind: GrantDispatchRefs, Repo: "github.com/o/r", Branch: "release/*"},
	}, "'runs', 'dispatch_refs'")

	// Matching branch is covered and pinned to refs/heads/<branch>.
	if code, msg := serveGH(b, "workflow", "run", "nightly.yml", "--ref", "release/v1"); code != 0 {
		t.Fatalf("matching dispatch_refs failed: code %d: %s", code, msg)
	}
	if writes := gh.writes(); len(writes) != 1 || !slices.Equal(writes[0], []string{"workflow", "run", "--repo=o/r", "--ref=refs/heads/release/v1", "nightly.yml"}) {
		t.Fatalf("writes = %v, want pinned --ref=refs/heads/release/v1", writes)
	}

	// Non-matching branch asks.
	if code, _ := serveGH(b, "workflow", "run", "nightly.yml", "--ref", "feature/x"); code != ExitTempFail {
		t.Fatalf("non-matching branch = %d, want ExitTempFail", code)
	}

	// Tag ref is never covered even under dispatch_refs = ["*"].
	bStar := repoLevelBroker(t, gh, []brokerscope.Grant{
		{Kind: brokerscope.KindRead, Repo: "github.com/o/r"},
		{Kind: GrantRuns, Repo: "github.com/o/r", Workflow: "nightly.yml"},
		{Kind: GrantDispatchRefs, Repo: "github.com/o/r", Branch: "*"},
	}, "'runs', 'dispatch_refs'")
	if code, _ := serveGH(bStar, "workflow", "run", "nightly.yml", "--ref", "refs/tags/v1.0"); code != ExitTempFail {
		t.Fatalf("tag ref under dispatch_refs = %d, want ExitTempFail", code)
	}

	// dispatch_refs alone (without runs) covers nothing.
	bAlone := repoLevelBroker(t, gh, []brokerscope.Grant{
		{Kind: brokerscope.KindRead, Repo: "github.com/o/r"},
		{Kind: GrantDispatchRefs, Repo: "github.com/o/r", Branch: "*"},
	}, "'runs', 'dispatch_refs'")
	if code, _ := serveGH(bAlone, "workflow", "run", "nightly.yml", "--ref", "release/v1"); code != ExitTempFail {
		t.Fatalf("dispatch_refs alone = %d, want ExitTempFail", code)
	}
}

func TestApproveForkRunsCoversForkRunsOnly(t *testing.T) {
	gh := &repoGrantFake{
		apiJSON: map[string]string{
			"repos/o/r/actions/runs/100": `{"id":100,"triggering_actor":{"login":"octocat"},"head_repository":{"full_name":"octocat/r"}}`,
			"repos/o/r/actions/runs/101": `{"id":101,"triggering_actor":{"login":"octocat"},"head_repository":{"full_name":"o/r"}}`,
		},
	}
	b := repoLevelBroker(t, gh, []brokerscope.Grant{
		{Kind: brokerscope.KindRead, Repo: "github.com/o/r"},
		{Kind: GrantApproveForkRuns, Repo: "github.com/o/r", Actor: "octocat"},
	}, "'approve_runs', 'approve_fork_runs'")

	// Fork run by granted actor runs unasked.
	if code, msg := serveGH(b, "api", "-X", "POST", "repos/o/r/actions/runs/100/approve"); code != 0 {
		t.Fatalf("fork run approval failed: code %d: %s", code, msg)
	}
	if len(gh.writes()) != 1 {
		t.Fatalf("writes = %v, want 1", gh.writes())
	}

	// Repository's own run is NOT covered by approve_fork_runs alone.
	if code, _ := serveGH(b, "api", "-X", "POST", "repos/o/r/actions/runs/101/approve"); code != ExitTempFail {
		t.Fatalf("repo own run under approve_fork_runs alone = %d, want ExitTempFail", code)
	}
}

func TestReleasesGrantChecksExistingTagAndMode(t *testing.T) {
	gh := &repoGrantFake{
		apiJSON: map[string]string{
			"repos/o/r/git/ref/tags/v1.0": `{"ref":"refs/tags/v1.0"}`,
		},
	}
	bDraft := repoLevelBroker(t, gh, []brokerscope.Grant{
		{Kind: brokerscope.KindRead, Repo: "github.com/o/r"},
		{Kind: GrantReleases, Repo: "github.com/o/r", Release: "draft"},
	}, "'releases'")

	// Draft release on existing tag runs with --verify-tag added.
	if code, msg := serveGH(bDraft, "release", "create", "v1.0", "--draft"); code != 0 {
		t.Fatalf("draft release failed: code %d: %s", code, msg)
	}
	if writes := gh.writes(); len(writes) != 1 || !slices.Contains(writes[0], "--verify-tag") {
		t.Fatalf("writes = %v, want --verify-tag", writes)
	}

	// Publish release is not covered by draft grant.
	if code, _ := serveGH(bDraft, "release", "create", "v1.0"); code != ExitTempFail {
		t.Fatalf("publish under draft grant = %d, want ExitTempFail", code)
	}

	// Missing tag asks naming git push origin <tag> under push_tags.
	if code, msg := serveGH(bDraft, "release", "create", "v2.0", "--draft"); code != ExitTempFail || !strings.Contains(msg, "push_tags") {
		t.Fatalf("missing tag = (%d, %q), want ExitTempFail naming push_tags", code, msg)
	}

	// Asset upload with release create is never covered (refused by hostFilePositionals).
	if code, _ := serveGH(bDraft, "release", "create", "v1.0", "--draft", "dist.tar.gz"); code == 0 || len(gh.writes()) != 1 {
		t.Fatalf("release create with asset = %d, writes=%v, want non-zero with no new write", code, gh.writes())
	}

	// Publish grant covers publish create/edit, not draft.
	bPub := repoLevelBroker(t, gh, []brokerscope.Grant{
		{Kind: brokerscope.KindRead, Repo: "github.com/o/r"},
		{Kind: GrantReleases, Repo: "github.com/o/r", Release: "publish"},
	}, "'releases'")
	if code, msg := serveGH(bPub, "release", "edit", "v1.0", "--title", "Release 1.0"); code != 0 {
		t.Fatalf("publish release edit failed: code %d: %s", code, msg)
	}
	if code, _ := serveGH(bPub, "release", "create", "v1.0", "--draft"); code != ExitTempFail {
		t.Fatalf("draft under publish grant = %d, want ExitTempFail", code)
	}
}

func TestLabelsGrantCoversCreateAndEditOnly(t *testing.T) {
	gh := &repoGrantFake{}
	b := repoLevelBroker(t, gh, []brokerscope.Grant{
		{Kind: brokerscope.KindRead, Repo: "github.com/o/r"},
		{Kind: GrantLabels, Repo: "github.com/o/r"},
	}, "'labels'")

	for _, argv := range [][]string{
		{"label", "create", "bug", "--color", "ff0000"},
		{"label", "edit", "bug", "--description", "broken"},
		{"api", "-X", "POST", "repos/o/r/labels", "-f", "name=feat"},
		{"api", "-X", "PATCH", "repos/o/r/labels/bug", "-f", "color=00ff00"},
	} {
		if code, msg := serveGH(b, argv...); code != 0 {
			t.Fatalf("gh %v failed: code %d: %s", argv, code, msg)
		}
	}
	if code, _ := serveGH(b, "label", "clone", "other/r"); code == 0 {
		t.Fatalf("label clone = %d, want non-zero", code)
	}
}

func TestProjectsGrantEndToEnd(t *testing.T) {
	gh := &repoGrantFake{
		boards: `{"projects":[{"number":5,"title":"Roadmap"},{"number":9,"title":"Secret"}]}`,
	}
	b := repoLevelBroker(t, gh, []brokerscope.Grant{
		{Kind: brokerscope.KindRead, Repo: "github.com/o/r"},
		{Kind: GrantProjects, Repo: "github.com/o/r", Project: "acme/5"},
	}, "'projects'")

	for _, argv := range [][]string{
		{"project", "item-add", "5", "--owner", "acme", "--url", "https://github.com/o/r/issues/1"},
		{"project", "item-edit", "5", "--owner", "acme", "--id", "ITEM1", "--field-id", "F1", "--number", "2"},
		{"project", "item-archive", "5", "--owner", "acme", "--id", "ITEM1"},
		{"pr", "edit", "1", "--add-project", "Roadmap"},
	} {
		if code, msg := serveGH(b, argv...); code != 0 {
			t.Fatalf("gh %v failed: code %d: %s", argv, code, msg)
		}
	}

	// Draft item edit, ungranted board, and ungranted board title ask.
	for _, argv := range [][]string{
		{"project", "item-edit", "5", "--owner", "acme", "--id", "ITEM1", "--body", "draft"},
		{"project", "item-add", "9", "--owner", "acme", "--url", "https://github.com/o/r/issues/1"},
		{"pr", "edit", "1", "--add-project", "Secret"},
	} {
		if code, _ := serveGH(b, argv...); code != ExitTempFail {
			t.Fatalf("gh %v = %d, want ExitTempFail", argv, code)
		}
	}
}

func TestGWD55HardRefusals(t *testing.T) {
	cases := []struct {
		argv    string
		outcome Outcome
		wantSub string
	}{
		{"repo edit --description x -R o/r", OutcomeRefused, "on the host"},
		{"repo delete o/r --yes", OutcomeRefused, "on the host"},
		{"repo archive o/r --yes", OutcomeRefused, "on the host"},
		{"repo unarchive o/r --yes", OutcomeRefused, "on the host"},
		{"repo deploy-key delete 1 -R o/r", OutcomeRefused, "on the host"},
		{"secret set FOO --body bar -R o/r", OutcomeRefused, "on the host"},
		{"secret delete FOO -R o/r", OutcomeRefused, "on the host"},
		{"variable set FOO --body bar -R o/r", OutcomeRefused, "on the host"},
		{"variable delete FOO -R o/r", OutcomeRefused, "on the host"},
		{"api graphql -f query={viewer{login}}", OutcomeOutOfScope, "gh pr view"},
		{"api -X DELETE repos/o/r/pulls/5/requested_reviewers -f reviewers[]=x", OutcomeRefused, "gh pr edit"},
		{"api -X DELETE repos/o/r/issues/5/assignees -f assignees[]=x", OutcomeRefused, "gh issue edit"},
		{"api -X DELETE repos/o/r/issues/5/comments/1", OutcomeRefused, "on the host"},
		{"api -X PATCH repos/o/r -f description=x", OutcomeRefused, "on the host"},
		{"api -X PUT repos/o/r/actions/secrets/FOO -f encrypted_value=x", OutcomeRefused, "on the host"},
		{"api -X POST repos/o/r/actions/variables -f name=FOO -f value=x", OutcomeRefused, "on the host"},
		{"api -X POST repos/o/r/keys -f key=ssh-ed25519", OutcomeRefused, "on the host"},
		{"api -X POST repos/o/r/rulesets -f name=main", OutcomeRefused, "on the host"},
		{"api -X PUT repos/o/r/branches/main/protection", OutcomeRefused, "on the host"},
		{"api -X PUT repos/o/r/collaborators/octocat", OutcomeRefused, "on the host"},
		{"api -X POST repos/o/r/transfer -f new_owner=other", OutcomeRefused, "on the host"},
	}
	for _, tc := range cases {
		d := Classify(splitArgv(tc.argv), "o/r", testScope)
		if d.Outcome != tc.outcome || !strings.Contains(d.Reason, tc.wantSub) {
			t.Errorf("gh %s: outcome=%q reason=%q, want (%q, %q)", tc.argv, d.Outcome, d.Reason, tc.outcome, tc.wantSub)
		}
	}
}
