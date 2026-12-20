package cli

// hosttrees_test.go pins a PATCHED EXTENSION at the host notch (docs/reference/pi-extensions.md
// §8.3, §11; PPX-D11, PPX-D18): the render links `~/<into>` to a versioned copy of the good build in
// the host-private trees directory, through an owned link swapped by rename, keeps the previous
// version until the next move, never takes a path the user owns, and says on a host that builds no
// tree that it builds none (a Mac's own lines: patchedtreemac_test.go); `yolo host apply` advances before the render in its acting posture only; `yolo host
// -- <bin>` advances only for its owning agent's programs; and the owning agent does not start at
// the host without the tree it loads.
//
// Every verb-level cell declares `host_management: "own"` (writeTreePackConfig, treeHostOwn): the
// unset key is `none` since the `assert` retirement (OQ-CO14), and under `none` the host renders,
// advances and stops for nothing (TestTheHostStopIsOffUnderHostManagementNone and
// TestAHostLaunchUnderHostManagementNoneAdvancesNothing), so a cell left on the unset key would pass
// with its call site deleted.

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/capture"
	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/hostlease"
	"github.com/mschulkind-oss/yolo-jail/internal/hostskills"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
	"golang.org/x/sys/unix"
)

// listTreeForAgent adds an agent pack declaring `tool` and its `tool/settings` surface to the
// fixture's selection, and the tree's list entry on it, so the agent pack owns the tree.
func (fx *treeFixture) listTreeForAgent(t *testing.T) {
	t.Helper()
	fx.listTreeForAgentWith(t, `{"kind":"config-list","surface":"tool/settings","path":"/packages","add":["~/.tool/ext/tool-ext"]}`)
}

// listTreeForAgentWith is listTreeForAgent with entry, a contribution naming the tree, in place of
// the config-list.
func (fx *treeFixture) listTreeForAgentWith(t *testing.T, entry string) {
	t.Helper()
	agent := filepath.Join(fx.packs, "agentpack")
	writeFile(t, filepath.Join(agent, "pack.json"), `{"name":"agentpack","contributes":[`+
		`{"kind":"program","bin":"tool","via":"npm","package":"tool"},`+
		`{"kind":"config","config":[{"agent":"tool","name":"settings","codec":"json","path":"~/.tool/settings.json"}]}]}`)
	data, err := os.ReadFile(filepath.Join(fx.treeDir, "pack.json"))
	if err != nil {
		t.Fatal(err)
	}
	manifest := strings.Replace(string(data), `"produces":["f.txt"]}]}`, `"produces":["f.txt"]},`+entry+`]}`, 1)
	writeFile(t, filepath.Join(fx.treeDir, "pack.json"), manifest)
	writeFile(t, filepath.Join(fx.home, ".config", "yolo-jail", "config.jsonc"), `{"packs":[`+
		`{"source":"file://`+agent+`","name":"agentpack"},{"source":"file://`+fx.treeDir+`","name":"treepack"}]}`)
}

// renderTrees runs the `files` render of the fixture's tree pack, in the posture asked for.
func (fx *treeFixture) renderTrees(t *testing.T, write bool) string {
	t.Helper()
	sel := selectConfiguredHostPacks()
	var p *packload.Pack
	for _, q := range sel.packs {
		if q.Name == "treepack" {
			p = q
		}
	}
	if p == nil {
		t.Fatal("no treepack in the selection")
	}
	var out bytes.Buffer
	applyHostFiles(richtext.Printer{W: &out}, &out, p, sel.packs, fx.home, "stamp", write, &hostApplySurvey{})
	return out.String()
}

func (fx *treeFixture) link() string { return filepath.Join(fx.home, ".tool", "ext", "tool-ext") }

// treeHostOwn is writeHostConfig's extra declaring `host_management: "own"`.
const treeHostOwn = `,"host_management":"own"`

// writeTreePackConfig rewrites the user config newTreeFixture wrote — the tree pack alone — with
// `host_management` set to mode, or unset when mode is "".
func (fx *treeFixture) writeTreePackConfig(t *testing.T, mode string) {
	t.Helper()
	extra := ""
	if mode != "" {
		extra = `,"host_management":"` + mode + `"`
	}
	writeFile(t, filepath.Join(fx.home, ".config", "yolo-jail", "config.jsonc"), `{"packs":[`+
		`{"source":"file://`+fx.treeDir+`","name":"treepack"}]`+extra+`}`)
}

// THE HOST RENDER (PPX-D11): `~/<into>` becomes a link the render owns, naming the good build's
// versioned copy in the host-private directory; an observe pass after it changes nothing; a move
// swaps the link and conservatively retains every version because host-session liveness is unknown.
func TestTheHostRenderLinksTheGoodBuildAndKeepsThePreviousVersion(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	stubAtLaunchTiming(t)
	fx := newTreeFixture(t, `"f.txt"`)
	advanceHostTrees(io.Discard, false, "", nil)
	if out := fx.renderTrees(t, false); !strings.Contains(out, "would update") {
		t.Fatalf("an observe pass over a home with no link does not say it would update:\n%s", out)
	}
	if _, err := os.Lstat(fx.link()); err == nil {
		t.Fatal("the observe pass wrote the link")
	}
	out := fx.renderTrees(t, true)
	first, err := os.Readlink(fx.link())
	if err != nil || !strings.HasPrefix(first, paths.HostTreesDir()+string(filepath.Separator)) {
		t.Fatalf("~/.tool/ext/tool-ext = %q (%v), want a link into %s\n%s", first, err, paths.HostTreesDir(), out)
	}
	if got, err := os.ReadFile(filepath.Join(fx.link(), "f.txt")); err != nil || string(got) != lines30(map[int]string{10: "ten", 12: "twelve"}) {
		t.Errorf("the tree through the link reads %q (%v)", got, err)
	}
	man, _ := hostskills.LoadManifest(hostSkillsManifestPath())
	if !man.OwnedBy(fx.link(), "treepack") {
		t.Error("the link is not in the files ownership record")
	}
	if info, err := os.Stat(paths.HostTreesDir()); err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("the host trees directory is %v (%v), want 0700", info.Mode(), err)
	}
	if out := fx.renderTrees(t, false); !strings.Contains(out, "unchanged") && strings.Contains(out, "would update") {
		t.Errorf("an observe pass after the render would change it:\n%s", out)
	}
	// A MOVE swaps the link and keeps the version it named.
	fx.commit(t, "v1.1.0", map[int]string{14: "fourteen"})
	fx.setNow(fx.now.Add(2 * time.Hour))
	advanceHostTrees(io.Discard, false, "", nil)
	fx.renderTrees(t, true)
	second, _ := os.Readlink(fx.link())
	if second == first || !isDir(first) || !isDir(second) {
		t.Fatalf("after a move the link names %q, and the previous version %q is kept: %v", second, first, isDir(first))
	}
	// THE NEXT MOVE still retains every earlier version: without a host-session liveness proof, an
	// older link target may belong to an overlapping session and is not treated as absent.
	fx.commit(t, "v1.2.0", map[int]string{14: "fourteen", 16: "sixteen"})
	fx.setNow(fx.now.Add(2 * time.Hour))
	advanceHostTrees(io.Discard, false, "", nil)
	fx.renderTrees(t, true)
	third, _ := os.Readlink(fx.link())
	if third == second || !isDir(first) || !isDir(second) || !isDir(third) {
		t.Errorf("after the second move: link %q, retained versions first=%v previous=%v current=%v", third,
			isDir(first), isDir(second), isDir(third))
	}
	// Three separately launched host sessions can still be using these three admitted copies.
	if len(fx.builds) != 3 {
		t.Errorf("built %d versions, want three session-overlapping candidates", len(fx.builds))
	}
}

// A PATH THE USER OWNS at `~/<into>` is never taken.
func TestTheHostRenderNeverTakesAUsersPath(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx := newTreeFixture(t, `"f.txt"`)
	advanceHostTrees(io.Discard, false, "", nil)
	if err := os.MkdirAll(fx.link(), 0o755); err != nil {
		t.Fatal(err)
	}
	if out := fx.renderTrees(t, true); !strings.Contains(out, "yolo has no record of writing it") {
		t.Errorf("the render did not refuse the user's directory:\n%s", out)
	}
	if info, err := os.Lstat(fx.link()); err != nil || info.Mode()&os.ModeSymlink != 0 {
		t.Error("the user's directory was replaced")
	}
}

// A HOST THAT BUILDS NO TREE advances none, and the render says so naming a jail that has it (§11).
func TestAHostThatBuildsNoTreeRendersNoneAndNamesAJail(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx := newTreeFixture(t, `"f.txt"`)
	prev := hostTreesBuild
	hostTreesBuild = func() bool { return false }
	t.Cleanup(func() { hostTreesBuild = prev })
	advanceHostTrees(io.Discard, false, "", nil)
	if len(fx.builds) != 0 {
		t.Error("a macOS host advanced a patched extension")
	}
	if out := fx.renderTrees(t, true); !strings.Contains(out, "YOLO_SETUP=podman-self yolo --") {
		t.Errorf("the macOS render does not name a jail:\n%s", out)
	}
}

// THE VERB'S POSTURE: `yolo host apply` checks and builds nothing in its dry run, and advances
// before the render with --assert. Red if hostApply stops calling advanceHostTrees.
func TestHostApplyAdvancesInItsActingPostureOnly(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx := newTreeFixture(t, `"f.txt"`)
	fx.writeTreePackConfig(t, "own")
	var errw bytes.Buffer
	hostApply(nil, io.Discard, &errw, false, nil)
	if len(fx.builds) != 0 {
		t.Fatalf("the dry run built the tree:\n%s", errw.String())
	}
	errw.Reset()
	hostApply([]string{"--assert"}, io.Discard, &errw, false, strings.NewReader(""))
	if len(fx.builds) != 1 {
		t.Fatalf("--assert built %d trees:\n%s", len(fx.builds), errw.String())
	}
	if target, err := os.Readlink(fx.link()); err != nil || !isDir(target) {
		t.Errorf("--assert did not render the link (%q, %v)", target, err)
	}
}

// `yolo host -- <bin>` ADVANCES ONLY FOR THE OWNING AGENT'S PROGRAMS: a launch of any other bin
// waits on no extension's fetch or build.
func TestAHostLaunchAdvancesOnlyItsOwnersTrees(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx := newTreeFixture(t, `"f.txt"`)
	fx.listTreeForAgent(t)
	advanceHostTrees(io.Discard, false, "claude", nil)
	if len(fx.builds) != 0 {
		t.Fatal("`yolo host -- claude` advanced a tree its owner, agentpack, loads")
	}
	advanceHostTrees(io.Discard, false, "tool", nil)
	if len(fx.builds) != 1 {
		t.Errorf("`yolo host -- tool` built %d trees, want the one its owner loads", len(fx.builds))
	}
}

// PPX-D18 AT THE HOST: the owning agent does not start while `~/<into>` names no build, says why,
// and starts once the render put the link there; every other program starts regardless.
func TestTheOwningAgentStopsAtTheHostWithoutItsTree(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx := newTreeFixture(t, `"f.txt"`)
	fx.listTreeForAgent(t)
	fx.writeHostConfig(t, treeHostOwn)
	var errw bytes.Buffer
	if hostTreeGate(&errw, "tool", fx.home) {
		t.Fatal("the owner started with no build of the tree it loads")
	}
	for _, w := range []string{"refusing to launch tool", "extension treepack/tool-ext", "yolo host apply --assert"} {
		if !strings.Contains(errw.String(), w) {
			t.Errorf("the stop does not name %q:\n%s", w, errw.String())
		}
	}
	if !hostTreeGate(io.Discard, "claude", fx.home) {
		t.Error("another program was stopped for the owner's tree")
	}
	advanceHostTrees(io.Discard, false, "tool", nil)
	fx.renderTrees(t, true)
	if !hostTreeGate(io.Discard, "tool", fx.home) {
		t.Error("the owner was stopped with the tree rendered")
	}
}

// writeHostConfig rewrites the fixture's user config, with the agent pack left out of the host
// floor (so no launch installs `tool`) and extra members after it.
func (fx *treeFixture) writeHostConfig(t *testing.T, extra string) {
	t.Helper()
	writeFile(t, filepath.Join(fx.home, ".config", "yolo-jail", "config.jsonc"), `{"packs":[`+
		`{"source":"file://`+filepath.Join(fx.packs, "agentpack")+`","name":"agentpack"},`+
		`{"source":"file://`+fx.treeDir+`","name":"treepack"}],"host_floor":{"agentpack":false}`+extra+`}`)
}

// THE STOP'S CALL SITE: `yolo host -- tool` refuses before exec while the tree its pack loads is not
// rendered. Red if hostExec stops calling hostTreeGate.
func TestAHostLaunchOfTheOwnerStopsWithoutItsTree(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx := newTreeFixture(t, `"f.txt"`)
	fx.listTreeForAgent(t)
	// `own` derives host_apply_on_launch on, which would build and render the tree first.
	fx.writeHostConfig(t, treeHostOwn+`,"host_apply_on_launch":false`)
	stubBins(t, "tool")
	got := captureHostExec(t)
	var errw bytes.Buffer
	if rc := hostExec(nil, []string{"tool"}, io.Discard, &errw, nil); rc != 1 || got.execed {
		t.Fatalf("rc=%d, execed %v: the owner launched without its tree\n%s", rc, got.execed, errw.String())
	}
	if !strings.Contains(errw.String(), "extension treepack/tool-ext") {
		t.Errorf("the refusal does not name the extension:\n%s", errw.String())
	}
}

// THE ADVANCE'S CALL SITE: under host_apply_on_launch, `yolo host -- tool` builds the tree its pack
// loads before the gate, the gate's apply renders it, and tool starts; `yolo host -- other` builds
// nothing. Red if hostExec stops calling advanceHostTrees.
func TestAHostLaunchAdvancesItsOwnersTreeBeforeTheGate(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx := newTreeFixture(t, `"f.txt"`)
	fx.listTreeForAgent(t)
	fx.writeHostConfig(t, treeHostOwn+`,"host_apply_on_launch":true`)
	stubBins(t, "tool", "other")
	got := captureHostExec(t)
	var errw bytes.Buffer
	hostExec(nil, []string{"other"}, io.Discard, &errw, nil)
	if len(fx.builds) != 0 {
		t.Fatalf("`yolo host -- other` built a tree it does not load:\n%s", errw.String())
	}
	errw.Reset()
	rc := hostExec(nil, []string{"tool"}, io.Discard, &errw, nil)
	if len(fx.builds) != 1 || rc != 0 || !got.execed {
		t.Fatalf("`yolo host -- tool`: %d builds, rc=%d, execed %v\n%s", len(fx.builds), rc, got.execed, errw.String())
	}
	if !isDir(fx.link()) {
		t.Error("the gate's apply did not render the tree's link")
	}
}

// blockGateSurvey makes the host-render gate's observe pass never answer within a 10 ms budget, as
// TestHostApplyGateExecsWhenTheBudgetExpires does: blocked outright, so the timeout is the only case
// the gate can select.
func blockGateSurvey(t *testing.T) {
	t.Helper()
	release := make(chan struct{})
	prevSurvey, prevBudget := hostApplyGateSurvey, hostApplyGateBudget
	hostApplyGateSurvey = func(_, _ io.Writer, _, _ bool, _ io.Reader, _ *hostApplySurvey) int {
		<-release
		return 0
	}
	hostApplyGateBudget = 10 * time.Millisecond
	t.Cleanup(func() {
		hostApplyGateSurvey, hostApplyGateBudget = prevSurvey, prevBudget
		close(release)
	})
}

// PPX-D44: A LAUNCH LINKS THE TREE IT BUILT WHEN THE RENDER CHECK OVERRUNS. The maintainer's launch:
// `yolo host -- tool` builds the tree its pack loads (a build far longer than the gate's budget),
// the gate's observe pass does not finish within its budget, so no apply renders anything, and the
// tree must still be linked before the stop looks for it, so tool starts on it. The line naming the
// overrun says the budget starts after the build. Red if the gate stops linking the launch's trees.
func TestAHostLaunchLinksTheTreeItBuiltWhenTheRenderCheckOverruns(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx := newTreeFixture(t, `"f.txt"`)
	fx.listTreeForAgent(t)
	fx.writeHostConfig(t, treeHostOwn+`,"host_apply_on_launch":true`)
	stubBins(t, "tool")
	got := captureHostExec(t)
	prevAdvance := hostTreeAdvance
	hostTreeAdvance = func(f packload.Fork, o advanceOptions) advanceResult {
		time.Sleep(50 * time.Millisecond) // five budgets
		return prevAdvance(f, o)
	}
	t.Cleanup(func() { hostTreeAdvance = prevAdvance })
	blockGateSurvey(t)
	var errw bytes.Buffer
	rc := hostExec(nil, []string{"tool"}, io.Discard, &errw, nil)
	if len(fx.builds) != 1 || rc != 0 || !got.execed {
		t.Fatalf("`yolo host -- tool`: %d builds, rc=%d, execed %v\n%s", len(fx.builds), rc, got.execed, errw.String())
	}
	if !isDir(fx.link()) {
		t.Fatalf("the tree this launch built is not linked:\n%s", errw.String())
	}
	report := errw.String()
	for _, w := range []string{
		"yolo host: linked ~/.tool/ext/tool-ext to the build of extension treepack/tool-ext that tool loads",
		"could not check whether the rest of your agent config files are up to date",
		"the check did not finish within 10ms",
		"Launching tool anyway",
		"`yolo host apply`",
	} {
		if !strings.Contains(report, w) {
			t.Errorf("the launch does not say %q:\n%s", w, report)
		}
	}
	// THE NEXT RENDER OWNS IT: the files ownership record names the link as the tree pack's, so the
	// apply sees it unchanged rather than as a path the user owns.
	man, err := hostskills.LoadManifest(hostSkillsManifestPath())
	if err != nil || !man.OwnedBy(fx.link(), "treepack") {
		t.Fatalf("the files ownership record does not name the link as treepack's (err %v)", err)
	}
	trees := hostLaunchTrees(selectConfiguredHostPacks().packs, "tool")
	if len(trees) != 1 {
		t.Fatalf("tool loads %d trees at the host, want 1", len(trees))
	}
	if res := renderHostTree(trees[0], fx.home, man, true); res.Action != "unchanged" {
		t.Errorf("the next render's observe pass says %q of the link the launch wrote, want unchanged", res.Action)
	}
}

// PPX-D44's other arm: an observe pass that DID answer, with a question pending, renders nothing and
// launches against the last apply — and the tree the launch built is still linked. Red if the
// decisions branch stops linking the launch's trees.
func TestAHostLaunchLinksTheTreeItBuiltWhenTheRenderNeedsADecision(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx := newTreeFixture(t, `"f.txt"`)
	fx.listTreeForAgent(t)
	fx.writeHostConfig(t, treeHostOwn+`,"host_apply_on_launch":true`)
	stubBins(t, "tool")
	got := captureHostExec(t)
	prevSurvey := hostApplyGateSurvey
	hostApplyGateSurvey = func(_, _ io.Writer, _, _ bool, _ io.Reader, s *hostApplySurvey) int {
		s.Changed = append(s.Changed, hostChange{Path: filepath.Join(fx.home, ".tool", "settings.json")})
		s.decisions = append(s.decisions, "a skill would be adopted")
		return 0
	}
	t.Cleanup(func() { hostApplyGateSurvey = prevSurvey })
	var errw bytes.Buffer
	rc := hostExec(nil, []string{"tool"}, io.Discard, &errw, nil)
	if rc != 0 || !got.execed {
		t.Fatalf("rc=%d, execed %v\n%s", rc, got.execed, errw.String())
	}
	if !strings.Contains(errw.String(), "left these host configuration parts unrendered") {
		t.Fatalf("the gate did not isolate the kind that needs a decision:\n%s", errw.String())
	}
	if !isDir(fx.link()) {
		t.Errorf("the tree this launch built is not linked:\n%s", errw.String())
	}
}

// A LAUNCH THE CAPABILITY GATE REFUSES BUILDS NOTHING (OQ-CAP2 before PPX-D11): the gate runs ahead
// of the advance, as it runs ahead of the render gate, so `yolo host -- tool` under a
// `required_capabilities` nothing satisfies stops without fetching or building the tree its pack
// loads. Red if the advance moves back above refuseHostUnmetCapabilities in hostLaunch.
func TestAHostLaunchTheCapabilityGateRefusesBuildsNoTree(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx := newTreeFixture(t, `"f.txt"`)
	fx.listTreeForAgent(t)
	fx.writeHostConfig(t, treeHostOwn+`,"host_apply_on_launch":true,"required_capabilities":["web_search"]`)
	t.Setenv(config.AllowUnmetCapabilitiesEnv, "")
	stubBins(t, "tool")
	got := captureHostExec(t)
	var errw bytes.Buffer
	rc := hostExec(nil, []string{"tool"}, io.Discard, &errw, nil)
	if rc != 1 || got.execed {
		t.Fatalf("rc=%d, execed %v: the capability gate did not refuse\n%s", rc, got.execed, errw.String())
	}
	if !strings.Contains(errw.String(), "declares 'web_search'") {
		t.Errorf("the refusal is not the capability gate's:\n%s", errw.String())
	}
	if len(fx.builds) != 0 {
		t.Errorf("a launch the capability gate refused built %d trees:\n%s", len(fx.builds), errw.String())
	}
}

// THE OTHER SPELLING, `yolo apply --setup host-self`, advances in its acting posture too: one operation.
func TestApplyAtHostAdvancesInItsActingPostureOnly(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx := newTreeFixture(t, `"f.txt"`)
	fx.writeTreePackConfig(t, "own")
	var errw bytes.Buffer
	applyMain([]string{"--setup", "host-self"}, io.Discard, &errw, false, nil)
	if len(fx.builds) != 0 {
		t.Fatalf("the dry run built the tree:\n%s", errw.String())
	}
	applyMain([]string{"--setup", "host-self", "--assert"}, io.Discard, &errw, false, strings.NewReader(""))
	if len(fx.builds) != 1 {
		t.Fatalf("--assert built %d trees:\n%s", len(fx.builds), errw.String())
	}
}

// A RETIRED HOST LINK does not prove its generation is unused: host sessions are untracked, so
// dropping the extension removes only the link and retains the versioned bytes for explicit cleanup.
func TestRetireHostTreeLinkRetainsItsGeneration(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx := newTreeFixture(t, `"f.txt"`)
	advanceHostTrees(io.Discard, false, "", nil)
	fx.renderTrees(t, true)
	target, err := os.Readlink(fx.link())
	if err != nil {
		t.Fatal(err)
	}
	man, err := hostskills.LoadManifest(hostSkillsManifestPath())
	if err != nil {
		t.Fatal(err)
	}
	fork := fx.tree(t)
	if _, ok := retireHostTreeLink(fork, fx.home, man, false); !ok {
		t.Fatal("the owned host tree link was not retired")
	}
	if _, err := os.Lstat(fx.link()); err == nil {
		t.Fatal("retiring the extension left its link")
	}
	if !isDir(filepath.Dir(target)) {
		t.Fatal("retiring a link deleted bytes an untracked host session may still read")
	}
}

// THE APPLY CALL SITE: dropping an extension retires its owned link but retains historical host
// generations because the apply cannot prove no running session still uses them.
func TestAnApplyThatDropsTheExtensionRetainsItsHostCopies(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx := newTreeFixture(t, `"f.txt"`)
	fx.writeTreePackConfig(t, "own")
	var errw bytes.Buffer
	hostApply([]string{"--assert"}, io.Discard, &errw, false, strings.NewReader(""))
	target, err := os.Readlink(fx.link())
	if err != nil {
		t.Fatalf("the first apply rendered no link: %v\n%s", err, errw.String())
	}
	other := filepath.Join(fx.packs, "otherpack")
	writeFile(t, filepath.Join(other, "pack.json"), `{"name":"otherpack","contributes":[]}`)
	writeFile(t, filepath.Join(fx.home, ".config", "yolo-jail", "config.jsonc"),
		`{"packs":[{"source":"file://`+other+`","name":"otherpack"}],"host_management":"own"}`)
	var out bytes.Buffer
	hostApply([]string{"--assert"}, &out, &errw, false, strings.NewReader("y\n"))
	if _, err := os.Lstat(fx.link()); err == nil {
		t.Fatalf("the dropped pack's link was not retired:\n%s", out.String())
	}
	if !isDir(filepath.Dir(target)) || !strings.Contains(out.String(), "kept 1 older patched-extension build(s)") ||
		!strings.Contains(out.String(), "running host session may still read these bytes") {
		t.Errorf("the dropped extension's historical bytes or retention disclosure are missing:\n%s", out.String())
	}
}

// UNDER host_management: none the host renders nothing, so no link is ever there, and the owner is
// never stopped for one — written, or with the key unset, which is `none` since OQ-CO14.
func TestTheHostStopIsOffUnderHostManagementNone(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	for name, extra := range map[string]string{"none": `,"host_management":"none"`, "unset": ""} {
		t.Run(name, func(t *testing.T) {
			fx := newTreeFixture(t, `"f.txt"`)
			fx.listTreeForAgent(t)
			fx.writeHostConfig(t, extra)
			if !hostTreeGate(io.Discard, "tool", fx.home) {
				t.Errorf("under host_management %s the owner was stopped for a tree the host never renders", name)
			}
		})
	}
}

// AT THE HOST THE ADVANCE'S LINES NAME THE HOST (PPX-D28), never "this jail": the wait line of a build
// a good build serves beside, and the line of a Ctrl-C that ends it, whose next step is the host's.
func TestAHostAdvancesLinesNameTheHost(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx := newTreeFixture(t, `"f.txt"`)
	// An owned host: under "none", the unset default, the apply named as the next step writes
	// nothing, so the line names the setting too (hostApplyStep).
	fx.writeHostConfig(t, treeHostOwn)
	var firstOut syncBuffer
	advanceHostTrees(&firstOut, false, "", nil)
	if strings.Contains(firstOut.String(), "this jail") {
		t.Errorf("a host advance's lines name a jail:\n%s", firstOut.String())
	}
	if len(fx.builds) != 1 {
		t.Fatalf("the first host advance built %d trees", len(fx.builds))
	}
	stubAtLaunchTiming(t)
	fx.commit(t, "v1.1.0", map[int]string{14: "fourteen"})
	fx.setNow(fx.now.Add(2 * time.Hour))
	prev := forkBuildChild
	forkBuildChild = func(ctx context.Context, _ time.Duration, _ string, _ forkBuild, _ captureStreams, _ bool) (int, bool) {
		_ = syscall.Kill(os.Getpid(), syscall.SIGINT)
		select {
		case <-ctx.Done():
		case <-time.After(eventGuard):
			t.Error("the Ctrl-C did not reach the advance")
		}
		return 130, false
	}
	t.Cleanup(func() { forkBuildChild = prev })
	var errw syncBuffer
	advanceHostTrees(&errw, false, "", nil)
	out := errw.String()
	if strings.Contains(out, "this jail") {
		t.Errorf("a host advance's lines name a jail:\n%s", out)
	}
	for _, w := range []string{"a Ctrl-C keeps the host on the good build", "the update was interrupted — the host keeps " +
		"the good build", "the next `yolo host apply --assert` tries again"} {
		if !strings.Contains(out, w) {
			t.Errorf("the host advance lacks %q:\n%s", w, out)
		}
	}
}

// THE GOOD-BUILD LINE'S CALL SITE (PPX-D26): `yolo host -- tool` names the build its link names,
// which is what the agent loads; once the machine's good build has moved past it with no render,
// the line names the linked build and that `yolo host apply --assert` renders the good one. Red if
// hostExec stops calling noteHostTreeLines.
func TestAHostLaunchNamesTheBuildItsLinkNames(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	stubAtLaunchTiming(t)
	fx := newTreeFixture(t, `"f.txt"`)
	fx.listTreeForAgent(t)
	fx.writeHostConfig(t, treeHostOwn+`,"host_apply_on_launch":true`)
	stubBins(t, "tool")
	captureHostExec(t)
	var errw bytes.Buffer
	if rc := hostExec(nil, []string{"tool"}, io.Discard, &errw, nil); rc != 0 {
		t.Fatalf("rc=%d\n%s", rc, errw.String())
	}
	good := patchedRecordOf(t, treeKeyCLI).Good
	first := "yolo host: extension " + treeKeyCLI + " at " + run.GoodBuildLabel(good) + " + " + run.PatchCount(good.Patches)
	if !strings.Contains(errw.String(), first) {
		t.Errorf("the launch does not name the build its link names (%q):\n%s", first, errw.String())
	}
	// THE GOOD BUILD MOVES (a jail launch's advance), and the host's link stays where it was.
	fx.commit(t, "v1.1.0", map[int]string{14: "fourteen"})
	fx.setNow(fx.now.Add(2 * time.Hour))
	if d, out := fx.deliver(t, true); d.Dir == "" {
		t.Fatalf("the jail launch's advance did not move the good build:\n%s", out)
	}
	moved := patchedRecordOf(t, treeKeyCLI).Good
	// No automatic apply, which `own` derives on, so the link stays on the earlier build.
	fx.writeHostConfig(t, treeHostOwn+`,"host_apply_on_launch":false`)
	errw.Reset()
	if rc := hostExec(nil, []string{"tool"}, io.Discard, &errw, nil); rc != 0 {
		t.Fatalf("rc=%d\n%s", rc, errw.String())
	}
	if strings.Contains(errw.String(), "at "+run.GoodBuildLabel(moved)) ||
		!strings.Contains(errw.String(), run.GoodBuildLabel(moved)+" + "+run.PatchCount(moved.Patches)+" is built, and "+
			"`yolo host apply --assert` renders it") {
		t.Errorf("the line names the good build where the link names an earlier one:\n%s", errw.String())
	}
	// UNDER host_management: none yolo writes no link, and says nothing of one.
	fx.writeHostConfig(t, `,"host_management":"none"`)
	errw.Reset()
	hostExec(nil, []string{"tool"}, io.Discard, &errw, nil)
	if strings.Contains(errw.String(), "yolo host: extension") {
		t.Errorf("under host_management none the launch names an extension build:\n%s", errw.String())
	}
}

// Under host_management none or unset every `yolo host -- tool` launch refuses before preparation.
// A no-op host apply gate does not license executing the command without host ownership.
func TestAHostLaunchUnderHostManagementNoneOrUnsetRefusesBeforePreparation(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	for name, extra := range map[string]string{"none": `,"host_management":"none"`, "unset": ""} {
		t.Run(name, func(t *testing.T) {
			fx := newTreeFixture(t, `"f.txt"`)
			fx.listTreeForAgent(t)
			fx.writeHostConfig(t, `,"host_apply_on_launch":true`+extra)
			stubBins(t, "tool")
			got := captureHostExec(t)
			var errw bytes.Buffer
			rc := hostExec(nil, []string{"tool"}, io.Discard, &errw, nil)
			if rc == 0 || got.execed || len(fx.builds) != 0 || !strings.Contains(errw.String(), "host_management") {
				t.Fatalf("host launch under host_management %s did not refuse before preparation (rc=%d exec=%v builds=%d):\n%s",
					name, rc, got.execed, len(fx.builds), errw.String())
			}
		})
	}
}

// A HOST COPY WHOSE ENTRY IS REAPED WHILE IT RUNS (PPX-D25) is never renamed in or linked: the
// copy is checked against the entry's completion marker once it ends.
func TestAHostCopyWhoseEntryIsReapedIsNeverLinked(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx := newTreeFixture(t, `"f.txt"`)
	advanceHostTrees(io.Discard, false, "", nil)
	prev := treeCopied
	treeCopied = func(key string) {
		if err := (&capture.Store{Dir: paths.CapturesDir()}).ReapEntry(key); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { treeCopied = prev })
	out := fx.renderTrees(t, true)
	if !strings.Contains(out, "was reaped while it was copied") {
		t.Errorf("the render does not say the build went while it was copied:\n%s", out)
	}
	if _, err := os.Lstat(fx.link()); err == nil {
		t.Error("a copy of a reaped build was linked")
	}
	if versions, _ := os.ReadDir(hostTreeVersionsDir(fx.tree(t))); len(versions) != 0 {
		t.Errorf("a copy of a reaped build was renamed in: %v", versions)
	}
}

// A TREE LISTED ONLY IN AN AUTONOMOUS POSTURE LIST reaches no host, so it never stops the owner's host
// launch (PPX-D26), though nothing renders it there. Red if the stop stops reading where the entry
// reaches.
//
// Under `own`, the one contract the stop runs under: with the key unset (`none`) hostTreeGate
// returns before it reads a tree, so this would pass with the ListedAtHost check deleted. And
// host_apply_on_launch off, which `own` derives on: the launch's own stop is under test, not an
// automatic apply's.
func TestATreeListedOnlyForJailsNeverStopsAHostLaunch(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx := newTreeFixture(t, `"f.txt"`)
	fx.listTreeForAgentWith(t, `{"kind":"autonomy","autonomous":{"lists":[{"surface":"tool/settings",`+
		`"path":"/packages","add":["~/.tool/ext/tool-ext"]}]}}`)
	fx.writeHostConfig(t, treeHostOwn+`,"host_apply_on_launch":false`)
	if f := fx.tree(t); f.Owner != "agentpack" || f.ListedAtHost {
		t.Fatalf("the fixture's tree: owner %q, listed at the host %v", f.Owner, f.ListedAtHost)
	}
	stubBins(t, "tool")
	got := captureHostExec(t)
	var errw bytes.Buffer
	if rc := hostExec(nil, []string{"tool"}, io.Discard, &errw, nil); rc != 0 || !got.execed {
		t.Errorf("rc=%d, execed %v: a tree no host loads stopped the owner's host launch\n%s", rc, got.execed, errw.String())
	}
}

// ON A HOST THAT BUILDS NO TREE `yolo host -- tool` starts the owner without the tree, and says so
// once, naming a jail that has it (§9, §11). Red if hostExec stops calling noteHostTreeLines.
func TestAHostThatBuildsNoTreeLaunchSaysTheOwnerStartsWithoutItsTree(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx := newTreeFixture(t, `"f.txt"`)
	fx.listTreeForAgent(t)
	// host_apply_on_launch off, as this config had it before `own` derived it on: the lines under
	// test are the launch's own, not an automatic apply's.
	fx.writeHostConfig(t, treeHostOwn+`,"host_apply_on_launch":false`)
	prev := hostTreesBuild
	hostTreesBuild = func() bool { return false }
	t.Cleanup(func() { hostTreesBuild = prev })
	stubBins(t, "tool", "other")
	got := captureHostExec(t)
	var errw bytes.Buffer
	if rc := hostExec(nil, []string{"tool"}, io.Discard, &errw, nil); rc != 0 || !got.execed {
		t.Fatalf("rc=%d, execed %v\n%s", rc, got.execed, errw.String())
	}
	for _, w := range []string{"extension " + treeKeyCLI + " is not delivered on this host", "tool starts without it",
		"YOLO_SETUP=podman-self yolo -- tool"} {
		if n := strings.Count(errw.String(), w); n != 1 {
			t.Errorf("the macOS launch says %q %d times, want once:\n%s", w, n, errw.String())
		}
	}
	errw.Reset()
	hostExec(nil, []string{"other"}, io.Discard, &errw, nil)
	if strings.Contains(errw.String(), "is not delivered on this host") {
		t.Errorf("a program that loads no tree was told of one:\n%s", errw.String())
	}
}

func TestHostOwnerTreeRegistrationLeavesJailAndForkSubscriptionsActive(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx := newTreeFixture(t, `"f.txt"`)
	fx.listTreeForAgent(t)
	manifestPath := filepath.Join(fx.treeDir, "pack.json")
	manifest, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	second := `,{"kind":"files","into":".tool/ext/other-ext","source":"git+file://` + fx.repo +
		`?ref=main","patches":"patches","build":"true","produces":["f.txt"]}]}`
	writeFile(t, manifestPath, strings.TrimSuffix(strings.TrimSpace(string(manifest)), "]}")+second)
	fx.writeHostConfig(t, treeHostOwn+`,"agent_updates":{"treepack":"next-launch","forkpack":"next-launch"}`)
	stubPreparationWorkerStart(t)

	// A fresh jail launch registers its complete selected tree vector through runBuildSlot.
	trees := packload.PatchedTrees(selectConfiguredHostPacks().packs)
	if len(trees) != 2 {
		t.Fatalf("fixture selected %d jail trees, want both the owner tree and the jail-only tree", len(trees))
	}
	var jailReport syncBuffer
	jailDeliveries := deliverTreesForLaunch(run.TreeBuildRequest{Trees: trees, Platform: patchedTestPlatform,
		Runtime: "podman", Workspace: "/ws", Build: true, CopyRoot: filepath.Join(t.TempDir(), "jail-trees"),
		Interrupt: &run.ActInterrupt{}}, &jailReport, &jailReport, false)
	for _, tree := range trees {
		if jailDeliveries[tree.Key()].Entry == "" {
			t.Fatalf("jail fixture did not admit selected tree %s: %+v\n%s", tree.Key(), jailDeliveries[tree.Key()], jailReport.String())
		}
	}

	fork := packload.Fork{Pack: "forkpack", Bin: "probetool", Source: forkTestSource,
		Build: "make install", Produces: []string{".local/bin/probetool"}}
	forkReq := run.ForkBuildRequest{Platform: patchedTestPlatform, Runtime: "podman"}
	if err := registerForkPreparation([]packload.ForkPin{{Fork: fork, Commit: forkTestCommit, Ref: "main"}}, forkReq, io.Discard, false); err != nil {
		t.Fatal(err)
	}

	var hostReport bytes.Buffer
	if !advanceHostTrees(&hostReport, false, "tool", nil) {
		t.Fatalf("owner host advance refused after the jail had admitted its selected trees:\n%s", hostReport.String())
	}
	state, err := preparationSubscriptions()
	if err != nil {
		t.Fatal(err)
	}
	active := make(map[string]bool)
	for _, record := range state {
		if record.Runtime == "podman" && record.Platform == patchedTestPlatform {
			active[record.Key] = record.Active
		}
	}
	for _, key := range []string{trees[0].Key(), trees[1].Key(), fork.Key()} {
		if !active[key] {
			t.Errorf("host owner registration revoked unrelated jail/fork subscription %s: %+v", key, state)
		}
	}
	if got := strings.Count(hostReport.String(), "using the last good build"); got != 1 {
		t.Errorf("host -- tool did not consume exactly its declared owner's admitted tree: %d lines\n%s", got, hostReport.String())
	}
}

// A REVERT REMOVES THE LINK and explicitly deletes its retained copies after warning that running
// host sessions may still read them. `--assert` is the destructive cleanup authority.
func TestARevertCleansRetiredGenerationsAfterDrop(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx := newTreeFixture(t, `"f.txt"`)
	fx.writeTreePackConfig(t, "own")
	var errw bytes.Buffer
	hostApply([]string{"--assert"}, io.Discard, &errw, false, strings.NewReader(""))
	target, err := os.Readlink(fx.link())
	if err != nil {
		t.Fatalf("the apply rendered no link: %v\n%s", err, errw.String())
	}
	other := filepath.Join(fx.packs, "otherpack")
	writeFile(t, filepath.Join(other, "pack.json"), `{"name":"otherpack","contributes":[]}`)
	writeFile(t, filepath.Join(fx.home, ".config", "yolo-jail", "config.jsonc"),
		`{"packs":[{"source":"file://`+other+`","name":"otherpack"}],"host_management":"own"}`)
	hostApply([]string{"--assert"}, io.Discard, &errw, false, strings.NewReader("y\n"))
	if !isDir(filepath.Dir(target)) {
		t.Fatal("ordinary drop deleted the generation before explicit cleanup")
	}
	writeFile(t, filepath.Join(fx.home, ".config", "yolo-jail", "config.jsonc"), `{"packs":[]}`)

	var out bytes.Buffer
	if rc := hostMain([]string{"apply", "--revert"}, &out, &errw, false, nil); rc != 0 {
		t.Fatalf("the orphan-generation dry revert rc=%d\n%s%s", rc, out.String(), errw.String())
	}
	if !strings.Contains(out.String(), "running host session may still read these bytes") ||
		!strings.Contains(out.String(), "would delete 1 older build(s)") || !isDir(filepath.Dir(target)) {
		t.Fatalf("the orphan-generation dry revert lost its warning, plan or bytes:\n%s", out.String())
	}
	out.Reset()
	if rc := hostMain([]string{"apply", "--revert", "--assert"}, &out, &errw, false, nil); rc != 0 {
		t.Fatalf("the orphan-generation confirmed revert rc=%d\n%s%s", rc, out.String(), errw.String())
	}
	if isDir(filepath.Dir(target)) || !strings.Contains(out.String(), "running host session may still read these bytes") {
		t.Fatalf("explicit orphan-generation cleanup did not warn and delete:\n%s", out.String())
	}
}

func TestARevertRemovesAPatchedExtensionsLinkAndItsCopies(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx := newTreeFixture(t, `"f.txt"`)
	fx.writeTreePackConfig(t, "own")
	var out, errw bytes.Buffer
	hostApply([]string{"--assert"}, io.Discard, &errw, false, strings.NewReader(""))
	target, err := os.Readlink(fx.link())
	if err != nil {
		t.Fatalf("the apply rendered no link: %v\n%s", err, errw.String())
	}
	fx.writeTreePackConfig(t, "")
	if rc := hostMain([]string{"apply", "--revert"}, &out, &errw, false, nil); rc != 0 {
		t.Fatalf("the dry revert rc=%d\n%s%s", rc, out.String(), errw.String())
	}
	if !strings.Contains(out.String(), "would remove") || !strings.Contains(out.String(), fx.link()) ||
		!strings.Contains(out.String(), "running host session may still read these bytes") ||
		!strings.Contains(out.String(), "stop all host agent sessions") {
		t.Errorf("the dry revert does not name the link and running-session warning:\n%s", out.String())
	}
	if !isDir(filepath.Dir(target)) {
		t.Fatal("the dry revert deleted the retained generation")
	}
	if _, err := os.Lstat(fx.link()); err != nil {
		t.Fatal("the dry revert removed the link")
	}
	out.Reset()
	if rc := hostMain([]string{"apply", "--revert", "--assert"}, &out, &errw, false, nil); rc != 0 {
		t.Fatalf("the revert rc=%d\n%s%s", rc, out.String(), errw.String())
	}
	if _, err := os.Lstat(fx.link()); err == nil {
		t.Errorf("the revert left the link:\n%s", out.String())
	}
	if isDir(filepath.Dir(target)) {
		t.Errorf("the explicit confirmed revert retained the host's versioned copies:\n%s", out.String())
	}
	warningAt := strings.Index(out.String(), "running host session may still read these bytes")
	deleteAt := strings.Index(out.String(), "deleted 1 older build(s)")
	if warningAt < 0 || deleteAt < 0 || warningAt > deleteAt {
		t.Errorf("the confirmed revert must warn about running sessions before deleting generations:\n%s", out.String())
	}
	if man, _ := hostskills.LoadManifest(hostSkillsManifestPath()); man.OwnedBy(fx.link(), "treepack") {
		t.Error("the revert left the link in the files ownership record")
	}
	if !strings.Contains(out.String(), "1 patched-extension link") {
		t.Errorf("the revert's summary does not count the link:\n%s", out.String())
	}
}

// AN UNREADABLE FILES RECORD fails no revert: the keys are still withdrawn, nothing the record
// cannot prove is yolo's is removed, and the line names the record and what to do. Applied under
// `own` and reverted with the key unset, as TestARevertRemovesAPatchedExtensionsLinkAndItsCopies is.
func TestARevertOverAnUnreadableFilesRecordRemovesNoLinkAndSaysSo(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx := newTreeFixture(t, `"f.txt"`)
	fx.writeTreePackConfig(t, "own")
	var out, errw bytes.Buffer
	hostApply([]string{"--assert"}, io.Discard, &errw, false, strings.NewReader(""))
	if _, err := os.Readlink(fx.link()); err != nil {
		t.Fatalf("the apply rendered no link: %v\n%s", err, errw.String())
	}
	fx.writeTreePackConfig(t, "")
	writeFile(t, hostSkillsManifestPath(), "{not json")
	if rc := hostMain([]string{"apply", "--revert", "--assert"}, &out, &errw, false, nil); rc != 0 {
		t.Fatalf("the revert rc=%d over an unreadable files record\n%s%s", rc, out.String(), errw.String())
	}
	if _, err := os.Lstat(fx.link()); err != nil {
		t.Error("the revert removed a link an unreadable record cannot prove is yolo's")
	}
	if !strings.Contains(out.String()+errw.String(), hostSkillsManifestPath()) ||
		!strings.Contains(out.String()+errw.String(), "no patched extension's link is removed") {
		t.Errorf("the revert does not say why it left the link, naming the record:\n%s%s", out.String(), errw.String())
	}
}

// `yolo host -- <bin>` REGISTERS ITS DECLARED OWNER'S TREES for next-launch preparation and reads an
// already admitted build without doing a foreground upstream refresh. A cold host still builds once.
func TestAHostLaunchQueuesAndConsumesItsOwnersTrees(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx := newTreeFixture(t, `"f.txt"`)
	fx.listTreeForAgent(t)
	fx.writeHostConfig(t, `,"host_management":"own","agent_updates":{"agentpack":"next-launch"}`)
	stubPreparationWorkerStart(t)
	var errw bytes.Buffer
	advanceHostTrees(&errw, false, "tool", nil)
	if len(fx.builds) != 1 || !strings.Contains(errw.String(), "preparing the cold host build now") {
		t.Fatalf("the cold host build was not established: builds=%d\n%s", len(fx.builds), errw.String())
	}
	before := patchedRecordOf(t, treeKeyCLI)
	if before.Good == nil {
		t.Fatal("the cold host launch admitted no tree build")
	}
	fx.commit(t, "v1.1.0", map[int]string{14: "fourteen"})
	fx.setNow(fx.now.Add(2 * time.Hour))
	errw.Reset()
	advanceHostTrees(&errw, false, "tool", nil)
	if len(fx.builds) != 1 || !strings.Contains(errw.String(), "using the last good build") {
		t.Errorf("the next-launch host call refreshed in foreground: builds=%d\n%s", len(fx.builds), errw.String())
	}
	after := patchedRecordOf(t, treeKeyCLI)
	if after.Good == nil || after.Good.Commit != before.Good.Commit {
		t.Errorf("the host call moved the admitted build: before=%+v after=%+v", before.Good, after.Good)
	}
	state, err := preparationSubscriptions()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, record := range state {
		if record.Key == treeKeyCLI && record.Runtime == "podman" && record.Active {
			found = true
		}
	}
	if !found {
		t.Errorf("the production host call did not register its selected owner tree: %+v", state)
	}
}

func TestHostUpdateUnsupportedTreeRefusesOnlyItsRequiredOwnerBeforeEffects(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx := newTreeFixture(t, `"f.txt"`)
	fx.listTreeForAgent(t)
	fx.writeHostConfig(t, `,"host_management":"own","host_apply_on_launch":false`)
	stubBins(t, "tool", "other")
	previous := hostTreesBuild
	hostTreesBuild = func() bool { return false }
	t.Cleanup(func() { hostTreesBuild = previous })
	got := captureHostExec(t)
	var out bytes.Buffer
	if rc := hostMain([]string{"--update", "--", "other"}, io.Discard, &out, false, nil); rc != 0 || !got.execed {
		t.Fatalf("empty owner vector refused: %d\n%s", rc, out.String())
	}
	*got = execCapture{}
	out.Reset()
	if rc := hostMain([]string{"--update", "--", "tool"}, io.Discard, &out, false, nil); rc == 0 || got.execed || len(fx.builds) != 0 {
		t.Fatalf("unsupported required tree launched/built: %d exec=%v builds=%d\n%s", rc, got.execed, len(fx.builds), out.String())
	}
	if !strings.Contains(out.String(), "patched trees cannot be freshly prepared") {
		t.Fatalf("unsupported refusal lost reason/next step: %s", out.String())
	}
}

func TestNoteRetainedHostTreeVersionsPointsToYoloPrune(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	oldDir := filepath.Join(paths.HostTreesDir(), "ext-slug", "v1")
	if err := os.MkdirAll(oldDir, 0o700); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	noteRetainedHostTreeVersions(richtext.Printer{W: &out, Color: false}, true)
	got := out.String()
	if !strings.Contains(got, "kept 1 older patched-extension build(s)") ||
		!strings.Contains(got, "automatic lease-gated reclaim") ||
		strings.Contains(got, "host apply --revert") {
		t.Errorf("unexpected retained host-tree notice:\n%s", got)
	}
}

// BGC-D2's call site: at the exec a host launch holds a shared lease on the patched-extension
// version it linked and has made that lease inheritable, and the version was materialized with a
// lease file. Red if hostExec stops calling acquireHostLeases or KeepAcrossExec.
func TestAHostLaunchHoldsALeaseOnTheLinkedTreeVersionAcrossTheExec(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx := newTreeFixture(t, `"f.txt"`)
	fx.listTreeForAgent(t)
	fx.writeHostConfig(t, treeHostOwn+`,"host_apply_on_launch":true`)
	stubBins(t, "tool")
	got := captureHostExec(t)
	var busyAtExec, inheritable bool
	var version string
	orig := hostSyscallExec
	hostSyscallExec = func(target string, argv, env []string) error {
		link, _ := os.Readlink(fx.link())
		version = link
		busyAtExec, _ = hostlease.Busy(link)
		inheritable = leaseDescriptorSurvivesExec(t)
		return orig(target, argv, env)
	}
	blockGateSurvey(t)
	var errw bytes.Buffer
	if rc := hostExec(nil, []string{"tool"}, io.Discard, &errw, nil); rc != 0 || !got.execed {
		t.Fatalf("`yolo host -- tool`: rc=%d execed=%v\n%s", rc, got.execed, errw.String())
	}
	if !hostlease.Has(version) {
		t.Errorf("version %s was materialized without a lease file", version)
	}
	if !busyAtExec {
		t.Errorf("no shared lease was held on %s at the exec", version)
	}
	if !inheritable {
		t.Error("the lease descriptor is still close-on-exec at the exec: the program would drop it")
	}
	if busy, _ := hostlease.Busy(version); busy {
		t.Error("the lease outlived a launch that did not exec (it must be closed on return)")
	}
}

// leaseDescriptorSurvivesExec reports whether any open descriptor of this process names a
// `.lease` file and is not close-on-exec.
func leaseDescriptorSurvivesExec(t *testing.T) bool {
	t.Helper()
	fds, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		t.Skipf("no /proc/self/fd: %v", err)
	}
	for _, fd := range fds {
		target, err := os.Readlink(filepath.Join("/proc/self/fd", fd.Name()))
		if err != nil || filepath.Base(target) != hostlease.FileName {
			continue
		}
		n, _ := strconv.Atoi(fd.Name())
		if flags, err := unix.FcntlInt(uintptr(n), unix.F_GETFD, 0); err == nil && flags&unix.FD_CLOEXEC == 0 {
			return true
		}
	}
	return false
}
