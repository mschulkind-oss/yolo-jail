package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// hostfloorapply_test.go pins `yolo host apply`'s floor stage at its call sites: the verb
// provisions the floor with the launch's own provisioning and removes what no selected pack
// delivers any more; the launch gate's apply touches the floor not at all; and the dependency
// pre-flight answers a floor program from the floor, never from PATH.

// TestHostApplyAssertProvisionsTheFloorAndRemovesADeselectedEntry: the dry run says what it
// would install and installs nothing; --assert installs it; dropping the pack from `packs` and
// asserting again removes the entry's launcher and record, and retains its install directory (a
// running host session may still read it; it used to be removed too), naming the one cleanup.
func TestHostApplyAssertProvisionsTheFloorAndRemovesADeselectedEntry(t *testing.T) {
	dist, _ := floorHostFixture(t, "")
	launcher := filepath.Join(paths.HostFloorDir(), "bin", "floorcli")

	rc, report := applyWith(t, false, nil)
	if rc != 0 || !strings.Contains(report, "floorcli: would install") {
		t.Fatalf("dry run rc=%d, want it to say it would install floorcli:\n%s", rc, report)
	}
	if _, err := os.Stat(launcher); err == nil || len(dist.NpmCalls("install")) != 0 {
		t.Fatalf("the dry run installed something")
	}

	rc, report = applyWith(t, true, nil)
	if rc != 0 {
		t.Fatalf("--assert rc=%d:\n%s", rc, report)
	}
	if _, err := os.Stat(launcher); err != nil {
		t.Fatalf("--assert did not provision floorcli (%v):\n%s", err, report)
	}
	if !strings.Contains(report, "floorcli 1.0.0, installed") {
		t.Errorf("the report does not say what it installed:\n%s", report)
	}

	writeFile(t, paths.UserConfigPath(), `{"packs":[]}`)
	rc, report = applyWith(t, true, nil)
	if rc != 0 || !strings.Contains(report, "floorcli: removed (no selected pack declares it any more)") {
		t.Fatalf("--assert after deselection rc=%d:\n%s", rc, report)
	}
	if _, err := os.Stat(launcher); err == nil {
		t.Errorf("%s survived the deselection", launcher)
	}
	if _, err := os.Stat(filepath.Join(paths.HostFloorDir(), "programs", "floorcli")); err != nil {
		t.Errorf("the deselection deleted install bytes a running host session may still read: %v", err)
	}
	if !strings.Contains(report, "automatic lease-gated reclaim") || !strings.Contains(report, "`yolo prune --apply` can reclaim more of them") {
		t.Errorf("the report does not name the retained versions' cleanup:\n%s", report)
	}
}

// TestTheLaunchGatesApplyNeverTouchesTheFloor: the gate's writing applies — the unattended one
// and the one it runs visibly on a terminal — are applyHostSurveyed without the verb's floor
// stage, so a launch neither installs every missing agent nor removes one: it installs only what
// it starts (resolveHostLaunchTarget). Driven through the gate's own two functions, so a gate that
// asked for the floor stage fails here. Each apply must still have run: the render it writes is
// checked, or a gate that applied nothing would pass.
func TestTheLaunchGatesApplyNeverTouchesTheFloor(t *testing.T) {
	for _, c := range []struct {
		name  string
		apply func(errw *bytes.Buffer, home string) bool
	}{
		{"unattended", func(errw *bytes.Buffer, home string) bool {
			return hostApplyGateApply(errw, "floorcli", home, nil)
		}},
		{"on a terminal", func(errw *bytes.Buffer, home string) bool {
			return hostApplyGateApplyInteractive(errw, strings.NewReader(""), home, "floorcli")
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			dist, _ := floorHostFixture(t, `,"host_wrappers":true`)
			home, err := os.UserHomeDir()
			if err != nil {
				t.Fatal(err)
			}
			var errw bytes.Buffer
			if !c.apply(&errw, home) {
				t.Fatalf("the gate's apply refused the launch:\n%s", errw.String())
			}
			if _, err := os.Stat(filepath.Join(paths.WrapDirUnder(home), "floorcli")); err != nil {
				t.Fatalf("the gate's apply did not run (no wrapper rendered: %v):\n%s", err, errw.String())
			}
			if _, err := os.Stat(paths.HostFloorDir()); err == nil || len(dist.NpmCalls("install")) != 0 {
				t.Errorf("the launch gate's apply provisioned the floor:\n%s", errw.String())
			}
		})
	}
}

// TestHostApplyAnswersAFloorProgramFromTheFloorNotFromPATH: floorcli is on no PATH, and the floor
// has not installed it yet. Probed through PATH it would be a MISSING declared dependency — a
// blocker the --assert refuses over, at a prompt it cannot answer here. Answered by the floor, it
// is the floor's to install, and the --assert completes (and installs it).
func TestHostApplyAnswersAFloorProgramFromTheFloorNotFromPATH(t *testing.T) {
	floorHostFixture(t, "")
	t.Setenv(paths.VerboseEnv, "1")
	rc, report := applyWith(t, false, nil)
	if rc != 0 || strings.Contains(report, "MISSING") {
		t.Fatalf("dry run rc=%d, and floorcli must not read as a missing dependency:\n%s", rc, report)
	}
	if !strings.Contains(report, "yolo installs it") {
		t.Errorf("the dependency line does not say the floor supplies floorcli:\n%s", report)
	}
	if rc, report := applyWith(t, true, nil); rc != 0 {
		t.Fatalf("--assert refused over a program the floor delivers (rc=%d):\n%s", rc, report)
	}
}

// TestCheckDepsAnswersAFloorProgramByItsFloorEntry: `yolo check-deps` asks the same question the
// apply's pre-flight does, and a program the floor delivers is not a missing host dependency
// whether or not any PATH has it.
func TestCheckDepsAnswersAFloorProgramByItsFloorEntry(t *testing.T) {
	floorHostFixture(t, "")
	var out, errw bytes.Buffer
	rc := checkDepsMain([]string{"--no-manifest"}, &out, &errw, false)
	if rc != 0 || !strings.Contains(out.String(), "floorcli") ||
		!strings.Contains(out.String(), "yolo installs it") {
		t.Fatalf("check-deps rc=%d, want floorcli answered by the floor:\n%s%s", rc, out.String(), errw.String())
	}
}
