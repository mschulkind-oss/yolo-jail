package callbrokerinput

import (
	"encoding/json"
	"testing"
)

// Default read-only roots are frozen workspace authority like Roots: /2 carries them, while
// /3 takes them only from the live source snapshot and refuses them even as null.
func TestDefaultReadOnlyRootsAreFrozenAuthorityOnlyForSnapshotLaunches(t *testing.T) {
	legacy := Launch{Version: "yolo.call-broker-launch/2", DefaultReadOnlyRoots: []string{"s3://public-data"}}
	data, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	if _, has := raw["default_read_only_roots"]; !has {
		t.Fatalf("/2 launch dropped default read-only roots: %s", data)
	}

	current := Launch{Version: SnapshotLaunchVersion}
	if data, err := json.Marshal(current); err != nil || ValidateAuthorityVersion(current, data) != nil {
		t.Fatalf("valid /3 refused: %s %v", data, err)
	}
	current.DefaultReadOnlyRoots = []string{"s3://public-data"}
	if _, err := json.Marshal(current); err == nil {
		t.Fatal("/3 accepted populated default read-only roots")
	}
	bad := []byte(`{"version":"yolo.call-broker-launch/3","default_read_only_roots":null}`)
	if ValidateAuthorityVersion(Launch{Version: SnapshotLaunchVersion}, bad) == nil {
		t.Fatal("/3 accepted default read-only roots even as null")
	}
}
