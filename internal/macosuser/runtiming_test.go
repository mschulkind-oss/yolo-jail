package macosuser

// runtiming_test.go pins RunMacosUser's spans on the launch's collector (Deps.Perf;
// docs/reference/perf-logging.md, the macos_user family): every step of a launch in order, the
// session's span ended before the teardown's own, and a refused step's span ended without the
// steps after it. Deleting the collector's use, or a step's begin, fails these.

import (
	"io"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/perf"
	"github.com/mschulkind-oss/yolo-jail/internal/progress"
	"github.com/mschulkind-oss/yolo-jail/internal/tracefile"
)

// spanEnds is the names of every span that ended among events, in order.
func spanEnds(events *[]perf.Event) []string {
	var out []string
	for _, e := range *events {
		if e.Kind == perf.KindEnd {
			out = append(out, e.Name)
		}
	}
	return out
}

// recordingLog is a collector whose events the test reads back.
func recordingLog() (*perf.Log, *[]perf.Event) {
	var events []perf.Event
	return perf.New(nil, func(e perf.Event) { events = append(events, e) }), &events
}

func TestRunMacosUserSpansEveryStepInOrder(t *testing.T) {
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
	// The top-level steps only: each step's own sub-spans (macos_user.<step>.<sub>) are
	// stagetiming_test.go's.
	var got []string
	for _, name := range spanEnds(events) {
		if strings.Count(name, ".") == 1 {
			got = append(got, name)
		}
	}
	want := []string{"preconditions", "context_preflight", "materialize", "host_nix",
		"guest_binaries", "ca_trust", "build_plan", "workspace_lock", "session_sweep", "install_profile",
		"stage", "env_file", "bootstrap", "provision", "start_jail_daemons", "service_probe", "agent",
		"stop_jail_daemons", "remove_env_file", "release_pack_tree"}
	for i := range want {
		want[i] = "macos_user." + want[i]
	}
	if !slices.Equal(got, want) {
		t.Errorf("the launch's spans ended as\n  %s\nwant\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
	// Every span that started ended: a dangling start is a hang in the host perf log.
	starts, ends := 0, 0
	for _, e := range *events {
		if e.Recorded {
			continue // a completed interval is recorded as one end line with no start
		}
		switch e.Kind {
		case perf.KindStart:
			starts++
		case perf.KindEnd:
			ends++
		}
	}
	if starts != ends {
		t.Errorf("%d spans started and %d ended", starts, ends)
	}
}

// A REFUSED BUILD ends its own span, and no later step's is ever started.
func TestAFailedMaterializeEndsItsSpanAndStartsNoLaterOne(t *testing.T) {
	d := mockDeps(nil)
	d.MaterializeDarwin = func(string, []any, *progress.Line) (*Darwin, bool, error) { return nil, false, errFake("no build") }
	log, events := recordingLog()
	d.Perf = log
	if rc := RunMacosUser(d, newOpts("/Users/Shared/yolo/proj")); rc != 1 {
		t.Fatalf("rc = %d, want the refusal", rc)
	}
	got := spanEnds(events)
	want := []string{"macos_user.preconditions", "macos_user.context_preflight",
		"macos_user.materialize"}
	if !slices.Equal(got, want) {
		t.Errorf("a refused build's spans: %v, want %v", got, want)
	}
	for _, e := range *events {
		if e.Kind == perf.KindStart && !slices.Contains(want, e.Name) {
			t.Errorf("a step after the refusal started: %s", e.Name)
		}
		if e.Kind == perf.KindMark && e.Name == sessionExecMark {
			t.Errorf("a refused launch emitted %s", sessionExecMark)
		}
	}
}

// THE STARTUP WINDOW ENDS AT AGENT HANDOFF (TR-D10): RunMacosUser emits session.exec
// immediately before RunWithProxy, so a multi-hour agent session closes the startup window
// at handoff instead of extending it through macos_user.agent.
func TestRunMacosUserMarksSessionExecAtAgentHandoff(t *testing.T) {
	var rec []string
	d := mockDeps(&rec)
	ws := "/Users/Shared/yolo/proj"
	fakeSupervisor(&d, &rec, ws, "", readyLine, "", false)
	d.GuestBinaries = func(string) (string, error) { return "/opt/yolo/bin/darwin-arm64", nil }

	now := time.Unix(1700000000, 0)
	clock := func() time.Time {
		now = now.Add(time.Millisecond)
		return now
	}
	tr := perf.MintTrace()
	traceRoot := t.TempDir()
	var events []perf.Event
	log := perf.NewTraced(clock, tr, perf.TraceSink(traceRoot, "launcher", tr, io.Discard), func(e perf.Event) {
		events = append(events, e)
	})
	d.Perf = log

	var atProxy []perf.Event
	d.RunWithProxy = func([]string) int {
		atProxy = append([]perf.Event(nil), events...)
		now = now.Add(2 * time.Hour)
		return 0
	}

	o := newOpts(ws)
	o.Config = provisionCfg()
	o.JailDaemons = openAIAdapterDaemons("")
	if rc := RunMacosUser(d, o); rc != 0 {
		t.Fatalf("rc = %d, want 0", rc)
	}

	var sawExec bool
	var agentStarted bool
	var probeEnded bool
	for _, e := range atProxy {
		if e.Kind == perf.KindEnd && e.Name == "macos_user.service_probe" {
			probeEnded = true
		}
		if e.Kind == perf.KindStart && e.Name == "macos_user.agent" {
			agentStarted = true
		}
		if e.Kind == perf.KindMark && e.Name == sessionExecMark {
			sawExec = true
			if !probeEnded || !agentStarted {
				t.Errorf("session.exec emitted before agent handoff (probeEnded=%v agentStarted=%v)", probeEnded, agentStarted)
			}
		}
	}
	if !sawExec {
		t.Fatalf("RunWithProxy entered without %s mark; events at handoff: %+v", sessionExecMark, atProxy)
	}

	parsed, err := tracefile.ReadDir(filepath.Join(traceRoot, tr.ID.String()))
	if err != nil {
		t.Fatalf("tracefile.ReadDir: %v", err)
	}
	sum := tracefile.Summarize(parsed, tracefile.Options{})
	if !sum.WindowEnded {
		t.Fatal("summary.WindowEnded = false, want true from session.exec")
	}
	if sum.Window() >= time.Minute {
		t.Errorf("summary.Window() = %v, want < 1m (session.exec should close window before 2h agent run)", sum.Window())
	}
	for _, top := range sum.Top {
		if top.Span.Name == "macos_user.agent" && top.Own >= time.Second {
			t.Errorf("macos_user.agent own time in startup window = %v, want < 1s", top.Own)
		}
	}
}

// A DRY RUN times nothing: it runs no step.
func TestADryRunRecordsNoSpan(t *testing.T) {
	d := mockDeps(nil)
	log, events := recordingLog()
	d.Perf = log
	o := newOpts("/Users/Shared/yolo/proj")
	o.DryRun = true
	RunMacosUser(d, o)
	if len(*events) != 0 {
		t.Errorf("a dry run recorded %d events", len(*events))
	}
}
