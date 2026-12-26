package run

import (
	"reflect"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
)

// TestDefaultsOnlyLaunchActivatesAfterDeclarationApprovalAndRefusesWrites pins AR-D4: a
// declaration whose only approval is a user default (no workspace root) starts, its scope file
// carries that default as a read-only root, and it names the default in the disclosure.
func TestDefaultsOnlyLaunchActivatesAfterDeclarationApprovalAndRefusesWrites(t *testing.T) {
	o, output, _ := scopedBrokerLaunchGateFixture(t)
	o.approvedDefaultRoots = map[string][]config.DefaultCallRoot{"tasks-loop": {
		{Source: "local-tasks", Resource: "tasks:public", Alias: "public", Origin: "user"},
	}}
	set := loopholes.NewHostSet(loopholes.LaunchBlock(jsonx.NewOrderedMap()))
	var lp *loopholes.Loophole
	for _, x := range set.All() {
		if x.Name == "tasks-loop" {
			lp = x
		}
	}
	policy, err := config.EffectiveCallBrokerCells(lp.CallBroker.Source, lp.CallBroker,
		mustPolicyJSON(t, `{"allow":{"tasks":{"on_request":["all.update"]}}}`),
		mustPolicyJSON(t, `{"requests":{"tasks":{"all":{"update":"ask"}}}}`))
	if err != nil {
		t.Fatal(err)
	}
	o.callBrokerCells = map[string]map[string]config.CallBrokerCellPolicy{"tasks-loop": policy}
	o.approvedScopes = map[string][]config.ScopeRepo{"tasks-loop": {}}
	o.writeScopeFiles("fixture-defaults-only", set.All())
	if o.scopeFiles["tasks-loop"] == "" {
		t.Fatalf("defaults-only launch wrote no scope file: %s", output)
	}
	f, err := brokerscope.ReadFile(o.scopeFiles["tasks-loop"])
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Repos) != 0 {
		t.Fatalf("a default leaked into the workspace repositories: %v", f.Repos)
	}
	if !reflect.DeepEqual(f.DefaultReadOnlyRoots, []string{"tasks:public"}) {
		t.Fatalf("defaults = %v, want [tasks:public]", f.DefaultReadOnlyRoots)
	}
	if !strings.Contains(output.String(), "user default root tasks:public") {
		t.Fatalf("the activated default is not disclosed: %s", output)
	}
}

// TestDefaultsOnlyLaunchFailsClosedWhenDeclarationDeclined pins the refusal: with no approval
// recorded (the declaration declined), the broker writes no scope file and starts no daemon.
func TestDefaultsOnlyLaunchFailsClosedWhenDeclarationDeclined(t *testing.T) {
	o, output, _ := scopedBrokerLaunchGateFixture(t)
	set := loopholes.NewHostSet(loopholes.LaunchBlock(jsonx.NewOrderedMap()))
	o.writeScopeFiles("fixture-declined", set.All())
	if o.scopeFiles["tasks-loop"] != "" {
		t.Fatal("a declined defaults-only declaration obtained a scope carrier")
	}
	if !strings.Contains(output.String(), "will not start") {
		t.Fatalf("the refusal does not name the next step: %s", output)
	}
}
