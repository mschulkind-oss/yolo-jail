package config_test

import (
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
)

func githubRepoLevelDeclarations() []config.ReadableBrokerDeclaration {
	return []config.ReadableBrokerDeclaration{{
		Pack:  "github",
		Label: "github-broker",
		Brokered: loopholedecl.Brokered{
			Source:              "github",
			RemoteHost:          "github.com",
			Grants:              []string{"create-pr", "create-issue", "runs", "dispatch-refs", "approve-run", "approve-fork-runs", "releases", "labels", "projects"},
			UnqualifiedRequests: loopholedecl.UnqualifiedRequestsOrigin,
		},
		ReadCapability: "read",
		KindCapabilities: map[string]string{
			"create-pr":         "create_pr",
			"create-issue":      "create_issue",
			"runs":              "runs",
			"dispatch-refs":     "dispatch_refs",
			"approve-run":       "approve_runs",
			"approve-fork-runs": "approve_fork_runs",
			"releases":          "releases",
			"labels":            "labels",
			"projects":          "projects",
		},
	}}
}

func TestReadableRepositoryLevelGrantsAndNotes(t *testing.T) {
	plan, err := config.ResolveReadableAllowance(config.ReadableAllowanceInput{
		User:          readableMap(t, `{"allow":{"github":{"always":["read","labels"],"on_request":["runs","dispatch_refs","approve_fork_runs","releases","projects"]}}}`),
		Workspace:     readableMap(t, `{"requests":{"github":{"runs":["nightly.yml"],"dispatch_refs":["release/*"],"approve_fork_runs":["octocat"],"releases":["draft","publish"],"labels":true,"projects":["acme/5"]}}}`),
		SelectedPacks: []string{"github"},
		Declarations:  githubRepoLevelDeclarations(),
	})
	if err != nil {
		t.Fatalf("ResolveReadableAllowance failed: %v", err)
	}
	for _, r := range plan.Requests {
		if r.Status != config.ReadableRequestGranted {
			t.Errorf("request %s = %q (%s), want granted", r.Path, r.Status, r.Reason)
		}
	}
	gate, err := config.ProduceReadableGateInput(writeOriginWorkspace(t, "acme/app"), plan)
	if err != nil {
		t.Fatalf("ProduceReadableGateInput failed: %v", err)
	}
	if len(gate.Sources) != 1 {
		t.Fatalf("gate sources %#v", gate.Sources)
	}
	for _, want := range []brokerscope.Grant{
		{Kind: brokerscope.KindDispatchRefs, Repo: "github.com/acme/app", Branch: "release/*"},
		{Kind: brokerscope.KindApproveForkRuns, Repo: "github.com/acme/app", Actor: "octocat"},
		{Kind: brokerscope.KindReleases, Repo: "github.com/acme/app", Release: "draft"},
		{Kind: brokerscope.KindReleases, Repo: "github.com/acme/app", Release: "publish"},
		{Kind: brokerscope.KindLabels, Repo: "github.com/acme/app"},
		{Kind: brokerscope.KindProjects, Repo: "github.com/acme/app", Project: "acme/5"},
	} {
		if !containsReadableGrant(gate.Sources[0].Grants, want) {
			t.Errorf("missing lowered grant %+v in %+v", want, gate.Sources[0].Grants)
		}
	}

	if note := brokerscope.GrantNote(brokerscope.Grant{Kind: brokerscope.KindDispatchRefs, Repo: "github.com/acme/app", Branch: "release/*"}); !strings.Contains(note, "release/*") {
		t.Errorf("dispatch-refs GrantNote = %q", note)
	}
	forkNote := brokerscope.GrantNote(brokerscope.Grant{Kind: brokerscope.KindApproveForkRuns, Repo: "github.com/acme/app", Actor: "octocat"})
	for _, wantSub := range []string{"read-only token", "Actions minutes", "pull_request_target"} {
		if !strings.Contains(forkNote, wantSub) {
			t.Errorf("approve-fork-runs GrantNote = %q, missing %q", forkNote, wantSub)
		}
	}
	pubNote := brokerscope.GrantNote(brokerscope.Grant{Kind: brokerscope.KindReleases, Repo: "github.com/acme/app", Release: "publish"})
	if !strings.Contains(pubNote, "public") || !strings.Contains(pubNote, "watchers") {
		t.Errorf("releases publish GrantNote = %q", pubNote)
	}
}

func TestReadableDispatchRefsAloneNamesRuns(t *testing.T) {
	plan, err := config.ResolveReadableAllowance(config.ReadableAllowanceInput{
		User:          readableMap(t, `{"allow":{"github":{"always":["read"],"on_request":["runs","dispatch_refs"]}}}`),
		Workspace:     readableMap(t, `{"requests":{"github":{"dispatch_refs":["release/*"]}}}`),
		SelectedPacks: []string{"github"},
		Declarations:  githubRepoLevelDeclarations(),
	})
	if err != nil {
		t.Fatalf("ResolveReadableAllowance failed: %v", err)
	}
	if len(plan.Requests) != 1 || plan.Requests[0].Status != config.ReadableRequestSkipped || !strings.Contains(plan.Requests[0].Reason, "runs") {
		t.Fatalf("dispatch_refs alone = %+v, want skipped naming runs", plan.Requests)
	}
}

func TestReadableRepositoryLevelGrantValidationErrors(t *testing.T) {
	user := readableMap(t, `{"allow":{"github":{"always":["read"],"on_request":["dispatch_refs","approve_fork_runs","releases","projects"]}}}`)
	for _, ws := range []string{
		`{"requests":{"github":{"dispatch_refs":["a*b*"]}}}`,
		`{"requests":{"github":{"approve_fork_runs":["bad actor"]}}}`,
		`{"requests":{"github":{"releases":["invalid"]}}}`,
		`{"requests":{"github":{"projects":["not-a-board"]}}}`,
	} {
		if _, err := config.ResolveReadableAllowance(config.ReadableAllowanceInput{
			User: user, Workspace: readableMap(t, ws), SelectedPacks: []string{"github"}, Declarations: githubRepoLevelDeclarations(),
		}); err == nil {
			t.Errorf("expected validation error for %s", ws)
		}
	}
}
