package run

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/perf"
	yoloruntime "github.com/mschulkind-oss/yolo-jail/internal/runtime"
)

func TestRunPreCollectorAndWrapperSpansUseActualStartEvidence(t *testing.T) {
	t.Run("actual wrapper and OS start evidence", func(t *testing.T) {
		_, ws, _, _ := attachStagingFixture(t)
		now := time.Now()
		wrapperStart := now.Add(-200 * time.Millisecond)
		osStart := now.Add(-50 * time.Millisecond)
		t.Setenv(WrapperStartNSEnv, fmt.Sprintf("%d", wrapperStart.UnixNano()))

		scope := NewInvocationScope()
		t.Cleanup(scope.Finalize)
		attachThroughRun(t, ws, func(o *Options) {
			recordingOn(o)
			o.InvocationScope = scope
			o.ProcessStartTime = func() (time.Time, string) { return osStart, "" }
		})

		tt := readLaunchTrace(t)
		var wrapperRecords, preCollectorRecords int
		for _, m := range tt.lane {
			if m["k"] == "record" {
				switch m["name"] {
				case "process.wrapper":
					wrapperRecords++
					if dur, ok := m["dur"].(float64); !ok || dur <= 0 {
						t.Errorf("process.wrapper dur = %v, want > 0", m["dur"])
					}
				case "process.pre_collector":
					preCollectorRecords++
					if dur, ok := m["dur"].(float64); !ok || dur <= 0 {
						t.Errorf("process.pre_collector dur = %v, want > 0", m["dur"])
					}
				}
			}
		}
		if wrapperRecords != 1 || preCollectorRecords != 1 {
			t.Fatalf("want 1 process.wrapper and 1 process.pre_collector record, got wrapper=%d pre_collector=%d",
				wrapperRecords, preCollectorRecords)
		}
	})

	t.Run("unavailable OS start and invalid wrapper carrier are not invented", func(t *testing.T) {
		_, ws, _, _ := attachStagingFixture(t)
		t.Setenv(WrapperStartNSEnv, "not-a-timestamp")

		scope := NewInvocationScope()
		t.Cleanup(scope.Finalize)
		attachThroughRun(t, ws, func(o *Options) {
			recordingOn(o)
			o.InvocationScope = scope
			o.ProcessStartTime = func() (time.Time, string) { return time.Time{}, "/proc/self/stat unavailable" }
		})

		tt := readLaunchTrace(t)
		var sawWrapperNote, sawPreCollectorNote bool
		for _, m := range tt.lane {
			if m["k"] == "record" && (m["name"] == "process.wrapper" || m["name"] == "process.pre_collector") {
				t.Fatalf("invented record when start evidence was unavailable: %v", m)
			}
			if m["k"] == "note" {
				switch m["name"] {
				case "process.wrapper.unavailable":
					sawWrapperNote = true
				case "process.pre_collector.unavailable":
					sawPreCollectorNote = true
				}
			}
		}
		if !sawWrapperNote || !sawPreCollectorNote {
			t.Fatalf("want unavailable notes, got wrapper=%v pre_collector=%v", sawWrapperNote, sawPreCollectorNote)
		}
		legacy, err := os.ReadFile(filepath.Join(ws, ".yolo", "logs", HostPerfLogName))
		if err != nil {
			t.Fatalf("host-perf.log: %v", err)
		}
		if strings.Contains(string(legacy), "not-a-timestamp") {
			t.Errorf("invalid wrapper carrier echoed into host-perf.log:\n%s", legacy)
		}
	})
}

func TestRunPhase1AndPreLockSpansWithoutDuplicates(t *testing.T) {
	checkSpans := func(t *testing.T, ws string, requireStagePacks bool) {
		t.Helper()
		scope := NewInvocationScope()
		t.Cleanup(scope.Finalize)
		attachThroughRun(t, ws, func(o *Options) {
			recordingOn(o)
			o.InvocationScope = scope
		})

		tt := readLaunchTrace(t)
		starts := map[string]int{}
		ends := map[string]int{}
		marks := map[string]int{}
		for _, m := range tt.lane {
			name, _ := m["name"].(string)
			switch m["k"] {
			case "start":
				starts[name]++
			case "end":
				ends[name]++
			case "mark":
				marks[name]++
			}
		}

		if marks["probes.done"] != 1 || starts["probes.done"] != 0 || ends["probes.done"] != 0 {
			t.Fatalf("probes.done must remain a single mark, got marks=%d starts=%d ends=%d",
				marks["probes.done"], starts["probes.done"], ends["probes.done"])
		}

		wantSpans := []string{
			"launch.probe.repo_root",
			"launch.probe.ensure_storage",
			"launch.probe.config_migration",
			"launch.probe.config",
			"launch.probe.resource_group",
			"launch.probe.host_import_exclusions",
			"launch.probe.setup",
			"launch.probe.network_refusal",
			"launch.probe.runtime",
			"launch.source_skew",
			"launch.pin_helper",
			"launch.select_home",
			"launch.prepare_pack_pins",
			"launch.channel",
			"launch.jail_grant",
			"launch.jail_daemons",
		}
		if requireStagePacks {
			wantSpans = append(wantSpans, "launch.stage_packs")
		} else if starts["launch.stage_packs"] != ends["launch.stage_packs"] || starts["launch.stage_packs"] > 1 {
			t.Errorf("span launch.stage_packs: starts=%d ends=%d, want balanced <= 1",
				starts["launch.stage_packs"], ends["launch.stage_packs"])
		}
		for _, name := range wantSpans {
			if starts[name] != 1 || ends[name] != 1 {
				t.Errorf("span %s: starts=%d ends=%d, want 1/1", name, starts[name], ends[name])
			}
		}
		if starts["launch.refresh_configured_packs"] != ends["launch.refresh_configured_packs"] || starts["launch.refresh_configured_packs"] > 1 {
			t.Errorf("launch.refresh_configured_packs: starts=%d ends=%d, want balanced <= 1",
				starts["launch.refresh_configured_packs"], ends["launch.refresh_configured_packs"])
		}
	}

	t.Run("warm attach", func(t *testing.T) {
		_, ws, _, _ := attachStagingFixture(t)
		checkSpans(t, ws, false)
	})

	t.Run("fallback staging without live tree", func(t *testing.T) {
		_, ws, _, _ := attachStagingFixture(t)
		cname := yoloruntime.JailName(ws, "podman-self")
		if err := os.Remove(paths.LivePackTreeRecord(cname)); err != nil {
			t.Fatalf("remove live pack tree record: %v", err)
		}
		checkSpans(t, ws, true)
	})
}

func TestKeeperContainerCreateSpanEndsOnFirstOutput(t *testing.T) {
	t.Run("ends on pid 1 first output before ready", func(t *testing.T) {
		saved := keeperStartJailMain
		t.Cleanup(func() { keeperStartJailMain = saved })

		wroteFirst := make(chan struct{})
		var wroteOnce bool

		keeperStartJailMain = func(argv []string, stdout, stderr io.Writer, onExit func()) (*jailMain, error) {
			wrappedErr := firstWriteWriter{
				w: stderr,
				onFirst: func() {
					if !wroteOnce {
						wroteOnce = true
						close(wroteFirst)
					}
				},
			}
			return saved(argv, stdout, wrappedErr, onExit)
		}

		var scope *InvocationScope
		var ctx string
		var session *sessionLock
		f := startKeeperFixture(t, true, func(p *keeperPlan) {
			lock, _, err := takeSessionLock(p.Cname)
			if err != nil {
				t.Fatal(err)
			}
			session = lock
			p.PerfRecording = true
			scope, ctx = launcherWaitingContext(t, p.Workspace, p.Cname)
			p.TraceContext = ctx
		})

		<-wroteFirst

		if !f.relay() {
			t.Fatalf("the relay ended before ready:\n%s", f.errOut.String())
		}
		session.release()
		if rc := f.wait(); rc != 0 {
			t.Fatalf("the keeper ended %d", rc)
		}
		scope.Finalize()

		tr, _ := perf.ParseContext(ctx)
		lanes := keeperLanes(filepath.Join(paths.TracesDir(), tr.Trace.String()))
		if len(lanes) != 1 {
			t.Fatalf("want 1 keeper lane, got %v", lanes)
		}
		var starts, ends int
		var startIdx, endIdx, spawnedIdx int = -1, -1, -1
		for i, m := range laneLines(t, lanes[0]) {
			if m["name"] == "container.create" {
				switch m["k"] {
				case "start":
					starts++
					startIdx = i
				case "end":
					ends++
					endIdx = i
				}
			}
			if m["k"] == "mark" && m["name"] == "jail_main.spawned" {
				spawnedIdx = i
			}
		}
		if starts != 1 || ends != 1 {
			t.Fatalf("container.create starts=%d ends=%d, want 1/1", starts, ends)
		}
		if startIdx < 0 || spawnedIdx < 0 || endIdx < 0 || !(startIdx < spawnedIdx && startIdx < endIdx) {
			t.Errorf("unexpected event order: start=%d spawned=%d end=%d", startIdx, spawnedIdx, endIdx)
		}
	})

	t.Run("ends cleanly when runtime start fails", func(t *testing.T) {
		saved := keeperStartJailMain
		t.Cleanup(func() { keeperStartJailMain = saved })
		keeperStartJailMain = func(argv []string, stdout, stderr io.Writer, onExit func()) (*jailMain, error) {
			return nil, errors.New("boom")
		}

		var scope *InvocationScope
		var ctx string
		f := startKeeperFixture(t, true, func(p *keeperPlan) {
			p.PerfRecording = true
			scope, ctx = launcherWaitingContext(t, p.Workspace, p.Cname)
			p.TraceContext = ctx
		})
		if f.relay() {
			t.Fatal("expected relay to fail when start failed")
		}
		if rc := f.wait(); rc == 0 {
			t.Fatal("expected non-zero keeper exit")
		}
		scope.Finalize()

		tr, _ := perf.ParseContext(ctx)
		lanes := keeperLanes(filepath.Join(paths.TracesDir(), tr.Trace.String()))
		if len(lanes) != 1 {
			t.Fatalf("want 1 keeper lane, got %v", lanes)
		}
		var starts, ends int
		for _, m := range laneLines(t, lanes[0]) {
			if m["name"] == "container.create" {
				switch m["k"] {
				case "start":
					starts++
				case "end":
					ends++
				}
			}
		}
		if starts != 1 || ends != 1 {
			t.Fatalf("container.create on failure: starts=%d ends=%d, want 1/1", starts, ends)
		}
	})
}
