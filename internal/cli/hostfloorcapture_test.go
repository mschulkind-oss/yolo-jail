package cli

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/hostfloor"
	"github.com/mschulkind-oss/yolo-jail/internal/hostfloor/floortest"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// TestHostSharedRefreshHonorsNoAutoCapture pins the gate refreshHostSharedProgramsForLaunch
// takes before it may capture a missing host copy (running its installer): with
// YOLO_NO_AUTO_CAPTURE set the refresh must not run, and without it the refresh may.
func TestHostSharedRefreshHonorsNoAutoCapture(t *testing.T) {
	t.Setenv(NoAutoCaptureEnv, "1")
	if hostSharedRefreshMayCapture() {
		t.Fatal("host shared refresh may capture while " + NoAutoCaptureEnv + " is set")
	}
	t.Setenv(NoAutoCaptureEnv, "")
	if !hostSharedRefreshMayCapture() {
		t.Fatal("host shared refresh is off without " + NoAutoCaptureEnv)
	}
}

// TestRefreshHostSharedProgramsForLaunchDoesNotCaptureUnderNoAutoCapture is the call-site
// regression for refreshHostSharedProgramsForLaunch itself: a user-selected shared-without-shim
// program would be built into the host floor on this launch, so the floor is constructed only
// when the gate lets the refresh run. Removing the gate fails the first half (newHostFloor is hit).
func TestRefreshHostSharedProgramsForLaunchDoesNotCaptureUnderNoAutoCapture(t *testing.T) {
	home := floortest.ResolvedTemp(t)
	t.Setenv("HOME", home)
	t.Setenv("YOLO_VERSION", "")
	t.Chdir(t.TempDir())

	packDir := filepath.Join(floortest.ResolvedTemp(t), "gatepack")
	if err := os.MkdirAll(packDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(packDir, "pack.json"), []byte(`{"name":"gatepack","contributes":[
	  {"kind":"program","bin":"gatecli","via":"npm","package":"gatecli-pkg","host_wrapper":false}
	]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	userCfg(t, home, `{"host_management":"own","packs":["file://`+packDir+`"]}`)

	pack, probs := packload.LoadDir(packDir, "gatepack")
	if len(probs) > 0 {
		t.Fatalf("LoadDir: %v", probs)
	}
	packs := []*packload.Pack{pack}

	origFloor := newHostFloor
	t.Cleanup(func() { newHostFloor = origFloor })
	floorBuilt := 0
	newHostFloor = func(outWriter io.Writer, progs []hostfloor.Program) *hostfloor.Floor {
		floorBuilt++
		return &hostfloor.Floor{
			Dir:          paths.HostFloorDir(),
			Node:         hostfloor.NodeDist{BaseURL: "http://127.0.0.1:1", Shipped: floortest.Shipped},
			Environ:      []string{"npm_config_registry=http://127.0.0.1:1"},
			Home:         home,
			Out:          outWriter,
			ManualUpdate: true,
		}
	}

	t.Setenv(NoAutoCaptureEnv, "1")
	var stderr bytes.Buffer
	refreshHostSharedProgramsForLaunch(packs, nil, &stderr)
	if floorBuilt != 0 {
		t.Fatalf("refresh built the host floor %d time(s) under %s; stderr:\n%s", floorBuilt, NoAutoCaptureEnv, stderr.String())
	}
	if _, err := os.Stat(filepath.Join(paths.HostFloorDir(), "bin", "gatecli")); err == nil {
		t.Fatal("refresh staged a host binary under " + NoAutoCaptureEnv)
	}

	// Control: with the gate open the same call reaches the floor, so the zero above is the gate's doing.
	t.Setenv(NoAutoCaptureEnv, "")
	stderr.Reset()
	refreshHostSharedProgramsForLaunch(packs, nil, &stderr)
	if floorBuilt != 1 {
		t.Fatalf("refresh without %s built the floor %d time(s), want 1; stderr:\n%s", NoAutoCaptureEnv, floorBuilt, stderr.String())
	}
}
