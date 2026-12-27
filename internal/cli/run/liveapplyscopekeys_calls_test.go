package run

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
)

// callRootsDelta is the `tasks` call-broker source as the apply sees it when its live file already
// holds the approved roots: one live file, proved, matching `team:alpha`.
func callRootsDelta(t *testing.T, workspace string) scopeDelta {
	t.Helper()
	path, file := writeTasksScope(t, workspace, nil)
	return scopeDelta{label: "tasks", source: "tasks", desired: []string{"team:alpha"}, nonRepo: true,
		files: []liveScopeFile{{Path: path, File: file, LiveScope: true}}}
}

// scopeKeyPlan builds the plan for one changed scope key against a live call-broker file that
// holds the approved roots. The file's bytes are the caller's to check.
func scopeKeyPlan(t *testing.T, key string, d scopeDelta) []applyChange {
	t.Helper()
	boot := jsonx.NewOrderedMap()
	current := jsonx.NewOrderedMap()
	current.Set(key, mustPolicyJSON(t, `{"tasks":{"roots":["team:alpha"]}}`))
	return buildApplyPlan(applyPlanInput{rt: "podman", running: true, bootOK: true, boot: boot, current: current,
		scopes: []scopeDelta{d}})
}

// keyChange is the plan's line for key, failing the test if it has none.
func keyChange(t *testing.T, plan []applyChange, key string) applyChange {
	t.Helper()
	for _, c := range plan {
		if c.key == key && c.kind == changeKey {
			return c
		}
	}
	t.Fatalf("the plan has no line for %s: %+v", key, plan)
	return applyChange{}
}

// TestACallRootsChangeOnAProvedLiveBrokerIsAppliedNow is c1 for call_roots: a changed root whose live
// file already matches the approval is applied now, not a restart.
func TestACallRootsChangeOnAProvedLiveBrokerIsAppliedNow(t *testing.T) {
	ws := t.TempDir()
	callBrokerApplyFixture(t)
	plan := scopeKeyPlan(t, "call_roots", callRootsDelta(t, ws))
	if c := keyChange(t, plan, "call_roots"); c.outcome != outcomeAppliedNow {
		t.Fatalf("call_roots outcome = %v (%s), want applied now", c.outcome, c.reason)
	}
}

// TestAScopesKeyWithoutProofWaitsForRestart is c2's missing-proof case for scopes: a live file with no
// live scope proof keeps the key at the next restart, with the reason.
func TestAScopesKeyWithoutProofWaitsForRestart(t *testing.T) {
	ws := t.TempDir()
	callBrokerApplyFixture(t)
	d := callRootsDelta(t, ws)
	d.files[0].LiveScope = false
	plan := scopeKeyPlan(t, "scopes", d)
	c := keyChange(t, plan, "scopes")
	if c.outcome != outcomeNextRestart || c.reason == "" {
		t.Fatalf("scopes without proof: outcome = %v reason = %q, want at next restart with a reason", c.outcome, c.reason)
	}
}

// TestAScopesKeyHeldWhenAnOlderBrokerCannotTakeItsAsks is c2's hold in blockOlderAskApply: a call
// broker whose live file carries no snapshot and whose asks cannot be proved holds the scopes key, so
// it stays pending and does not fold, even though the plan line said applied now.
func TestAScopesKeyHeldWhenAnOlderBrokerCannotTakeItsAsks(t *testing.T) {
	ws := t.TempDir()
	cfg := callBrokerApplyFixture(t)
	path, file := writeTasksScope(t, ws, nil)
	swapSeam(t, &liveScopeFilesSeam, func(context.Context, string, string, string) ([]liveScopeFile, error) {
		return []liveScopeFile{{Path: path, File: file, LiveScope: true}}, nil
	})
	d := callRootsDelta(t, ws)
	plan := scopeKeyPlan(t, "scopes", d)
	if c := keyChange(t, plan, "scopes"); c.outcome != outcomeAppliedNow {
		t.Fatalf("precondition: scopes outcome before the hold = %v (%s), want applied now", c.outcome, c.reason)
	}
	o := &Options{Workspace: ws}
	run := &applyRun{cfg: cfg, rt: "podman", cname: "fixture-container", mode: applyMode{running: true},
		current: mustPolicyJSON(t, `{}`)}
	held := o.blockOlderAskApply(run, plan)
	if c := keyChange(t, held, "scopes"); c.outcome != outcomeOlderAskPending {
		t.Fatalf("scopes behind an older broker: outcome = %v (%s), want kept old policy", c.outcome, c.reason)
	}
}

// TestAScopesKeyHeldWhenASnapshotHasNoConsumerProof is c2's hold in blockIncompleteSnapshotApply: a
// snapshot broker whose daemon has not proved it reads the snapshot holds the scopes key at the next
// restart with its reason, and the apply plans no scope write for it.
func TestAScopesKeyHeldWhenASnapshotHasNoConsumerProof(t *testing.T) {
	ws := t.TempDir()
	cfg := callBrokerApplyFixture(t)
	path, file := consumingSnapshotScope(t, ws, false)
	o, run := snapshotApplyRun(t, cfg, path, file)
	d := scopeDelta{label: "tasks", source: "tasks", desired: []string{"team:alpha"}, nonRepo: true,
		files: []liveScopeFile{{Path: path, File: file, LiveScope: true}}}
	plan := scopeKeyPlan(t, "scopes", d)
	held := o.blockIncompleteSnapshotApply(run, nil, plan)
	c := keyChange(t, held, "scopes")
	if c.outcome != outcomeNextRestart || !strings.Contains(c.reason, "snapshot apply is not active") {
		t.Fatalf("unproven snapshot: scopes outcome = %v reason = %q, want at next restart naming the snapshot", c.outcome, c.reason)
	}
}

// TestAFailedScopeStepHoldsBackEveryScopeKey is c2's link in foldApplied: a scope step that did not take
// effect holds back call_roots, scopes and repos even though their own plan lines say applied now. A
// control with the step applied folds them.
func TestAFailedScopeStepHoldsBackEveryScopeKey(t *testing.T) {
	ws := t.TempDir()
	if _, err := config.WriteWorkspaceBootBaseline(ws, "podman-self", jsonx.NewOrderedMap()); err != nil {
		t.Fatal(err)
	}
	o := &Options{Workspace: ws}
	run := &applyRun{rt: "podman", cname: "fixture-container", mode: applyMode{running: true},
		current: mustPolicyJSON(t, `{"call_roots":{"tasks":["team:alpha"]},"scopes":{"tasks":{}},"repos":{}}`)}
	keys := []applyChange{
		{kind: changeKey, key: "call_roots", outcome: outcomeAppliedNow},
		{kind: changeKey, key: "scopes", outcome: outcomeAppliedNow},
		{kind: changeKey, key: "repos", outcome: outcomeAppliedNow},
	}
	failed := append([]applyChange{{kind: changeScope, key: "brokered", outcome: outcomeNextRestart,
		reason: "write refused", scope: scopeDelta{label: "tasks", source: "tasks"}}}, keys...)
	if got := o.foldApplied(run, failed); len(got) != 0 {
		t.Fatalf("a failed scope step folded %v, want none", folderKeys(got))
	}
	applied := append([]applyChange{{kind: changeScope, key: "brokered", outcome: outcomeAppliedNow,
		scope: scopeDelta{label: "tasks", source: "tasks"}}}, keys...)
	got := folderKeys(o.foldApplied(run, applied))
	for _, k := range []string{"call_roots", "scopes", "repos"} {
		if !slices.Contains(got, k) {
			t.Fatalf("a successful scope step folded %v, want %s among them", got, k)
		}
	}
}

func folderKeys(in []foldedAppliedKey) []string {
	var out []string
	for _, f := range in {
		out = append(out, f.key)
	}
	return out
}
