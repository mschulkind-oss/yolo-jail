package callbrokerinput

import (
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
)

// preparedFor builds a valid prepared generation and the launch input it must join. The record
// holds roots as the prepare step writes them: an empty list for a /3 snapshot launch, which is
// equal to nil under the joint's comparison, and the input's roots for a /2 launch.
func preparedFor(version string, inputRoots, recordRoots []string) (PreparedHTTPClientGeneration, Launch) {
	identities := map[string]loopholedecl.CallBrokerProgramIdentity{}
	in := Launch{Version: version, Source: "tasks", Loophole: "tasks-http", Pack: "tasks-pack", Front: "http",
		FrontJailID: "front", DeclarationHash: "d", HTTPFrontGeneration: "gen-1", Roots: inputRoots, ProgramIdentities: identities}
	g := PreparedHTTPClientGeneration{Version: PreparedHTTPClientGenerationVersion, Phase: "prepared", Generation: "gen-1",
		Container: "jail", FrontJailID: "front", Runtime: "podman", Setup: "podman-self", PackTree: "pt", LaunchID: "1234567890abcdef",
		Loophole: "tasks-http", Front: "http", Pack: "tasks-pack", Source: "tasks", DeclarationHash: "d", Roots: recordRoots,
		ProgramIdentities: identities, Clients: []PreparedHTTPClientPlan{{Bin: "b", Pack: "tasks-pack", Front: "tasks-http",
			RecipePack: "tasks-pack", RecipeIdentity: "r", TokenVariable: "T", URLVariable: "U", TrustVariable: "C"}}}
	return g, in
}

// A /3 input carries no roots; the scope file's approved roots are checked by the scope, not the
// input. It is accepted with the scope's roots, refused if the input also carries roots, and the
// /2 rule (the scope's roots equal the input's) still holds for /2.
func TestPreparedClientJoinSkipsTheRootsComparisonOnlyForSnapshotLaunches(t *testing.T) {
	scopeRoots := []string{"team:alpha"}
	g3, in3 := preparedFor(SnapshotLaunchVersion, nil, []string{})
	if err := ValidatePreparedHTTPClientLaunch(g3, in3, "jail", "1234567890abcdef", "tasks", scopeRoots); err != nil {
		t.Fatalf("a /3 launch with approved scope roots must join: %v", err)
	}
	// The record agrees with the input here, so only the /3 roots check can refuse.
	gBad, inBad := preparedFor(SnapshotLaunchVersion, []string{"team:alpha"}, []string{"team:alpha"})
	if err := ValidatePreparedHTTPClientLaunch(gBad, inBad, "jail", "1234567890abcdef", "tasks", scopeRoots); err == nil {
		t.Fatal("a /3 input that carries roots must be refused")
	}
	g2, in2 := preparedFor("yolo.call-broker-launch/2", []string{"team:beta"}, []string{"team:beta"})
	if err := ValidatePreparedHTTPClientLaunch(g2, in2, "jail", "1234567890abcdef", "tasks", scopeRoots); err == nil {
		t.Fatal("a /2 launch whose scope roots differ from its input must be refused")
	}
	g2ok, in2ok := preparedFor("yolo.call-broker-launch/2", []string{"team:alpha"}, []string{"team:alpha"})
	if err := ValidatePreparedHTTPClientLaunch(g2ok, in2ok, "jail", "1234567890abcdef", "tasks", scopeRoots); err != nil {
		t.Fatalf("a /2 launch whose roots agree must join: %v", err)
	}
}
