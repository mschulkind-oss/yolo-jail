package macosuser

// provisionperf_test.go pins the provisioning stage's child spans and the host-side no-op fast
// path (docs/design/macos-user-provision-perf.md §2.3, §3) at their production call sites:
// RunMacosUser (the span step and the probes), runProvisionStage (the guest handoff and the
// receipt) and BuildRunPlanWithStages (the skip itself).

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/perf"
	"github.com/mschulkind-oss/yolo-jail/internal/provision"
)

func attrOf(e perf.Event, key string) string {
	for _, a := range e.Attrs {
		if a.Key == key {
			return a.Value
		}
	}
	return ""
}

// recorded returns the Recorded events named name.
func recorded(events []perf.Event, name string) []perf.Event {
	var out []perf.Event
	for _, e := range events {
		if e.Recorded && e.Name == name {
			out = append(out, e)
		}
	}
	return out
}

const stagePerfBody = "mise_install\t-\t1500\t0\n" +
	"tool_skills\t-\t20\t0\n" +
	"bootstrap\t-\t300\t0\n" +
	"launcher_install\tclaude\t4200\t0\n" +
	"launcher_install\tcodex\t100\t1\n" +
	"launcher_install\t-\t5\t0\n" + // a launcher_install names a program
	"bootstrap\tx\t5\t0\n" + // a stage-wide step names none
	"nonsense\t-\t5\t0\n" +
	"mise_install\t-\tabc\t0\n" +
	"short\tline\n"

// provisionRunDeps is a launch whose provisioning stage runs for real as far as the files go: the
// stage's argv writes stagePerfBody to the perf log and exits 0, and file reads and removes hit
// the workspace. The returned count is how many times the stage ran.
func provisionRunDeps(t *testing.T, ws string) (Deps, *int) {
	t.Helper()
	var rec []string
	d := mockDeps(&rec)
	d.PathIsDir = func(string) bool { return true }
	d.RemoveFile = removeFileReal
	d.ReadFile = readFileReal
	ran := 0
	run := d.Run
	d.Run = func(argv []string) int {
		if strings.Contains(strings.Join(argv, " "), "yolo provisioning") {
			ran++
			if err := os.WriteFile(provision.ProvisionPerfLog(ws), []byte(stagePerfBody), 0o644); err != nil {
				t.Fatal(err)
			}
			return 0
		}
		return run(argv)
	}
	return d, &ran
}

func provisionWorkspace(t *testing.T) string {
	t.Helper()
	ws, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(ws, ".yolo", "logs"), 0o755); err != nil {
		t.Fatal(err)
	}
	return ws
}

func TestRunMacosUserRecordsTheStagesChildSpansAndThenSkipsAnUnchangedRelaunch(t *testing.T) {
	ws := provisionWorkspace(t)
	d, ran := provisionRunDeps(t, ws)
	log, events := recordingLog()
	d.Perf = log
	o := newOpts(ws)
	o.Config = provisionCfg()
	if rc := RunMacosUser(d, o); rc != 42 {
		t.Fatalf("rc = %d", rc)
	}
	if *ran != 1 {
		t.Fatalf("the cold launch ran the stage %d times, want 1", *ran)
	}
	for _, c := range []struct{ name, program, rc string }{
		{"mise_install", "", "0"}, {"tool_skills", "", "0"}, {"bootstrap", "", "0"},
		{"launcher_install", "claude", "0"}, {"launcher_install", "codex", "1"},
	} {
		got := recorded(*events, "macos_user.provision."+c.name)
		var hit *perf.Event
		for i := range got {
			if attrOf(got[i], "program") == c.program {
				hit = &got[i]
			}
		}
		if hit == nil {
			t.Errorf("no macos_user.provision.%s span for program %q", c.name, c.program)
			continue
		}
		if attrOf(*hit, "phase") != c.name || attrOf(*hit, "rc") != c.rc {
			t.Errorf("%s/%s attrs = %v", c.name, c.program, hit.Attrs)
		}
	}
	if n := len(recorded(*events, "macos_user.provision.launcher_install")); n != 2 {
		t.Errorf("%d launcher_install spans, want 2 (a malformed line is dropped)", n)
	}
	if d := recorded(*events, "macos_user.provision.mise_install")[0].Dur; d != 1500*time.Millisecond {
		t.Errorf("mise_install = %v, want 1.5s", d)
	}
	rp := recorded(*events, "macos_user.provision.readiness_probe")
	if len(rp) != 1 || attrOf(rp[0], "fast_path") != "false" || attrOf(rp[0], "reason") != "no_stamp" {
		t.Errorf("cold readiness_probe = %+v, want fast_path=false reason=no_stamp", rp)
	}
	if _, err := os.Stat(ProvisionStatePath(ws)); err != nil {
		t.Fatalf("a clean stage wrote no receipt: %v", err)
	}

	// THE SAME LAUNCH AGAIN: the receipt proves the stage current, so it does not run, and the
	// trace says why the span has no children.
	d2, ran2 := provisionRunDeps(t, ws)
	log2, events2 := recordingLog()
	d2.Perf = log2
	if rc := RunMacosUser(d2, o); rc != 42 {
		t.Fatalf("rc = %d", rc)
	}
	if *ran2 != 0 {
		t.Fatalf("the unchanged relaunch ran the stage %d times, want 0", *ran2)
	}
	var skipped bool
	for _, e := range *events2 {
		if e.Kind == perf.KindStart && e.Name == "macos_user.provision" {
			skipped = attrOf(e, "skipped") == "true" && attrOf(e, "reason") == "noop_fast_path"
		}
	}
	if !skipped {
		t.Error("the fast-path skip did not mark macos_user.provision skipped=true reason=noop_fast_path")
	}
	rp = recorded(*events2, "macos_user.provision.readiness_probe")
	if len(rp) != 1 || attrOf(rp[0], "fast_path") != "true" {
		t.Errorf("warm readiness_probe = %+v, want fast_path=true", rp)
	}

	// A MUTATED mise_tools and YOLO_LAUNCH_UPDATE=1 each run the stage again.
	d3, ran3 := provisionRunDeps(t, ws)
	d3.Getenv = func(k string) string {
		if k == "YOLO_LAUNCH_UPDATE" {
			return "1"
		}
		return ""
	}
	if rc := RunMacosUser(d3, o); rc != 42 || *ran3 != 1 {
		t.Errorf("YOLO_LAUNCH_UPDATE=1: rc=%d, stage ran %d times, want 1", rc, *ran3)
	}
	d4, ran4 := provisionRunDeps(t, ws)
	o4 := newOpts(ws)
	o4.Config = provisionCfg()
	mise, _ := o4.Config.Get("mise_tools")
	mise.(*jsonx.OrderedMap).Set("neovim", "stable")
	if rc := RunMacosUser(d4, o4); rc != 42 || *ran4 != 1 {
		t.Errorf("mutated mise_tools: rc=%d, stage ran %d times, want 1", rc, *ran4)
	}
}

func TestRunProvisionStageReadsThePerfLogOnFailureToo(t *testing.T) {
	ws := provisionWorkspace(t)
	d, _ := provisionRunDeps(t, ws)
	log, events := recordingLog()
	d.Perf = log
	d.Run = func([]string) int {
		_ = os.WriteFile(provision.ProvisionPerfLog(ws), []byte("mise_install\t-\t10\t1\n"), 0o644)
		return provision.StageRefusedStatus
	}
	// A stale file from a previous launch must not be attributed to this one.
	_ = os.WriteFile(provision.ProvisionPerfLog(ws), []byte("bootstrap\t-\t99999\t0\n"), 0o644)
	plan := RunPlan{Workspace: ws, ProvisionArgv: []string{"x"}, provisionSpan: log.Span("macos_user.provision")}
	if runProvisionStage(d, printer{w: &strings.Builder{}}, plan) {
		t.Fatal("a refused stage continued")
	}
	if n := len(recorded(*events, "macos_user.provision.bootstrap")); n != 0 {
		t.Errorf("a stale perf line was attributed to this launch (%d bootstrap spans)", n)
	}
	if n := len(recorded(*events, "macos_user.provision.mise_install")); n != 1 {
		t.Errorf("a refused stage's own line was not recorded (%d spans)", n)
	}
	if _, err := os.Stat(ProvisionStatePath(ws)); err == nil {
		t.Error("a refused stage wrote a receipt")
	}
}

func TestProgramProbeSpansCarryProgramAndStatus(t *testing.T) {
	log, events := recordingLog()
	sp := log.Span("macos_user.provision")
	recordProvisionProbes(sp, ProvisionFastPath{Checked: true, Reason: "program_changed", Programs: []ProgramProbeReport{
		{Bin: "claude", Status: "ready"}, {Bin: "codex", Status: "stale"},
	}})
	got := recorded(*events, "macos_user.provision.program_probe")
	if len(got) != 2 || attrOf(got[0], "program") != "claude" || attrOf(got[1], "status") != "stale" {
		t.Errorf("program_probe spans = %+v", got)
	}
}

// fastPathFixture is a workspace with one installed native program and one mise tool.
type fastPathFixture struct {
	in       provisionInputs
	programs ProgramReadinessStage
	bin      string
}

func newFastPathFixture(t *testing.T) fastPathFixture {
	t.Helper()
	ws := provisionWorkspace(t)
	bin := filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	mise := jsonx.NewOrderedMap()
	mise.Set("neovim", "nightly")
	probe := entrypoint.ProgramProbe{Bin: "claude", Who: "program claude", Path: bin, Present: true,
		Install: packdecl.Install{Kind: "native", Bin: "claude", InstallerURL: "https://example.invalid/i.sh"}}
	return fastPathFixture{
		in:       provisionInputs{Workspace: ws, MiseTools: mise, NpmPrefix: "/p/npm", MiseDataDir: t.TempDir(), Home: "/h"},
		programs: ProgramReadinessStage{Probes: []entrypoint.ProgramProbe{probe}},
		bin:      bin,
	}
}

func (f fastPathFixture) check(update bool) ProvisionFastPath {
	return provisionFastPathFor(f.in, update, FloorStage{}, f.programs)
}

// stamp runs the clean-stage receipt write the way runProvisionStage does.
func (f fastPathFixture) stamp(t *testing.T) {
	t.Helper()
	fp := f.check(false)
	if fp.Digest == "" {
		t.Fatal("no digest")
	}
	if !writeProvisionState(f.in.Workspace, fp, f.programs.Probes) {
		t.Fatal("the receipt was not written")
	}
}

func TestFastPathHitsOnlyOnAProvenReceipt(t *testing.T) {
	f := newFastPathFixture(t)
	if fp := f.check(false); fp.Hit || fp.Reason != "no_stamp" {
		t.Fatalf("no receipt: %+v, want a miss for no_stamp", fp)
	}
	f.stamp(t)
	fp := f.check(false)
	if !fp.Hit || len(fp.Programs) != 1 || fp.Programs[0].Status != "ready" {
		t.Fatalf("receipt in place: %+v, want a hit", fp)
	}
	// No receipt temp file is left behind by the atomic write.
	ents, _ := os.ReadDir(filepath.Join(f.in.Workspace, ".yolo"))
	for _, e := range ents {
		if strings.HasSuffix(e.Name(), ".tmp") {
			t.Errorf("temp file left behind: %s", e.Name())
		}
	}
}

func TestFastPathMisses(t *testing.T) {
	cases := []struct {
		name, reason string
		mutate       func(t *testing.T, f *fastPathFixture) (update bool)
	}{
		{"mutated mise_tools", "inputs_changed", func(t *testing.T, f *fastPathFixture) bool {
			f.in.MiseTools.Set("neovim", "stable")
			return false
		}},
		{"mutated packdecl.Install", "inputs_changed", func(t *testing.T, f *fastPathFixture) bool {
			f.programs.Probes[0].Install.InstallerURL = "https://example.invalid/other.sh"
			return false
		}},
		{"edited workspace mise file", "inputs_changed", func(t *testing.T, f *fastPathFixture) bool {
			if err := os.WriteFile(filepath.Join(f.in.Workspace, "mise.toml"), []byte("[tools]\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			return false
		}},
		{"deleted binary", "program_missing", func(t *testing.T, f *fastPathFixture) bool {
			if err := os.Remove(f.bin); err != nil {
				t.Fatal(err)
			}
			f.programs.Probes[0].Present = false
			f.programs.Missing = []string{"program claude"}
			return false
		}},
		{"deleted binary the probe still reported present", "program_changed", func(t *testing.T, f *fastPathFixture) bool {
			if err := os.Remove(f.bin); err != nil {
				t.Fatal(err)
			}
			return false
		}},
		{"replaced binary", "program_changed", func(t *testing.T, f *fastPathFixture) bool {
			if err := os.WriteFile(f.bin, []byte("#!/bin/sh\necho replaced and longer\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			return false
		}},
		{"YOLO_LAUNCH_UPDATE=1", "launch_update", func(*testing.T, *fastPathFixture) bool { return true }},
		{"corrupt stamp", "corrupt_stamp", func(t *testing.T, f *fastPathFixture) bool {
			if err := os.WriteFile(ProvisionStatePath(f.in.Workspace), []byte("{not json"), 0o644); err != nil {
				t.Fatal(err)
			}
			return false
		}},
		{"stamp without a digest", "corrupt_stamp", func(t *testing.T, f *fastPathFixture) bool {
			if err := os.WriteFile(ProvisionStatePath(f.in.Workspace), []byte(`{"version":1}`), 0o644); err != nil {
				t.Fatal(err)
			}
			return false
		}},
		{"missing MISE_DATA_DIR", "mise_data_missing", func(t *testing.T, f *fastPathFixture) bool {
			f.in.PathIsDir = func(string) bool { return false }
			return false
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFastPathFixture(t)
			f.stamp(t)
			update := c.mutate(t, &f)
			fp := f.check(update)
			if fp.Hit || fp.Reason != c.reason {
				t.Errorf("%+v, want a miss for %s", fp, c.reason)
			}
		})
	}
}

func TestFastPathMissesOnAnUnmetFloor(t *testing.T) {
	f := newFastPathFixture(t)
	f.stamp(t)
	if fp := provisionFastPathFor(f.in, false, FloorStage{Unmet: []string{"22"}}, f.programs); fp.Hit {
		t.Error("an unmet Node floor was skipped")
	}
}

func TestPlanSkipsTheStageOnlyOnAFastPathHit(t *testing.T) {
	for _, hit := range []bool{false, true} {
		o := newOpts("/Users/Shared/yolo/proj")
		o.Config = provisionCfg()
		session := PlanSession{FastPath: ProvisionFastPath{Hit: hit, Checked: true}}
		plan := BuildRunPlanWithStages(o.Workspace, o.Config, o.Agents, o.AgentArgv, "/opt/yolo/yolo", "",
			HomeOverlay{}, HostContext{}, jsonx.NewOrderedMap(), mockDarwin(), nil, JailDaemons{}, FloorStage{}, ProgramReadinessStage{}, session)
		if got := len(plan.ProvisionArgv) == 0; got != hit || plan.ProvisionSkipped != hit {
			t.Errorf("hit=%v: empty argv=%v skipped=%v", hit, got, plan.ProvisionSkipped)
		}
	}
}

// programCallSite is a launch whose selected pack declares one npm program, driven through the
// production buildPlan so the plan's own program probes reach the fast path.
type programCallSite struct {
	ws, root, bin string
	deps          Deps
}

func newProgramCallSite(t *testing.T) programCallSite {
	t.Helper()
	ws := provisionWorkspace(t)
	// A workspace's own npm package must not identify an installed program.
	if err := os.WriteFile(filepath.Join(ws, "package.json"), []byte(`{"version":"unrelated-workspace"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	npmPrefix := filepath.Join(ws, ".yolo", "home", ".npm-global")
	if err := os.MkdirAll(npmPrefix, 0o755); err != nil {
		t.Fatal(err)
	}
	// These plain executable stubs have no installed npm version. Bound the
	// production manifest lookup to their prefix without replacing its stat
	// fingerprint, which the binary replacement assertions below exercise.
	if err := os.WriteFile(filepath.Join(npmPrefix, "package.json"), []byte(`{"private":true}`), 0o644); err != nil {
		t.Fatal(err)
	}
	deps := mockDeps(nil)
	deps.NodeFloorMet = func(string, string, string) bool { return true }
	deps.PathIsDir = func(string) bool { return true }
	return programCallSite{ws: ws, root: readinessPackRoot(t), deps: deps,
		bin: filepath.Join(npmPrefix, "bin", "readyfixture-bin")}
}

func (c programCallSite) install(t *testing.T, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(c.bin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(c.bin, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
}

func (c programCallSite) plan() RunPlan {
	o := newOpts(c.ws)
	o.Config = provisionCfg()
	o.HostPackRoot = c.root
	return buildPlan(c.deps, o, mockDarwin())
}

func TestBuildPlanFastPathHonorsTheSelectedProgramsAtTheCallSite(t *testing.T) {
	c := newProgramCallSite(t)
	c.install(t, "#!/bin/sh\n")
	cold := c.plan()
	if cold.ProvisionFast.Hit || len(cold.ProvisionArgv) == 0 {
		t.Fatalf("a launch with no receipt skipped the stage: %+v", cold.ProvisionFast)
	}
	if !writeProvisionState(c.ws, cold.ProvisionFast, cold.ProvisionPrograms.Probes) {
		t.Fatal("the receipt was not written")
	}
	state, reason := readProvisionState(c.ws)
	if reason != "" || len(state.Programs) != 1 || state.Programs[0].Path != c.bin || !strings.HasPrefix(state.Programs[0].Snapshot, "stat:") {
		t.Fatalf("plain fixture executable escaped its package boundary: %+v (%s)", state, reason)
	}
	if warm := c.plan(); !warm.ProvisionFast.Hit || len(warm.ProvisionArgv) != 0 || !warm.ProvisionSkipped {
		t.Fatalf("a proven receipt did not skip the stage: %+v argv=%v", warm.ProvisionFast, warm.ProvisionArgv)
	}
	for _, m := range []struct {
		name, reason string // reason documents the expected miss; the stage must run whatever it is
		mutate       func(t *testing.T)
	}{
		{"deleted binary", "program_missing", func(t *testing.T) {
			if err := os.Remove(c.bin); err != nil {
				t.Fatal(err)
			}
		}},
		{"replaced binary", "program_changed", func(t *testing.T) { c.install(t, "#!/bin/sh\n# replaced, longer\n") }},
		{"mutated packdecl.Install", "inputs_changed", func(t *testing.T) {
			p := filepath.Join(c.root, "readyfixture", "pack.json")
			b, _ := os.ReadFile(p)
			if err := os.WriteFile(p, []byte(strings.Replace(string(b), "readyfixture-pkg", "other-pkg", 1)), 0o644); err != nil {
				t.Fatal(err)
			}
		}},
		{"corrupt stamp", "corrupt_stamp", func(t *testing.T) {
			if err := os.WriteFile(ProvisionStatePath(c.ws), []byte("{not json"), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		// Each case starts from a fresh proven receipt.
		c.install(t, "#!/bin/sh\n")
		os.WriteFile(filepath.Join(c.root, "readyfixture", "pack.json"),
			[]byte(`{"name":"readyfixture","contributes":[{"kind":"program","bin":"readyfixture-bin","via":"npm","package":"readyfixture-pkg"}]}`), 0o644)
		base := c.plan()
		if !writeProvisionState(c.ws, base.ProvisionFast, base.ProvisionPrograms.Probes) || !c.plan().ProvisionFast.Hit {
			t.Fatalf("%s: no proven baseline", m.name)
		}
		m.mutate(t)
		got := c.plan()
		if got.ProvisionFast.Hit || len(got.ProvisionArgv) == 0 || got.ProvisionSkipped {
			t.Errorf("%s: skipped the stage (%+v)", m.name, got.ProvisionFast)
		} else if got.ProvisionFast.Reason == "" {
			t.Errorf("%s: a miss carried no reason", m.name)
		}
	}
	// YOLO_LAUNCH_UPDATE=1 at the call site.
	c.install(t, "#!/bin/sh\n")
	base := c.plan()
	writeProvisionState(c.ws, base.ProvisionFast, base.ProvisionPrograms.Probes)
	c.deps.Getenv = func(k string) string {
		if k == "YOLO_LAUNCH_UPDATE" {
			return "1"
		}
		return ""
	}
	if p := c.plan(); p.ProvisionFast.Hit || p.ProvisionFast.Reason != "launch_update" || len(p.ProvisionArgv) == 0 {
		t.Errorf("YOLO_LAUNCH_UPDATE=1: %+v", p.ProvisionFast)
	}
}

func TestFastPathReportsItsOwnDuration(t *testing.T) {
	f := newFastPathFixture(t)
	f.stamp(t)
	if fp := f.check(false); !fp.Hit || fp.Dur <= 0 {
		t.Fatalf("fast path = %+v, want a hit with a recorded duration", fp)
	}
}

// The stage's receipt is written by runProvisionStage from the plan's own program probes, so a
// program installed by the stage is what the next launch verifies.
func TestRunMacosUserStampsTheProgramsTheStageInstalled(t *testing.T) {
	c := newProgramCallSite(t)
	c.install(t, "#!/bin/sh\n")
	d, ran := provisionRunDeps(t, c.ws)
	d.NodeFloorMet = c.deps.NodeFloorMet
	o := newOpts(c.ws)
	o.Config = provisionCfg()
	o.HostPackRoot = c.root
	if rc := RunMacosUser(d, o); rc != 42 || *ran != 1 {
		t.Fatalf("cold: rc=%d ran=%d", rc, *ran)
	}
	st, reason := readProvisionState(c.ws)
	if reason != "" || len(st.Programs) != 1 || st.Programs[0].Bin != "readyfixture-bin" || st.Programs[0].Path != c.bin || !strings.HasPrefix(st.Programs[0].Snapshot, "stat:") {
		t.Fatalf("receipt = %+v (%s), want the program snapshot", st, reason)
	}
	d2, ran2 := provisionRunDeps(t, c.ws)
	d2.NodeFloorMet = c.deps.NodeFloorMet
	if rc := RunMacosUser(d2, o); rc != 42 || *ran2 != 0 {
		t.Fatalf("warm: rc=%d ran=%d, want the stage skipped", rc, *ran2)
	}
	if err := os.Remove(c.bin); err != nil {
		t.Fatal(err)
	}
	d3, ran3 := provisionRunDeps(t, c.ws)
	d3.NodeFloorMet = c.deps.NodeFloorMet
	if rc := RunMacosUser(d3, o); rc != 42 || *ran3 != 1 {
		t.Fatalf("deleted binary: rc=%d ran=%d, want the stage run", rc, *ran3)
	}
}

// A real npm install lays bin/<bin> as a symlink into lib/node_modules, and the workspace home is
// the account home. The receipt must still record the program and the warm launch must hit.
func TestBuildPlanFastPathRoundTripsASymlinkBackedProgram(t *testing.T) {
	c := newProgramCallSite(t)
	prefix := filepath.Dir(filepath.Dir(c.bin))
	cli := filepath.Join(prefix, "lib", "node_modules", "readyfixture-pkg", "cli.js")
	if err := os.MkdirAll(filepath.Dir(cli), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cli, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(cli), "package.json"), []byte(`{"version":"1.2.3"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cold := c.plan()
	if cold.ProvisionPrograms.Unknown != "" {
		t.Fatalf("probing a symlink-backed program was unknown: %s", cold.ProvisionPrograms.Unknown)
	}
	if err := os.MkdirAll(filepath.Dir(c.bin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../lib/node_modules/readyfixture-pkg/cli.js", c.bin); err != nil {
		t.Fatal(err)
	}
	base := c.plan()
	if base.ProvisionPrograms.Unknown != "" || len(base.ProvisionPrograms.Probes) != 1 {
		t.Fatalf("probes = %+v unknown=%q", base.ProvisionPrograms.Probes, base.ProvisionPrograms.Unknown)
	}
	if !writeProvisionState(c.ws, base.ProvisionFast, base.ProvisionPrograms.Probes) {
		t.Fatal("the receipt was not written")
	}
	b, err := os.ReadFile(ProvisionStatePath(c.ws))
	if err != nil || !strings.Contains(string(b), "readyfixture-bin") {
		t.Fatalf("the receipt does not record the program: %s (%v)", b, err)
	}
	if warm := c.plan(); !warm.ProvisionFast.Hit || len(warm.ProvisionArgv) != 0 || !warm.ProvisionSkipped {
		t.Fatalf("a proven receipt did not skip the stage: %+v", warm.ProvisionFast)
	}
	if err := os.Remove(c.bin); err != nil {
		t.Fatal(err)
	}
	if got := c.plan(); got.ProvisionFast.Hit || got.ProvisionFast.Reason != "program_missing" || len(got.ProvisionArgv) == 0 {
		t.Fatalf("a removed program did not fail closed: %+v", got.ProvisionFast)
	}
}

func TestFastPathFailsClosedWhenProgramProbingFailed(t *testing.T) {
	fp := provisionFastPathFor(provisionInputs{Workspace: t.TempDir()}, false, FloorStage{}, ProgramReadinessStage{Unknown: "boom"})
	if fp.Hit || fp.Reason != "program_unknown" || fp.Digest != "" {
		t.Fatalf("unknown probing: %+v", fp)
	}
	if writeProvisionState(t.TempDir(), fp, nil) {
		t.Fatal("a receipt was written with no digest")
	}
}
