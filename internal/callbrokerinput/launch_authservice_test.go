package callbrokerinput

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestLaunchFreezesAuthServiceGrantsAndKeepsV2Bytes pins c3: the granted set and the approval
// path round-trip, and a launch without them serializes with no new keys.
func TestLaunchFreezesAuthServiceGrantsAndKeepsV2Bytes(t *testing.T) {
	in := Launch{Version: "yolo.call-broker-launch/2", Loophole: "tasks", GrantedAuthServices: []string{"google-drive"},
		AuthServiceApprovalPath: "/state/w.auth-services.json"}
	data, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var back Launch
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatal(err)
	}
	if len(back.GrantedAuthServices) != 1 || back.GrantedAuthServices[0] != "google-drive" || back.AuthServiceApprovalPath != in.AuthServiceApprovalPath {
		t.Fatalf("frozen grant did not round-trip: %+v", back)
	}
	plain, err := json.Marshal(Launch{Version: "yolo.call-broker-launch/2", Loophole: "tasks"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(plain), "granted_auth_services") || strings.Contains(string(plain), "auth_service_approval_path") {
		t.Fatalf("empty grant added keys to a /2 launch: %s", plain)
	}
}
