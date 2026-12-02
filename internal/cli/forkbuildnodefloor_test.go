package cli

// forkbuildnodefloor_test.go pins FP-D26's CLI call sites: forkBuildChildArgv, runForkBuildJail
// and forkBuildRunJail all carry the fork's resolved NodeFloor through captureSeal into
// macosuser.ForkBuildOptions.NodeFloor, and runForkBuildJail refuses an invalid --node-floor.

import (
	"bytes"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/macosuser"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

func TestMacosUserForkBuildChildCarriesNodeFloorToTheAct(t *testing.T) {
	f := forkBuildHome(t)
	f.NodeFloor = "25"
	b := forkBuild{Fork: f, Commit: forkTestCommit, Platform: "darwin/arm64"}

	argv := forkBuildChildArgv(t.TempDir(), b, false, "macos-user")
	if !slices.Contains(argv, "--node-floor=25") {
		t.Fatalf("forkBuildChildArgv omitted --node-floor=25: %q", argv)
	}
	_, got := runChildArgvOnMac(t, argv)
	if len(got) != 1 || got[0].NodeFloor != "25" {
		t.Fatalf("macForkBuildAct got %+v, want NodeFloor=25", got)
	}

	// Omitted when NodeFloor is empty.
	f.NodeFloor = ""
	argvEmpty := forkBuildChildArgv(t.TempDir(), forkBuild{Fork: f, Commit: forkTestCommit, Platform: "darwin/arm64"},
		false, "macos-user")
	for _, a := range argvEmpty {
		if strings.HasPrefix(a, "--node-floor=") {
			t.Fatalf("forkBuildChildArgv emitted %q when NodeFloor is empty", a)
		}
	}
}

func TestForkBuildJailRefusesInvalidNodeFloor(t *testing.T) {
	var errBuf bytes.Buffer
	rc := runForkBuildJail([]string{
		"--workspace=" + t.TempDir(), "--bin=tool", "--build-id=abc",
		"--node-floor=>=25", "--only=forkpack", "--", "true",
	}, io.Discard, &errBuf)
	if rc != 2 || !strings.Contains(errBuf.String(), "invalid --node-floor") {
		t.Fatalf("runForkBuildJail = %d (%q), want rc=2 with invalid --node-floor", rc, errBuf.String())
	}
}

func TestInProcessForkBuildRunJailCarriesNodeFloorToTheAct(t *testing.T) {
	f := forkBuildHome(t)
	f.NodeFloor = "24.2"
	b := forkBuild{Fork: f, Commit: forkTestCommit, Platform: "darwin/arm64"}

	var got []macosuser.ForkBuildOptions
	prevAct := macForkBuildAct
	macForkBuildAct = func(_ macosuser.Deps, opts macosuser.ForkBuildOptions, _, _ string, _ bool) int {
		got = append(got, opts)
		return 0
	}
	t.Cleanup(func() { macForkBuildAct = prevAct })
	withFakeCaptureJail(t, func(o run.Options) int {
		if o.MacosUserRun == nil {
			t.Fatal("runCaptureJail left MacosUserRun nil")
		}
		return o.MacosUserRun(nil, o.Workspace, nil, nil, "/repo", "/packs",
			macosuser.HomeOverlay{}, macosuser.HostContext{}, false, nil, nil, macosuser.JailDaemons{})
	})

	ws := t.TempDir()
	rc := forkBuildRunJail(ws, b, captureStreams{out: io.Discard, errw: io.Discard}, false, captureAct{runtime: "macos-user"})
	if rc != 0 {
		t.Fatalf("forkBuildRunJail = %d, want 0", rc)
	}
	if len(got) != 1 || got[0].NodeFloor != "24.2" {
		t.Fatalf("macForkBuildAct got %+v, want NodeFloor=24.2", got)
	}

	// Ensure a fork with no NodeFloor passes "".
	b.Fork = packload.Fork{Pack: f.Pack, Base: f.Base, Bin: f.Bin, Source: f.Source, Build: f.Build, Produces: f.Produces}
	got = nil
	if rc := forkBuildRunJail(ws, b, captureStreams{out: io.Discard, errw: io.Discard}, false, captureAct{runtime: "macos-user"}); rc != 0 {
		t.Fatalf("forkBuildRunJail(empty) = %d, want 0", rc)
	}
	if len(got) != 1 || got[0].NodeFloor != "" {
		t.Fatalf("macForkBuildAct(empty) got %+v, want empty NodeFloor", got)
	}
}
