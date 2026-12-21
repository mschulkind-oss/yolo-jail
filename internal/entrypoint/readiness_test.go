package entrypoint

// readiness_test.go RUNS the jail's readiness act (readiness.go; docs/reference/program-readiness.md,
// OQ-JR1): the bootstrap a boot generates, over the launchers the same boot wrote, against a fake
// `npm`. Running it is the point, as for the Node floor beside it: a text assertion on the template
// passes for a script whose refusal never reaches the stage's status.
//
// Every case here goes through the production producers — GenerateAgentLaunchers and
// BootstrapScript over one Env — so deleting the readiness calls from the bootstrap, the
// install-only branch from a launcher, or the refusal's exit fails one of them.

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/provision"
	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
	"github.com/mschulkind-oss/yolo-jail/internal/testutil"
)

const (
	readyPack = "readyfix"
	readyBin  = "readyprobe"
)

// readyManifest is one pack declaring one npm program.
const readyManifest = `{"name": "` + readyPack + `", "contributes": [{"kind": "program", "bin": "` +
	readyBin + `", "via": "npm", "package": "readyprobe-pkg"}]}`

// readyHome is a temp jail home whose launchers and bootstrap one boot generated, with a fake
// npm that installs (or, under FAKE_NPM_OFFLINE, fails as npm does with no network) and logs
// every call to log. The program it installs records that it RAN in the same log, so "the
// readiness act never runs the program" is an observation rather than an absence.
type readyHome struct {
	e                              *Env
	fakeBin, yoloBin, log, scriptP string
}

func newReadyHome(t *testing.T, manifests map[string]string, extra map[string]string) readyHome {
	t.Helper()
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("no bash on PATH; the bootstrap is bash")
	}
	home := t.TempDir()
	workspace := t.TempDir()
	vars := map[string]string{
		"JAIL_HOME":      home,
		"YOLO_WORKSPACE": workspace,
	}
	if manifests != nil {
		vars["YOLO_PACK_ROOT"] = stageFloorPacks(t, manifests)
	}
	for k, v := range extra {
		vars[k] = v
	}
	e := NewEnv(vars)
	var stderr bytes.Buffer
	e.Stderr = &stderr
	if err := GenerateAgentLaunchers(e); err != nil {
		t.Fatal(err)
	}
	h := readyHome{e: e, fakeBin: filepath.Join(home, "fake-bin"), yoloBin: testutil.YoloBinaryDir(t), log: filepath.Join(home, "calls.log"),
		scriptP: filepath.Join(home, "bootstrap.sh")}
	writeTestFile(t, h.scriptP, BootstrapScript(e))
	if err := os.Chmod(h.scriptP, 0o755); err != nil {
		t.Fatal(err)
	}
	fakes := map[string]string{
		"npm": `#!/bin/bash
echo "npm $*" >> "$FAKE_LOG"
[ "$1" = install ] || exit 0
if [ -n "${FAKE_NPM_KILLED:-}" ]; then
    # What a killed install leaves: bash's job line, and no word a pattern would call an error.
    echo "Terminated                 npm install -g readyprobe-pkg@latest" >&2
    exit 143
fi
if [ -n "${FAKE_NPM_OFFLINE:-}" ]; then
    # npm's own words with no network, as the nested-jail check recorded them.
    echo "npm error code ENOTFOUND" >&2
    echo "npm error syscall getaddrinfo" >&2
    echo "npm error errno ENOTFOUND" >&2
    echo "npm error network request to https://registry.npmjs.org/readyprobe-pkg failed, reason: getaddrinfo ENOTFOUND registry.npmjs.org" >&2
    echo "npm error network This is a problem related to network connectivity." >&2
    echo "npm error A complete log of this run can be found in: /nowhere/_logs/debug-0.log" >&2
    exit 1
fi
if [ -n "${FAKE_NPM_404:-}" ]; then
    echo "npm error code E404" >&2
    echo "npm error 404 Not Found - GET https://registry.npmjs.org/readyprobe-pkg - Not found" >&2
    echo "npm error 404" >&2
    echo "npm error 404  'readyprobe-pkg@latest' is not in this registry." >&2
    exit 1
fi
mkdir -p "$NPM_CONFIG_PREFIX/bin"
printf '#!/bin/bash\necho "PROGRAM RAN $*" >> "%s"\n' "$FAKE_LOG" > "$NPM_CONFIG_PREFIX/bin/` + readyBin + `"
chmod +x "$NPM_CONFIG_PREFIX/bin/` + readyBin + `"
echo "added 1 package in 0s"
`,
		"fc-cache": "#!/bin/sh\nexit 0\n",
	}
	for name, body := range fakes {
		writeTestFile(t, filepath.Join(h.fakeBin, name), body)
		if err := os.Chmod(filepath.Join(h.fakeBin, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return h
}

// realBin is where the npm launcher looks for the program.
func (h readyHome) realBin() string { return filepath.Join(h.e.NpmBin(), readyBin) }

// run executes the bootstrap with the fakes and the system dirs on PATH — never the caller's
// PATH, whose real npm would change what is installed.
func (h readyHome) run(t *testing.T, env ...string) (rc int, out, calls string) {
	t.Helper()
	cmd := exec.Command(h.scriptP)
	cmd.Env = append([]string{
		"HOME=" + h.e.Home,
		"PATH=" + h.fakeBin + ":" + h.yoloBin + ":/bin:/usr/bin",
		"FAKE_LOG=" + h.log,
		"TMPDIR=" + os.TempDir(),
	}, env...)
	o, err := cmd.CombinedOutput()
	if ee, ok := err.(*exec.ExitError); ok {
		rc = ee.ExitCode()
	} else if err != nil {
		t.Fatalf("the bootstrap could not be run: %v\n%s", err, o)
	}
	c, _ := os.ReadFile(h.log)
	return rc, string(o), string(c)
}

// THE ACT: a cold home's declared program is installed by the stage, through its own launcher,
// and is never run there.
func TestReadinessInstallsADeclaredProgramBeforeTheCommandRuns(t *testing.T) {
	h := newReadyHome(t, map[string]string{readyPack: readyManifest}, nil)
	rc, out, calls := h.run(t)
	if rc != 0 {
		t.Fatalf("rc = %d, want 0 for an install that worked:\n%s", rc, out)
	}
	if !isExecutableFile(h.realBin()) {
		t.Errorf("the stage left %s uninstalled — the command would start without the program "+
			"its pack declares:\n%s", h.realBin(), out)
	}
	if !strings.Contains(calls, "npm install -g --prefer-online readyprobe-pkg@latest") {
		t.Errorf("the program was not installed through its launcher's npm install:\n%s", calls)
	}
	if strings.Contains(calls, "PROGRAM RAN") {
		t.Errorf("the readiness act RAN the program it installed:\n%s", calls)
	}
	if strings.Contains(out, "did not start this jail") {
		t.Errorf("a launch whose program installed was refused:\n%s", out)
	}
}

// A second boot of the same home installs nothing and says nothing (docs/reference/program-readiness.md, "What 'ready' means").
func TestAWarmHomeInstallsNothingAndSaysNothing(t *testing.T) {
	h := newReadyHome(t, map[string]string{readyPack: readyManifest}, nil)
	if rc, out, _ := h.run(t); rc != 0 {
		t.Fatalf("the cold run failed: rc=%d\n%s", rc, out)
	}
	if err := os.Remove(h.log); err != nil {
		t.Fatal(err)
	}
	rc, out, calls := h.run(t, "FAKE_NPM_OFFLINE=1")
	if rc != 0 {
		t.Errorf("rc = %d on a warm home (offline, which a warm home must not notice):\n%s", rc, out)
	}
	if strings.Contains(calls, "npm install") {
		t.Errorf("a warm home installed again, which is a refresh the act must never do:\n%s", calls)
	}
	if strings.Contains(out, readyBin) || strings.Contains(out, "Installing") {
		t.Errorf("a warm home's readiness act said something:\n%s", out)
	}
}

// THE RULING: an install that fails STOPS the launch, offline included, naming the pack, the
// program and the install's error, and offering the hatch by name. The status is the one the
// stage's wrapper passes through as a refusal.
func TestReadinessRefusesAProgramItCannotInstallOfflineIncluded(t *testing.T) {
	h := newReadyHome(t, map[string]string{readyPack: readyManifest}, nil)
	rc, out, _ := h.run(t, "FAKE_NPM_OFFLINE=1")
	if rc != provision.RefusedStatus {
		t.Errorf("rc = %d, want provision.RefusedStatus (%d) — any other status is degraded by the "+
			"stage's wrapper and the command runs without the program", rc, provision.RefusedStatus)
	}
	for what, want := range map[string]string{
		"the refusal": "did not start this jail, because",
		"the program": "program " + readyBin + " (pack " + readyPack + ")",
		"the error":   "getaddrinfo ENOTFOUND registry.npmjs.org",
		"the status":  "its install exited 1",
		"the hatch":   paths.AllowMissingProgramsEnv + "=1 yolo",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the refusal does not name %s (%q):\n%s", what, want, out)
		}
	}
}

// The error the refusal quotes is the install's own, not the launcher's closing line, which
// names nothing.
func TestTheRefusalQuotesTheInstallsErrorNotTheLaunchersClosingLine(t *testing.T) {
	h := newReadyHome(t, map[string]string{readyPack: readyManifest}, nil)
	_, out, _ := h.run(t, "FAKE_NPM_OFFLINE=1")
	summary := out[strings.Index(out, "did not start this jail"):]
	if strings.Contains(summary, "its install failed, above") {
		t.Errorf("the refusal quotes the launcher's closing line instead of the error:\n%s", summary)
	}
	// The line saying what failed and why, which is npm's fourth: its first three name only the
	// code, the syscall and the errno.
	if !strings.Contains(summary, "          npm error network request to https://registry.npmjs.org/readyprobe-pkg "+
		"failed, reason: getaddrinfo ENOTFOUND registry.npmjs.org\n") {
		t.Errorf("the refusal does not quote the line saying what failed and why, indented under the program:\n%s", summary)
	}
	if strings.Contains(summary, "npm error syscall") {
		t.Errorf("the refusal quotes npm's code block although a line says what failed:\n%s", summary)
	}

	// An install that names its error and no failure (npm's 404) is quoted by its error lines.
	_, out, _ = h.run(t, "FAKE_NPM_404=1")
	summary = out[strings.Index(out, "did not start this jail"):]
	if !strings.Contains(summary, "          npm error code E404\n          npm error 404 Not Found") {
		t.Errorf("an install naming only its error must be quoted by its error lines:\n%s", summary)
	}

	// An install whose output names no error (a killed npm, found by the nested-jail check) is
	// quoted by its own last line — still never the launcher's closing one.
	_, out, _ = h.run(t, "FAKE_NPM_KILLED=1")
	summary = out[strings.Index(out, "did not start this jail"):]
	if strings.Contains(summary, "its install failed, above") || !strings.Contains(summary, "          Terminated") {
		t.Errorf("an install with no error line must be quoted by its own last line:\n%s", summary)
	}
}

// The refusal survives the stage's wrapper with nobody at a terminal, so the command after the
// stage never runs — the shape the entrypoint runs the stage in (jailmain.go).
func TestARefusedReadinessNeverReachesTheCommand(t *testing.T) {
	h := newReadyHome(t, map[string]string{readyPack: readyManifest}, nil)
	logPath := provision.StartupLog(h.e.WorkspaceDir())
	stage := provision.Script(logPath, provision.Stage([]string{"true"}, []string{provision.StepRunBootstrapAt(h.scriptP)}), false)
	cmd := exec.Command("bash", "-c", stage+"\necho THE-COMMAND-RAN")
	cmd.Env = []string{"HOME=" + h.e.Home, "PATH=" + h.fakeBin + ":" + h.yoloBin + ":/bin:/usr/bin", "FAKE_LOG=" + h.log,
		"FAKE_NPM_OFFLINE=1", "TMPDIR=" + os.TempDir()}
	cmd.Stdin = nil
	o, err := cmd.CombinedOutput()
	rc := 0
	if ee, ok := err.(*exec.ExitError); ok {
		rc = ee.ExitCode()
	}
	if rc != provision.StageRefusedStatus || strings.Contains(string(o), "THE-COMMAND-RAN") {
		t.Errorf("rc = %d: a refused readiness act must end the stage with %d before the command:\n%s",
			rc, provision.StageRefusedStatus, o)
	}
}

// THE HATCH: the launch's own AllowMissingProgramsEnv, baked by the boot, starts the jail and
// lists each program it could not install, with its error.
func TestTheHatchStartsTheJailAndListsWhatItCouldNotInstall(t *testing.T) {
	h := newReadyHome(t, map[string]string{readyPack: readyManifest},
		map[string]string{paths.AllowMissingProgramsEnv: "1"})
	rc, out, _ := h.run(t, "FAKE_NPM_OFFLINE=1")
	if rc != 0 {
		t.Errorf("rc = %d: %s must start the jail:\n%s", rc, paths.AllowMissingProgramsEnv, out)
	}
	if strings.Contains(out, "did not start this jail") {
		t.Errorf("the hatch still refused:\n%s", out)
	}
	for _, want := range []string{
		paths.AllowMissingProgramsEnv + " is set, so this jail starts without these programs",
		"program " + readyBin + " (pack " + readyPack + ")",
		"getaddrinfo ENOTFOUND",
		"its install exited 1",
		"installs the first time you run it",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the hatch's list does not say %q:\n%s", want, out)
		}
	}
	// And the hatch is the BAKED value, not one the stage's own environment can supply: a
	// jail that never asked for it is refused even if the variable turns up in the stage.
	plain := newReadyHome(t, map[string]string{readyPack: readyManifest}, nil)
	if rc, out, _ := plain.run(t, "FAKE_NPM_OFFLINE=1", paths.AllowMissingProgramsEnv+"=1"); rc != provision.RefusedStatus {
		t.Errorf("rc = %d: the stage read the hatch from its own environment rather than the boot's:\n%s", rc, out)
	}
}

// The suite's off-switch: nothing is installed ahead of the command, and the stage says what it
// left. Not the hatch: it does not even try.
func TestNoProgramReadinessInstallsNothingAndSaysWhatItLeft(t *testing.T) {
	h := newReadyHome(t, map[string]string{readyPack: readyManifest},
		map[string]string{paths.NoProgramReadinessEnv: "1"})
	rc, out, calls := h.run(t)
	if rc != 0 {
		t.Errorf("rc = %d, want 0:\n%s", rc, out)
	}
	if strings.Contains(calls, "npm install") || isExecutableFile(h.realBin()) {
		t.Errorf("%s still installed the program:\n%s", paths.NoProgramReadinessEnv, calls)
	}
	if !strings.Contains(out, paths.NoProgramReadinessEnv) || !strings.Contains(out, "program "+readyBin+" (pack "+readyPack+")") {
		t.Errorf("the stage did not say what it left uninstalled:\n%s", out)
	}
}

// A CAPTURE OR BUILD JAIL'S value (paths.NoProgramReadinessCaptureJail, which the launcher sets
// for that jail) installs nothing too, and its notice says why in the jail's terms instead of
// naming a variable the user never typed: that jail's command is the install.
func TestACaptureJailsReadinessIsOffAndSaysWhy(t *testing.T) {
	h := newReadyHome(t, map[string]string{readyPack: readyManifest},
		map[string]string{paths.NoProgramReadinessEnv: paths.NoProgramReadinessCaptureJail})
	rc, out, calls := h.run(t)
	if rc != 0 {
		t.Errorf("rc = %d, want 0:\n%s", rc, out)
	}
	if strings.Contains(calls, "npm install") || isExecutableFile(h.realBin()) {
		t.Errorf("a capture jail's stage installed the program ahead of its command:\n%s", calls)
	}
	if !strings.Contains(out, "capture or build jail") || strings.Contains(out, paths.NoProgramReadinessEnv) {
		t.Errorf("the notice does not say this is a capture or build jail, or names the variable:\n%s", out)
	}
}

// A jail whose packs declare no program runs no readiness act and prints nothing for one (the
// reference's "How the act runs": no call, no output).
func TestAJailWithNoProgramsHasNoReadinessAct(t *testing.T) {
	h := newReadyHome(t, map[string]string{"plain": `{"name": "plain", "contributes": []}`}, nil)
	if got := readinessChecks(h.e); got != "" {
		t.Errorf("readinessChecks = %q for a jail with no program", got)
	}
	rc, out, calls := h.run(t)
	if rc != 0 || out != "" || calls != "" {
		t.Errorf("rc=%d, output %q, calls %q — want a silent, successful stage", rc, out, calls)
	}
}

// THE SET IS THE BOOT'S LAUNCHERS. Readiness asks for exactly the programs GenerateAgentLaunchers
// wrote a launcher for: not a name the image provides (it is ready already, and its launch-dir
// entry, if any, is a flag wrapper with nothing to install), not a program whose vendor publishes
// nothing for this platform (launchercollision.go keeps that a line, not a refusal), and a bin two
// packs declare once.
func TestReadinessAsksForExactlyTheLaunchersTheBootWrote(t *testing.T) {
	image := t.TempDir()
	writeTestFile(t, filepath.Join(image, "baked"), "#!/bin/sh\n")
	if err := os.Chmod(filepath.Join(image, "baked"), 0o755); err != nil {
		t.Fatal(err)
	}
	defer OverrideImageProbeBase(image)()
	h := newReadyHome(t, map[string]string{
		"first": `{"name": "first", "contributes": [
			{"kind": "program", "bin": "alpha", "via": "npm", "package": "alpha"},
			{"kind": "program", "bin": "beta", "via": "installer", "url": "https://example.invalid/i.sh"},
			{"kind": "program", "bin": "baked", "via": "npm", "package": "baked"},
			{"kind": "program", "bin": "gamma", "via": "npm", "package": "gamma", "platforms": ["plan9/amd64"]}]}`,
		"second": `{"name": "second", "contributes": [
			{"kind": "program", "bin": "alpha", "via": "npm", "package": "alpha-again"}]}`,
	}, nil)
	entries, err := os.ReadDir(h.e.LaunchDir())
	if err != nil {
		t.Fatal(err)
	}
	var launchers []string
	for _, en := range entries {
		launchers = append(launchers, en.Name())
	}
	var ready []string
	for _, p := range declaredReadyPrograms(h.e) {
		ready = append(ready, p.Bin)
	}
	sort.Strings(launchers)
	sort.Strings(ready)
	if strings.Join(ready, ",") != strings.Join(launchers, ",") || strings.Join(ready, ",") != "alpha,beta" {
		t.Errorf("readiness asks for %v, the boot wrote launchers %v; want both to be [alpha beta]", ready, launchers)
	}
	packs, err := LoadJailPacks(h.e)
	if err != nil {
		t.Fatal(err)
	}
	installOnly, err := SelectedProgramPreparations(h.e, packs, ProgramInstallOnly)
	if err != nil {
		t.Fatal(err)
	}
	fresh, err := SelectedProgramPreparations(h.e, packs, ProgramFreshRefresh)
	if err != nil {
		t.Fatal(err)
	}
	if len(installOnly) != len(fresh) || len(fresh) != 2 || installOnly[0].Mode != ProgramInstallOnly ||
		fresh[0].Mode != ProgramFreshRefresh || installOnly[0].Bin != fresh[0].Bin || installOnly[1].Bin != fresh[1].Bin {
		t.Errorf("install-only and fresh refresh selected different declaration vectors or modes: install=%+v fresh=%+v", installOnly, fresh)
	}
	// And the generated bootstrap carries exactly those calls.
	script, _ := os.ReadFile(h.scriptP)
	if got := strings.Count(string(script), "\n    _yolo_ready "); got != 2 {
		t.Errorf("the bootstrap carries %d readiness calls, want 2:\n%s", got, readinessChecks(h.e))
	}
}

// --- the launchers' install-only mode -------------------------------------------------------

// The npm launcher installs an absent program and runs nothing; a present one costs no npm call.
func TestTheNpmLaunchersInstallOnlyModeInstallsAndRunsNothing(t *testing.T) {
	h := newReadyHome(t, map[string]string{readyPack: readyManifest}, nil)
	pathEnv := h.fakeBin + ":/bin:/usr/bin"
	out, rc := runGeneratedLauncher(t, h.e, pathEnv, readyBin, installOnlyEnv, "FAKE_LOG="+h.log)
	if rc != 0 || !isExecutableFile(h.realBin()) {
		t.Fatalf("rc=%d, installed=%v: install-only must install an absent program:\n%s",
			rc, isExecutableFile(h.realBin()), out)
	}
	calls, _ := os.ReadFile(h.log)
	if strings.Contains(string(calls), "PROGRAM RAN") {
		t.Errorf("install-only ran the program:\n%s", calls)
	}
	if err := os.Remove(h.log); err != nil {
		t.Fatal(err)
	}
	if out, rc := runGeneratedLauncher(t, h.e, pathEnv, readyBin, installOnlyEnv, "FAKE_LOG="+h.log); rc != 0 {
		t.Errorf("rc=%d for a present program:\n%s", rc, out)
	}
	if calls, _ := os.ReadFile(h.log); len(calls) != 0 {
		t.Errorf("install-only did work for a present program (it must refresh nothing):\n%s", calls)
	}
	// A failed install says so and fails, with no advice to run the program again.
	cold := newReadyHome(t, map[string]string{readyPack: readyManifest}, nil)
	out, rc = runGeneratedLauncher(t, cold.e, cold.fakeBin+":/bin:/usr/bin", readyBin, installOnlyEnv,
		"FAKE_LOG="+cold.log, "FAKE_NPM_OFFLINE=1")
	if rc == 0 || !strings.HasSuffix(out, "  ⚠ "+readyBin+" not available: its install failed, above.\n") {
		t.Errorf("rc=%d: a failed install-only run must fail and say so last:\n%s", rc, out)
	}
}

// The installer launcher's install-only mode never refreshes a present program, even when its
// update is due: the readiness act asks for presence alone (OQ-PD12a keeps currency at the
// invocation). The control, without the mode, shows the update was due.
func TestTheInstallerLaunchersInstallOnlyModeNeverRefreshes(t *testing.T) {
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("curl not found")
	}
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		_, _ = w.Write([]byte("#!/bin/bash\nexit 0\n"))
	}))
	t.Cleanup(srv.Close)
	e, pathEnv, _ := misplacedFixture(t,
		`{"kind":"program","bin":"readynative","via":"installer","url":"`+srv.URL+`/install.sh"}`)
	realBin := filepath.Join(e.Home, ".local", "bin", "readynative")
	writeTestFile(t, realBin, "#!/bin/bash\necho READYNATIVE_RAN\n")
	if err := os.Chmod(realBin, 0o755); err != nil {
		t.Fatal(err)
	}
	// No stamp: an update is due on the next invocation.
	out, rc := runGeneratedLauncher(t, e, pathEnv, "readynative", installOnlyEnv)
	if rc != 0 || hits.Load() != 0 || strings.Contains(out, "READYNATIVE_RAN") {
		t.Errorf("rc=%d, installer fetched %d time(s): install-only must leave a present program "+
			"alone and run nothing:\n%s", rc, hits.Load(), out)
	}
	if _, rc := runGeneratedLauncher(t, e, pathEnv, "readynative"); rc != 0 || hits.Load() == 0 {
		t.Errorf("rc=%d, fetched %d time(s): the control launch did not run the due update, so this "+
			"case proves nothing", rc, hits.Load())
	}
}

// A fork's source launcher materializes the host's build and runs nothing; with no build from the
// host it fails naming why, which is the error a readiness refusal quotes.
func TestTheSourceLaunchersInstallOnlyModeMaterializesAndRunsNothing(t *testing.T) {
	home, launcher, fakeBin, argvLog := forkLauncher(t, `{"pi":{"key":"k1"}}`)
	cmd := exec.Command(launcher)
	cmd.Env = []string{"HOME=" + home, "PATH=" + fakeBin + ":" + os.Getenv("PATH"), installOnlyEnv}
	out, err := cmd.CombinedOutput()
	if err != nil || strings.Contains(string(out), "FORK_BUILD_RAN") {
		t.Errorf("err=%v: install-only must materialize the build and run nothing:\n%s", err, out)
	}
	if calls, _ := os.ReadFile(argvLog); !strings.Contains(string(calls), "--key=k1") {
		t.Errorf("the build was not materialized: %q", calls)
	}

	home, launcher, fakeBin, _ = forkLauncher(t, `{"pi":{"reason":"the build of commit abc failed"}}`)
	cmd = exec.Command(launcher)
	cmd.Env = []string{"HOME=" + home, "PATH=" + fakeBin + ":" + os.Getenv("PATH"), installOnlyEnv}
	out, err = cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "the build of commit abc failed") {
		t.Errorf("err=%v: a fork with no build must fail install-only, naming the host's reason:\n%s", err, out)
	}
}

// macos-user runs the same readiness act in its confined provisioning stage when the host
// cannot prove a declared program is present. The generated bootstrap therefore carries the
// exact launcher calls the stage executes.
func TestMacosUserBootstrapCarriesReadinessChecks(t *testing.T) {
	home := t.TempDir()
	vars := map[string]string{
		// HOME as the sandbox account's process has it, so every prefix the Env derives is
		// under the temp home — never the real one this test runs in.
		"HOME":                  home,
		"YOLO_PACK_ROOT":        stageFloorPacks(t, map[string]string{readyPack: readyManifest}),
		"YOLO_DARWIN_WORKSPACE": filepath.Join(home, "ws"),
		DarwinHomeSidecarEnv:    filepath.Join(home, "sidecar"),
	}
	e := DarwinEnvFrom(vars, home)
	if !strings.HasPrefix(e.NpmBin(), home) {
		t.Fatalf("the fixture's npm prefix %s is outside its temp home", e.NpmBin())
	}
	var stderr bytes.Buffer
	e.Stderr = &stderr
	if err := GenerateDarwinBootstrapScript(e); err != nil {
		t.Fatal(err)
	}
	script, err := os.ReadFile(DarwinBootstrapScriptPath(e.DarwinSidecar()))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(script), "_yolo_ready "+readyBin) {
		t.Errorf("the macos-user bootstrap does not carry the readiness call its confined stage runs")
	}
	if strings.Contains(stderr.String(), "macos-user does not install") {
		t.Errorf("the bootstrap still reports deferred program readiness:\n%s", stderr.String())
	}
}

func TestMacosUserReadinessAdmissionFailsTowardTheConfinedStage(t *testing.T) {
	home := t.TempDir()
	workspace := filepath.Join(home, "workspace-b")
	physicalHome := filepath.Join(workspace, ".yolo", "home")
	vars := map[string]string{
		"HOME":                  home,
		"YOLO_PACK_ROOT":        stageFloorPacks(t, map[string]string{readyPack: readyManifest}),
		"YOLO_DARWIN_WORKSPACE": workspace,
		DarwinLoginPathEnv:      "/usr/bin:/bin",
	}
	missing, err := MissingProgramReadiness(vars, home, workspace, physicalHome)
	if err != nil {
		t.Fatal(err)
	}
	if len(missing) != 1 || !strings.Contains(missing[0], readyBin) {
		t.Fatalf("missing programs = %v, want the selected absent program", missing)
	}

	writeTestFile(t, filepath.Join(physicalHome, "npm-global", "bin", readyBin), "#!/bin/sh\n")
	if err := os.Chmod(filepath.Join(physicalHome, "npm-global", "bin", readyBin), 0o755); err != nil {
		t.Fatal(err)
	}
	missing, err = MissingProgramReadiness(vars, home, workspace, physicalHome)
	if err != nil {
		t.Fatal(err)
	}
	if len(missing) != 0 {
		t.Errorf("host could prove the program present but readiness still needs a stage: %v", missing)
	}
}

func TestMacosUserReadinessAdmissionUsesConfiguredNpmPrefix(t *testing.T) {
	home := t.TempDir()
	workspace := filepath.Join(home, "workspace")
	physicalHome := filepath.Join(workspace, ".yolo", "home")
	prefix := filepath.Join(t.TempDir(), "custom-prefix")
	bin := filepath.Join(prefix, "bin", readyBin)
	writeTestFile(t, bin, "#!/bin/sh\n")
	if err := os.Chmod(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	missing, err := MissingProgramReadiness(map[string]string{
		"HOME":              home,
		"YOLO_PACK_ROOT":    stageFloorPacks(t, map[string]string{readyPack: readyManifest}),
		"NPM_CONFIG_PREFIX": prefix,
		DarwinLoginPathEnv:  "/usr/bin:/bin",
	}, home, workspace, physicalHome)
	if err != nil {
		t.Fatal(err)
	}
	if len(missing) != 0 {
		t.Fatalf("the host ignored the configured NPM_CONFIG_PREFIX %s: %v", prefix, missing)
	}
}

func TestMacosUserReadinessAdmissionTreatsUnreadablePacksAsUnknown(t *testing.T) {
	root := t.TempDir()
	broken := filepath.Join(root, "broken-pack")
	if err := os.MkdirAll(broken, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(broken, "pack.json"), []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	missing, err := MissingProgramReadiness(map[string]string{
		"YOLO_PACK_ROOT": root,
	}, t.TempDir(), t.TempDir(), t.TempDir())
	if err == nil {
		t.Fatalf("unreadable staged packs were treated as ready: missing=%v", missing)
	}
}

// --- lanes ----------------------------------------------------------------------------------

func laneKinds(kinds ...string) []readyProgram {
	var out []readyProgram
	for i, k := range kinds {
		var inst packdecl.Install
		inst.Kind, inst.Bin = k, string(rune('a'+i))
		out = append(out, readyProgram{Bin: inst.Bin, inst: inst})
	}
	return out
}

// npm programs share one lane, native programs share one, and each source or brew program has
// its own: no two lanes share an install prefix or an update lock.
func TestReadyLanesPartitionByInstallPrefix(t *testing.T) {
	got := readyLanes(laneKinds("npm", "native", "npm", packdecl.InstallKindSource, packdecl.InstallKindBrew, "native", packdecl.InstallKindSource))
	want := [][]int{{0, 2}, {1, 5}, {3}, {4}, {6}}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("lanes = %v, want %v", got, want)
	}
}

// harness runs readinessChecks' output against the production _yolo_ready functions (sliced out
// of the bootstrap template) and fake launchers, and returns the stage's stderr/stdout, the
// failure summary the stage would have refused with, and the perf log.
func (h readyHome) harness(t *testing.T, launchers map[string]string, extraEnv ...string) (out, failed, perf string) {
	t.Helper()
	cut := func(from, to string) string {
		i := strings.Index(bootstrapTemplate, from)
		j := strings.Index(bootstrapTemplate, to)
		if i < 0 || j < i {
			t.Fatalf("bootstrap template lost %q..%q", from, to)
		}
		return bootstrapTemplate[i:j]
	}
	marks := filepath.Join(h.e.Home, "marks")
	if err := os.MkdirAll(marks, 0o755); err != nil {
		t.Fatal(err)
	}
	for bin, body := range launchers {
		writeTestFile(t, filepath.Join(h.e.LaunchDir(), bin), "#!/bin/bash\n"+body)
		if err := os.Chmod(filepath.Join(h.e.LaunchDir(), bin), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	perfPath := filepath.Join(h.e.Home, "provision-perf.log")
	script := "_YOLO_LAUNCH_DIR=" + shquote.Quote(h.e.LaunchDir()) + "\n_yolo_phase_perf() { :; }\n" +
		cut("_yolo_now_ms() {", "# Initialize the font cache") +
		cut("_yolo_ready_failed=\"\"", "__YOLO_PROGRAM_READINESS__") +
		readinessChecks(h.e) + "\nprintf 'FAILED<%s>' \"$_yolo_ready_failed\"\n"
	cmd := exec.Command("bash", "-c", script)
	cmd.Env = append([]string{"HOME=" + h.e.Home, "PATH=/bin:/usr/bin", "TMPDIR=" + os.TempDir(),
		"MARKS=" + marks, "YOLO_PROVISION_PERF_LOG=" + perfPath}, extraEnv...)
	o, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("harness failed: %v\n%s\n--- script\n%s", err, o, script)
	}
	b, _ := os.ReadFile(perfPath)
	s := string(o)
	i := strings.LastIndex(s, "FAILED<")
	return s[:i], strings.TrimSuffix(s[i+len("FAILED<"):], ">"), string(b)
}

const twoLaneManifest = `{"name": "lanes", "contributes": [
	{"kind": "program", "bin": "alpha", "via": "npm", "package": "alpha"},
	{"kind": "program", "bin": "beta", "via": "npm", "package": "beta"},
	{"kind": "program", "bin": "gamma", "via": "installer", "url": "https://example.invalid/i.sh"}]}`

// barrier is a launcher body: create my marker, then wait (to a generous hang guard, never as
// the pass condition) for the other's.
func barrier(me, other string) string {
	return `touch "$MARKS/` + me + `"; n=0; while [ ! -e "$MARKS/` + other + `" ]; do
  n=$((n+1)); [ "$n" -lt 6000 ] || { echo "no overlap with ` + other + `"; exit 3; }; sleep 0.005
done; echo "` + me + ` saw ` + other + `"; exit 0
`
}

// Distinct lanes run CONCURRENTLY: each launcher finishes only once the other has started, which
// a serial run can never satisfy. Output replays in declaration order and each program has a
// launcher_install perf line.
func TestDistinctReadinessLanesRunConcurrently(t *testing.T) {
	h := newReadyHome(t, map[string]string{"lanes": twoLaneManifest}, nil)
	out, failed, perf := h.harness(t, map[string]string{
		"alpha": barrier("alpha", "gamma"),
		"beta":  "echo beta-ran\nexit 0\n",
		"gamma": barrier("gamma", "alpha"),
	})
	if failed != "" {
		t.Errorf("lanes failed (a serial run would hang on the barrier): %q\n%s", failed, out)
	}
	a, b, g := strings.Index(out, "alpha saw gamma"), strings.Index(out, "beta-ran"), strings.Index(out, "gamma saw alpha")
	if a < 0 || b < 0 || g < 0 || !(a < b && b < g) {
		t.Errorf("output is not replayed in declaration order (alpha, beta, gamma):\n%s", out)
	}
	for _, bin := range []string{"alpha", "beta", "gamma"} {
		found := false
		for _, l := range strings.Split(perf, "\n") {
			f := strings.Split(l, "\t")
			if len(f) == 4 && f[0] == "launcher_install" && f[1] == bin && f[3] == "0" {
				if _, err := strconv.Atoi(f[2]); err != nil {
					t.Errorf("%s duration %q", bin, f[2])
				}
				found = true
			}
		}
		if !found {
			t.Errorf("no launcher_install line for %s in:\n%s", bin, perf)
		}
	}
}

// Programs in one lane (a shared npm prefix) never overlap, and run in declaration order.
func TestAProgramsLaneSerializesProgramsSharingAPrefix(t *testing.T) {
	h := newReadyHome(t, map[string]string{"lanes": twoLaneManifest}, nil)
	out, failed, _ := h.harness(t, map[string]string{
		"alpha": `touch "$MARKS/alpha.running"; echo "alpha-start"; touch "$MARKS/alpha.done"; rm -f "$MARKS/alpha.running"; exit 0` + "\n",
		"beta":  `if [ -e "$MARKS/alpha.running" ] || [ ! -e "$MARKS/alpha.done" ]; then echo "beta-overlapped"; exit 1; fi; echo beta-after-alpha; exit 0` + "\n",
		"gamma": "exit 0\n",
	})
	if failed != "" || strings.Contains(out, "beta-overlapped") || !strings.Contains(out, "beta-after-alpha") {
		t.Errorf("npm programs sharing a prefix overlapped or ran out of order: failed=%q\n%s", failed, out)
	}
}

// Failure summaries aggregate in declaration order even when a later lane fails first.
func TestParallelReadinessAggregatesFailuresInDeclarationOrder(t *testing.T) {
	h := newReadyHome(t, map[string]string{"lanes": twoLaneManifest}, nil)
	out, failed, perf := h.harness(t, map[string]string{
		// alpha fails only after gamma has failed and finished, so gamma finishes FIRST.
		"alpha": `n=0; while [ ! -e "$MARKS/gamma.done" ]; do n=$((n+1)); [ "$n" -lt 6000 ] || exit 3; sleep 0.005; done; echo "install failed: alpha-reason"; exit 1` + "\n",
		"beta":  "exit 0\n",
		"gamma": `echo "install failed: gamma-reason"; touch "$MARKS/gamma.done"; exit 2` + "\n",
	})
	ia, ig := strings.Index(failed, "program alpha"), strings.Index(failed, "program gamma")
	if ia < 0 || ig < 0 || ia > ig {
		t.Errorf("failure summary not in declaration order:\n%s", failed)
	}
	if !strings.Contains(failed, "its install exited 1") || !strings.Contains(failed, "its install exited 2") ||
		!strings.Contains(failed, "alpha-reason") || !strings.Contains(failed, "gamma-reason") {
		t.Errorf("failure summary lost a status or reason:\n%s", failed)
	}
	if strings.Index(out, "alpha-reason") > strings.Index(out, "gamma-reason") {
		t.Errorf("failed output not replayed in declaration order:\n%s", out)
	}
	if !strings.Contains(perf, "launcher_install\talpha\t") || !strings.Contains(perf, "\t1\n") || !strings.Contains(perf, "\t2\n") {
		t.Errorf("perf lines lost the failing statuses:\n%s", perf)
	}
}

// YOLO_SERIAL_PROVISION=1 renders the plain sequential calls, and so does a single lane.
// readiness_scheduler_test.go exercises the cap and completion-driven scheduling through BootstrapScript.
func TestReadinessLanesHonorTheSerialSwitch(t *testing.T) {
	serial := newReadyHome(t, map[string]string{"lanes": twoLaneManifest}, map[string]string{SerialProvisionEnv: "1"})
	if got := readinessChecks(serial.e); strings.Contains(got, "_lane") || strings.Count(got, "\n_yolo_ready ")+1 != 3 {
		t.Errorf("%s=1 did not render plain sequential calls:\n%s", SerialProvisionEnv, got)
	}
	one := newReadyHome(t, map[string]string{readyPack: readyManifest}, nil)
	if got := readinessChecks(one.e); strings.Contains(got, "_lane") {
		t.Errorf("a single lane must have no subshell overhead:\n%s", got)
	}
}

// In workspace-home mode (Home == Sidecar) the account home is the workspace, so a link in the
// middle of a program path is followed and a link at the program's own path is left unresolved.
// Anywhere else the account home's links still name the previous workspace and stay refused.
func TestResolveIncomingLayoutPathLinksBelowHome(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	real := filepath.Join(home, "real")
	if err := os.MkdirAll(filepath.Join(real, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(real, "bin", "tool"), []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("real", filepath.Join(home, "mid")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../real/bin/tool", filepath.Join(real, "bin", "tool-link")); err != nil {
		t.Fatal(err)
	}
	mid := filepath.Join(home, "mid", "bin", "tool")
	final := filepath.Join(real, "bin", "tool-link")

	ws := DarwinHomeLayout{Home: home, Sidecar: home}
	got, err := resolveIncomingLayoutPath(home, mid, ws)
	if err != nil || got != filepath.Join(real, "bin", "tool") {
		t.Fatalf("workspace-home mid-path link: got %q, %v", got, err)
	}
	if got, err := resolveIncomingLayoutPath(home, final, ws); err != nil || got != final {
		t.Fatalf("workspace-home final link: got %q, %v; want the path unresolved", got, err)
	}

	sidecar := DarwinHomeLayout{Home: home, Sidecar: filepath.Join(home, "elsewhere")}
	if _, err := resolveIncomingLayoutPath(home, mid, sidecar); err == nil {
		t.Fatal("a mid-path account-home link was accepted outside workspace-home mode")
	}
	if _, err := resolveIncomingLayoutPath(home, final, sidecar); err == nil {
		t.Fatal("a final account-home link was accepted outside workspace-home mode")
	}
}

func TestReadinessHostBuildFailuresDoNotPromiseAnInJailInstall(t *testing.T) {
	for _, mixed := range []bool{false, true} {
		for _, allow := range []bool{false, true} {
			t.Run(fmt.Sprintf("mixed=%v/allow=%v", mixed, allow), func(t *testing.T) {
				root := forkPackTree(t)
				if mixed {
					writeTestFile(t, filepath.Join(root, readyPack, "pack.json"), readyManifest)
				}
				invocation := shquote.Join([]string{"my-yolo", "-p", "profile with spaces", "--", "bash", "-lc", "echo '$HOME'; echo \"hi\""})
				vars := map[string]string{"YOLO_PACK_ROOT": root, ForkBuildsEnv: `{"pi":{"reason":"pack pi-matt's build failed on the host — its log: /host/build.log — retry: yolo pack build pi-matt on the host"}}`, paths.LaunchInvocationEnv: invocation}
				if allow {
					vars[paths.AllowMissingProgramsEnv] = "1"
				}
				h := newReadyHome(t, nil, vars)
				rc, out, _ := h.run(t, "FAKE_NPM_OFFLINE=1")
				wantRC := provision.RefusedStatus
				if allow {
					wantRC = 0
				}
				if rc != wantRC {
					t.Fatalf("rc=%d want %d: %s", rc, wantRC, out)
				}
				for _, forbidden := range []string{"The full install output is above", "without the program, which then installs", "Each one installs the first time"} {
					if strings.Contains(out, forbidden) {
						t.Errorf("host build refusal promises %q: %s", forbidden, out)
					}
				}
				if !strings.Contains(out, "/host/build.log") || !strings.Contains(out, "yolo pack build pi-matt") {
					t.Errorf("host repair detail lost: %s", out)
				}
				if !allow && strings.Contains(out, "installs need the network") != mixed {
					t.Errorf("network hint must apply only to failed in-jail installs: %s", out)
				}
				if !allow && !strings.Contains(out, "\n          "+paths.AllowMissingProgramsEnv+"=1 "+invocation+"\n") {
					t.Errorf("missing exact copyable retry: %s", out)
				}
			})
		}
	}
}

func TestServiceRefusalsUseTheHostInvocation(t *testing.T) {
	invocation := shquote.Join([]string{"custom-yolo", "--", "bash", "-c", "echo 'a b'"})
	e := NewEnv(map[string]string{paths.LaunchInvocationEnv: invocation})
	var out bytes.Buffer
	e.Stderr = &out
	reportUnusableServices(e, dispositionRequested, []string{"fixture"})
	want := paths.AllowUnreachableServicesEnv + "=1 " + invocation
	if !strings.Contains(out.String(), want) {
		t.Fatalf("reachability retry lost invocation: %s", &out)
	}
	e.refuseService("fixture failed", true)
	if err := genFailuresError(e); err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("boot refusal lost invocation: %v", err)
	}
}

// TestLaunchInvocationReadsTheMountedFileWhenTheEnvIsUnset: a container gets the launch invocation
// as the read-only file the launcher mounts at the jail home, never as YOLO_LAUNCH_INVOCATION (which
// `podman inspect` would show); the variable still wins where a host sets it (macOS, tests).
func TestLaunchInvocationReadsTheMountedFileWhenTheEnvIsUnset(t *testing.T) {
	invocation := shquote.Join([]string{"my-yolo", "--with-credentials", "zai"})
	home := t.TempDir()
	writeTestFile(t, filepath.Join(home, paths.LaunchInvocationFileName), invocation)

	if got := launchInvocation(NewEnv(map[string]string{"JAIL_HOME": home})); got != invocation {
		t.Errorf("launchInvocation from the mounted file = %q, want %q", got, invocation)
	}
	if got := launchInvocation(NewEnv(map[string]string{"JAIL_HOME": home, paths.LaunchInvocationEnv: "env-yolo"})); got != "env-yolo" {
		t.Errorf("the variable must win over the file, got %q", got)
	}
	if got := launchInvocation(NewEnv(map[string]string{"JAIL_HOME": t.TempDir()})); got != "yolo" {
		t.Errorf("no file and no variable must fall back to yolo, got %q", got)
	}
}
