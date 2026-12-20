package cli

import (
	"context"
	"io"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/hostfloor"
	"github.com/mschulkind-oss/yolo-jail/internal/hostfloor/floortest"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
)

func TestHostPatchFailureOfAnotherForkIsOneWarningLineForAnUnrelatedLaunch(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	t.Setenv("YOLO_ALLOW_PATCH_FAILURES", "")
	t.Setenv("YOLO_ALLOW_MISSING_PROGRAMS", "1")
	fx := patchedFloorFixture(t)
	fx.commit(t, "v1.1.0", map[int]string{14: "fourteen"})
	selection := selectConfiguredHostPacks()
	if selection.loadErr != nil {
		t.Fatal(selection.loadErr)
	}
	programs := floorPrograms(selection.packs)
	floor := newHostFloor(io.Discard, programs)
	programIndex := -1
	for i := range programs {
		if programs[i].Bin() == "tool" {
			programIndex = i
			break
		}
	}
	if programIndex < 0 {
		t.Fatal("fixture selection has no patched tool program")
	}
	if _, _, err := floor.Ensure(context.Background(), programs[programIndex]); err != nil {
		t.Fatalf("install compatible floor copy: %v", err)
	}
	fx.commit(t, "v1.2.0", map[int]string{14: "fourteen", 11: "eleven"})
	fx.later(2 * time.Hour)
	if _, _, err := floor.Ensure(context.Background(), programs[programIndex]); err == nil {
		t.Fatal("the actual foreground floor advance did not retain its patch failure")
	}
	if record := floor.Status(programs[programIndex]).Record; record == nil {
		t.Fatal("fixture did not retain the usable old floor program")
	}
	var errw strings.Builder
	_, rc := hostReadinessAct(selection.packs, []string{"other-command"}, &errw, &run.ActInterrupt{})
	// YOLO-JAIL-58: the launch is of a tool the broken fork does not provide, so it is not refused:
	// the fork's failure is ONE warning line naming the fork, with no error block.
	if rc != 0 {
		t.Fatalf("a patch failure of a fork the launch does not run refused the launch:\n%s", errw.String())
	}
	if got := strings.Count(errw.String(), "fork forkpack/tool: patch series does not apply"); got != 1 ||
		strings.Contains(errw.String(), "refusing to launch") || strings.Contains(errw.String(), "ERROR:") ||
		strings.Contains(errw.String(), "Start anyway") {
		t.Fatalf("an unrelated launch did not get exactly the one-line warning:\n%s", errw.String())
	}
	if lines := strings.Count(strings.TrimSpace(errw.String()), "\n") + 1; lines != 1 {
		t.Fatalf("the warning is %d lines, want 1:\n%s", lines, errw.String())
	}
}

func countPatchedResolves(t *testing.T) func(bin string) int {
	t.Helper()
	var mu sync.Mutex
	counts := map[string]int{}
	orig := newHostFloor
	newHostFloor = func(out io.Writer, progs []hostfloor.Program) *hostfloor.Floor {
		f := orig(out, progs)
		origResolve := f.ResolvePatched
		f.ResolvePatched = func(ctx context.Context, p hostfloor.Program, installed *hostfloor.Record, allowAdvance bool) hostfloor.PatchedState {
			mu.Lock()
			counts[p.Bin()]++
			mu.Unlock()
			return origResolve(ctx, p, installed, allowAdvance)
		}
		return f
	}
	t.Cleanup(func() { newHostFloor = orig })
	return func(bin string) int {
		mu.Lock()
		defer mu.Unlock()
		return counts[bin]
	}
}

func TestHostReadinessActEnsuresSourceProgramAtMostOnce(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	t.Run("an unrelated launch resolves and installs nothing of an unrelated fork or npm program", func(t *testing.T) {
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

		writeFile(t, filepath.Join(fx.packs, "otherpack", "pack.json"),
			`{"name":"otherpack","contributes":[{"kind":"program","bin":"othercli","via":"npm","package":"othercli-pkg"}]}`)
		other := `{"source":"file://` + filepath.Join(fx.packs, "otherpack") + `","name":"otherpack"}`
		base := `{"source":"file://` + filepath.Join(fx.packs, "basepack") + `","name":"basepack"}`
		fork := `{"source":"file://` + fx.forkDir + `","name":"forkpack"}`
		writeFile(t, filepath.Join(fx.home, ".config", "yolo-jail", "config.jsonc"),
			`{"host_management":"own","packs":[`+base+`,`+fork+`,`+other+`]}`)
		dist.Publish("othercli-pkg", "1.0.0", "bin=othercli")
		fx.commit(t, "v1.1.0", map[int]string{14: "fourteen"})

		sel := selectConfiguredHostPacks()
		if sel.loadErr != nil {
			t.Fatal(sel.loadErr)
		}
		calls := countPatchedResolves(t)
		var errw strings.Builder
		r, rc := hostReadinessAct(sel.packs, []string{"other-command"}, &errw, &run.ActInterrupt{})
		if rc != 0 {
			t.Fatalf("hostReadinessAct failed (rc %d):\n%s", rc, errw.String())
		}
		// OQ-JHL1: an unrelated launch never resolves, installs or waits on another pack's fork or npm program.
		if got := calls("tool"); got != 0 {
			t.Errorf("ResolvePatched for the unrelated fork's tool called %d times, want 0", got)
		}
		if r.settled["tool"] || r.settled["othercli"] || floorHolds("othercli") {
			t.Errorf("an unrelated launch settled or installed another pack's program (settled tool=%v othercli=%v, floorHolds=%v):\n%s",
				r.settled["tool"], r.settled["othercli"], floorHolds("othercli"), errw.String())
		}
	})

	t.Run("an unrelated fork's failing patch is read, never ensured, by an unrelated launch", func(t *testing.T) {
		_, sel := refuseEarlyFixture(t, false, false)
		calls := countPatchedResolves(t)
		var errw strings.Builder
		_, rc := hostReadinessAct(sel.packs, []string{"other-command"}, &errw, &run.ActInterrupt{})
		if rc != 0 {
			t.Fatalf("an unrelated launch was refused by tool's patch failure (rc %d):\n%s", rc, errw.String())
		}
		if got := calls("tool"); got != 0 {
			t.Errorf("ResolvePatched for the unrelated fork called %d times, want 0", got)
		}
		// YOLO-JAIL-58: a launch that does not run the fork does not advance it, so a series failure
		// only the advance would find is the fork's own launch's to report, never a wait here.
		if strings.Contains(errw.String(), "refusing to launch") {
			t.Errorf("an unrelated launch was refused:\n%s", errw.String())
		}
	})

	t.Run("an unrelated fork is not ensured when it is the only patched program", func(t *testing.T) {
		t.Setenv("YOLO_ALLOW_PATCH_FAILURES", "")
		t.Setenv("YOLO_ALLOW_MISSING_PROGRAMS", "")
		fx := patchedFloorFixture(t)
		fx.commit(t, "v1.1.0", map[int]string{14: "fourteen"})
		sel := selectConfiguredHostPacks()
		if sel.loadErr != nil {
			t.Fatal(sel.loadErr)
		}
		calls := countPatchedResolves(t)
		var errw strings.Builder
		_, rc := hostReadinessAct(sel.packs, []string{"other-command"}, &errw, &run.ActInterrupt{})
		if rc != 0 {
			t.Fatalf("hostReadinessAct failed (rc %d):\n%s", rc, errw.String())
		}
		if got := calls("tool"); got != 0 {
			t.Errorf("ResolvePatched for the unrelated fork called %d times, want 0", got)
		}
	})
}

// YOLO-JAIL-58: only a launch of a program the broken fork provides is the fork's to refuse.
func TestHostProvidedByLaunchedForkScopesARefusalToThatFork(t *testing.T) {
	prog := func(bin, fork string) hostfloor.Program {
		var p hostfloor.Program
		p.Install.Bin, p.Install.ForkedBy = bin, fork
		return p
	}
	progs := []hostfloor.Program{prog("pi", "pi-mine"), prog("pi-extra", "pi-mine"), prog("flapboard", ""), prog("other", "otherfork")}
	broken := progs[0]
	for _, tc := range []struct {
		cmd0 string
		want bool
	}{{"pi-extra", true}, {"flapboard", false}, {"other", false}, {"unknown", false}} {
		if got := hostProvidedByLaunchedFork(progs, tc.cmd0, broken); got != tc.want {
			t.Errorf("launch of %q: refuse = %v, want %v", tc.cmd0, got, tc.want)
		}
	}
}

// YOLO-JAIL-58, AT THE CALL SITE of the launch-path preflight (host_apply_on_launch): a recorded patch
// failure refuses the launch of the broken fork's own program and not of an unrelated tool. Red with
// hostPatchPreflight's hostProvidedByLaunchedFork check deleted (the unrelated launch is refused) or
// replaced by a constant false (the fork's own launch is not).
func TestHostPatchPreflightRefusesOnlyTheBrokenForksOwnLaunch(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	stubAtLaunchTiming(t)
	t.Setenv("YOLO_ALLOW_PATCH_FAILURES", "")
	fx := patchedFloorFixture(t)
	fx.commit(t, "v1.1.0", map[int]string{14: "fourteen"})
	fx.writeUserConfig(t, `,"host_management":"own","host_apply_on_launch":true`)
	if rc, _, out := fx.hostLaunch(t); rc != 0 {
		t.Fatalf("the first launch: rc=%d\n%s", rc, out)
	}
	fx.commit(t, "v1.2.0", map[int]string{14: "fourteen", 11: "eleven"})
	fx.later(2 * time.Hour)
	if rc, _, out := fx.hostLaunch(t); rc == 0 || !strings.Contains(out, "0001-ten.patch") {
		t.Fatalf("the launch that records the failure: rc=%d\n%s", rc, out)
	}
	packs := selectConfiguredHostPacks().packs
	var own strings.Builder
	if hostPatchPreflight(&own, packs, "to launch tool", "yolo host -- tool", "tool", false, &run.ActInterrupt{}) ||
		!strings.Contains(own.String(), "refusing to launch tool") {
		t.Errorf("the broken fork's own launch was not refused:\n%s", own.String())
	}
	var other strings.Builder
	if !hostPatchPreflight(&other, packs, "to launch flapboard", "yolo host -- flapboard", "flapboard", false, &run.ActInterrupt{}) ||
		other.String() != "" {
		t.Errorf("an unrelated launch was refused or noisy:\n%s", other.String())
	}
}

// The warning for an unrelated launch names the broken fork and the repair, on one line.
func TestHostUnrelatedPatchWarningNamesTheForkAndTheRepair(t *testing.T) {
	var p hostfloor.Program
	p.Install.Bin, p.Install.ForkedBy = "pi", "pi-mine"
	got := hostUnrelatedPatchWarning(p, &packsrc.PatchFailure{Kind: "series"})
	for _, want := range []string{"fork pi-mine/pi", "yolo pack update", "yolo host -- pi"} {
		if !strings.Contains(got, want) {
			t.Errorf("warning lacks %q: %s", want, got)
		}
	}
	if strings.Contains(got, "\n") {
		t.Errorf("warning is not one line: %q", got)
	}
}

// addSiblingForkProgram makes the fixture's fork provide a second program, tool2, so a launch of it
// is a launch of a sibling of the program whose patch series fails (YOLO-JAIL-58).
func addSiblingForkProgram(t *testing.T, fx *patchedAdvanceFixture) {
	t.Helper()
	writeFile(t, filepath.Join(fx.packs, "basepack", "pack.json"),
		`{"name":"basepack","contributes":[{"kind":"program","bin":"tool","via":"npm","package":"tool"},`+
			`{"kind":"program","bin":"tool2","via":"npm","package":"tool2"}]}`)
	writeFile(t, fx.manifest, `{"name":"forkpack","contributes":[`+
		`{"kind":"program","bin":"tool","via":"source","fork_of":"basepack","source":"git+file://`+fx.repo+`?ref=main",`+
		`"patches":"patches","build":"sh build.sh","produces":[".local/bin/tool"]},`+
		`{"kind":"program","bin":"tool2","via":"source","fork_of":"basepack","source":"git+file://`+fx.repo+`?ref=main",`+
		`"patches":"patches","build":"sh build.sh","produces":[".local/bin/tool2"]}]}`)
}

// YOLO-JAIL-58: a launch of a program the broken fork itself provides is still refused, at the act.
func TestHostPatchFatalReadinessOfTheForksOwnLaunchMissingBypassDoesNotWaiveFailure(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	t.Setenv("YOLO_ALLOW_PATCH_FAILURES", "")
	t.Setenv("YOLO_ALLOW_MISSING_PROGRAMS", "1")
	fx := patchedFloorFixture(t)
	addSiblingForkProgram(t, fx)
	fx.commit(t, "v1.1.0", map[int]string{14: "fourteen"})
	selection := selectConfiguredHostPacks()
	if selection.loadErr != nil {
		t.Fatal(selection.loadErr)
	}
	programs := floorPrograms(selection.packs)
	floor := newHostFloor(io.Discard, programs)
	programIndex := -1
	for i := range programs {
		if programs[i].Bin() == "tool" {
			programIndex = i
			break
		}
	}
	if programIndex < 0 {
		t.Fatal("fixture selection has no patched tool program")
	}
	if _, _, err := floor.Ensure(context.Background(), programs[programIndex]); err != nil {
		t.Fatalf("install compatible floor copy: %v", err)
	}
	fx.commit(t, "v1.2.0", map[int]string{14: "fourteen", 11: "eleven"})
	fx.later(2 * time.Hour)
	if _, _, err := floor.Ensure(context.Background(), programs[programIndex]); err == nil {
		t.Fatal("the actual foreground floor advance did not retain its patch failure")
	}
	if record := floor.Status(programs[programIndex]).Record; record == nil {
		t.Fatal("fixture did not retain the usable old floor program")
	}
	var errw strings.Builder
	_, rc := hostReadinessAct(selection.packs, []string{"tool2"}, &errw, &run.ActInterrupt{})
	if rc == 0 {
		t.Fatalf("missing-program bypass waived the typed patch-application refusal:\n%s", errw.String())
	}
	// PF-D83: an intact build is here, so the refusal lists the patch failure's own hatch, the one
	// that runs it, and never offers the missing-program hatch, which does not leave the program out.
	if !strings.Contains(errw.String(), "0001-ten.patch") ||
		!strings.Contains(errw.String(), "\n  YOLO_ALLOW_PATCH_FAILURES=forkpack/tool yolo host -- tool2\n") ||
		!strings.Contains(errw.String(), "yolo host: refusing to launch: a patch series does not apply\n") ||
		strings.Contains(errw.String(), "YOLO_ALLOW_MISSING_PROGRAMS=1 yolo host") {
		t.Fatalf("readiness did not retain the concrete patch failure and refusal:\n%s", errw.String())
	}
}

// PF-D83's OTHER HALF, AT THE HOST: a patch failure that leaves nothing of the program to run — no
// intact build of the series, no installed copy — is a missing program like any other, which the
// missing-program hatch waives by launching without it, as a jail launch does; without the hatch the
// launch refuses, its error block offering no bypass that cannot run. Red with the readiness act
// refusing every patch failure whatever ran, or with the block offering YOLO_ALLOW_PATCH_FAILURES.
func TestHostPatchFailureWithNothingToRunIsAMissingProgramForTheForksOwnLaunch(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	t.Setenv("YOLO_ALLOW_PATCH_FAILURES", "")
	fx := patchedFloorFixture(t)
	addSiblingForkProgram(t, fx)
	fx.commit(t, "v1.1.0", map[int]string{14: "fourteen", 11: "eleven"})
	selection := selectConfiguredHostPacks()
	if selection.loadErr != nil {
		t.Fatal(selection.loadErr)
	}
	t.Setenv("YOLO_ALLOW_MISSING_PROGRAMS", "")
	var refused strings.Builder
	if _, rc := hostReadinessAct(selection.packs, []string{"tool2"}, &refused, &run.ActInterrupt{}); rc == 0 {
		t.Fatalf("a patch failure with nothing to run started the launch without the hatch:\n%s", refused.String())
	}
	if !strings.Contains(refused.String(), "0001-ten.patch") ||
		strings.Contains(refused.String(), "YOLO_ALLOW_PATCH_FAILURES=") ||
		!strings.Contains(refused.String(), "YOLO_ALLOW_MISSING_PROGRAMS=1 yolo host -- tool2") {
		t.Fatalf("the refusal of a patch failure with nothing to run:\n%s", refused.String())
	}
	t.Setenv("YOLO_ALLOW_MISSING_PROGRAMS", "1")
	var waived strings.Builder
	if _, rc := hostReadinessAct(selection.packs, []string{"tool2"}, &waived, &run.ActInterrupt{}); rc != 0 ||
		!strings.Contains(waived.String(), "starts WITHOUT what a selected pack declares") {
		t.Fatalf("the missing-program hatch did not waive a patch failure with nothing to run (rc %d):\n%s", rc, waived.String())
	}
}

// YOLO-JAIL-58: a launch of a program another fork does not provide never waits on that fork's
// rebuild: the readiness act asks for its state without an advance.
func TestHostUnrelatedLaunchDoesNotAdvanceAnotherForksFloor(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	t.Setenv("YOLO_ALLOW_PATCH_FAILURES", "")
	t.Setenv("YOLO_ALLOW_MISSING_PROGRAMS", "")
	fx := patchedFloorFixture(t)
	fx.commit(t, "v1.1.0", map[int]string{14: "fourteen"})
	sel := selectConfiguredHostPacks()
	if sel.loadErr != nil {
		t.Fatal(sel.loadErr)
	}
	var mu sync.Mutex
	advances := 0
	orig := newHostFloor
	newHostFloor = func(out io.Writer, progs []hostfloor.Program) *hostfloor.Floor {
		f := orig(out, progs)
		if inner := f.ResolvePatched; inner != nil {
			f.ResolvePatched = func(ctx context.Context, p hostfloor.Program, installed *hostfloor.Record, allowAdvance bool) hostfloor.PatchedState {
				if allowAdvance {
					mu.Lock()
					advances++
					mu.Unlock()
				}
				return inner(ctx, p, installed, allowAdvance)
			}
		}
		if inner := f.Advance; inner != nil {
			f.Advance = func(ctx context.Context, p hostfloor.Program, installed *hostfloor.Record) hostfloor.PatchedState {
				mu.Lock()
				advances++
				mu.Unlock()
				return inner(ctx, p, installed)
			}
		}
		return f
	}
	t.Cleanup(func() { newHostFloor = orig })
	var errw strings.Builder
	if _, rc := hostReadinessAct(sel.packs, []string{"other-command"}, &errw, &run.ActInterrupt{}); rc != 0 {
		t.Fatalf("unrelated launch refused (rc %d):\n%s", rc, errw.String())
	}
	mu.Lock()
	defer mu.Unlock()
	if advances != 0 {
		t.Fatalf("an unrelated launch advanced another fork's floor %d time(s); it must not wait on a rebuild", advances)
	}
}

// bypassedOldCopyFixture records a patch failure of the broken fork while its old copy is installed,
// then sets the patch-failure bypass for the fork's tool, so the bypass serves that old copy.
func bypassedOldCopyFixture(t *testing.T) (*patchedAdvanceFixture, []*packload.Pack) {
	t.Helper()
	t.Setenv("YOLO_ALLOW_PATCH_FAILURES", "")
	t.Setenv("YOLO_ALLOW_MISSING_PROGRAMS", "1")
	fx := patchedFloorFixture(t)
	fx.commit(t, "v1.1.0", map[int]string{14: "fourteen"})
	selection := selectConfiguredHostPacks()
	if selection.loadErr != nil {
		t.Fatal(selection.loadErr)
	}
	programs := floorPrograms(selection.packs)
	var floorOut strings.Builder
	floor := newHostFloor(&floorOut, programs)
	var tool hostfloor.Program
	for _, p := range programs {
		if p.Bin() == "tool" {
			tool = p
		}
	}
	if tool.Bin() != "tool" {
		t.Fatal("fixture selection has no patched tool program")
	}
	if _, _, err := floor.Ensure(context.Background(), tool); err != nil {
		t.Fatalf("install compatible floor copy: %v", err)
	}
	fx.commit(t, "v1.2.0", map[int]string{14: "fourteen", 11: "eleven"})
	fx.later(2 * time.Hour)
	if _, _, err := floor.Ensure(context.Background(), tool); err == nil {
		t.Fatalf("the actual foreground floor advance did not retain its patch failure:\n%s", floorOut.String())
	}
	t.Setenv("YOLO_ALLOW_PATCH_FAILURES", "forkpack/tool")
	return fx, selection.packs
}

// YOLO-JAIL-58: the bypass serving an old copy of the broken fork is, for an unrelated launch, the
// same one warning line as the typed refusal path, not the continuing full block. Red with the
// ContinuingPatchFailure hook in hostReadinessAct deleted (the held block is printed).
func TestHostBypassedOldCopyIsOneWarningLineForAnUnrelatedLaunch(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	_, packs := bypassedOldCopyFixture(t)
	var errw strings.Builder
	_, rc := hostReadinessAct(packs, []string{"other-command"}, &errw, &run.ActInterrupt{})
	if rc != 0 {
		t.Fatalf("the bypassed old copy refused an unrelated launch (rc %d):\n%s", rc, errw.String())
	}
	if got := strings.TrimSpace(errw.String()); strings.Count(got, "\n") != 0 ||
		!strings.Contains(got, "fork forkpack/tool:") || !strings.Contains(got, "yolo pack update") {
		t.Fatalf("an unrelated launch did not get exactly the one-line warning naming the fork and its repair:\n%s", errw.String())
	}
}

// YOLO-JAIL-58: a launch of the broken fork's own program still prints the full block under the bypass.
// Red with the ContinuingPatchFailure hook wired to every launch rather than the unrelated one.
func TestHostBypassedOldCopyKeepsTheFullBlockForTheForksOwnLaunch(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx, _ := bypassedOldCopyFixture(t)
	// The fork's own launch is target resolution's (hostExec), not the readiness act's, which skips
	// the launched program (HNR-D3).
	rc, _, out := fx.hostLaunch(t)
	if rc != 0 {
		t.Fatalf("the bypass refused the fork's own launch (rc %d):\n%s", rc, out)
	}
	if !strings.Contains(out, "0001-ten.patch") || !strings.Contains(out, "Continuing with") {
		t.Fatalf("the fork's own launch did not print the full patch-failure block under the bypass:\n%s", out)
	}
}
