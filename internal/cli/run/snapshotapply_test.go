package run

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
)

// consumingSnapshotScope is a running snapshot launch plus the proof its daemon would have
// written; withProof false leaves the launch unproven (a launcher never asserts consumption).
func consumingSnapshotScope(t *testing.T, workspace string, withProof bool) (string, brokerscope.File) {
	t.Helper()
	_, file := writeTasksScope(t, workspace, nil)
	file.BrokerStart, file.BrokerPID = strings.Repeat("d", 32), os.Getpid()
	path, file := snapshotTasksScope(t, file)
	if withProof {
		ref := file.PolicySnapshot
		err := brokerscope.PublishSnapshotConsumer(file, brokerscope.SnapshotConsumer{
			Binding: brokerscope.PolicyBinding{Source: file.Source, Workspace: file.Workspace, LaunchID: file.LaunchID,
				DeclarationHash: ref.DeclarationHash, InputDigest: ref.InputDigest},
			Start: file.BrokerStart, BrokerPID: file.BrokerPID, SupportedReaderPolicy: brokerscope.PolicySnapshotVersion})
		if err != nil {
			t.Fatal(err)
		}
	}
	return path, file
}

// snapshotApplyRun is a running snapshot source whose live scope file is read from path at each
// discovery, so a committed snapshot is what the next plan sees. Nothing is recorded as approved:
// a test plans with its own ScopeCheck and records approvals only before applyStep.
func snapshotApplyRun(t *testing.T, cfg *jsonx.OrderedMap, path string, file brokerscope.File) (*Options, *applyRun) {
	t.Helper()
	swapSeam(t, &liveScopeFilesSeam, func(context.Context, string, string, string) ([]liveScopeFile, error) {
		read, err := brokerscope.ReadFile(path)
		if err != nil {
			return nil, err
		}
		return []liveScopeFile{{Path: path, File: read, LiveScope: true}}, nil
	})
	o := &Options{Workspace: file.Workspace}
	current := mustPolicyJSON(t, `{"requests":{"tasks":{"working_set":{"update":"ask"},"all":{"update":"ask"}}}}`)
	return o, &applyRun{cfg: cfg, rt: "macos-user", cname: "fixture-container", mode: applyMode{running: true}, current: current}
}

// snapshotPreviewScope is the gate's scope check for the tasks source as the gate proposes it:
// roots are the entry's repositories, and defaults are the source's composed default roots.
func snapshotPreviewScope(roots []string, defaults []config.DefaultCallRoot) *config.ScopeCheck {
	src := config.ScopeSource{Source: "tasks", Label: "tasks", Defaults: defaults}
	for _, r := range roots {
		src.Entry = append(src.Entry, config.EntryRepo{Repo: r, Files: []string{"yolo-jail.toml"}})
	}
	return &config.ScopeCheck{Sources: []config.ScopeSource{src}}
}

// recordSnapshotApproval is what the gate records once the person answers y: the approved roots
// and defaults, which the write (applySnapshotScope) reads.
func recordSnapshotApproval(o *Options, roots []string, defaults []config.DefaultCallRoot) {
	var repos []config.ScopeRepo
	for _, r := range roots {
		repos = append(repos, config.ScopeRepo{Repo: r})
	}
	o.recordApprovedScopes(map[string][]config.ScopeRepo{"tasks": repos}, nil, nil,
		map[string][]config.DefaultCallRoot{"tasks": defaults})
}

// snapshotScopeStep is the plan's scope step for the tasks source, or nil.
func snapshotScopeStep(plan []applyChange) *applyChange {
	for i := range plan {
		if plan[i].kind == changeScope && plan[i].scope.source == "tasks" {
			return &plan[i]
		}
	}
	return nil
}

// A snapshot source whose daemon published proof is applied atomically: the preview plans a scope
// step for the proposed roots (not snapshot-pending), and running the step after the approval
// commits the approved roots and complete asks as the next sequence.
func TestApplyCommitsASnapshotForAVerifiedConsumer(t *testing.T) {
	workspace := t.TempDir()
	cfg := callBrokerApplyFixture(t)
	path, file := consumingSnapshotScope(t, workspace, true)
	o, run := snapshotApplyRun(t, cfg, path, file)
	plan := o.applyPlan(run, snapshotPreviewScope([]string{"team:beta"}, nil))
	for i := range plan {
		if plan[i].outcome == outcomeSnapshotPending {
			t.Fatalf("a verified consumer was held back: %+v", plan[i])
		}
	}
	step := snapshotScopeStep(plan)
	if step == nil || step.outcome != outcomeAppliedNow {
		t.Fatalf("no atomic snapshot step planned: %+v", plan)
	}
	recordSnapshotApproval(o, []string{"team:beta"}, nil)
	if err := o.applyStep(run, step, time.Now().Add(30*time.Second)); err != nil {
		t.Fatal(err)
	}
	read, err := brokerscope.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	got, err := brokerscope.ReadPolicy(read, file.PolicySnapshot.DeclarationHash, file.PolicySnapshot.InputDigest)
	if err != nil || got.Sequence != 2 || len(got.Roots) != 1 || got.Roots[0] != "team:beta" || len(read.Repos) != 1 || read.Repos[0] != "team:beta" {
		t.Fatalf("roots and asks were not committed together: %+v %v %v", got, read.Repos, err)
	}
	if !strings.Contains(string(got.Asks.Requests), `"update":"ask"`) {
		t.Fatalf("the approved asks were not carried: %s", got.Asks.Requests)
	}
}

// The default read-only roots the gate composes are previewed and committed with the roots, and
// the committed snapshot mirrors them into the scope file.
func TestSnapshotApplyCarriesDefaultReadOnlyRootsAndMirrorsUnion(t *testing.T) {
	workspace := t.TempDir()
	cfg := callBrokerApplyFixture(t)
	path, file := consumingSnapshotScope(t, workspace, true)
	o, run := snapshotApplyRun(t, cfg, path, file)
	defaults := []config.DefaultCallRoot{{Resource: "team:public"}}
	plan := o.applyPlan(run, snapshotPreviewScope([]string{"team:beta"}, defaults))
	step := snapshotScopeStep(plan)
	if step == nil || step.outcome != outcomeAppliedNow {
		t.Fatalf("snapshot scope step missing or held back: %+v", step)
	}
	recordSnapshotApproval(o, []string{"team:beta"}, defaults)
	if err := o.applyStep(run, step, time.Now().Add(30*time.Second)); err != nil {
		t.Fatal(err)
	}
	read, err := brokerscope.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	got, err := brokerscope.ReadPolicy(read, file.PolicySnapshot.DeclarationHash, file.PolicySnapshot.InputDigest)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.DefaultReadOnlyRoots) != 1 || got.DefaultReadOnlyRoots[0] != "team:public" || len(read.Repos) != 1 || read.Repos[0] != "team:beta" {
		t.Fatalf("default roots not snapshotted and mirrored: snapshot=%+v repos=%v", got, read.Repos)
	}
}

// Before any answer the preview must not call the gate's approval: with no scope (or a scope
// without the source), the snapshot source is held back with nothing approved and nothing written.
func TestSnapshotPreviewHoldsBackWithoutAGateProposal(t *testing.T) {
	workspace := t.TempDir()
	cfg := callBrokerApplyFixture(t)
	path, file := consumingSnapshotScope(t, workspace, true)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for name, scope := range map[string]*config.ScopeCheck{"nil scope": nil, "source missing": {}} {
		t.Run(name, func(t *testing.T) {
			o, run := snapshotApplyRun(t, cfg, path, file)
			held := false
			for _, c := range o.applyPlan(run, scope) {
				held = held || c.outcome == outcomeSnapshotPending
				if c.kind == changeScope && c.scope.source == "tasks" && c.outcome == outcomeAppliedNow {
					t.Fatalf("a source without a gate proposal planned a write: %+v", c)
				}
			}
			if !held {
				t.Fatal("a source without a gate proposal was not held back")
			}
		})
	}
	after, readErr := os.ReadFile(path)
	if readErr != nil || !bytes.Equal(before, after) {
		t.Fatalf("a held-back preview changed the scope file: %v", readErr)
	}
}

// An unchanged source with a snapshot plans no change: once the committed snapshot holds what the
// gate proposes, the preview finds nothing to write. The matching snapshot is committed through
// the production write, so the test does not hand-build it.
func TestSnapshotPreviewPlansNoChangeForAnUnchangedSource(t *testing.T) {
	for _, tc := range []struct {
		name     string
		defaults []config.DefaultCallRoot
	}{
		{name: "roots and asks"},
		{name: "unchanged default root", defaults: []config.DefaultCallRoot{{Resource: "team:public"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			workspace := t.TempDir()
			cfg := callBrokerApplyFixture(t)
			path, file := consumingSnapshotScope(t, workspace, true)
			o, run := snapshotApplyRun(t, cfg, path, file)
			scope := snapshotPreviewScope([]string{"team:alpha"}, tc.defaults)
			// Commit whatever the first preview asks for, as an approved apply would; the second
			// preview must then find the committed snapshot already holds the proposal.
			for _, c := range o.applyPlan(run, scope) {
				if c.kind == changeScope && c.scope.source == "tasks" {
					recordSnapshotApproval(o, []string{"team:alpha"}, tc.defaults)
					if err := o.applyStep(run, &c, time.Now().Add(30*time.Second)); err != nil {
						t.Fatal(err)
					}
				}
			}
			// The second preview runs on a fresh Options with nothing recorded, as the real preview
			// does: a preview that read the approval would find the defaults in o and pass here.
			fresh := &Options{Workspace: file.Workspace}
			again := fresh.applyPlan(run, scope)
			for _, c := range again {
				if c.kind == changeScope && c.scope.source == "tasks" {
					t.Fatalf("an unchanged source planned a write: %+v", c)
				}
				if c.outcome == outcomeSnapshotPending {
					t.Fatalf("an unchanged source was held back: %+v", c)
				}
			}
		})
	}
}

// The write uses the roots the person approved, even when they differ from the proposed roots the
// preview showed: the scope step is planned from the proposal and applied from the approval.
func TestSnapshotWriteUsesTheApprovedRootsNotTheProposal(t *testing.T) {
	workspace := t.TempDir()
	cfg := callBrokerApplyFixture(t)
	path, file := consumingSnapshotScope(t, workspace, true)
	o, run := snapshotApplyRun(t, cfg, path, file)
	plan := o.applyPlan(run, snapshotPreviewScope([]string{"team:beta"}, nil))
	step := snapshotScopeStep(plan)
	if step == nil || step.outcome != outcomeAppliedNow {
		t.Fatalf("snapshot scope step missing or held back: %+v", step)
	}
	recordSnapshotApproval(o, []string{"team:gamma"}, nil)
	if err := o.applyStep(run, step, time.Now().Add(30*time.Second)); err != nil {
		t.Fatal(err)
	}
	read, err := brokerscope.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	got, err := brokerscope.ReadPolicy(read, file.PolicySnapshot.DeclarationHash, file.PolicySnapshot.InputDigest)
	if err != nil || len(got.Roots) != 1 || got.Roots[0] != "team:gamma" || len(read.Repos) != 1 || read.Repos[0] != "team:gamma" {
		t.Fatalf("the write did not use the approved roots: snapshot=%+v repos=%v err=%v", got, read.Repos, err)
	}
}

func TestApplyRefusesAnUnprovenSnapshotLaunchWithoutWriting(t *testing.T) {
	workspace := t.TempDir()
	cfg := callBrokerApplyFixture(t)
	path, file := consumingSnapshotScope(t, workspace, false)
	o, run := snapshotApplyRun(t, cfg, path, file)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	pending := false
	for _, c := range o.applyPlan(run, nil) {
		pending = pending || c.outcome == outcomeSnapshotPending
	}
	if !pending {
		t.Fatal("an unproven launch was not held back")
	}
	delta := scopeDelta{label: "tasks", source: "tasks", files: []liveScopeFile{{Path: path, File: file, LiveScope: true}}}
	recordSnapshotApproval(o, []string{"team:beta"}, nil)
	err = o.applyStep(run, &applyChange{kind: changeScope, scope: delta}, time.Now().Add(30*time.Second))
	if err == nil || !strings.Contains(err.Error(), "started under an older yolo build; cannot update live") {
		t.Fatalf("a forced step on an unproven launch must refuse with the older-build message: %v", err)
	}
	after, readErr := os.ReadFile(path)
	if readErr != nil || !bytes.Equal(before, after) {
		t.Fatalf("a refused apply changed the scope file: %v", readErr)
	}
}
