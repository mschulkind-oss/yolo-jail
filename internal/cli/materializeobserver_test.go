package cli

// materializeobserver_test.go pins the two cli call sites that wire a macos-user native build's
// progress line to darwinpkg's observer: the launch's (macosUserMaterialize) and the fork build's
// (materializeDarwinWith). Each fails if its observer wiring is deleted.

import (
	"bytes"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/darwinpkg"
	"github.com/mschulkind-oss/yolo-jail/internal/perf"
	"github.com/mschulkind-oss/yolo-jail/internal/progress"
)

// observerLine is a non-live progress line with a hand-advanced clock, written to buf.
func observerLine(buf *bytes.Buffer) (*progress.Line, func(time.Duration)) {
	now := time.Unix(1_700_000_000, 0)
	cfg := progress.Config{Immediate: true, Now: func() time.Time { return now }, Tick: make(chan time.Time)}
	return cfg.Start(buf, "Building"), func(d time.Duration) { now = now.Add(d) }
}

func driveObserver(t *testing.T, obs *darwinpkg.MaterializeObserver, line *progress.Line, advance func(time.Duration)) {
	t.Helper()
	if obs == nil || obs.OnStatus == nil || obs.OnNotice == nil {
		t.Fatalf("the build was handed observer %+v, want both OnStatus and OnNotice wired", obs)
	}
	obs.OnStatus("Fetching foo")
	advance(progress.DefaultHeartbeat)
	line.Tick()
	obs.OnNotice("the skip-eval check timed out")
}

func checkObserved(t *testing.T, out string) {
	t.Helper()
	if !strings.Contains(out, "Building… Fetching foo (15s)") {
		t.Errorf("the status did not surface beside the elapsed tick:\n%s", out)
	}
	if !strings.Contains(out, "the skip-eval check timed out\n") {
		t.Errorf("the notice was not emitted on the line's writer:\n%s", out)
	}
}

func TestLaunchMaterializeWiresTheObserverToTheLine(t *testing.T) {
	var buf bytes.Buffer
	line, advance := observerLine(&buf)
	orig := launchMaterialize
	t.Cleanup(func() { launchMaterialize = orig })
	launchMaterialize = func(_ string, _ []any, _ string, _ io.Writer, _ *perf.Log, obs *darwinpkg.MaterializeObserver) (*darwinpkg.DarwinPackages, error) {
		driveObserver(t, obs, line, advance)
		return &darwinpkg.DarwinPackages{PathPrefix: []string{"/nix/store/floor/bin"}}, nil
	}
	if _, ok, err := macosUserMaterialize(nil)("/flake", nil, line); !ok || err != nil {
		t.Fatalf("materialize = %v %v", ok, err)
	}
	checkObserved(t, buf.String())
}

func TestForkToolchainMaterializeWiresTheObserverToTheLine(t *testing.T) {
	var buf bytes.Buffer
	line, advance := observerLine(&buf)
	orig := forkToolchainMaterialize
	t.Cleanup(func() { forkToolchainMaterialize = orig })
	forkToolchainMaterialize = func(_ string, _ []any, _, _ string, _ io.Writer, obs *darwinpkg.MaterializeObserver) (*darwinpkg.DarwinPackages, error) {
		driveObserver(t, obs, line, advance)
		return &darwinpkg.DarwinPackages{PathPrefix: []string{"/nix/store/floor/bin"}}, nil
	}
	if _, ok, err := materializeDarwinWith("/flake", nil, "/out", line); !ok || err != nil {
		t.Fatalf("materialize = %v %v", ok, err)
	}
	checkObserved(t, buf.String())
}

func TestMaterializeObserverIsNilWithoutALine(t *testing.T) {
	if materializeObserver(nil) != nil {
		t.Error("a build with no progress line was handed an observer")
	}
}
