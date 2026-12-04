package callbrokerinput

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
)

func TestSnapshotLaunchRemovesFrozenAuthorityWhileLegacyLaunchKeepsItsBytes(t *testing.T) {
	legacy := Launch{Version: "yolo.call-broker-launch/2", Roots: []string{"team:alpha"}, ReadStanding: true, ReadGrantStanding: "granted"}
	type oldLaunch Launch
	want, err := json.Marshal(oldLaunch(legacy))
	if err != nil {
		t.Fatal(err)
	}
	got, err := json.Marshal(legacy)
	if err != nil || string(got) != string(want) {
		t.Fatal("/2 serialized bytes changed")
	}
	current := Launch{Version: SnapshotLaunchVersion}
	data, err := json.Marshal(current)
	if err != nil || ValidateAuthorityVersion(current, data) != nil {
		t.Fatalf("valid /3: %s %v", data, err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"roots", "effective_cells", "read_standing", "read_grant_standing", "read_withheld"} {
		if _, exists := raw[key]; exists {
			t.Fatalf("/3 serializes frozen authority %s", key)
		}
		raw[key] = json.RawMessage(`null`)
		bad, err := json.Marshal(raw)
		if err != nil {
			t.Fatal(err)
		}
		if ValidateAuthorityVersion(current, bad) == nil {
			t.Fatalf("/3 accepted frozen authority %s even as null", key)
		}
		delete(raw, key)
	}
	current.Roots = []string{"team:alpha"}
	if _, err := json.Marshal(current); err == nil {
		t.Fatal("/3 accepted populated frozen roots")
	}
}

// TestJoinsRideBothLaunchVersions pins that the declared joins are carried and accepted by /2
// and /3 alike: they are declaration, not frozen authority.
func TestJoinsRideBothLaunchVersions(t *testing.T) {
	for _, version := range []string{"yolo.call-broker-launch/2", SnapshotLaunchVersion} {
		in := Launch{Version: version, Joins: []loopholedecl.CallBrokerJoin{{Cell: "trigger", Resource: "pipeline"}}}
		data, err := json.Marshal(in)
		if err != nil || ValidateAuthorityVersion(in, data) != nil {
			t.Fatalf("%s: %s %v", version, data, err)
		}
		var back Launch
		if err := json.Unmarshal(data, &back); err != nil || len(back.Joins) != 1 || back.Joins[0].Resource != "pipeline" {
			t.Fatalf("%s: joins lost: %+v %v", version, back.Joins, err)
		}
	}
	if data, _ := json.Marshal(Launch{Version: SnapshotLaunchVersion}); strings.Contains(string(data), "joins") {
		t.Fatalf("empty joins serialized: %s", data)
	}
}
