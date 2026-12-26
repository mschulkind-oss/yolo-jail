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

func snapshotApplyRun(t *testing.T, cfg *jsonx.OrderedMap, path string, file brokerscope.File) (*Options, *applyRun) {
	t.Helper()
	swapSeam(t, &liveScopeFilesSeam, func(context.Context, string, string, string) ([]liveScopeFile, error) {
		return []liveScopeFile{{Path: path, File: file, LiveScope: true}}, nil
	})
	o := &Options{Workspace: file.Workspace}
	o.recordApprovedScopes(map[string][]config.ScopeRepo{"tasks": {{Repo: "team:beta"}}}, nil, nil)
	current := mustPolicyJSON(t, `{"requests":{"tasks":{"working_set":{"update":"ask"},"all":{"update":"ask"}}}}`)
	return o, &applyRun{cfg: cfg, rt: "macos-user", cname: "fixture-container", mode: applyMode{running: true}, current: current}
}

// A snapshot source whose daemon published proof is applied atomically: the plan carries a
// scope step (not snapshot-pending), and running it commits the approved roots and complete
// asks as the next sequence. Deleting the verification or the commit fails this.
func TestApplyCommitsASnapshotForAVerifiedConsumer(t *testing.T) {
	workspace := t.TempDir()
	cfg := callBrokerApplyFixture(t)
	path, file := consumingSnapshotScope(t, workspace, true)
	o, run := snapshotApplyRun(t, cfg, path, file)
	var step *applyChange
	plan := o.applyPlan(run, nil)
	for i := range plan {
		if plan[i].outcome == outcomeSnapshotPending {
			t.Fatalf("a verified consumer was held back: %+v", plan[i])
		}
		if plan[i].kind == changeScope && plan[i].scope.source == "tasks" {
			step = &plan[i]
		}
	}
	if step == nil || step.outcome != outcomeAppliedNow {
		t.Fatalf("no atomic snapshot step planned: %+v", plan)
	}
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

// An unproven snapshot launch keeps its old authority byte for byte, even when the step is
// forced: the consumer check runs again under the source lock, inside the commit.
func TestSnapshotApplyCarriesDefaultReadOnlyRootsAndMirrorsUnion(t *testing.T) {
	workspace := t.TempDir()
	cfg := callBrokerApplyFixture(t)
	path, file := consumingSnapshotScope(t, workspace, true)
	o, run := snapshotApplyRun(t, cfg, path, file)
	o.approvedDefaultRoots = map[string][]config.DefaultCallRoot{"tasks": {{Resource: "team:public"}}}
	var step *applyChange
	plan := o.applyPlan(run, nil)
	for i := range plan {
		if plan[i].kind == changeScope && plan[i].scope.source == "tasks" {
			step = &plan[i]
		}
	}
	if step == nil {
		t.Fatal("snapshot scope step missing")
	}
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
	err = o.applyStep(run, &applyChange{kind: changeScope, scope: delta}, time.Now().Add(30*time.Second))
	if err == nil || !strings.Contains(err.Error(), "started under an older yolo build; cannot update live") {
		t.Fatalf("a forced step on an unproven launch must refuse with the older-build message: %v", err)
	}
	after, readErr := os.ReadFile(path)
	if readErr != nil || !bytes.Equal(before, after) {
		t.Fatalf("a refused apply changed the scope file: %v", readErr)
	}
}
