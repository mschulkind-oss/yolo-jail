package macosuser

// materializeprogress_test.go pins the CALL SITES that hand the nix build step's progress line to
// Deps.MaterializeDarwin (RunMacosUser's materialize step and materializeForkToolchain). Each test
// fails if either site stops passing its line, or stops clearing the detail before "done".

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/progress"
)

// progressStubClock is a hand-advanced clock and Tick channel, so no test waits on real time.
type progressStubClock struct{ t time.Time }

func (c *progressStubClock) now() time.Time { return c.t }

func progressStubConfig() (progress.Config, *progressStubClock) {
	clk := &progressStubClock{t: time.Unix(1_700_000_000, 0)}
	return progress.Config{Immediate: true, Now: clk.now, Tick: make(chan time.Time)}, clk
}

// narratingMaterialize is a MaterializeDarwin that reports the way darwinpkg's observer does: a
// transient status, a heartbeat past the interval, and a persistent notice.
func narratingMaterialize(clk *progressStubClock, ok bool) func(string, []any, *progress.Line) (*Darwin, bool, error) {
	return func(_ string, _ []any, line *progress.Line) (*Darwin, bool, error) {
		line.Set("Fetching foo")
		clk.t = clk.t.Add(progress.DefaultHeartbeat)
		line.Tick()
		line.Println("the skip-eval check timed out")
		if !ok {
			return nil, false, errFake("boom")
		}
		return &Darwin{PathPrefix: []string{"/nix/store/floor/bin"}, System: "aarch64-darwin"}, true, nil
	}
}

func checkNarration(t *testing.T, out, label string, wantDone bool) {
	t.Helper()
	if !strings.Contains(out, label+"… Fetching foo (15s)") {
		t.Errorf("the detail did not surface beside the elapsed tick:\n%s", out)
	}
	if !strings.Contains(out, "the skip-eval check timed out\n") {
		t.Errorf("the notice was not emitted onto Out:\n%s", out)
	}
	if wantDone {
		if !strings.Contains(out, label+": done (15") || strings.Contains(out, "done — Fetching foo") {
			t.Errorf("done did not clear the transient detail:\n%s", out)
		}
	} else if !strings.Contains(out, label+": failed — Fetching foo") {
		t.Errorf("a failed build did not keep its last detail:\n%s", out)
	}
}

func TestRunMacosUserHandsTheBuildLineToMaterialize(t *testing.T) {
	for _, ok := range []bool{true, false} {
		var buf bytes.Buffer
		d := mockDeps(nil)
		cfg, clk := progressStubConfig()
		d.Out, d.Progress = &buf, cfg
		d.MaterializeDarwin = narratingMaterialize(clk, ok)
		RunMacosUser(d, newOpts("/Users/Shared/yolo/proj"))
		checkNarration(t, buf.String(), "Building the sandbox's tools with nix", ok)
	}
}

func TestMaterializeForkToolchainHandsTheBuildLineToMaterialize(t *testing.T) {
	for _, ok := range []bool{true, false} {
		var buf bytes.Buffer
		d := mockDeps(nil)
		cfg, clk := progressStubConfig()
		d.Out, d.Progress = &buf, cfg
		d.MaterializeDarwin = narratingMaterialize(clk, ok)
		opts, _ := forkBuildActOptions(t)
		materializeForkToolchain(d, printer{w: d.Out}, opts)
		checkNarration(t, buf.String(), "Building the fork build's tools with nix (the floor a macos-user launch runs on)", ok)
	}
}
