package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
)

// packupdate_test.go pins the INSTALL/UPDATE split (docs/reference/trust-paths.md, "Where a pin would change the outcome").
//
// The ruling is about which ACT may resolve a new npm version, so the thing worth testing
// is not that the refresh works — it is that `install` never reaches it. Those two verbs
// shared one case arm for the whole life of the command and printed identical output, so
// a regression that quietly re-merged them would be invisible from the outside: both would
// still fetch, both would still write the lockfile, and only the silent-update path nobody
// watches would come back.
//
// A note on a global these tests trip: refreshNpmPrograms reads the staged tree through
// entrypoint.LoadJailPacks, which calls packload.TolerateSkew() — a process-wide switch to
// the version-tolerant manifest decoder. That is correct where the refresh runs (in-jail,
// reading a tree a possibly-different-aged host CLI staged), and it is why the refresh is
// gated on YOLO_PACK_ROOT rather than run unconditionally. In this binary it would mean every
// test after one of these reads manifests tolerantly, and the malformed-pack pins in this
// package depend on the strict decoder, so each fixture reaching the refresh restores it
// (packload.OverrideSkewTolerance). TestJailTreeFixturesRestoreTheStrictDecoder holds that.

// stageNpmPackRoot writes one pack tree carrying the given manifest, plus a launcher dir
// holding an inert executable for each named bin. Returns the Env a refresh would read —
// a jail Env, i.e. one with YOLO_PACK_ROOT set.
func stageNpmPackRoot(t *testing.T, manifest string, launchers ...string) *entrypoint.Env {
	t.Helper()
	// The refresh reads this tree through entrypoint.LoadJailPacks, which switches the process
	// to the tolerant decoder; force strict host behavior both before and after this fixture.
	packload.OverrideSkewTolerance(false)
	t.Cleanup(func() { packload.OverrideSkewTolerance(false) })
	home := t.TempDir()
	packRoot := t.TempDir()
	packDir := filepath.Join(packRoot, "acme")
	if err := os.MkdirAll(packDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(packDir, "pack.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	e := entrypoint.NewEnv(map[string]string{"JAIL_HOME": home, "YOLO_PACK_ROOT": packRoot})
	if err := os.MkdirAll(e.LaunchDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, bin := range launchers {
		if err := os.WriteFile(filepath.Join(e.LaunchDir(), bin),
			[]byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return e
}

// THE JAIL-TREE FIXTURES LEAVE THE STRICT DECODER IN FORCE. Each fixture that stages a tree a
// command reads through entrypoint.LoadJailPacks flips the process to the tolerant decoder,
// and a test after it in this binary then reads an undecodable or duplicated manifest as a
// clean one: under `go test -count=2` every malformed-pack pin in this package failed on its
// second run. So after each such fixture, a manifest with a field this build does not know
// must still be a manifest problem.
func TestJailTreeFixturesRestoreTheStrictDecoder(t *testing.T) {
	strict := func(t *testing.T, after string) {
		t.Helper()
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "pack.json"),
			[]byte(`{"name":"probe","no_such_field":true}`), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, probs := packload.LoadDir(dir, "probe"); len(probs) == 0 {
			t.Errorf("after %s, a manifest naming an unknown field loads with no problem: "+
				"the tolerant decoder was left on for every later test", after)
		}
	}
	strict(t, "nothing (the control)")
	t.Run("accountClaudeGeneratedLauncher", TestAccountClaudeGeneratedLauncherDispatchesFixtureFallback)
	strict(t, "TestAccountClaudeGeneratedLauncherDispatchesFixtureFallback")
	t.Run("stageNpmPackRoot", func(t *testing.T) {
		e := stageNpmPackRoot(t, `{"name":"acme","contributes":[`+
			`{"kind":"program","bin":"npmtool","via":"npm","package":"npmtool"}]}`, "npmtool")
		var out, errw bytes.Buffer
		if rc := refreshPrograms(e, richtext.Printer{W: &out}, &errw,
			func(string, string) error { return nil }); rc != 0 {
			t.Fatalf("refresh rc = %d: %s", rc, errw.String())
		}
	})
	strict(t, "a refresh over stageNpmPackRoot's tree")
	t.Run("newDevLoop", func(t *testing.T) {
		l := newDevLoop(t)
		l.setPack("src", "key-a")
		l.regenerate()
	})
	strict(t, "newDevLoop + regenerate")
	t.Run("UpdateReachesTheLauncherInUpdateMode", TestUpdateReachesTheLauncherInUpdateMode)
	strict(t, "TestUpdateReachesTheLauncherInUpdateMode")
	t.Run("programsJail", func(t *testing.T) {
		programsJail(t)
		if rc, _, errw := runPrograms2(t, "ls"); rc != 0 {
			t.Fatalf("programs ls rc = %d: %s", rc, errw)
		}
	})
	strict(t, "`yolo programs ls` over programsJail's tree")
}

func TestFreshRefreshHiddenDispatchUsesSelectedInstallOnlyDeclarations(t *testing.T) {
	const manifest = `{"name":"acme","contributes":[` +
		`{"kind":"program","bin":"fresh-app","via":"npm","package":"fresh-app"},` +
		`{"kind":"program","bin":"fresh-dependency","via":"installer","url":"https://example.invalid/install.sh"}]}`
	e := stageNpmPackRoot(t, manifest, "fresh-app", "fresh-dependency")
	log := filepath.Join(t.TempDir(), "refresh.log")
	for _, bin := range []string{"fresh-app", "fresh-dependency"} {
		body := "#!/bin/sh\nprintf '%s:%s:%s\\n' " + bin + " \"${YOLO_PACK_UPDATE:-}\" \"$#\" >> \"$FRESH_LOG\"\n"
		if err := os.WriteFile(filepath.Join(e.LaunchDir(), bin), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("JAIL_HOME", e.Home)
	t.Setenv("YOLO_PACK_ROOT", e.Getenv("YOLO_PACK_ROOT"))
	t.Setenv("FRESH_LOG", log)
	if rc := runInternal([]string{"refresh-programs"}); rc != 0 {
		t.Fatalf("the actual hidden refresh-programs caller returned %d", rc)
	}
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Fields(string(data))
	sort.Strings(got)
	if strings.Join(got, ",") != "fresh-app:1:0,fresh-dependency:1:0" {
		t.Fatalf("selected fresh launchers received %q; want both selected dependencies in refresh-only mode with no application argv", got)
	}
}

func TestFreshLauncherPreparationCancellationKillsTheOwnedProcessGroup(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	launcher := filepath.Join(t.TempDir(), "launcher")
	started := filepath.Join(t.TempDir(), "started")
	body := "#!/bin/sh\nprintf started > \"$PREP_STARTED\"\nexec sleep 30\n"
	if err := os.WriteFile(launcher, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PREP_STARTED", started)
	done := make(chan error, 1)
	go func() { done <- execProgramPreparation(ctx, "tool", launcher, entrypoint.ProgramFreshRefresh) }()
	deadline := time.After(eventGuard)
	for {
		if _, err := os.Stat(started); err == nil {
			break
		}
		select {
		case <-deadline:
			t.Fatal("fresh launcher did not start")
		case <-time.After(10 * time.Millisecond):
		}
	}
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("cancelled fresh launcher succeeded")
		}
	case <-time.After(eventGuard):
		t.Fatal("cancelled fresh launcher process group remained alive")
	}
}

// TestInstallAndUpdateAreDifferentActs is the ruling at the dispatch: update refreshes an
// npm-declared program, install never does.
//
// It drives packMain rather than the two functions directly, because "which verb reaches
// the refresh" is the entire claim — calling packUpdate and observing a refresh would
// prove only that packUpdate calls what packUpdate calls.
func TestInstallAndUpdateAreDifferentActs(t *testing.T) {
	// A HOME with no config: LoadPacks finds nothing, so the git/lockfile half is a
	// no-op and the only thing left to observe is the npm half.
	t.Setenv("HOME", t.TempDir())

	calls := 0
	saved := programRefresh
	programRefresh = func(pr richtext.Printer, errw io.Writer) int { calls++; return 0 }
	t.Cleanup(func() { programRefresh = saved })

	var out, errw bytes.Buffer
	if rc := packMain([]string{"install"}, &out, &errw, false); rc != 0 {
		t.Fatalf("pack install rc = %d: %s", rc, errw.String())
	}
	if calls != 0 {
		t.Errorf("`pack install` resolved an npm version — install installs what is "+
			"recorded and NEVER asks a registry what is latest (docs/reference/trust-paths.md OQ-TP5); "+
			"got %d refresh calls", calls)
	}

	out.Reset()
	errw.Reset()
	if rc := packMain([]string{"update"}, &out, &errw, false); rc != 0 {
		t.Fatalf("pack update rc = %d: %s", rc, errw.String())
	}
	if calls != 1 {
		t.Errorf("`pack update` must be the act that refreshes an npm-declared program — "+
			"with the launcher's hourly reinstall gone it is the only one left; got %d "+
			"refresh calls", calls)
	}
}

func TestInternalFreshProgramRefreshUsesOnlyTheStagedSelectedTree(t *testing.T) {
	e := stageNpmPackRoot(t, `{"name":"acme","contributes":[`+
		`{"kind":"program","bin":"selected-tool","via":"npm","package":"selected-tool"}]}`, "selected-tool")
	t.Setenv("HOME", e.Getenv("JAIL_HOME"))
	t.Setenv("JAIL_HOME", e.Getenv("JAIL_HOME"))
	t.Setenv("YOLO_PACK_ROOT", e.Getenv("YOLO_PACK_ROOT"))
	log := filepath.Join(t.TempDir(), "refresh")
	launcher := filepath.Join(e.LaunchDir(), "selected-tool")
	if err := os.WriteFile(launcher, []byte("#!/bin/sh\nprintf '%s|%s\\n' \"${YOLO_PACK_UPDATE:-}\" \"$*\" >> "+shquote.Quote(log)+"\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if rc := runInternal([]string{"refresh-programs"}); rc != 0 {
		t.Fatalf("internal refresh-programs rc=%d", rc)
	}
	got, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "1|\n" {
		t.Fatalf("fresh helper did not run the staged launcher only in update mode: %q", got)
	}
	if rc := runInternal([]string{"refresh-programs", "selected-tool"}); rc != 2 {
		t.Fatalf("internal fresh helper accepted an arbitrary selector: rc=%d", rc)
	}
	if got, _ := os.ReadFile(log); string(got) != "1|\n" {
		t.Fatalf("invalid selector caused another update: %q", got)
	}
}

// TestUpdateReachesTheLauncherInUpdateMode is the CALL-SITE pin, and it exists because every
// other test in this file passes with the refresh disconnected from the command.
//
// Two single-point mutations survived the whole unit gate on 2026-08-18, and each is the same
// shape: a test that pins a FUNCTION while the wiring that reaches it is pinned nowhere.
//
//   - `var programRefresh = func(richtext.Printer, io.Writer) int { return 0 }` — green. The
//     dispatch test above installs its own stub over that variable, and the refresh tests
//     below call refreshNpmPrograms / refreshProgramsFromOS directly, so nothing asserted
//     which function the seam is actually wired to. `yolo pack update` would refresh nothing,
//     print nothing, and exit 0.
//   - dropping `launcherUpdateEnv+"=1"` from execLauncherUpdate — also green, and worse
//     than doing nothing: without the variable the launcher takes its NORMAL path, which
//     ends in `exec`. `yolo pack update` would then START every agent CLI it was asked to
//     refresh, one after another, into the user's terminal.
//
// So this drives packMain end to end against a real launcher script on disk that records the
// environment it was handed. It is the only test here that fails if either seam is cut, and
// the `install` half re-asserts the ruling's split at the production wiring rather than over
// a stub.
func TestUpdateReachesTheLauncherInUpdateMode(t *testing.T) {
	// `pack update` reads the tree below through entrypoint.LoadJailPacks (stageNpmPackRoot's
	// reason).
	packload.OverrideSkewTolerance(false)
	t.Cleanup(func() { packload.OverrideSkewTolerance(false) })
	home := t.TempDir()
	packRoot := t.TempDir()
	packDir := filepath.Join(packRoot, "acme")
	if err := os.MkdirAll(packDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(packDir, "pack.json"),
		[]byte(`{"name":"acme","contributes":[`+
			`{"kind":"program","bin":"npmtool","via":"npm","package":"npmtool"}]}`),
		0o644); err != nil {
		t.Fatal(err)
	}
	// JAIL_HOME as well as HOME: EnvFromOS prefers it, and this jail sets it — left alone,
	// LaunchDir would resolve to the REAL ~/.yolo/bin/launch and the refresh would run
	// whatever agent launcher it found there.
	t.Setenv("HOME", home)
	t.Setenv("JAIL_HOME", home)
	t.Setenv("YOLO_PACK_ROOT", packRoot)

	e := entrypoint.NewEnv(map[string]string{"JAIL_HOME": home, "YOLO_PACK_ROOT": packRoot})
	if err := os.MkdirAll(e.LaunchDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	record := filepath.Join(t.TempDir(), "handed-env")
	if err := os.WriteFile(filepath.Join(e.LaunchDir(), "npmtool"),
		[]byte("#!/bin/sh\nprintf '%s' \"${"+launcherUpdateEnv+":-<unset>}\" > "+shquote.Quote(record)+"\n"),
		0o755); err != nil {
		t.Fatal(err)
	}

	var out, errw bytes.Buffer
	if rc := packMain([]string{"install"}, &out, &errw, false); rc != 0 {
		t.Fatalf("pack install rc = %d: %s", rc, errw.String())
	}
	if _, err := os.Stat(record); err == nil {
		t.Error("`pack install` ran the npm launcher — install installs what is recorded and " +
			"NEVER asks a registry what is latest (docs/reference/trust-paths.md OQ-TP5)")
	}

	out.Reset()
	errw.Reset()
	if rc := packMain([]string{"update"}, &out, &errw, false); rc != 0 {
		t.Fatalf("pack update rc = %d: %s", rc, errw.String())
	}
	got, err := os.ReadFile(record)
	if err != nil {
		t.Fatalf("`pack update` never ran the npm launcher, so nothing resolves a new version "+
			"at all — with the hourly reinstall gone this command is the only act left: %v\n%s",
			err, out.String()+errw.String())
	}
	if string(got) != "1" {
		t.Errorf("the launcher was handed %s=%q, want \"1\". Without it the launcher takes its "+
			"normal path and EXECS the tool, so `yolo pack update` starts every agent CLI it "+
			"was asked to refresh instead of refreshing them", launcherUpdateEnv, got)
	}
}

// TestUpdateReportsAFailedRefresh: the npm half's exit code has to reach the caller, or a
// scripted `yolo pack update && …` would proceed on a jail whose agent never updated.
func TestUpdateReportsAFailedRefresh(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	saved := programRefresh
	programRefresh = func(pr richtext.Printer, errw io.Writer) int { return 1 }
	t.Cleanup(func() { programRefresh = saved })

	var out, errw bytes.Buffer
	if rc := packMain([]string{"update"}, &out, &errw, false); rc == 0 {
		t.Error("a failed npm refresh must fail the update")
	}
}

// TestRefreshRunsEveryPackDeclaredLauncher is this cell INVERTED by OQ-PD14, and the file
// keeps the record of which behaviour is defended.
//
// It used to be TestRefreshRunsOnlyNpmDeclaredLaunchers and asserted that a native launcher
// was SKIPPED. That was honest while core had no way to know how an installer-delivered
// program updates itself — the native template's only update was a hardcoded
// `"$REAL_BIN" install`, a no-op for every vendor whose verb is spelled otherwise. The pack
// declares the verb now, so `yolo pack update` walks the same set the launchers do, and the
// skip was the reason claude, agy and codex could not be refreshed at all.
//
// WHAT STAYS: the walk reads the MANIFEST, not the launcher directory. That directory also
// holds the package-manager launchers (pnpm), which no pack declares and which have no
// update mode — running one with YOLO_PACK_UPDATE=1 would exec pnpm rather than refresh it.
// `requires` is still not a program and still installs nothing.
func TestRefreshRunsEveryPackDeclaredLauncher(t *testing.T) {
	e := stageNpmPackRoot(t, `{"name":"acme","contributes":[`+
		`{"kind":"program","bin":"npmtool","via":"npm","package":"npmtool"},`+
		`{"kind":"program","bin":"nativetool","via":"installer","url":"https://example/i.sh"},`+
		`{"kind":"program","bin":"jq"}]}`,
		"npmtool", "nativetool", "pnpm", "jq")

	var ran []string
	var out, errw bytes.Buffer
	rc := refreshPrograms(e, richtext.Printer{W: &out}, &errw,
		func(bin, path string) error { ran = append(ran, bin); return nil })

	if rc != 0 {
		t.Fatalf("refresh rc = %d: %s", rc, errw.String())
	}
	sort.Strings(ran)
	if len(ran) != 2 || ran[0] != "nativetool" || ran[1] != "npmtool" {
		t.Errorf("every pack-declared program must be refreshed, and nothing else; ran %v "+
			"(pnpm is not a pack's, and `requires` installs nothing)", ran)
	}
	for _, want := range []string{"npmtool", "nativetool", "https://example/i.sh"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("the refresh must name what it resolved against (%q):\n%s",
				want, out.String())
		}
	}
}

// TestRefreshReportsALauncherThatFailed is the CONSUMER half of "an update that failed is
// not an update that happened", and it was the unpinned half.
//
// The launcher side of that rule is held by internal/entrypoint's script tests: update
// mode exits non-zero for a failed `npm install` and for a registry that did not answer.
// Nothing held the side that READS that exit code. `TestUpdateReportsAFailedRefresh`
// stubs programRefresh out wholesale, so it pins packUpdate -> programRefresh and says nothing
// about run() -> rc; `TestRefreshReportsAProgramWithNoLauncher` covers the launcher that
// is ABSENT, which is a different branch. Deleting the `rc = 1` beside the run error left
// the whole unit gate green (measured 2026-08-18) with the launcher correctly reporting a
// failure nobody read — the silent no-op the split exists to delete, one layer up from
// where it was fixed.
func TestRefreshReportsALauncherThatFailed(t *testing.T) {
	e := stageNpmPackRoot(t, `{"name":"acme","contributes":[`+
		`{"kind":"program","bin":"npmtool","via":"npm","package":"npmtool"}]}`, "npmtool")

	var out, errw bytes.Buffer
	rc := refreshPrograms(e, richtext.Printer{W: &out}, &errw,
		func(bin, path string) error { return errors.New("exit status 1") })

	if rc == 0 {
		t.Error("a launcher that exited non-zero must fail the refresh: `yolo pack update` " +
			"is the ONLY act allowed to resolve a version now, so a scripted " +
			"`yolo pack update && …` that proceeds after a failed resolve leaves the jail " +
			"running the old CLI while reporting success")
	}
	if !strings.Contains(errw.String(), "npmtool") {
		t.Errorf("the failure must name the program — a refresh walks every npm-declared "+
			"program in turn, so 'something failed' does not say which:\n%s", errw.String())
	}
}

// TestRefreshReportsAProgramWithNoLauncher: a declared program whose launcher this jail
// never generated (two packs claiming one bin name; a home older than the declaration)
// has nothing to refresh, and silence there would read as "updated".
func TestRefreshReportsAProgramWithNoLauncher(t *testing.T) {
	e := stageNpmPackRoot(t, `{"name":"acme","contributes":[`+
		`{"kind":"program","bin":"npmtool","via":"npm","package":"npmtool"}]}`)

	var out, errw bytes.Buffer
	rc := refreshPrograms(e, richtext.Printer{W: &out}, &errw,
		func(bin, path string) error {
			t.Errorf("a missing launcher must not be executed: %s", path)
			return nil
		})
	if rc == 0 {
		t.Error("a program with no launcher must fail the refresh, not pass silently")
	}
	if !strings.Contains(errw.String(), "npmtool") {
		t.Errorf("the failure must name the program:\n%s", errw.String())
	}
}

// TestRefreshOnTheHostSaysWhereToRunIt. A pack-declared program is installed inside a
// jail, into that jail's own prefixes, by the launcher the entrypoint generated. On the
// host there is nothing to refresh — and a verb that silently did nothing would leave a
// user believing their agent CLI had just been updated.
func TestRefreshOnTheHostSaysWhereToRunIt(t *testing.T) {
	t.Setenv("YOLO_PACK_ROOT", "") // no staged tree: this is the host

	var out, errw bytes.Buffer
	if rc := refreshProgramsFromOS(richtext.Printer{W: &out}, &errw); rc != 0 {
		t.Fatalf("the host case is not an error: rc = %d, %s", rc, errw.String())
	}
	got := out.String()
	if !strings.Contains(got, "jail") {
		t.Errorf("the host case must say WHERE a pack-declared program lives:\n%s", got)
	}
	if !strings.Contains(got, "yolo pack update") {
		t.Errorf("...and name the command to run there:\n%s", got)
	}
}

// TestPackUpdateOnHostTriggersHostApplyAssert asserts OQ-3:
// On the host, yolo pack update triggers host apply --assert under active host management —
// `own`, the one value that renders since the `assert` retirement (OQ-CO14). The loop held
// "assert" too until then; the retired value has its own test below.
func TestPackUpdateOnHostTriggersHostApplyAssert(t *testing.T) {
	for _, mode := range []string{"own"} {
		t.Run("mode="+mode, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
			t.Setenv("YOLO_VERSION", "")
			t.Setenv("YOLO_PACK_ROOT", "")

			cfg := `{"packs":[],"host_management":"` + mode + `"}`
			writeFile(t, filepath.Join(home, ".config", "yolo-jail", "config.jsonc"), cfg)

			var applyArgs []string
			savedApply := hostApplyFromPackUpdate
			hostApplyFromPackUpdate = func(args []string, out, errw io.Writer, color bool, stdin io.Reader) int {
				applyArgs = args
				return 0
			}
			t.Cleanup(func() { hostApplyFromPackUpdate = savedApply })

			var out, errw bytes.Buffer
			if rc := packMain([]string{"update"}, &out, &errw, false); rc != 0 {
				t.Fatalf("pack update rc = %d: %s", rc, errw.String())
			}
			if len(applyArgs) != 1 || applyArgs[0] != "--assert" {
				t.Errorf("expected host apply with [--assert], got: %v", applyArgs)
			}
		})
	}
}

// TestPackUpdateOnHostSkipsHostApplyUnderNone asserts that under host_management: "none",
// yolo pack update does not touch host apply — written, and UNSET, which means "none" since the
// `assert` retirement (OQ-CO14): an unset key used to trigger the apply here, and now says nothing.
func TestPackUpdateOnHostSkipsHostApplyUnderNone(t *testing.T) {
	for _, cfg := range []string{`{"packs":[],"host_management":"none"}`, `{"packs":[]}`} {
		t.Run(cfg, func(t *testing.T) { packUpdateSkipsHostApply(t, cfg) })
	}
}

func packUpdateSkipsHostApply(t *testing.T, cfg string) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("YOLO_VERSION", "")
	t.Setenv("YOLO_PACK_ROOT", "")

	writeFile(t, filepath.Join(home, ".config", "yolo-jail", "config.jsonc"), cfg)

	called := false
	savedApply := hostApplyFromPackUpdate
	hostApplyFromPackUpdate = func(args []string, out, errw io.Writer, color bool, stdin io.Reader) int {
		called = true
		return 0
	}
	t.Cleanup(func() { hostApplyFromPackUpdate = savedApply })

	var out, errw bytes.Buffer
	if rc := packMain([]string{"update"}, &out, &errw, false); rc != 0 {
		t.Fatalf("pack update rc = %d: %s", rc, errw.String())
	}
	if called {
		t.Error("pack update must not trigger host apply under host_management \"none\"")
	}
	if strings.Contains(errw.String(), "host_management") {
		t.Errorf("pack update said something about host_management under none:\n%s", errw.String())
	}
}

// TestPackUpdateRefusesTheRetiredAssertsHostHalf is OQ-CO14 face 1 at `yolo pack update`: a config
// still saying "assert" used to have its host half run `yolo host apply --assert`. The value
// resolves to `none` now, so without the refusal the update would silently skip what it used to
// do; it prints the retirement message instead, exits 1, and runs no host apply. Its pack half
// still runs (the refusal comes after it), which a deleted refusal line would not change — what
// would change is the exit code and the message, which is what this pins.
func TestPackUpdateRefusesTheRetiredAssertsHostHalf(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("YOLO_VERSION", "")
	t.Setenv("YOLO_PACK_ROOT", "")
	writeFile(t, filepath.Join(home, ".config", "yolo-jail", "config.jsonc"),
		`{"packs":[],"host_management":"assert"}`)

	called := false
	savedApply := hostApplyFromPackUpdate
	hostApplyFromPackUpdate = func(args []string, out, errw io.Writer, color bool, stdin io.Reader) int {
		called = true
		return 0
	}
	t.Cleanup(func() { hostApplyFromPackUpdate = savedApply })

	var out, errw bytes.Buffer
	if rc := packMain([]string{"update"}, &out, &errw, false); rc != 1 {
		t.Fatalf("pack update under the retired \"assert\": rc = %d, want 1\n%s%s", rc, out.String(), errw.String())
	}
	if called {
		t.Error("pack update ran a host apply under the retired \"assert\"")
	}
	for _, want := range []string{`yolo pack update: host_management: "assert" is RETIRED`, `"none"`, `"own"`} {
		if !strings.Contains(errw.String(), want) {
			t.Errorf("the refusal does not say %q:\n%s", want, errw.String())
		}
	}
}

// TestPackUpdateInJailSkipsHostApply asserts that inside a jail,
// yolo pack update does not attempt host apply.
func TestPackUpdateInJailSkipsHostApply(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("YOLO_VERSION", "1.0.0")
	t.Setenv("YOLO_PACK_ROOT", "")

	called := false
	savedApply := hostApplyFromPackUpdate
	hostApplyFromPackUpdate = func(args []string, out, errw io.Writer, color bool, stdin io.Reader) int {
		called = true
		return 0
	}
	t.Cleanup(func() { hostApplyFromPackUpdate = savedApply })

	var out, errw bytes.Buffer
	if rc := packMain([]string{"update"}, &out, &errw, false); rc != 0 {
		t.Fatalf("pack update rc = %d: %s", rc, errw.String())
	}
	if called {
		t.Error("pack update in a jail must not trigger host apply")
	}
}

// TestPackInstallNeverCallsHostApply asserts that pack install never triggers host apply.
func TestPackInstallNeverCallsHostApply(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("YOLO_VERSION", "")
	t.Setenv("YOLO_PACK_ROOT", "")

	called := false
	savedApply := hostApplyFromPackUpdate
	hostApplyFromPackUpdate = func(args []string, out, errw io.Writer, color bool, stdin io.Reader) int {
		called = true
		return 0
	}
	t.Cleanup(func() { hostApplyFromPackUpdate = savedApply })

	var out, errw bytes.Buffer
	if rc := packMain([]string{"install"}, &out, &errw, false); rc != 0 {
		t.Fatalf("pack install rc = %d: %s", rc, errw.String())
	}
	if called {
		t.Error("pack install must never trigger host apply")
	}
}

// TestRefreshBoundsAHungLauncherAndNamesItsSource: a refresh whose launcher never returns (an
// installer download or update act that stalls, with no `agy` process to say why) must end
// within its bound, and say which source it was refreshing and what to do next. Before the
// bound it hung for as long as the stall lasted: `yolo pack update` printed "refreshing <url>"
// and then nothing for 19m41s.
//
// The launcher is a stand-in that sleeps for far longer than the bound, and the bound is
// passed to the runner, so the test measures wall time without waiting out the production
// bound.
func TestRefreshBoundsAHungLauncherAndNamesItsSource(t *testing.T) {
	const source = "https://antigravity.google/cli/install.sh"
	e := stageNpmPackRoot(t, `{"name":"acme","contributes":[`+
		`{"kind":"program","bin":"agy","via":"installer","url":"`+source+`"}]}`)
	launcher := filepath.Join(e.LaunchDir(), "agy")
	if err := os.WriteFile(launcher, []byte("#!/bin/sh\nexec sleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	var out, errw bytes.Buffer
	start := time.Now()
	rc := refreshPrograms(e, richtext.Printer{W: &out}, &errw,
		execLauncherUpdateWithin(io.Discard, io.Discard, 200*time.Millisecond))
	// The stand-in sleeps 30s; the bound is 200ms. Ten seconds is far from either, so this proves
	// the bound ended the launcher without being a timing race.
	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Fatalf("a hung refresh held `yolo pack update` for %v past its 200ms bound", elapsed)
	}
	if rc == 0 {
		t.Error("a refresh that timed out must fail the update")
	}
	for _, want := range []string{"agy", source, "timed out", "yolo pack update"} {
		if !strings.Contains(errw.String(), want) {
			t.Errorf("the timeout must name %q and the next step:\n%s", want, errw.String())
		}
	}
}
