package entrypoint

// bootloudness_test.go pins the boot path's DISCLOSURES: every place the entrypoint takes a
// decision the user pays for — a timeout, a degradation, a discarded failure — and now says
// so. One test per production report, and each is written to FAIL IF THE REPORTING LINE IS
// DELETED rather than to assert the sentence a comment makes.
//
// Every assertion reads one of the two sinks this package already has (Env.Stderr, which
// attachBootLog tees into <workspace>/.yolo/boot.log, and Env.LogOnly, which is that file
// alone). Nothing here is behind a flag, an env dial or a level, because nothing in the
// production code is: OQ-RO3 forbids a quiet mode, so a disclosure that could be switched
// off would not be one.
//
// WHY THE FAILURES ARE PROVOKED THE WAY THEY ARE: these tests run as ROOT in the jail, where
// root can unlink, chmod and write essentially anything on a normal filesystem, so the ways to
// make a syscall actually fail are structural rather than permission-based. THREE OF THEM ARE
// GENUINELY PORTABLE, being POSIX semantics rather than one kernel's: a non-empty directory
// passed to os.Remove (ENOTEMPTY), a self-referential symlink passed to os.WriteFile (ELOOP),
// and a regular file where a directory is expected (ENOTDIR). A test that needs a permission
// denial instead would silently SKIP in here, which is the one place this package's behaviour
// matters.
//
// THE FOURTH IS NOT PORTABLE, AND CALLING IT SO COST AN OUTAGE. One os.Remove branch below can
// only be reached through a directory whose entries refuse to be unlinked at all, and this file
// used to reach for /proc/self/fd while calling procfs "the portable way" — portable across
// UIDs, which was the property under test, but NOT across operating systems. macOS has no
// procfs, so on darwin the fixture's symlink dangled, the swept directory could not be listed,
// the production code took its "absent is the normal case" branch, no report was emitted, and
// the assertion blamed the reporting line. check-macos failed on eight consecutive commits
// (2026-09-19/20) while this Linux gate stayed green. What replaced it is a MEASUREMENT rather
// than a claim — see fdDirRefusesRemoval — and the lesson generalises: a comment asserting a
// kernel's behaviour is the thing to distrust in here.

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

// testEnv is an Env whose two sinks are discarded, for the tests that care about a
// function's effects rather than what it said.
func testEnv(t *testing.T) *Env {
	t.Helper()
	e, _, _ := loudEnv(t)
	return e
}

// loudEnv returns an Env wired to in-memory sinks, plus the two buffers: the first is
// Stderr (the terminal, and therefore boot.log), the second is LogOnly (boot.log alone).
// Which buffer a line lands in is itself load-bearing — a degradation the user pays for
// belongs on the terminal, and the positive "this ran and found nothing" record does not.
func loudEnv(t *testing.T) (e *Env, stderr, logOnly *bytes.Buffer) {
	t.Helper()
	stderr = &bytes.Buffer{}
	logOnly = &bytes.Buffer{}
	e = NewEnv(map[string]string{"JAIL_HOME": t.TempDir()})
	e.Stderr = stderr
	e.LogOnly = logOnly
	return e, stderr, logOnly
}

// mustContain fails with both the wanted fragment and the whole sink, because the usual
// failure here is a report that exists but no longer names the thing a reader needs.
func mustContain(t *testing.T, what string, got *bytes.Buffer, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(got.String(), want) {
			t.Errorf("%s does not mention %q.\nGot:\n%s", what, want, got.String())
		}
	}
}

// fakeBin writes an executable script named name into its own temp dir and puts that dir
// on PATH for the test. It is how the bounded-subprocess reports are exercised without
// running any real tool — and in particular WITHOUT running an agent CLI: the `claude`
// case below is a two-line shell script that exits non-zero, never the agent.
func fakeBin(t *testing.T, name, script string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	return dir
}

// ---------------------------------------------------------------------------
// runBoundedStep: the one reporting path every bounded boot subprocess takes.
// ---------------------------------------------------------------------------

// TestBoundedStepNamesWhatItWaitedForAndHowLong is the headline case. A timeout that says
// nothing is the defect this whole file exists for: the boot silently loses the step's
// effect AND spends the full bound doing it, so the user pays a wait they cannot attribute.
func TestBoundedStepNamesWhatItWaitedForAndHowLong(t *testing.T) {
	e, stderr, _ := loudEnv(t)
	runBoundedStep(e, "the-step-under-test", 30*time.Millisecond, exec.Command("sleep", "30"))
	mustContain(t, "a timed-out bounded step", stderr,
		"the-step-under-test", // WHAT it was waiting for
		"timed out",
		"30ms", // HOW LONG it waited
	)
	if strings.Contains(stderr.String(), "ok in") {
		t.Error("a timed-out step reported success")
	}
}

// TestBoundedStepReportsAFailureAndThatTheBootContinues: a non-zero exit is a degradation,
// so it says both that it failed and what the boot does about it. Without the second half
// the line reads as fatal, which sends a reader looking for a refusal that never happened.
func TestBoundedStepReportsAFailureAndThatTheBootContinues(t *testing.T) {
	e, stderr, _ := loudEnv(t)
	runBoundedStep(e, "the-failing-step", time.Minute, exec.Command("false"))
	mustContain(t, "a failed bounded step", stderr, "the-failing-step", "failed", "continues")
}

// TestBoundedStepNoticesASuccessThatTookRealTime is the ~10-second-silent-gap lesson applied
// to the boot path: a step that SUCCEEDS but takes seconds still cost the user those seconds,
// and an unattributed wait is indistinguishable from a hang.
func TestBoundedStepNoticesASuccessThatTookRealTime(t *testing.T) {
	prev := boundedStepSlowNotice
	boundedStepSlowNotice = time.Nanosecond
	t.Cleanup(func() { boundedStepSlowNotice = prev })

	e, stderr, _ := loudEnv(t)
	runBoundedStep(e, "the-slow-step", time.Minute, exec.Command("true"))
	mustContain(t, "a slow but successful bounded step", stderr, "the-slow-step", "took")
}

// TestBoundedStepNoticesASubMillisecondSlowStep: the threshold is compared against the
// unrounded time. Rounding to the printed millisecond first made a step that took less than
// half a millisecond read as 0s, so on a fast runner the slow notice never fired (CI run
// 36201802094). A fake clock makes the step take 100µs against a 50µs threshold.
func TestBoundedStepNoticesASubMillisecondSlowStep(t *testing.T) {
	prevNotice, prevNow := boundedStepSlowNotice, boundedStepNow
	t.Cleanup(func() { boundedStepSlowNotice, boundedStepNow = prevNotice, prevNow })
	boundedStepSlowNotice = 50 * time.Microsecond
	base := time.Unix(1_000_000, 0)
	calls := 0
	boundedStepNow = func() time.Time {
		calls++
		if calls == 1 {
			return base
		}
		return base.Add(100 * time.Microsecond)
	}

	e, stderr, _ := loudEnv(t)
	runBoundedStep(e, "the-fast-slow-step", time.Minute, exec.Command("true"))
	mustContain(t, "a sub-millisecond step past a sub-millisecond threshold", stderr, "the-fast-slow-step", "took")
}

// TestBoundedStepKeepsAQuickSuccessOffTheTerminal is the other half of the same ruling: the
// positive record belongs in boot.log, so the log answers "did it happen?", and NOT on the
// terminal, where a line per healthy step is the noise OQ-RO3's readable launch protects.
func TestBoundedStepKeepsAQuickSuccessOffTheTerminal(t *testing.T) {
	e, stderr, logOnly := loudEnv(t)
	runBoundedStep(e, "the-quick-step", time.Minute, exec.Command("true"))
	if stderr.Len() != 0 {
		t.Errorf("a quick, successful bounded step wrote to the terminal: %q", stderr.String())
	}
	mustContain(t, "the boot log", logOnly, "the-quick-step", "ok in")
}

// ---------------------------------------------------------------------------
// The three call sites that route through it.
// ---------------------------------------------------------------------------

// TestLdCacheGenerationReportsItsOwnTimeout pins the FIRST of the two silent timeout
// branches this change removed. generateLdCache used to carry a private 30-second select
// that killed ldconfig and said nothing, so a jail whose ld.so.cache was never populated
// looked identical to one where it was — and the difference is every dlopen in the jail.
func TestLdCacheGenerationReportsItsOwnTimeout(t *testing.T) {
	// A shell SPIN rather than `sleep`, because fakeBin replaces PATH with its own temp
	// dir and a fake that shells out to an unfound `sleep` exits 127 instantly — which
	// lands in the FAILURE branch and silently tests the wrong report.
	fakeBin(t, "ldconfig", "while :; do :; done")
	prev := ldCacheTimeout
	ldCacheTimeout = 30 * time.Millisecond
	t.Cleanup(func() { ldCacheTimeout = prev })

	e, stderr, _ := loudEnv(t)
	generateLdCache(e)
	mustContain(t, "a timed-out ldconfig", stderr, "ldconfig", "timed out")
}

// TestLdCacheGenerationRecordsAnAbsentLdconfig: skipping because the tool is not there is
// not a failure, but it IS the answer to "why does this jail have no ld.so.cache", so it
// goes to the log rather than nowhere.
func TestLdCacheGenerationRecordsAnAbsentLdconfig(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	e, stderr, logOnly := loudEnv(t)
	generateLdCache(e)
	if stderr.Len() != 0 {
		t.Errorf("an absent ldconfig is not a degradation and must stay off the terminal: %q", stderr.String())
	}
	mustContain(t, "the boot log", logOnly, "ldconfig")
}

// TestRetiredMiseToolRemovalReportsAFailure pins the SECOND silent timeout branch.
//
// It calls miseUninstallTools rather than miseUninstallRetired only because a FAILING tool
// has to be supplied; the loop itself is live on every launch when a retired tool is
// installed, which the companion tests below pin.
func TestRetiredMiseToolRemovalReportsAFailure(t *testing.T) {
	fakeBin(t, "mise", "exit 7")
	e, stderr, _ := loudEnv(t)
	if err := os.MkdirAll(filepath.Join(e.MiseData, "installs", "retired-tool", "1.0.0"), 0o755); err != nil {
		t.Fatal(err)
	}
	miseUninstallTools(e, []string{"retired-tool"})
	mustContain(t, "a failed mise uninstall", stderr, "retired-tool", "failed")
}

// TestRetiredMiseToolRemovalSkipsWhenAbsent verifies that miseUninstallRetired spawns no
// mise subprocess when none of packload.EmbeddedRetireMiseTools() are installed in mise.
func TestRetiredMiseToolRemovalSkipsWhenAbsent(t *testing.T) {
	if len(packload.RetireMiseTools(nil)) == 0 {
		t.Skip("the retired-tool list is empty")
	}
	e, stderr, logOnly := loudEnv(t)
	invocations := filepath.Join(t.TempDir(), "mise-calls.log")
	fakeBin(t, "mise", "printf '%s\\n' \"$*\" >> "+invocations+"\nexit 1")

	miseUninstallRetired(e)

	if _, err := os.Stat(invocations); !os.IsNotExist(err) {
		data, _ := os.ReadFile(invocations)
		t.Fatalf("miseUninstallRetired spawned mise when no retired tool was installed:\n%s", string(data))
	}
	if stderr.Len() != 0 {
		t.Errorf("skipping absent retired tools wrote to terminal: %q", stderr.String())
	}
	mustContain(t, "the boot log", logOnly, "retired tool", "skipped (not installed)")
}

// TestRetiredMiseToolRemovalUninstallsWhenPresent verifies that miseUninstallRetired still
// runs `mise uninstall --all <tool>` for any retired tool installed in $MISE_DATA_DIR/installs
// (by sanitized directory name or .mise-installs.toml), while skipping absent ones.
func TestRetiredMiseToolRemovalUninstallsWhenPresent(t *testing.T) {
	e, stderr, logOnly := loudEnv(t)
	// Seed only npm:@anthropic-ai/claude-code (via mise's sanitized dir name); leave
	// npm:@github/copilot absent.
	if err := os.MkdirAll(filepath.Join(e.MiseData, "installs", "npm-anthropic-ai-claude-code", "1.0.0"), 0o755); err != nil {
		t.Fatal(err)
	}
	invocations := filepath.Join(t.TempDir(), "mise-calls.log")
	fakeBin(t, "mise", "printf '%s\\n' \"$*\" >> "+invocations+"\nexit 0")

	miseUninstallRetired(e)

	data, err := os.ReadFile(invocations)
	if err != nil {
		t.Fatalf("expected mise to be invoked for installed retired tool: %v", err)
	}
	calls := strings.TrimSpace(string(data))
	wantCall := "uninstall --all npm:@anthropic-ai/claude-code"
	if calls != wantCall {
		t.Errorf("mise invocations = %q, want %q", calls, wantCall)
	}
	if stderr.Len() != 0 {
		t.Errorf("successful uninstall wrote to terminal: %q", stderr.String())
	}
	mustContain(t, "the boot log", logOnly,
		"mise uninstall --all npm:@anthropic-ai/claude-code (retired tool): ok in",
		"mise uninstall --all npm:@github/copilot (retired tool): skipped (not installed)",
	)
}

// TestRetiredMiseToolRemovalIgnoresEmptyDirs verifies that an empty leftover directory under
// $MISE_DATA_DIR/installs/<tool> with no .mise-installs.toml entry does not trigger `mise uninstall`.
func TestRetiredMiseToolRemovalIgnoresEmptyDirs(t *testing.T) {
	e, stderr, logOnly := loudEnv(t)
	if err := os.MkdirAll(filepath.Join(e.MiseData, "installs", "npm-github-copilot"), 0o755); err != nil {
		t.Fatal(err)
	}
	invocations := filepath.Join(t.TempDir(), "mise-calls.log")
	fakeBin(t, "mise", "printf '%s\\n' \"$*\" >> "+invocations+"\nexit 0")

	miseUninstallRetired(e)

	if _, err := os.Stat(invocations); !os.IsNotExist(err) {
		data, _ := os.ReadFile(invocations)
		t.Fatalf("miseUninstallRetired spawned mise for an empty leftover directory:\n%s", string(data))
	}
	if stderr.Len() != 0 {
		t.Errorf("skipping empty leftover dir wrote to terminal: %q", stderr.String())
	}
	mustContain(t, "the boot log", logOnly,
		"mise uninstall --all npm:@github/copilot (retired tool): skipped (not installed)",
	)
}

// TestMiseUninstallRetiredRunsAtMostOncePerContainerBoot verifies that mise_uninstall_retired
// runs on the container's main-process boot and is skipped on a session's pass (notSessionPass).
func TestMiseUninstallRetiredRunsAtMostOncePerContainerBoot(t *testing.T) {
	step := mustBootStep(t, "mise_uninstall_retired")
	if len(strings.Fields(step.notSessionPass)) < 4 {
		t.Errorf("mise_uninstall_retired must declare a descriptive notSessionPass reason, got %q", step.notSessionPass)
	}
	for _, c := range []struct {
		name        string
		sessionPass bool
		wantRun     bool
	}{
		{"container main-process boot", false, true},
		{"session pass in hold-main jail", true, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			e, stderr, logOnly := loudEnv(t)
			if err := os.MkdirAll(filepath.Join(e.MiseData, "installs", "npm-anthropic-ai-claude-code", "1.0.0"), 0o755); err != nil {
				t.Fatal(err)
			}
			invocations := filepath.Join(t.TempDir(), "mise-calls.log")
			fakeBin(t, "mise", "printf '%s\\n' \"$*\" >> "+invocations+"\nexit 0")

			runSteps(&bootRun{e: e, target: bootContainer, sessionPass: c.sessionPass}, []bootStep{step})

			_, err := os.Stat(invocations)
			ran := err == nil
			if ran != c.wantRun {
				t.Errorf("mise invoked = %v, want %v", ran, c.wantRun)
			}
			if !c.wantRun && (stderr.Len() != 0 || logOnly.Len() != 0) {
				t.Errorf("session pass wrote output for mise_uninstall_retired: stderr %q, log %q",
					stderr.String(), logOnly.String())
			}
		})
	}
}

// TestRetiredMiseToolRemovalManifestFallbackAndUnreadableStore verifies both:
//  1. A retired tool recorded under a custom directory name in .mise-installs.toml is detected.
//  2. When $MISE_DATA_DIR/installs is unreadable (ENOTDIR), miseUninstallRetired falls back
//     to running mise uninstall --all rather than silently skipping.
func TestRetiredMiseToolRemovalManifestFallbackAndUnreadableStore(t *testing.T) {
	t.Run("mise-installs.toml mapping", func(t *testing.T) {
		e, _, _ := loudEnv(t)
		installsDir := filepath.Join(e.MiseData, "installs")
		if err := os.MkdirAll(filepath.Join(installsDir, "custom-copilot-dir", "0.1.0"), 0o755); err != nil {
			t.Fatal(err)
		}
		manifest := "[custom-copilot-dir]\nshort = \"npm:@github/copilot\"\nfull = \"npm:@github/copilot\"\n"
		if err := os.WriteFile(filepath.Join(installsDir, ".mise-installs.toml"), []byte(manifest), 0o644); err != nil {
			t.Fatal(err)
		}
		invocations := filepath.Join(t.TempDir(), "mise-calls.log")
		fakeBin(t, "mise", "printf '%s\\n' \"$*\" >> "+invocations+"\nexit 0")

		miseUninstallRetired(e)

		data, err := os.ReadFile(invocations)
		if err != nil {
			t.Fatalf("expected mise to be invoked via .mise-installs.toml mapping: %v", err)
		}
		if got := strings.TrimSpace(string(data)); got != "uninstall --all npm:@github/copilot" {
			t.Errorf("mise invocations = %q, want %q", got, "uninstall --all npm:@github/copilot")
		}
	})

	t.Run("unreadable installs dir falls back to mise uninstall", func(t *testing.T) {
		e, _, _ := loudEnv(t)
		if err := os.MkdirAll(e.MiseData, 0o755); err != nil {
			t.Fatal(err)
		}
		// Regular file at installs/ produces ENOTDIR on os.ReadDir.
		if err := os.WriteFile(filepath.Join(e.MiseData, "installs"), []byte("not a dir"), 0o644); err != nil {
			t.Fatal(err)
		}
		invocations := filepath.Join(t.TempDir(), "mise-calls.log")
		fakeBin(t, "mise", "printf '%s\\n' \"$*\" >> "+invocations+"\nexit 0")

		miseUninstallRetired(e)

		data, err := os.ReadFile(invocations)
		if err != nil {
			t.Fatalf("expected conservative fallback to invoke mise: %v", err)
		}
		lines := strings.Split(strings.TrimSpace(string(data)), "\n")
		if len(lines) != len(packload.EmbeddedRetireMiseTools()) {
			t.Errorf("fallback invoked mise %d times, want %d:\n%s",
				len(lines), len(packload.EmbeddedRetireMiseTools()), string(data))
		}
	})
}

// ---------------------------------------------------------------------------
// Degradations that are not subprocesses.
// ---------------------------------------------------------------------------

// TestScratchPermissionsReportTheirFailureAndItsSymptom: /tmp not being 1777 does not break
// the boot, it breaks Chromium's sandboxed children hours later, which is unattributable
// from the symptom alone. Named through the scratchChmod seam because root cannot be made
// to fail a chmod of a directory it owns.
func TestScratchPermissionsReportTheirFailureAndItsSymptom(t *testing.T) {
	prev := scratchChmod
	scratchChmod = func(string, os.FileMode) error { return os.ErrPermission }
	t.Cleanup(func() { scratchChmod = prev })

	dir := t.TempDir()
	e, stderr, _ := loudEnv(t)
	configureScratchPermissionsDirs(e, dir)
	mustContain(t, "a failed scratch chmod", stderr, dir, "1777", "scratch")
}

// TestATimezoneAppliedOnlyHalfwayIsReported. The early returns above this write are the
// genuinely empty cases and stay silent; by the time the write runs, /etc/localtime already
// names the zone, so a lost /etc/timezone leaves the two readers of the timezone permanently
// disagreeing — with nothing anywhere saying why.
func TestATimezoneAppliedOnlyHalfwayIsReported(t *testing.T) {
	zoneDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(zoneDir, "Fake"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(zoneDir, "Fake", "Zone"), []byte("TZif"), 0o644); err != nil {
		t.Fatal(err)
	}
	runDir := t.TempDir()
	// A NON-EMPTY DIRECTORY where the file goes: os.WriteFile then fails EISDIR even for
	// root, and the symlink above it still succeeds, which is exactly the half-applied
	// state the report is about.
	if err := os.MkdirAll(filepath.Join(runDir, "timezone", "occupied"), 0o755); err != nil {
		t.Fatal(err)
	}
	prev := tzRunDir
	tzRunDir = runDir
	t.Cleanup(func() { tzRunDir = prev })

	e, stderr, _ := loudEnv(t)
	e.Vars["TZ"] = "Fake/Zone"
	e.Vars["TZDIR"] = zoneDir
	configureTimezone(e)

	if _, err := os.Readlink(filepath.Join(runDir, "localtime")); err != nil {
		t.Fatalf("localtime was not linked, so this test is not reaching the half-applied "+
			"state it exists for: %v", err)
	}
	mustContain(t, "a half-applied timezone", stderr, "Fake/Zone", "timezone")
}

// TestADroppedStorePackageFarmThatCannotBeClearedIsReported is R2's inversion. The farm's
// bin dir sits IMMEDIATELY before /bin on BootPath, so a symlink surviving from a previous,
// opted-in entry shadows the baked binary of the same name — the jail then runs a closure
// this launch never asked for, and nothing said so.
func TestADroppedStorePackageFarmThatCannotBeClearedIsReported(t *testing.T) {
	root := t.TempDir()
	// A regular FILE where the bin dir belongs: ReadDir fails ENOTDIR, which is a clear
	// failure root cannot avoid.
	if err := os.WriteFile(storeBinDir(root), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	e, stderr, _ := loudEnv(t)
	if err := buildStorePackageFarm(e, root, nil, nil); err != nil {
		t.Fatalf("a farm that cannot be cleared must DEGRADE, not refuse the boot: %v", err)
	}
	mustContain(t, "an uncleared farm", stderr, storeBinDir(root), "PATH", "shadow")
}

// TestAStaleGeneratedClientThatSurvivesIsReported: this removal is the CUTOVER, not
// tidiness. ~/.local/bin precedes /bin, so a surviving script shadows the baked binary on
// every future launch — and for the retired loophole clients the symptom is the inverse of
// the truth: "not available" in a jail where the loophole is running fine.
func TestAStaleGeneratedClientThatSurvivesIsReported(t *testing.T) {
	e, stderr, _ := loudEnv(t)
	// The shim-dir half of the sweep calls os.Remove with no IsRegular filter, so a
	// NON-EMPTY DIRECTORY named after a retired file fails ENOTEMPTY for root too.
	occupied := filepath.Join(e.BlockDir(), staleShimFiles[0])
	if err := os.MkdirAll(filepath.Join(occupied, "occupant"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := RemoveStaleGeneratedClients(e); err != nil {
		t.Fatalf("the cutover sweep must not refuse a boot over a file it cannot unlink: %v", err)
	}
	mustContain(t, "a surviving retired bootstrap file", stderr, occupied, "PATH")
}

// fdDirCandidates are the file-descriptor directories the fixture below will try, in order.
//
// /dev/fd FIRST, BECAUSE IT IS THE SPELLING THAT EXISTS ON BOTH: on Linux it is a symlink to
// /proc/self/fd (MEASURED in this jail, 2026-09-20: `/dev/fd -> /proc/self/fd`), and on macOS
// it is devfs's fdesc directory, procfs being absent entirely. /proc/self/fd is kept only as
// the fallback for a Linux without /dev/fd. Neither is trusted on sight — fdDirRefusesRemoval
// measures whichever one it is handed.
var fdDirCandidates = []string{"/dev/fd", "/proc/self/fd"}

// fdDirRefusesRemoval reports whether dir lists name as an entry with the THREE properties
// removeRetiredGeneratedDirs needs in order to reach its reporting branch at all — the
// directory can be listed, the entry is not a directory (those it skips without attempting),
// and the entry refuses os.Remove — and, when it does not, which of the three was missing.
//
// IT IS A MEASUREMENT, NOT AN OS CHECK. That is the whole repair: the previous fixture
// asserted a property of procfs it never verified and was wrong for an entire operating
// system, and a `runtime.GOOS == "darwin"` branch would be the same mistake with a different
// spelling. Every property here is observed on the machine running the test, so a platform
// where a file-descriptor directory behaves differently produces a SKIP naming the reason
// rather than a failure pointed at the production code.
//
// The removal attempt is destructive in principle, so callers pass an entry THEY own (see
// unremovableEntryDir): if some kernel does let the unlink through, the only thing lost is a
// descriptor the test opened for this purpose.
func fdDirRefusesRemoval(dir, name string) (ok bool, why string) {
	// Mirrors removeRetiredGeneratedDirs' own ReadDir, including that a directory it cannot
	// list is one it skips wholesale — which is exactly what darwin did with the dangling
	// procfs symlink, and exactly the case that must NOT read as a usable fixture.
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false, dir + " cannot be listed (" + err.Error() + "), so the sweep would " +
			"skip it without attempting anything"
	}
	found := false
	for _, entry := range entries {
		if entry.Name() != name {
			continue
		}
		if entry.IsDir() {
			return false, dir + "/" + name + " is reported as a directory, which the sweep " +
				"skips without attempting"
		}
		found = true
	}
	if !found {
		return false, dir + " does not list an entry named " + name
	}
	if err := os.Remove(filepath.Join(dir, name)); err == nil {
		return false, dir + "/" + name + " was removed successfully, so this directory " +
			"cannot provoke the failure the report is about"
	}
	return true, ""
}

// unremovableEntryDir returns a file-descriptor directory whose entries this process has
// JUST OBSERVED to refuse os.Remove as uid 0, and the entry NAME it proved it with, or skips
// the test when no candidate on this OS can be shown to do that.
//
// The name comes back because the caller must be able to re-run the same measurement through
// the path PRODUCTION will use — see the test below, where the difference between the two
// paths is what sent this to CI red on darwin.
func unremovableEntryDir(t *testing.T) (string, string) {
	t.Helper()
	// A descriptor this test owns, so the probe's removal attempt can only ever touch an
	// entry this test created. os.DevNull rather than a temp file on purpose: a
	// file-descriptor directory reports the type of whatever the descriptor points AT (on
	// darwin fdesc_attr passes the underlying vnode's va_type straight through, VDIR
	// included), and a character device can never be mistaken for a directory and skipped.
	own, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { own.Close() })
	name := strconv.Itoa(int(own.Fd()))

	var why []string
	for _, dir := range fdDirCandidates {
		ok, reason := fdDirRefusesRemoval(dir, name)
		if ok {
			return dir, name
		}
		why = append(why, reason)
	}
	t.Skip("no file-descriptor directory on this platform could be shown to refuse an " +
		"unlink for uid 0, so the un-emptiable branch of removeRetiredGeneratedDirs is " +
		"UNPINNED here: " + strings.Join(why, "; "))
	return "", ""
}

// TestARetiredGeneratedDirThatCannotBeEmptiedIsReported. One of those leftovers is a `grep`
// blocker, which starts intercepting again the moment its directory is back on a PATH.
//
// THE COVERAGE GAP, stated because the version of this test that caused the outage hid one:
// the only way to provoke a failing os.Remove as uid 0 here is a directory the kernel refuses
// to let anything be unlinked from, and whether such a directory exists is a property of the
// OS. unremovableEntryDir measures it and SKIPS where it cannot be had, which means this
// report's un-emptiable branch is pinned only on platforms where that measurement succeeds.
// It skips rather than fails there deliberately: a suite that goes red over what a fixture
// cannot reach teaches readers to ignore red.
//
// ESTABLISHED FOR DARWIN FROM SOURCE, NOT MEASURED — no macOS machine was available: XNU's
// devfs_fdesc_support.c maps /dev/fd/N's vnop_remove to eopnotsupp, and the /dev/fd directory
// vnode's own table (devfs_devfd_vnodeop_entries, devfs_vnops.c) declares no vnop_remove at
// all and so falls to vn_default_error. An unlink there cannot succeed. What is NOT
// established is the listing half: that readdir emits d_type = DT_UNKNOWN, which makes Go
// lstat every entry, and that devfs_devfd_lookup answers EBADF (which Go does not treat as
// "not exist") for a descriptor closed in between. Both are why the fixture measures instead
// of assuming, and why it can legitimately skip on darwin.
func TestARetiredGeneratedDirThatCannotBeEmptiedIsReported(t *testing.T) {
	fdDir, name := unremovableEntryDir(t)
	e, stderr, _ := loudEnv(t)
	link := filepath.Join(e.Home, retiredGeneratedDirs[0])
	if err := os.Symlink(fdDir, link); err != nil {
		t.Fatal(err)
	}
	// RE-MEASURED THROUGH THE SYMLINK, because that is the path the sweep opens and the
	// two are not interchangeable — which is the darwin failure this repair is for. The
	// first measurement ran against /dev/fd directly and passed; the sweep then read the
	// same directory through e.Home/<name>, its ReadDir returned an error, and `continue`
	// skipped the whole directory without attempting anything. Nothing was reported,
	// because nothing was wrong — the fixture had simply never presented the state.
	//
	// The instability is inherent rather than incidental: a file-descriptor directory
	// lists the descriptors of whoever is looking, ReadDir's own transient one included,
	// so an entry can be gone by the time Go lstats it for a DT_UNKNOWN readdir.
	if ok, why := fdDirRefusesRemoval(link, name); !ok {
		t.Skip("the fixture does not survive being read through the path the sweep uses, " +
			"so the un-emptiable branch is UNPINNED here: " + why)
	}
	removeRetiredGeneratedDirs(e)
	// THE POST-HOC GUARD, and it is deliberately narrow. The re-measurement above closed
	// the PATH difference; it cannot close the TIME one, since the directory's contents
	// are descriptors that come and go. So a missing report is re-tested rather than
	// trusted: if the premises still hold, this is a real regression and it fails. Only a
	// fixture that has demonstrably stopped presenting the state skips.
	if !strings.Contains(stderr.String(), retiredGeneratedDirs[0]) {
		if ok, why := fdDirRefusesRemoval(link, name); !ok {
			t.Skip("the sweep reported nothing and the fixture no longer holds, so this " +
				"says nothing about the production code: " + why)
		}
	}
	mustContain(t, "an un-emptiable retired script dir", stderr,
		retiredGeneratedDirs[0], "intercept")
}

// TestTheFdDirFixtureRejectsADirectoryItCannotProve reproduces the darwin failure ON LINUX,
// which is the half of this repair that keeps the next one from reaching CI.
//
// AGENTS.md records the shape as a class — "the darwin PATH-RESOLUTION class is reproducible
// on Linux", where a fixture handing out an unresolved path passes here and fails there. This
// is that class one level up, in the fixture rather than the path: the two ways a
// file-descriptor directory can fail to be a fixture are that it is not there (darwin, for
// /proc/self/fd) and that its entries unlink perfectly happily (any ordinary directory), and
// BOTH are reproducible here with a temp dir. The predicate must reject them, because a
// fixture that cannot fail loudly makes its test report on the production code's behalf.
func TestTheFdDirFixtureRejectsADirectoryItCannotProve(t *testing.T) {
	assertRejected := func(t *testing.T, ok bool, why, wantReason, complaint string) {
		t.Helper()
		if ok {
			t.Fatal(complaint)
		}
		if !strings.Contains(why, wantReason) {
			t.Errorf("the refusal must say which property was missing; wanted %q, got: %q",
				wantReason, why)
		}
	}

	t.Run("absent, as /proc/self/fd is on darwin", func(t *testing.T) {
		ok, why := fdDirRefusesRemoval(filepath.Join(t.TempDir(), "no-such-procfs"), "0")
		assertRejected(t, ok, why, "cannot be listed",
			"the fixture accepted a directory that does not exist — the exact state a "+
				"dangling procfs symlink leaves on macOS, where the sweep then reports nothing")
	})

	t.Run("entries that unlink happily", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "0"), nil, 0o644); err != nil {
			t.Fatal(err)
		}
		ok, why := fdDirRefusesRemoval(dir, "0")
		assertRejected(t, ok, why, "removed successfully",
			"the fixture accepted a directory whose entries CAN be removed: the sweep would "+
				"empty it, report nothing, and the assertion would blame the reporting line")
	})

	t.Run("an entry the sweep skips as a directory", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.Mkdir(filepath.Join(dir, "0"), 0o755); err != nil {
			t.Fatal(err)
		}
		ok, why := fdDirRefusesRemoval(dir, "0")
		assertRejected(t, ok, why, "is reported as a directory",
			"the fixture accepted an entry removeRetiredGeneratedDirs never attempts to remove")
	})
}

// TestAGitIdentityThatCouldNotBeRecordedIsReported. The symptom otherwise is `git commit`
// saying "Please tell me who you are", which reads as yolo never having been TOLD the
// identity rather than as yolo having been unable to record it — and the usual cause is a
// ~/.gitconfig mounted read-only, which no part of that message hints at.
func TestAGitIdentityThatCouldNotBeRecordedIsReported(t *testing.T) {
	failing := fakeBin(t, "git", "exit 1")
	e, stderr, _ := loudEnv(t)
	e.Vars[DarwinLoginPathEnv] = failing // where gitForConfig looks
	e.Vars["YOLO_GIT_NAME"] = "Some One"
	e.Vars["YOLO_GIT_EMAIL"] = "some@one.example"
	configureGit(e)
	mustContain(t, "a failed git identity write", stderr, "user.name", "user.email", "read-only")
}

// TestAnAbsentGitIsRecordedButNotWarned: no git means there is no identity to set, which is
// an empty case rather than a degradation — but it is still the answer to "why does this
// jail have no git identity", so it belongs in the log.
//
// Absent from where configureGit looks (gitForConfig): the agent's PATH, which is pointed at
// an empty directory, since left alone it is the image's /bin:/usr/bin, which holds a real git
// on the machine running this. The process's PATH is emptied too, so a lookup that came back
// to it would find nothing either way.
func TestAnAbsentGitIsRecordedButNotWarned(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	e, stderr, logOnly := loudEnv(t)
	e.Vars["YOLO_GIT_NAME"] = "Some One"
	e.Vars[DarwinLoginPathEnv] = t.TempDir()
	configureGit(e)
	if stderr.Len() != 0 {
		t.Errorf("an absent git is not a degradation: %q", stderr.String())
	}
	mustContain(t, "the boot log", logOnly, "git")
}

// ---------------------------------------------------------------------------
// The real defect: a failed credential copy that reported success.
// ---------------------------------------------------------------------------

// TestAFailedSharedCredentialCopyLeavesTheLocalFileAlone is a regression test for the worst
// shape in this class — a silent failure reported as the success it prevented.
//
// linkThroughShared set copied = true BEFORE knowing whether the write had happened, then
// removed the local credential and symlinked it at the still-empty shared path, logging
// "shared empty; copied local credential into shared". A fresh login was destroyed and the
// log said it had been preserved.
//
// The two provoked failures are the two writes that stand between reading the local file and
// deleting it.
func TestAFailedSharedCredentialCopyLeavesTheLocalFileAlone(t *testing.T) {
	const creds = `{"token":"the-only-copy"}`

	t.Run("the shared dir cannot be created", func(t *testing.T) {
		dir := t.TempDir()
		link := filepath.Join(dir, "credentials.json")
		if err := os.WriteFile(link, []byte(creds), 0o600); err != nil {
			t.Fatal(err)
		}
		// A regular file where a parent directory belongs: MkdirAll fails ENOTDIR.
		if err := os.WriteFile(filepath.Join(dir, "blocker"), nil, 0o644); err != nil {
			t.Fatal(err)
		}
		shared := filepath.Join(dir, "blocker", "shared", "credentials.json")

		e, _, _ := loudEnv(t)
		decision, err := e.linkThroughShared(link, shared, shared, sharedFileNode)
		if err != nil {
			t.Fatalf("a failed copy must degrade, not fail the hook: %v", err)
		}
		assertCredentialSurvived(t, link, creds, decision, "shared dir")
	})

	t.Run("the shared file cannot be written", func(t *testing.T) {
		dir := t.TempDir()
		link := filepath.Join(dir, "credentials.json")
		if err := os.WriteFile(link, []byte(creds), 0o600); err != nil {
			t.Fatal(err)
		}
		// A self-referential symlink: Stat fails (so the copy-into-empty branch is taken)
		// and WriteFile then fails ELOOP, for root as much as for anyone.
		shared := filepath.Join(dir, "loop")
		if err := os.Symlink("loop", shared); err != nil {
			t.Fatal(err)
		}

		e, _, _ := loudEnv(t)
		decision, err := e.linkThroughShared(link, shared, shared, sharedFileNode)
		if err != nil {
			t.Fatalf("a failed copy must degrade, not fail the hook: %v", err)
		}
		assertCredentialSurvived(t, link, creds, decision, "shared file")
	})
}

// assertCredentialSurvived checks the two halves that matter together: the bytes are still
// there AND the decision string says the copy did not happen. Either alone is passable while
// the defect is live — the destructive version returned a cheerful decision, and a decision
// check alone would not notice a future edit that deleted the file anyway.
func assertCredentialSurvived(t *testing.T, link, want, decision, which string) {
	t.Helper()
	got, err := os.ReadFile(link)
	if err != nil {
		t.Fatalf("the local credential was DESTROYED after the %s write failed: %v", which, err)
	}
	if string(got) != want {
		t.Errorf("the local credential was rewritten: got %q, want %q", got, want)
	}
	if fi, err := os.Lstat(link); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		t.Error("the local credential was replaced by a symlink to a shared file that was " +
			"never written — the credential is gone and the tool will read an empty file")
	}
	if strings.Contains(decision, "copied local credential into shared") {
		t.Errorf("the decision reports a copy that did not happen: %q", decision)
	}
	if !strings.Contains(decision, "left in place") {
		t.Errorf("the decision must say the local credential was left in place, got: %q", decision)
	}
}
