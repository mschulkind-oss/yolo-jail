package macosuser

// buildplantiming_test.go pins buildPlan's child spans on the launch's collector
// (docs/reference/perf-logging.md, the macos_user family): each phase inside the build_plan
// step is spanned as macos_user.build_plan.<phase>, every one starts and ends, and each ends
// inside the build_plan step. Deleting a phase's span, or the collector's use, fails this.

import (
	"slices"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/perf"
)

// buildPlanPhases are the phases buildPlan spans, in the order it runs them.
var buildPlanPhases = []string{
	"env",
	"disclosures",
	"node_floor",
	"program_readiness",
	"provision_fast_path",
	"home_overlay",
	"pack_trees",
	"darwin_user_tmpdir",
	"assemble",
}

func TestBuildPlanSpansEachPhaseUnderBuildPlan(t *testing.T) {
	var rec []string
	d := mockDeps(&rec)
	ws := "/Users/Shared/yolo/proj"
	fakeSupervisor(&d, &rec, ws, "", readyLine, "", false)
	d.GuestBinaries = func(string) (string, error) { return "/opt/yolo/bin/darwin-arm64", nil }
	log, events := recordingLog()
	d.Perf = log
	o := newOpts(ws)
	o.Config = provisionCfg()
	o.JailDaemons = openAIAdapterDaemons("")
	if rc := RunMacosUser(d, o); rc != 42 {
		t.Fatalf("rc = %d", rc)
	}

	var phases []string
	for _, name := range spanEnds(events) {
		if after, ok := strings.CutPrefix(name, "macos_user.build_plan."); ok {
			phases = append(phases, after)
		}
	}
	for _, want := range buildPlanPhases {
		if !slices.Contains(phases, want) {
			t.Errorf("no macos_user.build_plan.%s span ended; ended build_plan children: %v", want, phases)
		}
	}

	// Every child starts and ends once, and each ends while build_plan is open: the step's own
	// end comes after its last child.
	open := map[string]int{}
	buildPlanOpen := false
	for _, e := range *events {
		switch {
		case e.Name == "macos_user.build_plan":
			buildPlanOpen = e.Kind == perf.KindStart
		case strings.HasPrefix(e.Name, "macos_user.build_plan."):
			if !buildPlanOpen {
				t.Errorf("%s ran outside macos_user.build_plan", e.Name)
			}
			if e.Kind == perf.KindStart {
				open[e.Name]++
			} else {
				open[e.Name]--
			}
		}
	}
	for name, n := range open {
		if n != 0 {
			t.Errorf("%s starts minus ends = %d, want 0", name, n)
		}
	}
}
