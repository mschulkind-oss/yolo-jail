package run

import (
	"context"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerlock"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
	"github.com/mschulkind-oss/yolo-jail/internal/callbrokerinput"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// consumerProofNow reads the scope file as the apply does: the consumer proof and the committed
// policy, read under the source lock. The binding (declaration hash and input digest) is the
// launch's, and it does not change across snapshots.
func consumerProofNow(t *testing.T, scope, declarationHash, inputDigest string) (brokerscope.PolicySnapshot, brokerscope.SnapshotConsumer) {
	t.Helper()
	sf, err := brokerscope.ReadFile(scope)
	if err != nil {
		t.Fatal(err)
	}
	var proof brokerscope.SnapshotConsumer
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	err = brokerlock.WithTransactionContext(ctx, paths.BrokerSourceDir(sf.Source), func() error {
		var readErr error
		proof, readErr = brokerscope.ReadSnapshotConsumerLocked(sf, declarationHash, inputDigest)
		return readErr
	})
	if err != nil {
		t.Fatalf("the running broker has no verified consumer proof: %v", err)
	}
	policy, err := brokerscope.ReadPolicy(sf, declarationHash, inputDigest)
	if err != nil {
		t.Fatal(err)
	}
	return policy, proof
}

// TestSnapshotLaunchRealBroker starts the current yolo's call-broker on the /3 input the production
// launch writes, then checks that three workspace edits each govern the next call of that same
// process after `yolo config apply`: a second root, a source cell set to false, and a scoped ask set
// to false. The source's change is set back to true before the scoped ask is tested, so each refusal
// has one cause.
func TestSnapshotLaunchRealBroker(t *testing.T) {
	if testing.Short() {
		t.Skip("builds an older broker tree and two yolo binaries; the fast pins are in liveapplypins_test.go")
	}
	_, classifier := buildRealOlderBroker(t)
	current := filepath.Join(t.TempDir(), "yolo-current")
	build := exec.Command("go", "build", "-mod=vendor", "-o", current, "../../../cmd/yolo")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("current Main build: %v %s", err, out)
	}
	f := realOlderBrokerWith(t, current, classifier, productionLaunchInput, true)

	// The launch input is /3: the approved roots and asks are left to the policy snapshot.
	var input map[string]json.RawMessage
	if err := json.Unmarshal(mustOldRead(t, f.input), &input); err != nil {
		t.Fatal(err)
	}
	if got := strings.Trim(string(input["version"]), `"`); got != callbrokerinput.SnapshotLaunchVersion {
		t.Fatalf("the production launch wrote input version %q, want %s", got, callbrokerinput.SnapshotLaunchVersion)
	}

	// Sequence 1, and the consumer proof the ready daemon wrote, read under the source lock.
	sf, err := brokerscope.ReadFile(f.scope)
	if err != nil {
		t.Fatal(err)
	}
	if sf.PolicySnapshot == nil {
		t.Fatal("the launch committed no policy snapshot")
	}
	declaration, digest := sf.PolicySnapshot.DeclarationHash, sf.PolicySnapshot.InputDigest
	first, _ := consumerProofNow(t, f.scope, declaration, digest)
	if first.Sequence != 1 || !slices.Equal(first.Roots, []string{"team:alpha"}) || first.Model != "legacy/1" {
		t.Fatalf("the launch snapshot is not sequence 1 for team:alpha: %+v", first)
	}
	if next := f.call(t); !strings.Contains(next, "done") {
		t.Fatalf("the launch's first call was not allowed: %s", next)
	}
	effects := func() string { return string(mustOldRead(t, f.effects)) }
	ran := effects()

	// Each edit goes through `yolo config apply` while the same broker process keeps running.
	// edit applies one workspace edit. An edit that changes call_roots or scopes must apply and
	// fold (ZRL-D13): exit 0, so the scope step committed the snapshot the next call reads.
	edit := func(change, extra string, mustApply bool) brokerscope.PolicySnapshot {
		t.Helper()
		f.requests(t, "true", change, extra)
		rc, out := f.apply(t)
		if mustApply && rc != 0 {
			t.Fatalf("apply rc=%d, want 0 for a call_roots or scopes change: %s", rc, out)
		}
		if !mustApply && rc != 0 && !strings.Contains(out, "needs a restart") {
			t.Logf("apply rc=%d: %s", rc, out)
		}
		policy, _ := consumerProofNow(t, f.scope, declaration, digest)
		return policy
	}

	// Edit 1: the second root. Nothing else changes, so the next call is allowed.
	second := edit("true", "", true)
	if second.Sequence != 2 || !slices.Equal(second.Roots, []string{"team:alpha", "team:beta"}) || second.Model != "legacy/1" {
		t.Fatalf("the second root did not reach the snapshot: %+v", second)
	}
	if next := f.call(t); !strings.Contains(next, "done") {
		t.Fatalf("the second root refused a call on team:alpha: %s", next)
	}
	if effects() == ran {
		t.Fatal("the allowed call after the second root did not run its effect")
	}
	ran = effects()

	// Edit 2: the source's change cell set to false. It is the only cause, so the call is refused.
	cell := edit("false", "", false)
	if cell.Sequence != 3 || cell.Model != "legacy/1" || !strings.Contains(string(cell.Asks.Requests), `"change":false`) {
		t.Fatalf("the cell change did not reach the snapshot's asks: %+v", cell)
	}
	if next := f.call(t); strings.Contains(next, "done") || effects() != ran {
		t.Fatalf("a call after the cell was set to false was not refused: %s", next)
	}

	// Edit 3: change back to true, and a scoped ask set to false on team:alpha. The scope is the only
	// cause, so the call is refused by it.
	scoped := edit("true", "[scopes.withdraw]\nsource='fixture-tasks'\nresource='team:alpha'\n[scopes.withdraw.requests.all]\nchange=false\n", true)
	if scoped.Sequence != 4 || scoped.Model != "legacy/1" || len(scoped.Asks.Scopes) != 1 ||
		scoped.Asks.Scopes[0].Alias != "withdraw" || scoped.Asks.Scopes[0].Resource != "team:alpha" ||
		!strings.Contains(string(scoped.Asks.Scopes[0].Requests), `"change":false`) ||
		!strings.Contains(string(scoped.Asks.Requests), `"change":true`) {
		t.Fatalf("the scoped ask did not reach the snapshot's asks: %+v", scoped)
	}
	if next := f.call(t); strings.Contains(next, "done") || effects() != ran {
		t.Fatalf("a call under the scoped false ask was not refused: %s", next)
	}
}
