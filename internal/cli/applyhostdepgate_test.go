package cli

// applyhostdepgate_test.go pins docs/reference/report-tiers.md's dependency rule's dependency
// gate: on `--assert` a missing declared dependency STOPS the run, at the prompt, with nothing
// written.
//
// EVERY TEST HERE GOES THROUGH applyHost, not through gateHostDeps. That is the rule this
// repo's test discipline turns on — "does it fail if I delete the CALL SITE?" — and it is
// especially load-bearing for a gate: the gate's whole claim is about WHEN it runs relative to
// the render, so a unit test of the function would pass with the call removed from apply.go and
// every writing apply sailing past a missing binary.
//
// The `--assert` fixtures assert on the HOME as well as the report, because "refused" and
// "nothing was written" are two claims and only one of them is in the text.

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/mschulkind-oss/yolo-jail/internal/notty"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
)

// gateConfigJSON is the fixture's CONFIG surface — the destination the render LOOP writes.
const gateConfigJSON = `{"kind":"config","config":[{"agent":"gp","name":"settings",` +
	`"codec":"json","path":"~/.gp/settings.json","mode":"rmw",` +
	`"managed":{"gateKey":"gateValue"}}]}`

// depGateFixture builds a throwaway $HOME whose only pack declares the given contributions plus
// a config surface and a briefing, and returns the home with the two paths they would write.
//
// THE WRITTEN DESTINATIONS ARE THE INSTRUMENT. A refusal that says "nothing was written" is
// checkable only against a run that would otherwise have written something, so every fixture
// here has destinations whose presence or absence answers the question the report merely
// claims.
//
// TWO OF THEM, EITHER SIDE OF THE RENDER LOOP, and that is the point rather than thoroughness.
// The briefing alone was the instrument until 2026-09-11, and applyHostBriefings runs AFTER the
// config render loop — so the gate could be moved from its pre-flight position to just above
// the prune pass, below the loop, and the whole package stayed green while a real config file
// landed in the home under a report that said "Nothing was written" (measured by mutation). The
// gate's claim is about the LOOP, so the instrument has to be something the loop writes.
//
// UNDER `host_management: "own"`, for the same reason: the unset key is `none` since the
// `assert` retirement (OQ-CO14), and under `none` the loop composes no config surface at all, so
// the config destination's absence after a refusal would be true of every run and prove
// nothing. The surface declares `rmw`, so `own` runs the same writer `assert` did for it.
//
// PATH holds `apt` and nothing else the deps resolve to, so the remedy in the report is the
// detected manager's and the declared binaries are deterministically missing — on this machine
// and on CI (see hostdepstub_test.go for why that sentence has to be true of both).
func depGateFixture(t *testing.T, contributions ...string) (home, briefing, binDir string) {
	t.Helper()
	home, briefing, _, binDir = depGateFixtureWithConfig(t, contributions...)
	return home, briefing, binDir
}

// depGateFixtureWithConfig is depGateFixture, also handing back the config destination — the
// one a test needs when it is asserting on the RENDER LOOP rather than on the tail.
func depGateFixtureWithConfig(t *testing.T, contributions ...string) (home, briefing, cfgDest, binDir string) {
	t.Helper()
	binDir = fakeBinDir(t, "apt")
	home = t.TempDir()
	packDir := filepath.Join(t.TempDir(), "gatepack")
	writeFile(t, filepath.Join(packDir, "pack.json"),
		`{"name":"gatepack","description":"g","contributes":[`+
			strings.Join(contributions, ",")+`,`+gateConfigJSON+`,`+
			`{"kind":"briefing","from":"briefing/prose.md","into":".gate/AGENTS.md"}]}`)
	writeFile(t, filepath.Join(packDir, "briefing", "prose.md"), "Gate prose.\n")
	writeFile(t, filepath.Join(home, ".config", "yolo-jail", "config.jsonc"),
		`{"host_management":"own","packs":[{"source":"file://`+packDir+`","name":"gatepack"}]}`)
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	// OUT OF A JAIL, pinned rather than inherited, for the PATH sentence's reason: this is a host
	// apply, and in a jail (YOLO_VERSION set) the launch PATH is the process PATH alone, so a
	// test's `host_path` folder was on no PATH yolo searched (hostpath.Resolve). Unset, not
	// emptied, because internal/loopholes reads the variable's presence.
	t.Setenv("YOLO_VERSION", "")
	os.Unsetenv("YOLO_VERSION")
	return home, filepath.Join(home, ".gate", "AGENTS.md"),
		filepath.Join(home, ".gp", "settings.json"), binDir
}

// wroteNothing is what "Nothing was written" MEANS, checked against the home rather than
// against the sentence — on both sides of the render loop.
//
// cfgDest is the load-bearing half. It is written INSIDE apply.go's config render loop, which
// the gate's pre-flight position is a claim about; briefing is written after that loop, so an
// assertion on it alone survives moving the gate down past the loop entirely.
func wroteNothing(t *testing.T, home, briefing, cfgDest, report string) {
	t.Helper()
	if _, err := os.Stat(cfgDest); !os.IsNotExist(err) {
		t.Errorf("%s exists — a config surface was RENDERED before the run refused, so "+
			"\"Nothing was written\" is not what the refusal means:\n%s", cfgDest, report)
	}
	if _, err := os.Stat(briefing); !os.IsNotExist(err) {
		t.Errorf("%s exists — the run wrote before it refused, so \"nothing was written\" is "+
			"not what the refusal means:\n%s", briefing, report)
	}
	for _, dir := range []string{filepath.Join(home, ".gate"), filepath.Join(home, ".gp")} {
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Errorf("the apply created the destination directory %s before refusing", dir)
		}
	}
}

// watchInstalls replaces the install runner with one that records what it was asked to run and
// does whatever `then` says. The default runner is already disarmed for the package
// (hostdepstub_test.go); this is how a test says what should happen INSTEAD.
func watchInstalls(t *testing.T, then func(cmd string) error) *[]string {
	t.Helper()
	var ran []string
	prev := depInstallRun
	t.Cleanup(func() { depInstallRun = prev })
	depInstallRun = func(cmd string, _ []string, _ io.Writer, _ bool) error {
		ran = append(ran, cmd)
		if then == nil {
			return nil
		}
		return then(cmd)
	}
	return &ran
}

// A DECLINED INSTALL IS FATAL, AT THE PROMPT, WITH NOTHING WRITTEN — the dependency rule's
// `--assert` row, and the reversal of env-manager plan OQ-9's "a decline is non-fatal" for this
// verb (what this does not license protects the reversal; the reason is that an --assert's
// promise is a READY environment).
//
// The briefing is the measurement: the gate runs before the first render, so a `n` leaves a
// home the apply never touched. An end-of-run refusal would pass every assertion about the exit
// code and fail this one.
func TestApplyHostAssertRefusesADeclinedInstall(t *testing.T) {
	home, briefing, cfgDest, _ := depGateFixtureWithConfig(t,
		`{"kind":"program","bin":"gatebin","via":"npm","package":"gatebin"}`)
	ran := watchInstalls(t, nil)

	var out, errw bytes.Buffer
	rc := applyHost(&out, &errw, false, true, strings.NewReader("n\n"))
	report := out.String() + errw.String()

	if rc != 1 {
		t.Fatalf("a declined install must refuse the run; rc=%d\n%s", rc, report)
	}
	if len(*ran) != 0 {
		t.Errorf("a NO ran the install anyway: %v\n%s", *ran, report)
	}
	if !strings.Contains(report, "refused") || !strings.Contains(report, "declined") {
		t.Errorf("the refusal must say it was declined:\n%s", report)
	}
	if !strings.Contains(report, "Nothing was written") {
		t.Errorf("the refusal must state that nothing was written:\n%s", report)
	}
	// The command is printed ABOVE the prompt, whatever the answer — the dependency rule, point
	// 4's whole protection, since promptYesNo has no terminal check by contract.
	if !strings.Contains(report, "npm install -g gatebin") {
		t.Errorf("the exact install command must be shown before the prompt:\n%s", report)
	}
	wroteNothing(t, home, briefing, cfgDest, report)
}

// SILENCE IS NO (the dependency rule, point 4). promptYesNo reads a nil stdin as NO, so an
// unattended --assert — CI, a script, a cron — refuses rather than installing a package on a
// machine nobody is watching.
func TestApplyHostAssertRefusesAnUnattendedInstall(t *testing.T) {
	home, briefing, cfgDest, _ := depGateFixtureWithConfig(t,
		`{"kind":"program","bin":"gatebin","via":"npm","package":"gatebin"}`)
	ran := watchInstalls(t, nil)

	var out, errw bytes.Buffer
	rc := applyHost(&out, &errw, false, true, nil)
	report := out.String() + errw.String()
	if rc != 1 {
		t.Fatalf("an unattended --assert must refuse; rc=%d\n%s", rc, report)
	}
	if len(*ran) != 0 {
		t.Errorf("nobody answered and yolo installed anyway: %v", *ran)
	}
	wroteNothing(t, home, briefing, cfgDest, report)
}

// A MISSING NEED (a `program` with no `via`) IS FATAL AND IS NEVER OFFERED AN INSTALL — OQ-RO7,
// the one place the two dep shapes are told apart.
//
// The stdin is `y`, deliberately: there must be no prompt for that answer to be read by. A gate
// that offered the install would consume it and run something, and the kind's definition says
// yolo never installs a need. The remedy is still NAMED — the user is the actor.
func TestApplyHostAssertRefusesAMissingNeedWithoutOfferingAnInstall(t *testing.T) {
	home, briefing, cfgDest, _ := depGateFixtureWithConfig(t,
		`{"kind":"program","bin":"reqbin","install_hints":{"apt":"reqbin-pkg"}}`)
	ran := watchInstalls(t, nil)

	var out, errw bytes.Buffer
	rc := applyHost(&out, &errw, false, true, strings.NewReader("y\n"))
	report := out.String() + errw.String()

	if rc != 1 {
		t.Fatalf("a missing `requires` must refuse the run; rc=%d\n%s", rc, report)
	}
	if len(*ran) != 0 {
		t.Errorf("yolo offered to install a `requires`, which contradicts the kind: %v\n%s",
			*ran, report)
	}
	if strings.Contains(report, "[y/N]") {
		t.Errorf("there must be no install prompt for a `requires`:\n%s", report)
	}
	if !strings.Contains(report, "reqbin") || !strings.Contains(report, "Nothing was written") {
		t.Errorf("the refusal must name the binary and say nothing was written:\n%s", report)
	}
	// The remedy is still stated — the blocker has a fix, it is just not yolo's to run.
	if !strings.Contains(report, "sudo apt install -y reqbin-pkg") {
		t.Errorf("a `requires` blocker must still name its remedy:\n%s", report)
	}
	wroteNothing(t, home, briefing, cfgDest, report)
}

// A MISSING `program` IS OFFERED, AND A YES INSTALLS IT AND CONTINUES — the other half of
// OQ-RO7, and the verdict block's "Installed `rg`; applied: …" row.
//
// The stdin is a PIPE, which is the point of the dependency rule, point 4: promptYesNo has no
// terminal check by contract and the dependency rule rules that none is added here, so a
// scripted `y` installs. That is the ruling being pinned, not an accident of the fixture.
func TestApplyHostAssertInstallsAnOfferedProgramAndCarriesOn(t *testing.T) {
	_, briefing, cfgDest, binDir := depGateFixtureWithConfig(t,
		`{"kind":"program","bin":"gatebin","via":"npm","package":"gatebin"}`)
	// The stub "install" writes into the fixture's own PATH dir: the re-probe has to find the
	// binary through the same PATH the run is using, which is what makes this a test of the
	// re-probe rather than of the seam.
	ran := watchInstalls(t, func(string) error {
		return os.WriteFile(filepath.Join(binDir, "gatebin"), []byte("#!/bin/sh\n"), 0o755)
	})

	var out, errw bytes.Buffer
	rc := applyHost(&out, &errw, false, true, strings.NewReader("y\n"))
	report := out.String() + errw.String()

	if rc != 0 {
		t.Fatalf("an accepted install must let the apply continue; rc=%d\n%s", rc, report)
	}
	if len(*ran) != 1 || (*ran)[0] != "npm install -g gatebin" {
		t.Fatalf("the pack's own declared command is what runs; got %v\n%s", *ran, report)
	}
	// The VERDICT leads with it: an apply that changed the machine's toolchain said something
	// no count below it can express (the verdict block).
	if !strings.Contains(report, "Installed `gatebin`") {
		t.Errorf("the verdict must name what it installed:\n%s", report)
	}
	// And the run CONTINUED — the render happened, which is the half a refusal shares no
	// output with.
	if _, err := os.Stat(briefing); err != nil {
		t.Errorf("the apply did not write after installing: %v\n%s", err, report)
	}
	// THE CONTROL for every wroteNothing() above: the config surface really is written by the
	// render loop on a run that gets that far, so its absence in a refusal is evidence rather
	// than a fixture that never had a config destination to lose.
	if _, err := os.Stat(cfgDest); err != nil {
		t.Errorf("the config render loop never wrote %s, so the refusal tests' assertion "+
			"that it is absent proves nothing: %v\n%s", cfgDest, err, report)
	}
	// The re-probe's answer reaches the per-contribution LINE and the COUNTS, not only the
	// verdict — a report still calling the binary missing after installing it would contradict
	// the sentence it ends with. Exactly ONE `MISSING` survives, and it is the blocker the
	// prompt was about, printed before the install ran.
	if n := strings.Count(report, "MISSING"); n != 1 {
		t.Errorf("`MISSING` appears %d times, want the blocker line only:\n%s", n, report)
	}
	// The per-contribution line says present too, with the path the re-probe resolved — it is
	// the --verbose view's now (detail on demand), which is why this half asks for that view.
	verboseReport(t)
	var vout, verrw bytes.Buffer
	if rc := applyHost(&vout, &verrw, false, true, strings.NewReader("y\n")); rc != 0 {
		t.Fatalf("the second apply must be a settled no-op; rc=%d\n%s%s",
			rc, vout.String(), verrw.String())
	}
	if v := vout.String() + verrw.String(); !strings.Contains(v,
		"present at "+filepath.Join(binDir, "gatebin")) {
		t.Errorf("the installed dep must report present, with its resolved path:\n%s", v)
	}
	if !strings.Contains(report, "1 declared dependency present") ||
		strings.Contains(report, "missing (") {
		t.Errorf("the counts must say present, with no missing clause:\n%s", report)
	}
}

// PS-D1 AND PS-D4 AT THE GATE (docs/reference/provisioner-sets.md): an accepted `via: installer`
// remedy runs as the download-check-run command the prompt printed, with no terminal and a
// /dev/null stdin, and the prompt says so before it is answered; an npm remedy in the same run
// keeps the terminal. The runner is stubbed (no pack's install ever runs in a test): what it is
// handed is the evidence, and the real runner's two modes are TestRunDepInstallCommand*'s.
func TestApplyHostAssertRunsAnInstallerRemedyWithNoTerminal(t *testing.T) {
	_, _, _, binDir := depGateFixtureWithConfig(t,
		`{"kind":"program","bin":"gatecurl","via":"installer","url":"https://example.invalid/i.sh"}`,
		`{"kind":"program","bin":"gatenpm","via":"npm","package":"gatenpm"}`)
	modes := map[string]bool{}
	prev := depInstallRun
	t.Cleanup(func() { depInstallRun = prev })
	depInstallRun = func(cmd string, _ []string, _ io.Writer, noTerminal bool) error {
		modes[cmd] = noTerminal
		bin := "gatenpm"
		if strings.Contains(cmd, "installer-check") {
			bin = "gatecurl"
		}
		return os.WriteFile(filepath.Join(binDir, bin), []byte("#!/bin/sh\n"), 0o755)
	}
	var out, errw bytes.Buffer
	rc := applyHost(&out, &errw, false, true, strings.NewReader("y\n"))
	report := out.String() + errw.String()
	if rc != 0 {
		t.Fatalf("rc=%d\n%s", rc, report)
	}
	installer := packdecl.InstallerRemedy("https://example.invalid/i.sh")
	if noTerminal, ran := modes[installer]; !ran || !noTerminal {
		t.Errorf("the installer remedy must run as printed with no terminal; ran=%v "+
			"noTerminal=%v, runs %v", ran, noTerminal, modes)
	}
	if noTerminal, ran := modes["npm install -g gatenpm"]; !ran || noTerminal {
		t.Errorf("an npm remedy keeps the terminal; ran=%v noTerminal=%v", ran, noTerminal)
	}
	prompt := strings.Index(report, "Install them now?")
	said := strings.Index(report, "runs with no terminal and no input")
	if said < 0 || prompt < 0 || said > prompt {
		t.Errorf("the prompt must say, before it is answered, that an installer runs with no "+
			"terminal:\n%s", report)
	}
}

// AN INSTALL STOPPED BY A SIGNAL STOPS THE RUN (PS-D1). An installer run with no terminal is out
// of the terminal's foreground group, so a Ctrl-C reaches yolo, which forwards it to the installer
// (internal/notty) rather than dying of it as it did when the installer shared its terminal. Where
// that stopped the apply outright, the gate must now stop it: an installer interrupted after it
// had already put its binary in place used to pass the re-probe, and the run went on to the next
// install and then wrote the host's config, over a Ctrl-C. The stub hands back what the real
// runner returns for that case, having left the binary behind.
func TestApplyHostAssertStopsWhenAnInstallIsInterrupted(t *testing.T) {
	home, briefing, cfgDest, binDir := depGateFixtureWithConfig(t,
		`{"kind":"program","bin":"gatecurl","via":"installer","url":"https://example.invalid/i.sh"}`,
		`{"kind":"program","bin":"gatenpm","via":"npm","package":"gatenpm"}`)
	ran := watchInstalls(t, func(cmd string) error {
		if !strings.Contains(cmd, "installer-check") {
			return os.WriteFile(filepath.Join(binDir, "gatenpm"), []byte("#!/bin/sh\n"), 0o755)
		}
		if err := os.WriteFile(filepath.Join(binDir, "gatecurl"), []byte("#!/bin/sh\n"), 0o755); err != nil {
			return err
		}
		return &notty.Stopped{Signal: syscall.SIGINT, Err: errors.New("signal: interrupt")}
	})
	var out, errw bytes.Buffer
	rc := applyHost(&out, &errw, false, true, strings.NewReader("y\n"))
	report := out.String() + errw.String()
	if rc != 128+int(syscall.SIGINT) {
		t.Errorf("an interrupted install must stop the run with the interrupt's status; rc=%d\n%s",
			rc, report)
	}
	if len(*ran) != 1 {
		t.Errorf("nothing may run after an interrupted install; ran %v\n%s", *ran, report)
	}
	if !strings.Contains(report, "installing `gatecurl` was interrupted") {
		t.Errorf("the refusal must say which install was interrupted:\n%s", report)
	}
	wroteNothing(t, home, briefing, cfgDest, report)
}

// The real runner's two modes: with noTerminal the command leads a session of its own (so it has
// no controlling terminal, internal/notty) and reads a /dev/null stdin; without it, it stays in
// this process's session, where a package manager's `sudo` can ask for a password. The session
// is read from /proc, so this runs on Linux; its output reaches the report in both modes.
func TestRunDepInstallCommandWithNoTerminalLeavesTheSession(t *testing.T) {
	if _, err := os.Stat("/proc/self/stat"); err != nil {
		t.Skip("no /proc to read a session id from")
	}
	const probe = `set -- $(cat /proc/$$/stat); echo "sid=$6"; ` +
		`if read -r x; then echo GOT-INPUT; else echo NO-INPUT; fi`
	sid, err := unix.Getsid(0)
	if err != nil {
		t.Skipf("getsid: %v", err)
	}
	own := strconv.Itoa(sid)
	for _, tc := range []struct {
		noTerminal bool
		ownSession bool
	}{{true, false}, {false, true}} {
		var log bytes.Buffer
		if err := runDepInstallCommand(probe, os.Environ(), &log, tc.noTerminal); err != nil {
			t.Fatalf("noTerminal=%v: %v (%s)", tc.noTerminal, err, log.String())
		}
		got := log.String()
		if inOwn := strings.Contains(got, "sid="+own+"\n"); inOwn != tc.ownSession {
			t.Errorf("noTerminal=%v: in this process's session (%s) = %v, want %v:\n%s",
				tc.noTerminal, own, inOwn, tc.ownSession, got)
		}
		if !strings.Contains(got, "NO-INPUT") {
			t.Errorf("noTerminal=%v: the command read input:\n%s", tc.noTerminal, got)
		}
	}
}

// AN INSTALL THAT RUNS AND LEAVES THE BINARY MISSING IS A DECLINE (the dependency rule, point
// 5). The command's exit code is not the evidence — an installer that exits 0 and delivers
// nothing leaves the environment exactly as unready as one that failed loudly — so the RE-PROBE
// decides.
func TestApplyHostAssertRefusesWhenTheInstallProducesNothing(t *testing.T) {
	home, briefing, cfgDest, _ := depGateFixtureWithConfig(t,
		`{"kind":"program","bin":"gatebin","via":"npm","package":"gatebin"}`)
	ran := watchInstalls(t, func(string) error { return nil }) // "succeeds", installs nothing

	var out, errw bytes.Buffer
	rc := applyHost(&out, &errw, false, true, strings.NewReader("y\n"))
	report := out.String() + errw.String()

	if rc != 1 {
		t.Fatalf("an install that produced nothing must refuse the run; rc=%d\n%s", rc, report)
	}
	if len(*ran) != 1 {
		t.Errorf("the install should have been attempted exactly once; got %v", *ran)
	}
	if !strings.Contains(report, "did not produce it") {
		t.Errorf("the refusal must say the install did not produce the binary:\n%s", report)
	}
	wroteNothing(t, home, briefing, cfgDest, report)
}

// THE DRY RUN IS UNCHANGED: it reports the same blocker, never prompts, never installs, and
// exits 0 (OQ-RO5, whose pin the dependency rule keeps deliberately). Its whole output IS the
// finding.
func TestApplyHostDryRunReportsAMissingDepAndNeverPrompts(t *testing.T) {
	_, briefing, _ := depGateFixture(t,
		`{"kind":"program","bin":"gatebin","via":"npm","package":"gatebin"}`)
	ran := watchInstalls(t, nil)

	var out, errw bytes.Buffer
	// A `y` on stdin that nothing may read: the dry run writes nothing, so it has nothing to
	// confirm and nothing to offer.
	rc := applyHost(&out, &errw, false, false, strings.NewReader("y\n"))
	report := out.String() + errw.String()

	if rc != 0 {
		t.Fatalf("the dry run must stay exit 0 over a missing dep; rc=%d\n%s", rc, report)
	}
	if len(*ran) != 0 {
		t.Errorf("the dry run installed something: %v\n%s", *ran, report)
	}
	if strings.Contains(report, "[y/N]") {
		t.Errorf("the dry run must not prompt:\n%s", report)
	}
	if !strings.Contains(report, "An --assert would NOT complete") {
		t.Errorf("the verdict must say an --assert would not complete:\n%s", report)
	}
	if !strings.Contains(report, "npm install -g gatebin") {
		t.Errorf("the dry run must still show the remedy:\n%s", report)
	}
	if _, err := os.Stat(briefing); !os.IsNotExist(err) {
		t.Error("the dry run wrote into the home")
	}
}

// THE RUNNER RUNS A COMMAND, NOT AN ARGV. A pack's install hint is a line a user would type —
// an `installer` program's remedy is a download-check-run command line — so splitting it on
// spaces would mangle exactly the remedy the pack wrote down.
//
// This is the one test that calls the real runner (the seam is disarmed package-wide, see
// hostdepstub_test.go), and it stays inside a temp dir: the commands here write a file and
// return a status, which is what the shell property needs and all it needs.
func TestRunDepInstallCommandGoesThroughAShell(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "out")

	var log bytes.Buffer
	// A PIPE and a REDIRECT: both are shell syntax, and both are shapes real hints have. The
	// command is a shell line, so a path spliced into it is quoted as one word.
	if err := runDepInstallCommand("echo installed | tr a-z A-Z > "+shquote.Quote(out), os.Environ(), &log, false); err != nil {
		t.Fatalf("a well-formed command must succeed: %v (%s)", err, log.String())
	}
	body, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("the command did not run through a shell: %v", err)
	}
	if strings.TrimSpace(string(body)) != "INSTALLED" {
		t.Errorf("shell output = %q, want the piped form", body)
	}

	// A failing command is an ERROR, and its output reaches the writer — which is how the
	// gate's refusal gets to say what went wrong rather than only that something did.
	log.Reset()
	if err := runDepInstallCommand("echo boom >&2; exit 3", os.Environ(), &log, false); err == nil {
		t.Error("a non-zero exit must be reported as an error")
	}
	if !strings.Contains(log.String(), "boom") {
		t.Errorf("the command's own output must reach the report, got %q", log.String())
	}

	// THE ENVIRONMENT IT IS HANDED is the one it runs with — the gate hands it the launch PATH
	// (HE-D6) — and not this process's own.
	marked := filepath.Join(dir, "marked")
	if err := runDepInstallCommand(`printf '%s|%s' "$YOLO_TEST_INSTALL_MARK" "$PATH" > `+shquote.Quote(marked),
		[]string{"YOLO_TEST_INSTALL_MARK=handed", "PATH=/launch/path/bin"}, &log, false); err != nil {
		t.Fatalf("the marked command failed: %v (%s)", err, log.String())
	}
	if body, _ := os.ReadFile(marked); string(body) != "handed|/launch/path/bin" {
		t.Errorf("the command saw %q, want the environment it was handed", body)
	}
}
