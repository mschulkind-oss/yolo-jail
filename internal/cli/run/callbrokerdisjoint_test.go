package run

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/callbrokerinput"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
)

// TestCallBrokerLaunchInputDisjointRootsV2AndSnapshotOnlyV3 pins the /2 producer: Roots is
// workspace-only and DefaultReadOnlyRoots carries the non-suppressed defaults, disjoint, and the
// /3 launch authority omits both lists on the wire.
func TestCallBrokerLaunchInputDisjointRootsV2AndSnapshotOnlyV3(t *testing.T) {
	decl := &loopholedecl.CallBroker{Source: "aws", Front: "cli", Program: "aws", Cells: []loopholedecl.CallBrokerCell{{Name: "list", Kind: "read"}}}
	lp := &loopholes.Loophole{Name: "aws", Pack: "aws", Source: loopholes.SourcePack, Enabled: true, CallBroker: decl}
	policy := map[string]map[string]config.CallBrokerCellPolicy{"aws": {"list": {}}}
	in, err := selectedCallBrokerLaunchInputWithDefaults(lp,
		map[string][]config.ScopeRepo{"aws": {{Repo: "s3://ws/"}}},
		map[string][]config.DefaultCallRoot{"aws": {{Resource: "s3://ws/"}, {Resource: "s3://pub/"}}},
		policy, nil, config.AuthServiceGrantResult{}, "")
	if err != nil {
		t.Fatal(err)
	}
	if in.Version != "yolo.call-broker-launch/2" {
		t.Fatalf("producer version = %q; the production producer stays /2", in.Version)
	}
	if !reflect.DeepEqual(in.Roots, []string{"s3://ws/"}) {
		t.Fatalf("Roots = %v; defaults must not enter the workspace list", in.Roots)
	}
	if !reflect.DeepEqual(in.DefaultReadOnlyRoots, []string{"s3://pub/"}) {
		t.Fatalf("DefaultReadOnlyRoots = %v", in.DefaultReadOnlyRoots)
	}
	data, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	if err := callbrokerinput.ValidateAuthorityVersion(*in, data); err != nil {
		t.Fatalf("/2 launch refused: %v", err)
	}

	snap := *in
	snap.Version = callbrokerinput.SnapshotLaunchVersion
	snap.Roots, snap.DefaultReadOnlyRoots = nil, nil
	snap.EffectiveCells, snap.ReadStanding, snap.ReadGrantStanding, snap.ReadWithheld = nil, false, "", false
	data, err = json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), `"roots"`) || strings.Contains(string(data), `"default_read_only_roots"`) {
		t.Fatalf("/3 launch serialized frozen roots: %s", data)
	}
	if err := callbrokerinput.ValidateAuthorityVersion(snap, data); err != nil {
		t.Fatalf("/3 launch refused: %v", err)
	}
	if err := callbrokerinput.ValidateAuthorityVersion(snap, []byte(`{"roots":null,"version":"yolo.call-broker-launch/3"}`)); err == nil {
		t.Fatal("/3 launch carrying a roots key was accepted")
	}
}
