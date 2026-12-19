package config

import (
	"os"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
)

func TestPrepareWorkspaceApprovalDefersEveryRecordAndShowsOnlyRefreshDelta(t *testing.T) {
	ws := approvalWorkspace(t)
	read := &WorkspaceRead{Config: decode(t, `{"mcp_servers":{"test":{"command":"test"}}}`)}
	first := &reportPrompter{accept: true}
	ok, _, _, a, err := PrepareWorkspaceApproval(ws, read, githubScope(origin), true, false, first, nil)
	if !ok || err != nil || a == nil || first.got == nil {
		t.Fatalf("prepare: ok=%v err=%v", ok, err)
	}
	if exists(ApprovalSnapshotPath(ws)) || exists(ApprovalScopePath(ws)) {
		t.Fatal("early approval wrote a record")
	}
	// A remote refresh adds a repository. The second question must not repeat the config
	// or the first repository, and neither answer may write until final launch validation.
	next := brokerscope.Remote{Name: "upstream", Repo: "o/new"}
	second := &reportPrompter{accept: true}
	ok, _, _, b, err := PrepareWorkspaceApproval(ws, read, githubScope(origin, next), true, false, second, a)
	if !ok || err != nil || b == nil || second.got == nil {
		t.Fatalf("refresh: ok=%v err=%v", ok, err)
	}
	report := second.got
	if report.ConfigChanged || !report.ScopeChanged || len(report.DiffLines) != 0 {
		t.Fatalf("not a delta: %+v", report)
	}
	block := strings.Join(report.ScopeBlock, "\n")
	if !strings.Contains(block, "o/new") || strings.Contains(block, "+ o/r ") {
		t.Fatalf("not a delta: %s", block)
	}
	if exists(ApprovalSnapshotPath(ws)) || exists(ApprovalScopePath(ws)) {
		t.Fatal("refresh approval wrote a record")
	}
	if err := b.Record(); err != nil {
		t.Fatal(err)
	}
	if !exists(ApprovalSnapshotPath(ws)) || !exists(ApprovalScopePath(ws)) {
		t.Fatal("final approval lost a record part")
	}
	if got := ApprovedScope(ws, "github"); len(got) != 2 {
		t.Fatalf("final scope: %v", got)
	}
}

func TestPrepareWorkspaceApprovalDeclineKeepsAllPriorFiles(t *testing.T) {
	ws := approvalWorkspace(t)
	read := &WorkspaceRead{Config: decode(t, `{"packages":["hello"]}`)}
	if err := RecordApprovalOfRead(ws, &WorkspaceRead{Config: decode(t, `{}`)}, nil, nil); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(ApprovalSnapshotPath(ws))
	if err != nil {
		t.Fatal(err)
	}
	ok, _, _, a, err := PrepareWorkspaceApproval(ws, read, nil, true, false, &yesPrompter{}, nil)
	if !ok || err != nil {
		t.Fatalf("prepare: %v %v", ok, err)
	}
	ok, _, _, b, err := PrepareWorkspaceApproval(ws, read, githubScope(origin), true, false, &noPrompter{}, a)
	if ok || err != nil || b != nil {
		t.Fatalf("decline: %v %v", ok, err)
	}
	after, _ := os.ReadFile(ApprovalSnapshotPath(ws))
	if string(before) != string(after) || exists(ApprovalScopePath(ws)) {
		t.Fatal("declined delta changed a record")
	}
}

func TestPrepareWorkspaceApprovalNoDeltaRetainsInitialConfigDecision(t *testing.T) {
	ws := approvalWorkspace(t)
	read := &WorkspaceRead{Config: decode(t, `{"packages":["hello"]}`)}
	ok, _, _, a, err := PrepareWorkspaceApproval(ws, read, nil, true, false, &yesPrompter{}, nil)
	if !ok || err != nil {
		t.Fatalf("prepare: %v %v", ok, err)
	}
	ok, _, _, b, err := PrepareWorkspaceApproval(ws, read, nil, true, false, &failPrompter{t: t}, a)
	if !ok || err != nil {
		t.Fatalf("recheck: %v %v", ok, err)
	}
	if err := b.Record(); err != nil {
		t.Fatal(err)
	}
	ok, err = CheckConfigChanges(ws, read.Config, false, false, nil)
	if !ok || err != nil {
		t.Fatalf("initial decision was lost: %v %v", ok, err)
	}
}

func TestPrepareWorkspaceApprovalDefersLoopholeGrantRecord(t *testing.T) {
	ws := approvalWorkspace(t)
	writeGrantUserConfig(t, "[allow.fixture]\nalways = ['read']\n")
	read := &WorkspaceRead{Config: decode(t, `{}`)}
	scope := WithLoopholeGrants(nil, ws, read, grantFixture())
	prompt := &reportPrompter{accept: true}
	ok, _, _, a, err := PrepareWorkspaceApproval(ws, read, scope, true, false, prompt, nil)
	if !ok || err != nil || a == nil || prompt.got == nil || !prompt.got.GrantsChanged {
		t.Fatalf("prepare: %v %v %+v", ok, err, prompt.got)
	}
	if exists(ApprovalSnapshotPath(ws)) || exists(ApprovalLoopholeGrantsPath(ws)) {
		t.Fatal("early approval wrote a config or grant record")
	}
	if err := a.Record(); err != nil {
		t.Fatal(err)
	}
	if !exists(ApprovalSnapshotPath(ws)) || !exists(ApprovalLoopholeGrantsPath(ws)) {
		t.Fatal("final approval lost a record part")
	}
	if got := RecordedLoopholeGrants(ws)["fixture"]; len(got) != 1 || got[0] != "read" {
		t.Fatalf("recorded grants: %v", got)
	}
}
