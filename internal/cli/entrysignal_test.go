package cli

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/darwinpkg"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/macosuser"
	"github.com/mschulkind-oss/yolo-jail/internal/nixchildren"
	"github.com/mschulkind-oss/yolo-jail/internal/procgroup"
	"github.com/mschulkind-oss/yolo-jail/internal/procgroup/procgrouptest"
	"github.com/mschulkind-oss/yolo-jail/internal/reporoot"
	"github.com/mschulkind-oss/yolo-jail/internal/testtmp"
)

const (
	captureSignalChildEnv = "YOLO_CAPTURE_SIGNAL_CHILD"
	hostSignalChildEnv    = "YOLO_HOST_SIGNAL_CHILD"
	applySignalChildEnv   = "YOLO_APPLY_SIGNAL_CHILD"
	entrySignalHeldEnv    = "YOLO_ENTRY_SIGNAL_HELD"
)

// entryNixStandIn is a nix whose build holds the FIFO at held open in the foreground (a background job
// of a non-interactive sh ignores SIGINT), started through nixchildren.Start exactly as
// darwinpkg.MaterializeAt starts its nix. It returns once that nix exits.
func entryNixStandIn(t *testing.T, held string) func() error {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "nix")
	script := "#!/bin/sh\nsleep 600 3>'" + held + "'\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return func() error {
		cmd := exec.Command(bin)
		procgroup.LeadGroup(cmd)
		release, err := nixchildren.Start(cmd)
		if err != nil {
			return err
		}
		defer release()
		return cmd.Wait()
	}
}

// TestASigtermToCaptureEndsItsNixGrandchild (PS-D2, the capture host entry): a SIGTERM sent to
// `yolo capture` alone ends the nix that its macos-user fork build materializes the floor with, and
// the grandchild that nix forked. The entry's own arm (nixchildren.StopOnSignal) is what ends it;
// without one the signal's default action ended yolo and left nix running with no parent.
func TestASigtermToCaptureEndsItsNixGrandchild(t *testing.T) {
	if os.Getenv(captureSignalChildEnv) == "1" {
		held := os.Getenv(entrySignalHeldEnv)
		forkBuildHome(t)
		t.Setenv("YOLO_SETUP", "seatbelt-yolo-account")
		standIn := entryNixStandIn(t, held)
		forkToolchainMaterialize = func(string, []any, string, string, io.Writer, *darwinpkg.MaterializeObserver) (*darwinpkg.DarwinPackages, error) {
			return nil, standIn()
		}
		macForkBuildAct = func(d macosuser.Deps, _ macosuser.ForkBuildOptions, _, _ string, _ bool) int {
			if _, _, err := d.MaterializeDarwin("/flake", nil, nil); err != nil {
				return 1
			}
			return 0
		}
		withFakeCaptureJail(t, func(o run.Options) int {
			return o.MacosUserRun(jsonx.NewOrderedMap(), o.Workspace, nil, nil, "/flake", "/packs",
				macosuser.HomeOverlay{}, macosuser.HostContext{}, false, jsonx.NewOrderedMap(), nil, macosuser.JailDaemons{})
		})
		runCapture([]string{"capture", "probetool"})
		os.Exit(0)
	}
	h := procgrouptest.NewHolder(t)
	cmd := exec.Command(os.Args[0], "-test.run=^TestASigtermToCaptureEndsItsNixGrandchild$")
	cmd.Env = testtmp.ChildEnv(append(os.Environ(), captureSignalChildEnv+"=1", entrySignalHeldEnv+"="+h.Path, "TMPDIR="+t.TempDir()))
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = cmd.Wait()
	}()
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	procgrouptest.AwaitGrandchildEnd(t, h, func() {
		if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
			t.Fatal(err)
		}
	}, done)
}

// TestASigtermToHostEndsItsNixGrandchild (PS-D2, the host floor entry): a SIGTERM sent to `yolo host`
// alone, while its launch materializes the floor's nix closure, ends that nix and its grandchild.
func TestASigtermToHostEndsItsNixGrandchild(t *testing.T) {
	if os.Getenv(hostSignalChildEnv) == "1" {
		held := os.Getenv(entrySignalHeldEnv)
		const floorNixProgram = `{"kind":"program","bin":"floorcli","via":"npm","package":"floorcli-pkg",` +
			`"install_hints":{"nix":"floorcli-nix"}}`
		floorHostFixtureWith(t, floorNixProgram, `,"provisioners":{"host":["nix"]}`)
		stubBins(t, "nix")
		repo := t.TempDir()
		resolveHostFloorBundle = func() (reporoot.Resolution, bool) {
			return reporoot.Resolution{Root: repo}, true
		}
		standIn := entryNixStandIn(t, held)
		hostFloorNixMaterialize = func(string, []any, string, string, io.Writer) (*darwinpkg.DarwinPackages, error) {
			return nil, standIn()
		}
		captureHostExec(t)
		runHost([]string{"--", "floorcli"})
		os.Exit(0)
	}
	h := procgrouptest.NewHolder(t)
	cmd := exec.Command(os.Args[0], "-test.run=^TestASigtermToHostEndsItsNixGrandchild$")
	cmd.Env = testtmp.ChildEnv(append(os.Environ(), hostSignalChildEnv+"=1", entrySignalHeldEnv+"="+h.Path, "TMPDIR="+t.TempDir()))
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = cmd.Wait()
	}()
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	procgrouptest.AwaitGrandchildEnd(t, h, func() {
		if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
			t.Fatal(err)
		}
	}, done)
}

// TestASigtermToApplyEndsItsNixGrandchild (PS-D2, the apply entry): a SIGTERM sent to `yolo apply`
// alone, while its host apply materializes the floor's nix closure, ends that nix and its grandchild.
// The floor is reached through applyHostFloor -> floor.Ensure -> hostFloorNixMaterialize, which no
// arm of its own covers.
func TestASigtermToApplyEndsItsNixGrandchild(t *testing.T) {
	if os.Getenv(applySignalChildEnv) == "1" {
		held := os.Getenv(entrySignalHeldEnv)
		const floorNixProgram = `{"kind":"program","bin":"floorcli","via":"npm","package":"floorcli-pkg",` +
			`"install_hints":{"nix":"floorcli-nix"}}`
		floorHostFixtureWith(t, floorNixProgram, `,"provisioners":{"host":["nix"]}`)
		stubBins(t, "nix")
		repo := t.TempDir()
		resolveHostFloorBundle = func() (reporoot.Resolution, bool) {
			return reporoot.Resolution{Root: repo}, true
		}
		standIn := entryNixStandIn(t, held)
		hostFloorNixMaterialize = func(string, []any, string, string, io.Writer) (*darwinpkg.DarwinPackages, error) {
			return nil, standIn()
		}
		captureHostExec(t)
		runApply([]string{"apply", "--setup", "host-self", "--assert"})
		os.Exit(0)
	}
	h := procgrouptest.NewHolder(t)
	cmd := exec.Command(os.Args[0], "-test.run=^TestASigtermToApplyEndsItsNixGrandchild$")
	cmd.Env = testtmp.ChildEnv(append(os.Environ(), applySignalChildEnv+"=1", entrySignalHeldEnv+"="+h.Path, "TMPDIR="+t.TempDir()))
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = cmd.Wait()
	}()
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	procgrouptest.AwaitGrandchildEnd(t, h, func() {
		if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
			t.Fatal(err)
		}
	}, done)
}
