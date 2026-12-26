package run

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
)

// The host daemon compares the launch input's cells with the selected declaration by deep
// equality (callbroker.currentAuthority). A read cell declares no default table, so the input
// must keep that absence through its JSON round trip, or the first call after a fresh launch is
// refused as "selected pack declaration changed".
func TestKeeperPlanRoundTripsApprovedDefaultRoots(t *testing.T) {
	want := map[string][]config.DefaultCallRoot{"aws": {{Source: "aws", Resource: "s3://public/", Alias: "public", Origin: "user"}}}
	data, err := json.Marshal(keeperPlan{ApprovedDefaultRoots: want})
	if err != nil {
		t.Fatal(err)
	}
	var got keeperPlan
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.ApprovedDefaultRoots, want) {
		t.Fatalf("ApprovedDefaultRoots = %v, want %v", got.ApprovedDefaultRoots, want)
	}
	got = keeperPlan{}
	if err := json.Unmarshal([]byte(`{"build":"legacy"}`), &got); err != nil {
		t.Fatal(err)
	}
	if got.ApprovedDefaultRoots != nil {
		t.Fatalf("old keeperplan unexpectedly acquired defaults: %v", got.ApprovedDefaultRoots)
	}
}

func TestLaunchInputMergesDefaultRootsReadOnlyAndWorkspaceRootsWin(t *testing.T) {
	decl := &loopholedecl.CallBroker{Source: "aws", Front: "cli", Program: "aws", Cells: []loopholedecl.CallBrokerCell{{Name: "list", Kind: "read"}}}
	lp := &loopholes.Loophole{Name: "aws", Pack: "aws", Source: loopholes.SourcePack, Enabled: true, CallBroker: decl}
	policy := map[string]map[string]config.CallBrokerCellPolicy{"aws": {"list": {}}}
	in, err := selectedCallBrokerLaunchInputWithDefaults(lp,
		map[string][]config.ScopeRepo{"aws": {{Repo: "s3://shared/"}}},
		map[string][]config.DefaultCallRoot{"aws": {{Resource: "s3://shared/"}, {Resource: "s3://public/"}}},
		policy, nil, config.AuthServiceGrantResult{}, "")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(in.Roots, []string{"s3://shared/"}) {
		t.Fatalf("Roots = %v; defaults must never enter the workspace list", in.Roots)
	}
	if !reflect.DeepEqual(in.DefaultReadOnlyRoots, []string{"s3://public/"}) {
		t.Fatalf("DefaultReadOnlyRoots = %v; explicit overlap must remain full authority", in.DefaultReadOnlyRoots)
	}
}

func TestLaunchInputKeepsAReadCellEqualToItsDeclarationAfterJSON(t *testing.T) {
	decl := &loopholedecl.CallBroker{Source: "aws", Front: "cli", Program: "aws", Cells: []loopholedecl.CallBrokerCell{
		{Name: "put", Tables: []string{"all"}, Default: map[string]bool{"all": false}},
		{Name: "list", Kind: "read"},
	}}
	lp := &loopholes.Loophole{Name: "aws", Pack: "aws", Source: loopholes.SourcePack, Enabled: true, CallBroker: decl}
	policy := map[string]map[string]config.CallBrokerCellPolicy{"aws": {
		"put":  {Tables: map[string]config.CallBrokerTablePolicy{"all": {Decision: "ask", Request: "absent", Ceiling: "on_request"}}},
		"list": {},
	}}
	in, err := selectedCallBrokerLaunchInput(lp, map[string][]config.ScopeRepo{"aws": nil}, policy, nil, config.AuthServiceGrantResult{}, "")
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var back CallBrokerLaunchInput
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(decl.Cells, back.Cells) {
		t.Fatalf("cells differ after the JSON round trip:\n decl %#v\n sent %#v", decl.Cells, back.Cells)
	}
}
