package run

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/image"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/perf"
	yoloruntime "github.com/mschulkind-oss/yolo-jail/internal/runtime"
	"github.com/mschulkind-oss/yolo-jail/internal/storage"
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
			"launch.early_attach",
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
		// The early gate hit, so the runtime is the setup's and the readiness probe never runs.
		if starts["launch.probe.runtime"] != 0 {
			t.Errorf("span launch.probe.runtime ran on an early attach hit, want none")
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
		var starts, ends, spawnedCount int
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
				spawnedCount++
				spawnedIdx = i
			}
		}
		if starts != 1 || ends != 1 || spawnedCount != 1 {
			t.Fatalf("container.create starts=%d ends=%d jail_main.spawned=%d, want 1/1/1", starts, ends, spawnedCount)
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

func TestAttachHostGapSpans(t *testing.T) {
	_, ws, _, _ := attachStagingFixture(t)
	scope := NewInvocationScope()
	t.Cleanup(scope.Finalize)
	attachThroughRun(t, ws, func(o *Options) {
		recordingOn(o)
		o.InvocationScope = scope
	})

	tt := readLaunchTrace(t)
	starts := map[string]int{}
	ends := map[string]int{}
	for _, m := range tt.lane {
		name, _ := m["name"].(string)
		switch m["k"] {
		case "start":
			starts[name]++
		case "end":
			ends[name]++
		}
	}

	wantSpans := []string{
		"launch.reap_orphaned_jails",
		"launch.probe_running_container",
		"launch.probe_keeper",
		"attach.inspect_container_env",
		"attach.check_grant_and_setup",
		"attach.running_pack_view",
		"attach.validate_private_http",
		"attach.check_contract",
		"attach.hold_session_lock",
		"attach.live_apply",
		"launch.refresh_jail_briefings.mechanics_facts",
		"launch.refresh_jail_briefings.inputs",
		"launch.handoff_read",
		"launch.refresh_jail_briefings.prepare_skills",
		"launch.refresh_jail_briefings.write_briefings",
	}
	for _, name := range wantSpans {
		if starts[name] != 1 || ends[name] != 1 {
			t.Errorf("attach span %s: starts=%d ends=%d, want 1/1", name, starts[name], ends[name])
		}
	}
}

func TestFreshLaunchHostGapSpans(t *testing.T) {
	home := packHome(t)
	writeUserPacks(t, home, `[]`)
	ws := t.TempDir()
	t.Setenv("PATH", t.TempDir())

	var out, errOut bytes.Buffer
	o := dispatchOptions(t, ws, "podman", &out, &errOut, nil)
	recordingOn(o)
	repo, _ := o.RepoRoot()
	o.PathExists = func(p string) bool {
		return p == filepath.Join(prebuiltBinDir(repo.Root), "yolo-entrypoint")
	}
	o.Exec = func([]string, string, []string, time.Duration) ExecResult {
		return ExecResult{Ran: true, RC: 0}
	}
	o.autoLoad = func(image.AutoLoadOptions) image.LoadResult {
		return image.LoadResult{OK: true, Ref: "localhost/yolo-jail:test"}
	}
	scope := NewInvocationScope()
	t.Cleanup(scope.Finalize)
	o.InvocationScope = scope

	_ = Run(*o)

	tt := readLaunchTrace(t)
	starts := map[string]int{}
	ends := map[string]int{}
	records := map[string]int{}
	for _, m := range tt.lane {
		name, _ := m["name"].(string)
		switch m["k"] {
		case "start":
			starts[name]++
		case "end":
			ends[name]++
		case "record":
			records[name]++
		}
	}

	wantPreCollector := []string{
		"launch.pre_collector.arm_launch_record",
		"launch.pre_collector.early_guards",
		"launch.pre_collector.attach_launch_log",
	}
	for _, name := range wantPreCollector {
		if records[name] != 1 {
			t.Errorf("pre-collector record %s: count=%d, want 1", name, records[name])
		}
	}

	wantSpans := []string{
		// Window 1: launch.reap_orphaned_jails -> launch.auto_capture
		"launch.reap_orphaned_jails",
		"launch.probe_running_container",
		"launch.probe_keeper",
		"launch.check_config_changes",
		"launch.recompose_grants",
		"launch.check_doorway_placement",
		"launch.write_config_artifacts",
		"launch.recheck_running_container",
		"launch.find_stale_container",
		"launch.materialize_packs",
		"launch.prepare_fresh_skills",
		"launch.retire_stale_state",
		"launch.settings_preflight",
		"launch.prepare_programs",
		"launch.auto_capture",
		"launch.record_context",
		"launch.note_network",
		// Window 2: launch.unify_home -> launch.assemble_argv
		"launch.refresh_host_shared",
		"launch.ensure_durable_dir",
		"launch.retire_jail_venv",
		"launch.plan_store_packages",
		"launch.unify_home",
		"launch.deliver_channel",
		"launch.stage_jail_grant",
		"launch.mint_broker_certs",
		"launch.probe_store_prune",
		"launch.cache_relocations",
		"launch.resolve_mise_store",
		"launch.host_cas_alias",
		"launch.stage_host_files",
		"launch.ensure_shared_dirs",
		"launch.mark_mise_use_recording",
		"launch.host_ca_trust",
		"launch.build_home_skeleton",
		"launch.prepare_ctx_mounts",
		"launch.assemble_argv",
		"launch.refresh_jail_briefings.mechanics_facts",
		"launch.refresh_jail_briefings.skill_imports",
		"launch.refresh_jail_briefings.inputs",
		"launch.handoff_read",
		"launch.refresh_jail_briefings.render_builtins",
		"launch.refresh_jail_briefings.prepare_skills",
		"launch.refresh_jail_briefings.write_briefings",
	}
	for _, name := range wantSpans {
		if starts[name] != 1 || ends[name] != 1 {
			t.Errorf("fresh launch span %s: starts=%d ends=%d, want 1/1", name, starts[name], ends[name])
		}
	}
}

func evalGapTmpDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestFreshLaunchOverlapsAutoLoadImageAndMiseStore(t *testing.T) {
	home := packHome(t)
	ext := filepath.Join(evalGapTmpDir(t), "ext-mise-store")
	if err := os.MkdirAll(ext, 0o755); err != nil {
		t.Fatal(err)
	}
	cfgDir := filepath.Join(home, ".config", "yolo-jail")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "config.toml"),
		[]byte("packs = []\nmise_store = \""+ext+"\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ws := evalGapTmpDir(t)
	t.Setenv("PATH", t.TempDir())
	t.Setenv("YOLO_VERSION", "")

	podmanExec := func(argv []string, _ string, _ []string, _ time.Duration) ExecResult {
		if len(argv) >= 2 && argv[0] == "podman" && argv[1] == "info" {
			return ExecResult{Ran: true, RC: 0, Stdout: `{"Host":{"Security":{"Rootless":true}}}`}
		}
		return ExecResult{Ran: true, RC: 0}
	}

	t.Run("runs autoLoad and mise_store concurrently", func(t *testing.T) {
		var out, errOut bytes.Buffer
		o := dispatchOptions(t, ws, "podman", &out, &errOut, nil)
		repo, _ := o.RepoRoot()
		o.PathExists = func(p string) bool {
			return p == filepath.Join(prebuiltBinDir(repo.Root), "yolo-entrypoint")
		}
		o.Exec = podmanExec
		answeringPodman(o, `{"Host":{"Security":{"Rootless":true}}}`)

		autoEntered := make(chan struct{})
		miseEntered := make(chan struct{})
		release := make(chan struct{})

		o.autoLoad = func(image.AutoLoadOptions) image.LoadResult {
			close(autoEntered)
			select {
			case <-miseEntered:
			case <-time.After(5 * time.Second):
				t.Error("timed out waiting for resolve_mise_store to overlap with auto_load_image")
			}
			<-release
			return image.LoadResult{OK: true, Ref: "localhost/yolo-jail:test"}
		}
		o.MiseStoreMountProbe = func(p string) (storage.MiseStoreMountIdentity, error) {
			close(miseEntered)
			select {
			case <-autoEntered:
			case <-time.After(5 * time.Second):
				t.Error("timed out waiting for auto_load_image to overlap with resolve_mise_store")
			}
			close(release)
			return storage.MiseStoreMountIdentity{MountPoint: p, FSType: "ext4"}, nil
		}

		_ = Run(*o)
		select {
		case <-release:
		default:
			t.Fatalf("auto_load_image and resolve_mise_store did not overlap; stderr:\n%s", errOut.String())
		}
	})

	t.Run("autoLoad failure suppresses buffered mise_store error", func(t *testing.T) {
		var out, errOut bytes.Buffer
		o := dispatchOptions(t, ws, "podman", &out, &errOut, nil)
		repo, _ := o.RepoRoot()
		o.PathExists = func(p string) bool {
			return p == filepath.Join(prebuiltBinDir(repo.Root), "yolo-entrypoint")
		}
		o.Exec = podmanExec
		answeringPodman(o, `{"Host":{"Security":{"Rootless":true}}}`)
		o.autoLoad = func(image.AutoLoadOptions) image.LoadResult {
			return image.LoadResult{OK: false}
		}
		o.MiseStoreMountProbe = func(string) (storage.MiseStoreMountIdentity, error) {
			return storage.MiseStoreMountIdentity{}, errors.New("mise probe boom")
		}

		if rc := Run(*o); rc != 1 {
			t.Fatalf("Run rc=%d, want 1", rc)
		}
		if strings.Contains(errOut.String(), "mise probe boom") {
			t.Errorf("expected autoLoad failure to return before printing mise_store error, got stderr:\n%s", errOut.String())
		}
	})
}

// TestStartupDAGMiseRefusalExitsBeforeCommit pins Region B's contract for a stored mise-store
// refusal: the MISE node does not fail the region, and the refusal is reported and exits 1 once the
// image load has succeeded, before the serial commit runs.
func TestStartupDAGMiseRefusalExitsBeforeCommit(t *testing.T) {
	home := packHome(t)
	ext := filepath.Join(evalGapTmpDir(t), "ext-mise-store")
	if err := os.MkdirAll(ext, 0o755); err != nil {
		t.Fatal(err)
	}
	cfgDir := filepath.Join(home, ".config", "yolo-jail")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "config.toml"),
		[]byte("packs = []\nmise_store = \""+ext+"\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ws := evalGapTmpDir(t)
	t.Setenv("PATH", t.TempDir())
	t.Setenv("YOLO_VERSION", "")

	var out, errOut bytes.Buffer
	o := dispatchOptions(t, ws, "podman", &out, &errOut, nil)
	repo, _ := o.RepoRoot()
	o.PathExists = func(p string) bool {
		return p == filepath.Join(prebuiltBinDir(repo.Root), "yolo-entrypoint")
	}
	o.Exec = func(argv []string, _ string, _ []string, _ time.Duration) ExecResult {
		if len(argv) >= 2 && argv[0] == "podman" && argv[1] == "info" {
			return ExecResult{Ran: true, RC: 0, Stdout: `{"Host":{"Security":{"Rootless":true}}}`}
		}
		return ExecResult{Ran: true, RC: 0}
	}
	answeringPodman(o, `{"Host":{"Security":{"Rootless":true}}}`)
	imageLoaded := false
	o.autoLoad = func(image.AutoLoadOptions) image.LoadResult {
		imageLoaded = true
		return image.LoadResult{OK: true, Ref: "localhost/yolo-jail:test"}
	}
	o.MiseStoreMountProbe = func(string) (storage.MiseStoreMountIdentity, error) {
		return storage.MiseStoreMountIdentity{}, errors.New("mise refusal sentinel")
	}

	if rc := Run(*o); rc != 1 {
		t.Fatalf("Run rc=%d, want 1; stderr:\n%s", rc, errOut.String())
	}
	if !imageLoaded {
		t.Fatal("the image load did not run; a mise refusal must not stop it")
	}
	if !strings.Contains(errOut.String(), "mise refusal sentinel") {
		t.Errorf("the mise refusal was not reported; stderr:\n%s", errOut.String())
	}
}
