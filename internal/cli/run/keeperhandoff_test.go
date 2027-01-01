package run

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/image"
	"github.com/mschulkind-oss/yolo-jail/internal/jailcontent"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/perf"
)

// TestLauncherToKeeperHandoffSpans pins the structured perf spans covering the launcher side of
// the handoff between launch.refresh_jail_briefings and the keeper's started event.
func TestLauncherToKeeperHandoffSpans(t *testing.T) {
	home := packHome(t)
	writeUserPacks(t, home, `[]`)
	ws := t.TempDir()
	t.Setenv("PATH", t.TempDir())

	savedSpawner := defaultKeeperSpawner
	t.Cleanup(func() { defaultKeeperSpawner = savedSpawner })
	defaultKeeperSpawner = func(launch *Options, planPath string, progress, lifeline, lock *os.File,
		reserved []*os.File) (func() int, error) {
		if _, err := readKeeperPlan(planPath); err != nil {
			return nil, err
		}
		fd, err := syscall.Dup(int(progress.Fd()))
		if err != nil {
			return nil, err
		}
		prog := os.NewFile(uintptr(fd), "fake-keeper-progress")
		done := make(chan struct{})
		go func() {
			defer close(done)
			defer prog.Close()
			_ = writeFrame(prog, frameStarted, []byte("4242"))
		}()
		return func() int {
			<-done
			return 0
		}, nil
	}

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
	scope.Finalize()

	tt := readLaunchTrace(t)
	starts := map[string]int{}
	ends := map[string]int{}
	firstStart := map[string]int{}
	firstEnd := map[string]int{}
	for i, m := range tt.lane {
		name, _ := m["name"].(string)
		switch m["k"] {
		case "start":
			starts[name]++
			if _, ok := firstStart[name]; !ok {
				firstStart[name] = i
			}
		case "end":
			ends[name]++
			if _, ok := firstEnd[name]; !ok {
				firstEnd[name] = i
			}
		}
	}

	wantOrdered := []string{
		"launch.refresh_jail_briefings",
		"launch.post_briefing.mcp_callbacks",
		"launch.post_briefing.record_metadata",
		"launch.post_briefing.preflights",
		"launch.post_briefing.records",
		"launch.post_briefing.disclosures",
		"launch.build_keeper_plan",
		"launch.prepare_keeper_handoff",
		"launch.keeper_write_plan",
		"launch.keeper_spawn",
		"launch.await_keeper_started",
		"launch.await_container_spawned",
	}
	// The launch's own commit and image record run on the real Run path, before the handoff.
	for _, name := range []string{"launch.record_current_image", "launch.commit_home", "launch.prepare_keeper_handoff"} {
		if starts[name] != 1 || ends[name] != 1 {
			t.Errorf("real launch caller for %s: starts=%d ends=%d, want 1/1", name, starts[name], ends[name])
		}
	}
	prevEnd := -1
	for _, name := range wantOrdered {
		if starts[name] != 1 || ends[name] != 1 {
			t.Errorf("handoff span %s: starts=%d ends=%d, want 1/1", name, starts[name], ends[name])
			continue
		}
		if firstStart[name] <= prevEnd {
			t.Errorf("handoff span %s started at %d, want after previous span end %d", name, firstStart[name], prevEnd)
		}
		if firstEnd[name] <= firstStart[name] {
			t.Errorf("handoff span %s ended at %d before start %d", name, firstEnd[name], firstStart[name])
		}
		prevEnd = firstEnd[name]
	}
}

// TestKeeperHandoffStartupSpansAndPreCollector pins the keeper's pre-collector records and
// check_plan sub-spans between keeper lifetime start and launch.start_loopholes, without
// adopting the launcher's YOLO_WRAPPER_START_NS or inventing unavailable process start evidence.
func TestKeeperHandoffStartupSpansAndPreCollector(t *testing.T) {
	t.Run("recorded pre-collector and check_plan sub-spans", func(t *testing.T) {
		tree := t.TempDir()
		root := filepath.Join(tree, "demo")
		if err := os.MkdirAll(root, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "pack.json"), []byte(`{"contributes":[]}`), 0o644); err != nil {
			t.Fatal(err)
		}
		pk, probs := packload.LoadDir(root, "demo")
		if len(probs) > 0 {
			t.Fatalf("LoadDir: %v", probs)
		}
		if err := packload.WritePackTreeRecord(tree, []*packload.Pack{pk}); err != nil {
			t.Fatal(err)
		}
		now := time.Now()
		t.Setenv(WrapperStartNSEnv, fmt.Sprintf("%d", now.Add(-500*time.Millisecond).UnixNano()))

		var scope *InvocationScope
		var ctx string
		var session *sessionLock
		f := startKeeperFixtureWith(t, true, func(p *keeperPlan) {
			lock, _, err := takeSessionLock(p.Cname)
			if err != nil {
				t.Fatal(err)
			}
			session = lock
			scope, ctx = launcherWaitingContext(t, p.Workspace, p.Cname)
			p.PerfRecording, p.TraceContext = true, ctx
			p.PackTree = tree
			p.Packs = []string{"demo"}
		}, func(o *Options) {
			o.ProcessStartTime = func() (time.Time, string) { return now.Add(-40 * time.Millisecond), "" }
			o.RecordPreCollector("keeper.read_plan", 3*time.Millisecond)
		})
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
		lines := laneLines(t, lanes[0])

		startIdx := map[string]int{}
		endIdx := map[string]int{}
		records := map[string]int{}
		for i, m := range lines {
			name, _ := m["name"].(string)
			switch m["k"] {
			case "start":
				if _, ok := startIdx[name]; !ok {
					startIdx[name] = i
				}
			case "end":
				if _, ok := endIdx[name]; !ok {
					endIdx[name] = i
				}
			case "record":
				records[name]++
			}
		}

		if records["keeper.pre_collector"] != 1 {
			t.Errorf("keeper.pre_collector records = %d, want 1", records["keeper.pre_collector"])
		}
		if records["keeper.read_plan"] != 1 {
			t.Errorf("keeper.read_plan records = %d, want 1", records["keeper.read_plan"])
		}
		if records["process.wrapper"] != 0 {
			t.Errorf("keeper must not record launcher's process.wrapper, got %d", records["process.wrapper"])
		}

		checkStart, okCS := startIdx["keeper.check_plan"]
		checkEnd, okCE := endIdx["keeper.check_plan"]
		loopholesStart, okLS := startIdx["launch.start_loopholes"]
		if !okCS || !okCE || !okLS {
			t.Fatalf("missing keeper.check_plan (%v,%v) or launch.start_loopholes (%v)", okCS, okCE, okLS)
		}
		for _, name := range []string{
			"keeper.check_plan.decode_config",
			"keeper.check_plan.load_pack_tree",
			"keeper.check_plan.verify_services",
		} {
			s, okS := startIdx[name]
			e, okE := endIdx[name]
			if !okS || !okE {
				t.Errorf("span %s missing start(%v) or end(%v)", name, okS, okE)
				continue
			}
			if s <= checkStart || e >= checkEnd || e >= loopholesStart || s >= e {
				t.Errorf("span %s [%d,%d] not nested inside keeper.check_plan [%d,%d] before launch.start_loopholes (%d)",
					name, s, e, checkStart, checkEnd, loopholesStart)
			}
		}
	})

	t.Run("unavailable OS start emits note without inventing record", func(t *testing.T) {
		var scope *InvocationScope
		var ctx string
		var session *sessionLock
		f := startKeeperFixtureWith(t, true, func(p *keeperPlan) {
			lock, _, err := takeSessionLock(p.Cname)
			if err != nil {
				t.Fatal(err)
			}
			session = lock
			scope, ctx = launcherWaitingContext(t, p.Workspace, p.Cname)
			p.PerfRecording, p.TraceContext = true, ctx
		}, func(o *Options) {
			o.ProcessStartTime = func() (time.Time, string) { return time.Time{}, "/proc/self/stat unavailable" }
		})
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
		var sawNote bool
		for _, m := range laneLines(t, lanes[0]) {
			if m["k"] == "record" && m["name"] == "keeper.pre_collector" {
				t.Fatalf("invented keeper.pre_collector when OS start unavailable: %v", m)
			}
			if m["k"] == "note" && m["name"] == "keeper.pre_collector.unavailable" {
				sawNote = true
			}
		}
		if !sawNote {
			t.Errorf("missing keeper.pre_collector.unavailable note")
		}
	})
}

// TestKeeperHandoffPreservesInvariantsAndReusesLoopholeSet verifies JL-D20 (build stamp),
// JL-D35 (staged pack-tree load without scanning skills dirs), and JL-D68 (bidirectional
// service-plan verification) through checkPlanWithSet.
func TestKeeperHandoffPreservesInvariantsAndReusesLoopholeSet(t *testing.T) {
	// Build a staged pack tree with both a loophole and a skills directory so we can prove
	// JL-D35 adopts loopholes from the staged tree while skipping skills-dir adoption.
	tree := t.TempDir()
	root := filepath.Join(tree, "acme")
	mod := filepath.Join(root, "loopholes", "acme-proxy")
	skillDir := filepath.Join(root, "skills", "demo")
	if err := os.MkdirAll(mod, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("# demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	manifest := `{"name":"acme-proxy","transport":"none","host_daemon":{"cmd":["/bin/true"],"publishes":"socket"}}`
	if err := os.WriteFile(filepath.Join(mod, "manifest.jsonc"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "pack.json"),
		[]byte(`{"contributes":[{"kind":"loophole","from":"loopholes/acme-proxy"},{"kind":"skills","from":"skills"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	p, probs := packload.LoadDir(root, "acme")
	if len(probs) > 0 {
		t.Fatalf("LoadDir: %v", probs)
	}
	if err := packload.WritePackTreeRecord(tree, []*packload.Pack{p}); err != nil {
		t.Fatal(err)
	}

	t.Run("JL-D20 refuses mismatched build stamp", func(t *testing.T) {
		k := planCheckKeeper(t, tree, []string{"acme"}, []string{"acme-proxy"})
		k.plan.Build = "0.0.0@other-commit"
		if _, _, _, err := k.checkPlanWithSet(); err == nil || !strings.Contains(err.Error(), "0.0.0@other-commit") {
			t.Fatalf("want JL-D20 build mismatch refusal, got %v", err)
		}
	})

	t.Run("JL-D35 refuses pack-name mismatch against staged tree", func(t *testing.T) {
		k := planCheckKeeper(t, tree, []string{"different-pack"}, []string{"acme-proxy"})
		if _, _, _, err := k.checkPlanWithSet(); err == nil || !strings.Contains(err.Error(), "different-pack") {
			t.Fatalf("want JL-D35 pack mismatch refusal, got %v", err)
		}
	})

	t.Run("JL-D68 refuses undisclosed service keeper would start", func(t *testing.T) {
		k := planCheckKeeper(t, tree, []string{"acme"}, nil)
		if _, _, _, err := k.checkPlanWithSet(); err == nil || !strings.Contains(err.Error(), `"acme-proxy"`) {
			t.Fatalf("want JL-D68 undisclosed-service refusal, got %v", err)
		}
	})

	t.Run("JL-D68 refuses disclosed service keeper would not start", func(t *testing.T) {
		k := planCheckKeeper(t, tree, []string{"acme"}, []string{"acme-proxy", "ghost-service"})
		if _, _, _, err := k.checkPlanWithSet(); err == nil || !strings.Contains(err.Error(), `"ghost-service"`) {
			t.Fatalf("want JL-D68 missing-service refusal, got %v", err)
		}
	})

	t.Run("matching plan returns verified loophole set and skips skills adoption", func(t *testing.T) {
		k := planCheckKeeper(t, tree, []string{"acme"}, []string{"acme-proxy"})
		jailcontent.SetPackSkillDirs(nil)
		t.Cleanup(func() { jailcontent.SetPackSkillDirs(nil) })

		cfg, set, allow, err := k.checkPlanWithSet()
		if err != nil {
			t.Fatalf("checkPlanWithSet: %v", err)
		}
		if cfg == nil || allow == nil {
			t.Fatalf("want non-nil cfg and allow, got cfg=%v allowNil=%v", cfg, allow == nil)
		}
		if _, ok := set.Lookup("acme-proxy"); !ok {
			t.Errorf("returned loophole set missing staged pack's acme-proxy")
		}
		if got := k.o.hostServiceNamesFrom(set, allow, "podman", cfg); !slices.Equal(got, []string{"acme-proxy"}) {
			t.Errorf("hostServiceNamesFrom = %v, want [acme-proxy]", got)
		}
		if dirs := jailcontent.PackSkillDirs(); len(dirs) != 0 {
			t.Errorf("keeper checkPlan adopted %d pack skill dirs (%v), want 0", len(dirs), dirs)
		}
	})
}

// TestPinnedLoopholeSetAvoidsDuplicateDiscovery verifies that pinning the converged host loophole
// set on Options serves hostServiceNames, plannedLoopholeNames, and noteLoopholesOff without
// re-reading pack modules.
func TestPinnedLoopholeSetAvoidsDuplicateDiscovery(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	emptyLoopholeDirs(t)
	t.Cleanup(packRecordScope())

	tree := stagedLoopholeTree(t)
	packs, err := loadKeeperPackTree(tree)
	if err != nil {
		t.Fatal(err)
	}
	adoptKeeperPackRecords(packs)

	cfg := jsonx.NewOrderedMap()
	o := NewDefaultOptions()
	fillDefaults(&o)

	set := o.hostLoopholeSet(cfg)
	o.pinnedLoopholeSet = &set
	// Clear process-wide pack modules after pinning: if hostServiceNames or plannedLoopholeNames
	// re-discovered instead of reusing pinnedLoopholeSet, acme-proxy would disappear.
	adoptKeeperPackRecords(nil)

	if got := o.hostServiceNames("podman", cfg); !slices.Equal(got, []string{"acme-proxy"}) {
		t.Errorf("hostServiceNames with pinned set = %v, want [acme-proxy]", got)
	}
	if got := o.plannedLoopholeNames("podman", cfg); !slices.Equal(got, []string{"acme-proxy"}) {
		t.Errorf("plannedLoopholeNames with pinned set = %v, want [acme-proxy]", got)
	}
	o.pinnedLoopholeSet = nil
	if got := o.plannedLoopholeNames("podman", cfg); len(got) != 0 {
		t.Errorf("plannedLoopholeNames after unpinning = %v, want empty", got)
	}
}
