package config

import (
	"slices"
	"strings"
	"testing"
)

// The check path's `yolo check --accept-config-changes` reads the change set through ScopeChanges
// (WW-D20), not the launch's gate, so the skipped requests the gate shows must reach its
// ScopeChanges too: the approval output names the requests the user's ceiling leaves out.
func TestScopeChangesCarriesTheSkippedRequestsTheGateShows(t *testing.T) {
	ws := skippedBrokerFixture(t, "[allow.github]\nalways = [\"read\"]\n", skippedGitHubRequests)
	_, scope := skippedGateScope(t, ws)
	rep, err := ScopeChanges(ws, scope)
	if err != nil {
		t.Fatal(err)
	}
	if !rep.ScopeChanged || rep.ScopeChanges == nil {
		t.Fatalf("a new scope did not report a change: changed=%v set=%v", rep.ScopeChanged, rep.ScopeChanges)
	}
	if !slices.Contains(rep.ScopeChanges.SkippedRequests, brokeredSkippedHeading) {
		t.Fatalf("the check's change set lacks the skipped requests the gate shows:\n%q", rep.ScopeChanges.SkippedRequests)
	}
	if got := strings.Join(rep.ScopeChanges.SkippedRequests, "\n"); !strings.Contains(got, "yolo allow github on_request runs") {
		t.Fatalf("the skipped requests lack the allow command:\n%s", got)
	}
}
