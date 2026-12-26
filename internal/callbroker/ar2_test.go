package callbroker

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
)

// A write to a default read-only root refuses with the typed error and names the workspace
// verb that makes it writable; the refusal never reads as a pack bug.
func TestCLIAndHTTPHandlersEnforceDefaultReadOnlyRootRefusal(t *testing.T) {
	cells := []loopholedecl.CallBrokerCell{{Name: "update", Tables: []string{"all"}}}
	resources := []loopholedecl.CallBrokerResource{{Type: "project"}}
	c := Classifier{Source: "fixture", Roots: []string{"team:alpha"}, DefaultReadOnlyRoots: []string{"team:public"}, Resources: resources, Cells: cells}
	write := &Classification{Writes: []Write{{Cell: "update", Chain: []Resource{{Type: "project", ID: "team:public"}}, Description: "write public"}}}
	err := c.normalizeOperations(write, typedClassifierVersion, false, false)
	var readOnly *ReadOnlyDefaultRootError
	if !errors.As(err, &readOnly) {
		t.Fatalf("default-only write error = %v, want *ReadOnlyDefaultRootError", err)
	}
	next := readOnly.NextStep()
	if !strings.Contains(next, "yolo config add call_roots.fixture team:public --project") || !strings.Contains(next, "yolo config apply") {
		t.Fatalf("next step does not name the workspace verbs: %q", next)
	}
	if strings.Contains(readOnly.Error(), "bug in the pack") {
		t.Fatalf("refusal reads as a pack bug: %q", readOnly.Error())
	}
}

// Creation extraction admits workspace roots only: a chain rooted in a default-only root
// records no working-set entry, audits the rejection, and still returns the executed result.
func TestExtractCLIJoinedUsesWorkspaceRootsOnlyAndRejectsDefaultReadOnlyRoot(t *testing.T) {
	// The joined chain is rooted in team:gamma, which is default-only for this classifier.
	answer := strings.Replace(joinedAnswer("change", "pr", "#7"), `"id":"team:alpha"`, `"id":"team:gamma"`, 1)
	join := loopholedecl.CallBrokerJoin{Cell: "change", Resource: "pr"}
	f := joinedFixture(t, join, answer)
	c := f.h.classifier
	c.Roots = []string{"team:alpha"}
	c.DefaultReadOnlyRoots = []string{"team:gamma"}
	call := Classification{Argv: []string{"update-pr", "1"}, StdinSHA256: emptySHA(),
		Writes: []Write{{Cell: "change", Chain: []Resource{{Type: "pr", ID: "#1"}, {Type: "project", ID: "team:alpha"}}, Description: "update test PR"}}}
	if _, err := c.ExtractCLIJoined(t.Context(), call, nil, CLIResult{ExitCode: 0}, []loopholedecl.CallBrokerJoin{join}); err == nil {
		t.Fatal("extraction admitted a chain rooted in a default-only root")
	}
	c.DefaultReadOnlyRoots = nil
	c.Roots = []string{"team:alpha", "team:gamma"}
	if joined, err := c.ExtractCLIJoined(t.Context(), call, nil, CLIResult{ExitCode: 0}, []loopholedecl.CallBrokerJoin{join}); err != nil || len(joined) != 1 {
		t.Fatalf("workspace-rooted chain refused: %+v %v", joined, err)
	}
}

// Status names the user-derived read-only roots beside the workspace repositories.
func TestAccessStatusReportsDefaultReadOnlyRoots(t *testing.T) {
	h, _, _, _ := testCallHandler(t)
	h.input.DefaultReadOnlyRoots = []string{"team:public"}
	status, err := h.accessStatus(t.Context(), "launch")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(status)
	if err != nil {
		t.Fatal(err)
	}
	var wire struct {
		DefaultReadOnlyRoots []string `json:"default_read_only_roots"`
	}
	if err := json.Unmarshal(raw, &wire); err != nil || len(wire.DefaultReadOnlyRoots) != 1 || wire.DefaultReadOnlyRoots[0] != "team:public" {
		t.Fatalf("status default_read_only_roots = %+v (%s) %v", wire, raw, err)
	}
}

// A workspace-approved write root downgraded live to a user-derived read-only default refuses
// at revalidation and at act: a clean named refusal, no host effect, and no new pending request.
func TestLiveDowngradeToDefaultReadOnlyRootRefusesRevalidateAndAct(t *testing.T) {
	f := selectedOnceFixture(t)
	if v, _, err := f.call(t, "ask", "update", "a1"); err != nil || v.Verdict != "asks" {
		t.Fatalf("ask: %+v %v", v, err)
	}
	pending := f.pending(t)
	sf, err := brokerscope.ReadFile(f.scopePath)
	if err != nil || len(sf.Repos) == 0 {
		t.Fatalf("scope has no workspace root: %v", err)
	}
	root := sf.Repos[0]
	sf.Repos, sf.DefaultReadOnlyRoots = nil, []string{root}
	if _, err := brokerscope.Write(sf); err != nil {
		t.Fatal(err)
	}
	var readOnly *ReadOnlyDefaultRootError
	if _, err := f.h.revalidate(pending[0]); !errors.As(err, &readOnly) {
		t.Fatalf("revalidate after downgrade = %v, want *ReadOnlyDefaultRootError", err)
	}
	v, _, err := f.call(t, "act", "update", "a1")
	if v.Verdict != "refused" || !strings.Contains(v.Next, "yolo config add call_roots.") || !strings.Contains(v.Next, "yolo config apply") || strings.Contains(v.Next, "bug in the pack") || f.effects(t) != 0 {
		t.Fatalf("act after downgrade: %+v %v effects=%d", v, err, f.effects(t))
	}
	if got := len(f.pending(t)); got != len(pending) {
		t.Fatalf("downgraded write filed a pending request: %d -> %d", len(pending), got)
	}
}

// An absent default-root list is omitted from status JSON, while Repositories still lists the
// effective roots, workspace-approved first.
func TestAccessStatusOmitsEmptyDefaultRootsAndListsThemInRepositories(t *testing.T) {
	h, _, _, _ := testCallHandler(t)
	status, err := h.accessStatus(t.Context(), "launch")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(status)
	if err != nil || strings.Contains(string(raw), "default_read_only_roots") {
		t.Fatalf("empty default roots not omitted: %s %v", raw, err)
	}
	h.input.DefaultReadOnlyRoots = []string{"team:public"}
	status, err = h.accessStatus(t.Context(), "launch")
	if err != nil {
		t.Fatal(err)
	}
	if n := len(status.Repositories); n == 0 || status.Repositories[n-1] != "team:public" {
		t.Fatalf("repositories do not end with default roots: %v", status.Repositories)
	}
}
