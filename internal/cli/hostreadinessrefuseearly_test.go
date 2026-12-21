package cli

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/hostfloor"
	"github.com/mschulkind-oss/yolo-jail/internal/hostfloor/floortest"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// REFUSE EARLY: once the readiness act knows the launch is going to be refused (a patch series
// that does not apply), it starts no further OPTIONAL refresh for another program, such as an npm
// registry poll or a capture older than DefaultCaptureRefreshAge: that work would be spent on a
// launch that does not happen. The refusal prints as before.
//
// The fixture is a patched fork whose series stops applying, plus a second pack's npm program
// whose installed copy is due its poll. othercli's poll is counted at the fake registry (an
// event, not a time), and the registry offers a newer version so the poll would act.
func refuseEarlyFixture(t *testing.T, otherFirst, sibling bool) (*floortest.Dist, hostPackSet) {
	t.Helper()
	t.Setenv("YOLO_ALLOW_PATCH_FAILURES", "")
	t.Setenv("YOLO_ALLOW_MISSING_PROGRAMS", "")
	fx := newPatchedAdvanceFixture(t, "")
	fx.relocatable = true
	real, err := filepath.EvalSymlinks(fx.home)
	if err != nil {
		t.Fatal(err)
	}
	fx.home = real
	t.Setenv("HOME", real)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(real, ".config"))
	t.Chdir(floortest.ResolvedTemp(t))
	dist := withForkFloor(t)
	fx.platform = floorPatchedPlatform()
	prev := prepareOpenAIAuthHost
	prepareOpenAIAuthHost = func(hostPrelaunch, io.Writer) (managedOpenAIHostLaunch, error) { return nil, nil }
	t.Cleanup(func() { prepareOpenAIAuthHost = prev })

	if sibling {
		addSiblingForkProgram(t, fx)
	}
	writeFile(t, filepath.Join(fx.packs, "otherpack", "pack.json"),
		`{"name":"otherpack","contributes":[{"kind":"program","bin":"othercli","via":"npm","package":"othercli-pkg"}]}`)
	other := `{"source":"file://` + filepath.Join(fx.packs, "otherpack") + `","name":"otherpack"}`
	base := `{"source":"file://` + filepath.Join(fx.packs, "basepack") + `","name":"basepack"}`
	fork := `{"source":"file://` + fx.forkDir + `","name":"forkpack"}`
	list := base + "," + fork + "," + other
	if otherFirst {
		list = other + "," + base + "," + fork
	}
	writeFile(t, filepath.Join(fx.home, ".config", "yolo-jail", "config.jsonc"),
		`{"host_management":"own","packs":[`+list+`]}`)
	dist.Publish("othercli-pkg", "1.0.0", "bin=othercli")

	sel := selectConfiguredHostPacks()
	if sel.loadErr != nil {
		t.Fatal(sel.loadErr)
	}
	// Install both programs at a clean series, so each has a usable copy on the floor.
	fx.commit(t, "v1.1.0", map[int]string{14: "fourteen"})
	floor := newHostFloor(io.Discard, floorPrograms(sel.packs))
	for _, p := range floorPrograms(sel.packs) {
		if p.Bin() == "tool2" {
			continue // the sibling's build script makes no tool2: it only stands for a launch of the fork's own
		}
		if _, _, err := floor.Ensure(context.Background(), p); err != nil {
			t.Fatalf("install %s: %v", p.Bin(), err)
		}
	}
	// The series stops applying, the floor's clock is two hours on (past the poll interval), and the
	// registry has a newer othercli: only a launch that still refreshes it would poll.
	fx.commit(t, "v1.2.0", map[int]string{14: "fourteen", 11: "eleven"})
	fx.later(2 * time.Hour)
	dist.Publish("othercli-pkg", "1.1.0", "bin=othercli")
	orig := newHostFloor
	newHostFloor = func(out io.Writer, progs []hostfloor.Program) *hostfloor.Floor {
		f := orig(out, progs)
		f.Now = func() time.Time { return time.Now().Add(2 * time.Hour) }
		return f
	}
	t.Cleanup(func() { newHostFloor = orig })
	return dist, sel
}

func TestAnotherForksPatchFailureDoesNotHoldAnUnrelatedLaunchsRefresh(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	stubAtLaunchTiming(t)
	for _, tc := range []struct {
		name       string
		otherFirst bool
	}{
		{"the other program is declared after the failing one", false},
		{"the other program is declared before the failing one", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dist, sel := refuseEarlyFixture(t, tc.otherFirst, false)
			// Record the fork's standing patch failure first: an unrelated launch does not advance
			// another fork's floor (YOLO-JAIL-58), so it warns on a standing failure already known.
			floor := newHostFloor(io.Discard, floorPrograms(sel.packs))
			for _, p := range floorPrograms(sel.packs) {
				if p.Bin() == "tool" {
					_, _, _ = floor.Ensure(context.Background(), p)
				}
			}
			polls := len(dist.NpmCalls("view"))
			var errw strings.Builder
			_, rc := hostReadinessAct(sel.packs, []string{"other-command"}, &errw, &run.ActInterrupt{})
			// YOLO-JAIL-58 and OQ-JHL1: the launch is unrelated to the broken fork, so it is warned, not
			// refused, and it does not touch the other program at all: othercli is installed on its own
			// first use, so this launch makes no registry poll for it.
			if rc != 0 {
				t.Fatalf("an unrelated launch was refused (rc %d):\n%s", rc, errw.String())
			}
			if got := len(dist.NpmCalls("view")) - polls; got != 0 {
				t.Errorf("the unrelated launch polled othercli %d time(s), want none (lazy first use):\n%s", got, errw.String())
			}
			if !strings.Contains(errw.String(), "yolo host: ⚠ fork forkpack/tool: patch series does not apply") {
				t.Errorf("the one-line warning is missing:\n%s", errw.String())
			}
		})
	}
}

// The REFUSE-EARLY call site: a launch of a program the broken fork itself provides (tool2, a sibling
// of tool) is refused, and the refusal starts no optional registry poll of another program.
func TestAKnownPatchRefusalOfTheForksOwnLaunchStartsNoOptionalRefreshOfAnotherProgram(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	stubAtLaunchTiming(t)
	for _, tc := range []struct {
		name       string
		otherFirst bool
	}{
		{"the other program is declared after the failing one", false},
		{"the other program is declared before the failing one", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dist, sel := refuseEarlyFixture(t, tc.otherFirst, true)
			polls := len(dist.NpmCalls("view"))
			var errw strings.Builder
			_, rc := hostReadinessAct(sel.packs, []string{"tool2"}, &errw, &run.ActInterrupt{})
			if rc == 0 {
				t.Fatalf("the launch was not refused:\n%s", errw.String())
			}
			if got := len(dist.NpmCalls("view")) - polls; got != 0 {
				t.Errorf("the refused launch still polled the registry for othercli %d time(s):\n%s", got, errw.String())
			}
			for _, want := range []string{"yolo host: refusing to launch: a patch series does not apply\n", "\nStart anyway:\n"} {
				if !strings.Contains(errw.String(), want) {
					t.Errorf("the refusal lacks %q:\n%s", want, errw.String())
				}
			}
		})
	}
}

// A projected MCP server's program and the launched command's own program, both npm, both at 1.0.0
// on the floor, with 1.1.0 published: the launch's check phase polls both (newer verdicts), then
// the launched command's update fails (an UpdateRefusal). The refusal stops the launch and starts
// no optional update of the later program, despite its newer verdict (Floor.HoldRefresh, REFUSE
// EARLY): zero npm installs of it, and the floor keeps 1.0.0.
func refuseEarlyNPMFixture(t *testing.T) *floortest.Dist {
	t.Helper()
	dist, _ := floorHostFixtureWith(t, `{"kind":"program","bin":"updcli","via":"npm","package":"updcli-pkg"},`+
		`{"kind":"mcp","name":"fixture-server","bin":"mcpcli","config":{"command":"mcpcli"}},`+
		`{"kind":"program","bin":"mcpcli","via":"npm","package":"mcpcli-pkg"}`, "")
	dist.Publish("updcli-pkg", "1.0.0", "bin=updcli")
	dist.Publish("mcpcli-pkg", "1.0.0", "bin=mcpcli")
	captureHostExec(t)
	var errw bytes.Buffer
	if rc := hostExec(nil, []string{"updcli"}, io.Discard, &errw, nil); rc != 0 || !floorHolds("mcpcli") {
		t.Fatalf("setup: the first launch: rc=%d\n%s", rc, errw.String())
	}
	dist.Publish("updcli-pkg", "1.1.0", "bin=updcli", "fail")
	dist.Publish("mcpcli-pkg", "1.1.0", "bin=mcpcli")
	return dist
}

func TestAKnownUpdateRefusalOfCmd0StartsNoOptionalUpdateOfALaterProgramWithANewerVerdict(t *testing.T) {
	dist := refuseEarlyNPMFixture(t)
	got := captureHostExec(t)
	var errw bytes.Buffer
	views := len(dist.NpmCalls("view"))
	installs := len(dist.NpmCalls("install"))
	rc := hostExec(nil, []string{"updcli"}, io.Discard, &errw, nil)
	if rc == 0 || got.execed {
		t.Fatalf("rc=%d execed=%v: the launch ran past a known update refusal\n%s", rc, got.execed, errw.String())
	}
	// The check phase did record a newer verdict for the later program: it was polled this launch.
	polledLater := false
	for _, l := range dist.NpmCalls("view")[views:] {
		if strings.Contains(l, "mcpcli-pkg") {
			polledLater = true
		}
	}
	if !polledLater {
		t.Fatalf("the later program was never polled, so no newer verdict was recorded:\n%s", errw.String())
	}
	for _, l := range dist.NpmCalls("install")[installs:] {
		if strings.Contains(l, "mcpcli-pkg") {
			t.Errorf("the refused launch started an optional update of mcpcli: %q\n%s", l, errw.String())
		}
	}
	b, err := os.ReadFile(filepath.Join(paths.HostFloorDir(), "bin", "mcpcli"))
	if err != nil || !strings.Contains(string(b), "Installed by yolo host: mcpcli 1.0.0,") {
		t.Errorf("the floor did not keep mcpcli 1.0.0: %v %q", err, b)
	}
}
