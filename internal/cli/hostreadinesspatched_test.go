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
)

func TestHostPatchFatalReadinessMissingBypassDoesNotWaiveFailure(t *testing.T) {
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
	if rc == 0 {
		t.Fatalf("missing-program bypass waived the typed patch-application refusal:\n%s", errw.String())
	}
	// PF-D83: an intact build is here, so the refusal lists the patch failure's own hatch, the one
	// that runs it, and never offers the missing-program hatch, which does not leave the program out.
	if !strings.Contains(errw.String(), "0001-ten.patch") ||
		!strings.Contains(errw.String(), "\nStart anyway:\n  YOLO_ALLOW_PATCH_FAILURES=forkpack/tool yolo host -- other-command ") ||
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
func TestHostPatchFailureWithNothingToRunIsAMissingProgram(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	t.Setenv("YOLO_ALLOW_PATCH_FAILURES", "")
	fx := patchedFloorFixture(t)
	fx.commit(t, "v1.1.0", map[int]string{14: "fourteen", 11: "eleven"})
	selection := selectConfiguredHostPacks()
	if selection.loadErr != nil {
		t.Fatal(selection.loadErr)
	}
	t.Setenv("YOLO_ALLOW_MISSING_PROGRAMS", "")
	var refused strings.Builder
	if _, rc := hostReadinessAct(selection.packs, []string{"other-command"}, &refused, &run.ActInterrupt{}); rc == 0 {
		t.Fatalf("a patch failure with nothing to run started the launch without the hatch:\n%s", refused.String())
	}
	if !strings.Contains(refused.String(), "0001-ten.patch") ||
		strings.Contains(refused.String(), "YOLO_ALLOW_PATCH_FAILURES=") ||
		!strings.Contains(refused.String(), "YOLO_ALLOW_MISSING_PROGRAMS=1 yolo host -- other-command") {
		t.Fatalf("the refusal of a patch failure with nothing to run:\n%s", refused.String())
	}
	t.Setenv("YOLO_ALLOW_MISSING_PROGRAMS", "1")
	var waived strings.Builder
	if _, rc := hostReadinessAct(selection.packs, []string{"other-command"}, &waived, &run.ActInterrupt{}); rc != 0 ||
		!strings.Contains(waived.String(), "starts WITHOUT what a selected pack declares") {
		t.Fatalf("the missing-program hatch did not waive a patch failure with nothing to run (rc %d):\n%s", rc, waived.String())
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
	t.Run("patched program succeeds and non-source todo program is ensured", func(t *testing.T) {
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
		if got := calls("tool"); got != 1 {
			t.Errorf("ResolvePatched for tool called %d times, want 1", got)
		}
		if !r.settled["tool"] {
			t.Errorf("tool was not marked settled")
		}
		if !r.settled["othercli"] || !floorHolds("othercli") {
			t.Errorf("non-source todo program othercli was not ensured (settled=%v, floorHolds=%v):\n%s",
				r.settled["othercli"], floorHolds("othercli"), errw.String())
		}
	})

	t.Run("patched program fails without re-ensuring in todo", func(t *testing.T) {
		_, sel := refuseEarlyFixture(t, false)
		calls := countPatchedResolves(t)
		var errw strings.Builder
		r, rc := hostReadinessAct(sel.packs, []string{"other-command"}, &errw, &run.ActInterrupt{})
		if rc == 0 {
			t.Fatalf("expected non-zero rc on patch failure:\n%s", errw.String())
		}
		if got := calls("tool"); got != 1 {
			t.Errorf("ResolvePatched for tool called %d times, want 1", got)
		}
		if !r.settled["tool"] {
			t.Errorf("tool was not marked settled")
		}
		if got := strings.Count(errw.String(), "program tool (pack basepack)"); got != 1 {
			t.Errorf("expected tool failure once in output, got %d:\n%s", got, errw.String())
		}
	})

	t.Run("patched program only without todo or brewTap", func(t *testing.T) {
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
		r, rc := hostReadinessAct(sel.packs, []string{"other-command"}, &errw, &run.ActInterrupt{})
		if rc != 0 {
			t.Fatalf("hostReadinessAct failed (rc %d):\n%s", rc, errw.String())
		}
		if got := calls("tool"); got != 1 {
			t.Errorf("ResolvePatched for tool called %d times, want 1", got)
		}
		if !r.settled["tool"] {
			t.Errorf("tool was not marked settled")
		}
	})
}
