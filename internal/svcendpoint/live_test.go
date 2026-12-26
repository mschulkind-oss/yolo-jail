package svcendpoint

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// THE LIVE FILE WINS OVER THE LAUNCH-TIME ONE. The launch-time directory is writable from the jail,
// so a file forged there must not displace the endpoint the host published in the read-only one;
// and only a regular file there counts.
func TestALiveEndpointIsNeverDisplacedByALaunchTimeOne(t *testing.T) {
	dir := t.TempDir()
	old := liveBrokersDir
	liveBrokersDir = dir
	t.Cleanup(func() { liveBrokersDir = old })
	forged := filepath.Join(t.TempDir(), "svc"+paths.ServiceEndpointExt)
	if err := os.WriteFile(forged, []byte("127.0.0.1:1 Zm9yZ2Vk token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := ResolveEndpoint("svc", forged); got != forged {
		t.Errorf("with no live file: %s, want the launch-time one", got)
	}
	live := LiveEndpointPath("svc")
	if err := os.Symlink(forged, live); err != nil {
		t.Fatal(err)
	}
	if got := ResolveEndpoint("svc", forged); got != forged {
		t.Errorf("a symlink in the live directory was taken as an endpoint: %s", got)
	}
	if err := os.Remove(live); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(live, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, launch := range []string{forged, ""} {
		if got := ResolveEndpoint("svc", launch); got != live {
			t.Errorf("ResolveEndpoint(launch=%q) = %s, want the live file", launch, got)
		}
	}
}
