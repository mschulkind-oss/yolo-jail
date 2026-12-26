package run

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
	"github.com/mschulkind-oss/yolo-jail/internal/callbrokerinput"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
)

// frozenAuthorityFields are the six launch-input keys that carried workspace authority in /2. A
// /3 input holds none of them, not even as null: the policy snapshot is the one place it lives.
var frozenAuthorityFields = []string{"roots", "default_read_only_roots", "effective_cells", "read_standing", "read_grant_standing", "read_withheld"}

func wantNoFrozenAuthority(t *testing.T, data []byte) {
	t.Helper()
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	if got := string(fields["version"]); got != `"`+callbrokerinput.SnapshotLaunchVersion+`"` {
		t.Fatalf("launch input version = %s, want %q", got, callbrokerinput.SnapshotLaunchVersion)
	}
	for _, key := range frozenAuthorityFields {
		if value, exists := fields[key]; exists {
			t.Errorf("/3 launch input carries frozen workspace authority %s=%s", key, value)
		}
	}
}

// TestCallBrokerLaunchCarriesNoRootsAndItsSnapshotKeepsThemDisjoint pins both halves of the /3
// launch: the input omits every workspace authority field, and the snapshot built from the same
// approvals holds the workspace roots alone in Roots and only the defaults they do not cover in
// DefaultReadOnlyRoots.
func TestCallBrokerLaunchCarriesNoRootsAndItsSnapshotKeepsThemDisjoint(t *testing.T) {
	decl := &loopholedecl.CallBroker{Source: "aws", Front: "cli", Program: "aws", Cells: []loopholedecl.CallBrokerCell{{Name: "list", Kind: "read"}}}
	lp := &loopholes.Loophole{Name: "aws", Pack: "aws", Source: loopholes.SourcePack, Enabled: true, CallBroker: decl}
	o := &Options{
		approvedScopes:       map[string][]config.ScopeRepo{"aws": {{Repo: "s3://ws/"}}},
		approvedDefaultRoots: map[string][]config.DefaultCallRoot{"aws": {{Resource: "s3://ws/"}, {Resource: "s3://pub/"}}},
		callBrokerCells:      map[string]map[string]config.CallBrokerCellPolicy{"aws": {"list": {}}},
		callBrokerDelivered:  noDeliveredAsks("aws"),
	}
	in, err := selectedCallBrokerLaunchInputWithDefaults(lp, o.approvedScopes, o.approvedDefaultRoots, o.callBrokerCells, nil, config.AuthServiceGrantResult{}, "")
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	wantNoFrozenAuthority(t, data)
	if err := callbrokerinput.ValidateAuthorityVersion(*in, data); err != nil {
		t.Fatalf("/3 launch refused: %v", err)
	}
	if err := callbrokerinput.ValidateAuthorityVersion(*in, []byte(`{"roots":null,"version":"yolo.call-broker-launch/3"}`)); err == nil {
		t.Fatal("/3 launch carrying a roots key was accepted")
	}
	produce := launchInputProducers()["call-broker-scope"].Produce
	if _, err := produce(LaunchInputContext{CallBroker: in}); err != nil {
		t.Fatalf("the producer refused its own /3 input: %v", err)
	}
	legacy := *in
	legacy.Version = "yolo.call-broker-launch/2"
	if _, err := produce(LaunchInputContext{CallBroker: &legacy}); err == nil {
		t.Fatal("the producer fell back to a /2 input")
	}
	snap, err := o.proposedSnapshot(decl, "aws", brokerscope.PolicySnapshot{})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(snap.Roots, []string{"s3://ws/"}) {
		t.Fatalf("Roots = %v; defaults must not enter the workspace list", snap.Roots)
	}
	if !reflect.DeepEqual(snap.DefaultReadOnlyRoots, []string{"s3://pub/"}) {
		t.Fatalf("DefaultReadOnlyRoots = %v", snap.DefaultReadOnlyRoots)
	}
}

// noDeliveredAsks is what the config gate captures for a broker whose workspace asks for
// nothing, for a test that builds its Options without running the gate.
func noDeliveredAsks(name string) map[string]brokerscope.DeliveredAsks {
	return map[string]brokerscope.DeliveredAsks{name: {Requests: json.RawMessage(`{}`), Scopes: json.RawMessage(`{}`), PackRead: json.RawMessage(`null`), Model: "legacy/1"}}
}
