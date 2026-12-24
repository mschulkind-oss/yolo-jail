package callbroker

import (
	"bytes"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/loopholegrant"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// An ungranted call broker has no endpoint: its daemon never started. The launch names the
// standing in YOLO_LOOPHOLE_NO_GRANT_<SLUG>, and the forwarder must print that standing's §5
// refusal, not the "host broker is not running" text meant for a missing active daemon.
func TestForwardCLIUngrantedStandingPrintsItsRefusalNotNotRunning(t *testing.T) {
	for _, standing := range []loopholegrant.Standing{loopholegrant.Requestable, loopholegrant.Pending, loopholegrant.NotAllowed} {
		t.Run(string(standing), func(t *testing.T) {
			refusal := loopholegrant.Refusal{Client: "aws-broker", Pack: "aws", Access: "read S3", Kind: "read", Standing: standing}
			env := map[string]string{paths.LoopholeNoGrantEnv("aws-broker"): refusal.MarshalEnv()}
			getenv := func(k string) string { return env[k] }
			var errOut bytes.Buffer
			rc := ForwardCLI("aws-broker", "act", []string{"s3", "ls"}, nil, &bytes.Buffer{}, &errOut, getenv)
			if rc != loopholegrant.RefusedExit {
				t.Fatalf("exit = %d, want %d", rc, loopholegrant.RefusedExit)
			}
			if strings.Contains(errOut.String(), "not running") {
				t.Fatalf("ungranted standing reported as a missing broker: %q", errOut.String())
			}
			if errOut.String() != refusal.Text() {
				t.Fatalf("stderr = %q, want the §5 refusal %q", errOut.String(), refusal.Text())
			}
		})
	}
}

// Without a no-grant refusal, a missing endpoint still means the broker is not running.
func TestForwardCLIMissingEndpointWithoutGrantRefusalSaysNotRunning(t *testing.T) {
	var errOut bytes.Buffer
	rc := ForwardCLI("aws-broker", "act", []string{"s3", "ls"}, nil, &bytes.Buffer{}, &errOut, func(string) string { return "" })
	if rc != 69 {
		t.Fatalf("exit = %d, want 69", rc)
	}
	if !strings.Contains(errOut.String(), "host broker is not running") {
		t.Fatalf("stderr = %q, want the not-running text", errOut.String())
	}
}
