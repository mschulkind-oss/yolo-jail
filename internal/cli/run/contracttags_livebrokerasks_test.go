package run

import (
	"slices"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/callbrokerinput"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
)

// TestCallBrokerLaunchAlwaysTakesSnapshot pins the writer behind callBrokersTakeSnapshot: a
// call-broker launch input is always the snapshot version (/3), so every call-broker this build
// starts reads on_request per request and takes its asks from a snapshot (ZRL-D13). A /2 writer
// would make the live-broker-asks tag a lie, so this test fails if one appears.
func TestCallBrokerLaunchAlwaysTakesSnapshot(t *testing.T) {
	lp := &loopholes.Loophole{Name: "tasks", Pack: "fixture", Source: loopholes.SourcePack, Enabled: true,
		CallBroker: &loopholedecl.CallBroker{Source: "tasks", Front: "cli", Program: "tasks", Classifier: []string{"classify"}}}
	input, err := selectedCallBrokerLaunchInput(lp, map[string][]config.ScopeRepo{"tasks": nil},
		map[string]map[string]config.CallBrokerCellPolicy{"tasks": {}}, nil, config.AuthServiceGrantResult{}, "")
	if err != nil {
		t.Fatal(err)
	}
	if input.Version != callbrokerinput.SnapshotLaunchVersion {
		t.Fatalf("selected call-broker launch input version = %q, want %q", input.Version, callbrokerinput.SnapshotLaunchVersion)
	}
	if !callBrokersTakeSnapshot() {
		t.Fatal("callBrokersTakeSnapshot must hold while the only writer writes the snapshot version")
	}
}

// TestLiveBrokerAsksIsPerLaunchAndProvedFromTheJail pins c5: a launch advertises the tag (it is
// not in the frozen base list), and a jail's inspected tags prove it only when present.
func TestLiveBrokerAsksIsPerLaunchAndProvedFromTheJail(t *testing.T) {
	if slices.Contains(launchContractTags, contractLiveBrokerAsks) {
		t.Fatal("live-broker-asks must be per launch, not in the frozen base list")
	}
	tags := launchContractTagsFor("podman", false)
	if !slices.Contains(strings.Split(tags, ","), contractLiveBrokerAsks) {
		t.Fatalf("a podman launch with no call-broker must still advertise %s; tags = %s", contractLiveBrokerAsks, tags)
	}
	if !jailHasLiveBrokerAsks([]string{"YOLO_CONTRACT_TAGS=" + tags}) {
		t.Fatal("a jail whose launch advertises the tag must prove it")
	}
	without := strings.Replace(tags, ","+contractLiveBrokerAsks, "", 1)
	if jailHasLiveBrokerAsks([]string{"YOLO_CONTRACT_TAGS=" + without}) {
		t.Fatal("a jail without the tag must not prove live on_request")
	}
	if jailHasLiveBrokerAsks(nil) {
		t.Fatal("an unreadable listing must not prove the tag")
	}
}

// TestLiveBrokerAsksReachesThePlanForOnRequest pins that the plan's on_request row is applied now
// only when the jail proves the tag, through keyOutcome's brokerAsks input.
func TestLiveBrokerAsksReachesThePlanForOnRequest(t *testing.T) {
	if o, _ := keyOutcome("podman", "on_request", false, true); o != outcomeAppliedNow {
		t.Errorf("on_request with the tag: outcome = %v, want applied now", o)
	}
	if o, _ := keyOutcome("podman", "on_request", false, false); o != outcomeNextRestart {
		t.Errorf("on_request without the tag: outcome = %v, want at next restart", o)
	}
	if o, _ := keyOutcome("container", "on_request", false, true); o != outcomeNextRestart {
		t.Errorf("on_request on Apple Container: outcome = %v, want at next restart", o)
	}
}
