package provision

import (
	"github.com/mschulkind-oss/yolo-jail/internal/testutil"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// The container's stage and macos-user's are two different subsets of the same six steps,
// run by two packages that cannot import each other. These tests pin the properties that
// have to hold for BOTH, because the alternative is each backend asserting its own copy
// and the two drifting apart in the one place nothing compares them.

// The FailedMarker is a cross-process contract with a reader in another package and a
// third reader that is PROSE shipped to every agent. A rename that kept both sides of the
// Go contract compiling would still invalidate the skill text, so the literal is pinned.
func TestFailedMarkerIsTheLiteralTheSkillAndTheBriefingLookFor(t *testing.T) {
	if FailedMarker != "PROVISIONING FAILED" {
		t.Fatalf("FailedMarker = %q. Two readers outside Go depend on this exact string: "+
			"jailcontent.ReadProvisioningFailed greps the startup log for it to decide "+
			"whether the briefing shows its banner, and the built-in diagnosing-the-jail "+
			"skill tells every agent to look for it. Renaming it makes a failed provision "+
			"report as healthy.", FailedMarker)
	}
}

// The marker has to reach the LOG, not only the console: the console line scrolls away
// and the log is what the next launch's briefing reads.
func TestScriptWritesTheMarkerIntoTheLog(t *testing.T) {
	s := Script(StartupLog("/ws"), Setup("false"), true)
	idx := strings.Index(s, FailedMarker)
	if idx < 0 {
		t.Fatal("the script never emits the marker")
	}
	if !strings.Contains(s[idx:], "| yolo internal log-append /ws startup.log") {
		t.Errorf("the marker is printed but not appended to the log:\n%s", s[idx:])
	}
}

// A FAILED STAGE THAT NOBODY VETOED MUST NOT ABORT THE LAUNCH. Apart from a step that
// REFUSES (RefusedStatus, TestARefusingStepStopsTheLaunchBeforeTheTarget), the only path out
// with a non-zero status is the interactive `n` answer; a non-interactive run (no tty) has
// nobody to ask, and a jail whose tools did not install is still a jail the user asked
// for — the record is in the log.
func TestOnlyAnExplicitNoPropagatesAFailure(t *testing.T) {
	s := Script(StartupLog("/ws"), Setup("false"), true)
	if !strings.Contains(s, `if [ -t 0 ]`) {
		t.Error("the prompt is not gated on a tty, so a non-interactive launch would block " +
			"or abort on a failed stage")
	}
	if !strings.Contains(s, `case "$_ans" in [nN]*) exit `+strconv.Itoa(StageAbortedStatus)+`;; esac`) {
		t.Error("the only exit path is no longer the explicit `n` answer")
	}
}

// The stage's own exit status has to survive the pipe into tee, or a failure is invisible:
// the pipeline's status is tee's, which is 0 whenever tee could write.
func TestTheStagesStatusIsReadThroughPIPESTATUS(t *testing.T) {
	s := Script(StartupLog("/ws"), Setup("false"), true)
	if !strings.Contains(s, `_pstatus=("${PIPESTATUS[@]}"); _prc="${_pstatus[0]}"`) {
		t.Error("the script reads the pipeline's status rather than the stage's; a failed " +
			"stage would report success because tee succeeded")
	}
}

// A workspace path is arbitrary on macos-user, where the container's was the fixed
// /workspace bind — so the path reaches the script in two places with two different
// quoting rules: single-quoted as a redirect target, and inside a DOUBLE-quoted printf
// format where a `$` would be expanded and a `"` would end the string early.
//
// ⚠ ASSERTED BY PARSING IT, not by grepping for escapes. A substring test over the
// composed string is the shape that reads plausible and checks nothing: the raw path
// appears LEGITIMATELY inside the single-quoted redirects, so "the raw path is absent"
// fails on a correct script, and "the escaped form is present" passes on one that is
// escaped in the safe position and raw in the dangerous one. `bash -n` is the only
// assertion here that distinguishes those.
func TestAnAwkwardWorkspacePathCannotBreakTheScript(t *testing.T) {
	for _, ws := range []string{
		`/Users/Shared/a"b$c`,
		`/Users/Shared/it's a repo`,
		"/Users/Shared/`whoami`",
		`/Users/Shared/back\slash`,
	} {
		assertParses(t, Script(StartupLog(ws), Setup(StepRunBootstrapAt(ws+"/.yolo/home/yolo-bootstrap.sh")), true))
	}
}

// And the shapes both backends really emit, parsed the same way: a syntax error here is
// a launch that dies before it provisions anything.
func TestBothBackendsComposeParseableScripts(t *testing.T) {
	for _, color := range []bool{true, false} {
		assertParses(t, Script(StartupLog("/workspace"), SetupBypassingShims(
			StepPruneStore, StepAnnounceMiseInstall(color), StepMiseInstall,
			StepAnnounceBootstrap(color), StepRunBootstrap, StepRunVenvPrecreate), color))
		assertParses(t, Script(StartupLog("/Users/Shared/yolo/proj"), Setup(
			StepAnnounceMiseInstall(color), StepMiseInstall, StepAnnounceBootstrap(color),
			StepRunBootstrapAt("/Users/Shared/yolo/proj/.yolo/home/yolo-bootstrap.sh")), color))
	}
}

func TestStepAnnounceColorsAndDiffersOnlyByANSI(t *testing.T) {
	for _, tc := range []struct {
		name string
		fn   func(bool) string
		want string
	}{
		{"mise install", StepAnnounceMiseInstall, "  ↳ mise install"},
		{"bootstrap", StepAnnounceBootstrap, "  ↳ bootstrap"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			colored := tc.fn(true)
			plain := tc.fn(false)
			if strings.Contains(colored, "'") || strings.Contains(plain, "'") {
				t.Fatalf("announce step must contain no single quote so sh -c '...' stays valid: %q / %q", colored, plain)
			}
			assertParses(t, StageBypassingShims([]string{colored}, []string{colored}))
			assertParses(t, StageBypassingShims([]string{plain}, []string{plain}))
			assertParses(t, SetupBypassingShims(colored))
			assertParses(t, SetupBypassingShims(plain))
			stripped := strings.ReplaceAll(strings.ReplaceAll(colored, `\033[1;36m`, ""), `\033[0m`, "")
			if stripped != plain {
				t.Errorf("colored without ANSI = %q, want %q", stripped, plain)
			}
			if !strings.Contains(colored, `\033[1;36m`+tc.want+`\033[0m`) {
				t.Errorf("colored = %q, want bold cyan %q", colored, tc.want)
			}
			if !strings.Contains(plain, `"`+tc.want+`\n"`) || strings.Contains(plain, `\033`) {
				t.Errorf("plain = %q, want uncolored %q", plain, tc.want)
			}
		})
	}
}

// assertParses runs `bash -n` over a composed script. Skipped where bash is absent —
// this is a parse check, and a machine without bash is not evidence either way.
func assertParses(t *testing.T, script string) {
	t.Helper()
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash on PATH; the parse check needs one")
	}
	path := filepath.Join(t.TempDir(), "stage.sh")
	if err := os.WriteFile(path, []byte(script+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(bash, "-n", path).CombinedOutput()
	if err != nil {
		t.Errorf("the composed stage script does not parse: %v\n%s\n--- script ---\n%s",
			err, out, script)
	}
}

// And the SAFE path — every container path, and every sane Mac one — must pass through
// untouched, which is what lets the container's golden stay byte-identical across the
// move of these bytes into this package.
func TestSafePathsAreUnchanged(t *testing.T) {
	if got := StartupLog("/workspace"); got != "/workspace/.yolo/logs/startup.log" {
		t.Fatalf("StartupLog = %q", got)
	}
	if got := dquoteEscape("/workspace/.yolo/logs/startup.log"); got != "/workspace/.yolo/logs/startup.log" {
		t.Errorf("a safe path was rewritten: %q", got)
	}
}

// StepRunBootstrapAt is how a backend with no bind names the script. A path with a quote
// in it must not be able to close the command.
func TestBootstrapStepQuotesItsPath(t *testing.T) {
	if got := StepRunBootstrapAt("/ws/.yolo/home/yolo-bootstrap.sh"); !strings.Contains(got, "{ /ws/.yolo/home/yolo-bootstrap.sh >&2; }") {
		t.Errorf("a safe path was quoted unnecessarily: %q", got)
	}
	got := StepRunBootstrapAt(`/ws/a'b/yolo-bootstrap.sh`)
	if strings.Contains(got, "{ /ws/a'b") {
		t.Errorf("an unquoted path with a single quote in it: %q", got)
	}
}

// The shim bypass is not cosmetic: the generated bootstrap script uses `find` and `grep`,
// and a jail that selects the guardrails pack refuses both with exit 127.
func TestSetupBypassingShimsActuallyBypasses(t *testing.T) {
	if !strings.HasPrefix(SetupBypassingShims("true"), "YOLO_BYPASS_SHIMS=1 sh -c '") {
		t.Error("the container's stage no longer bypasses the blocked-tool shims")
	}
}

// runStage runs Script(setup) followed by a TARGET line in one shell, which is equivalent to
// the way a container's first session runs them (the stage in a shell of its own, then the
// command only when the stage exited 0: run.buildProvisionStage and entrypoint/jailmain.go),
// because Script `exit`s on everything the entrypoint treats as a refusal, with the log in a temp dir and
// stdin wired to `stdin` (nil = /dev/null, the non-interactive shape). It returns the exit
// status, stdout, stderr and the log.
func runStage(t *testing.T, setup string, stdin *os.File) (rc int, stdout, stderr, log string) {
	return runStageColor(t, setup, stdin, true)
}

// runStageColor is runStage with the console line's color decided by the caller.
func runStageColor(t *testing.T, setup string, stdin *os.File, color bool) (rc int, stdout, stderr, log string) {
	t.Helper()
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash on PATH; the stage script is bash")
	}
	logPath := StartupLog(t.TempDir())
	if err := os.MkdirAll(filepath.Dir(logPath), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bash, "-c", Script(logPath, setup, color)+"; echo TARGET-REACHED")
	cmd.Env = append(os.Environ(), "PATH="+testutil.YoloBinaryDir(t)+":"+os.Getenv("PATH"))
	if stdin != nil {
		cmd.Stdin = stdin
	}
	var out, errb strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &errb
	err = cmd.Run()
	if ee, ok := err.(*exec.ExitError); ok {
		rc = ee.ExitCode()
	} else if err != nil {
		t.Fatalf("the stage script could not be run: %v", err)
	}
	body, _ := os.ReadFile(logPath)
	return rc, out.String(), errb.String(), string(body)
}

// THE REFUSAL (docs/reference/agent-program-runtimes.md OQ-AR3): a step exiting RefusedStatus stops the
// composed command before the target, with that status — and without anyone at a terminal
// to ask, which is the case the old "only `n` propagates" wrapper waved through.
func TestARefusingStepStopsTheLaunchBeforeTheTarget(t *testing.T) {
	rc, stdout, stderr, log := runStage(t, Setup("echo installing >&2", "exit "+strconv.Itoa(RefusedStatus)), nil)
	if rc != StageRefusedStatus {
		t.Errorf("rc = %d, want StageRefusedStatus (%d) from wrapper — the caller (the container's "+
			"exit, macos-user's orchestrator) reads the refusal from it", rc, StageRefusedStatus)
	}
	if strings.Contains(stdout, "TARGET-REACHED") {
		t.Errorf("the target ran after a step refused the launch — the jail started unready:\n%s", stdout)
	}
	// The record is still written: a refusal IS a failed provision, and macos-user's
	// orchestrator tells "ran" from "never started" by the marker's presence.
	if !strings.Contains(log, FailedMarker) {
		t.Errorf("the refusal left no %q in the log:\n%s", FailedMarker, log)
	}
	if !strings.Contains(stderr, "refused the launch") {
		t.Errorf("the console does not say the launch was refused:\n%s", stderr)
	}
	if strings.Contains(stderr, "continue anyway") {
		t.Errorf("a refusal offered to continue — that prompt is the escape hatch OQ-AR3 ruled out:\n%s", stderr)
	}
}

// EVERY OTHER FAILURE STILL DEGRADES — the vacuity guard for the test above, and the half of
// the change that must not move: a non-interactive failed stage records the failure and the
// target runs, with status 0 from the wrapper.
func TestAnOrdinaryFailureStillReachesTheTarget(t *testing.T) {
	for _, status := range []int{1, 2, 77, 79, 127} {
		rc, stdout, _, log := runStage(t, Setup("exit "+strconv.Itoa(status)), nil)
		if rc != 0 || !strings.Contains(stdout, "TARGET-REACHED") {
			t.Errorf("exit %d: rc = %d, target reached = %v — an ordinary failed step must keep "+
				"degrading, only RefusedStatus refuses", status, rc, strings.Contains(stdout, "TARGET-REACHED"))
		}
		if !strings.Contains(log, FailedMarker) {
			t.Errorf("exit %d: the failure was not recorded in the log:\n%s", status, log)
		}
	}
	// And a clean stage is silent.
	rc, stdout, _, log := runStage(t, Setup("true"), nil)
	if rc != 0 || !strings.Contains(stdout, "TARGET-REACHED") || strings.Contains(log, FailedMarker) {
		t.Errorf("a clean stage: rc %d, stdout %q, log %q", rc, stdout, log)
	}
}

// THE STATUS IS SPELLED ONCE. The literal 78 must reach the script from the constant, or a
// renumbering would leave the wrapper testing for a status nothing produces any more.
func TestTheRefusalTestReadsTheConstant(t *testing.T) {
	s := Script(StartupLog("/ws"), Setup("true"), true)
	if !strings.Contains(s, `[ "$_prc" -eq `+strconv.Itoa(RefusedStatus)+` ]`) {
		t.Errorf("the wrapper does not test for RefusedStatus (%d):\n%s", RefusedStatus, s)
	}
	// Before the prompt, so a terminal cannot be offered the hatch: asserted behaviorally at
	// a real pty in provision_tty_linux_test.go, and structurally here for every GOOS.
	refuse := strings.Index(s, "-eq "+strconv.Itoa(RefusedStatus))
	prompt := strings.Index(s, "[ -t 0 ]")
	if refuse < 0 || prompt < 0 || refuse > prompt {
		t.Errorf("the refusal must be decided before the tty prompt (refusal at %d, prompt at %d)", refuse, prompt)
	}
}

// TestTheConsoleLineHonorsColor runs a FAILING stage both ways. With color the
// console line is red; without it — the NO_COLOR half of the one gate, decided by
// each backend's caller — it carries no escape at all, and the words, the marker in
// the log and the exit behavior are exactly the colored stage's.
//
// MUTATION: ignore `color` in Script and the plain run fails.
func TestTheConsoleLineHonorsColor(t *testing.T) {
	_, _, colored, _ := runStageColor(t, "false", nil, true)
	if !strings.Contains(colored, "\x1b[1;31m") {
		t.Fatalf("control: the colored failure line is not red:\n%q", colored)
	}
	rc, stdout, plain, log := runStageColor(t, "false", nil, false)
	if strings.Contains(plain, "\x1b[") {
		t.Errorf("color=false still wrote an escape to the console:\n%q", plain)
	}
	if !strings.Contains(plain, "✗ Provisioning failed (exit 1)") {
		t.Errorf("the plain failure line lost its words:\n%q", plain)
	}
	if !strings.Contains(log, FailedMarker) || rc != 0 || !strings.Contains(stdout, "TARGET-REACHED") {
		t.Errorf("color=false changed more than the escapes: rc %d, stdout %q, log %q", rc, stdout, log)
	}
	if s := Script(StartupLog("/ws"), Setup("false"), false); strings.Contains(s, `\033`) {
		t.Errorf("color=false left an escape in the script:\n%s", s)
	}
}

// StepMiseInstall shows mise's progress only when there is something to install:
// verbose when `mise ls --missing` lists a tool, the old quiet install otherwise, and
// the install's own exit status is the step's on both branches. Run through
// SetupBypassingShims, the container's `sh -c '…'` wrapping, so a quote in the step
// that would break that wrapping fails here too.
func TestMiseInstallIsVerboseOnlyWhenSomethingIsMissing(t *testing.T) {
	for _, tc := range []struct {
		name      string
		missing   bool
		installRC int
		wantArgs  string
		wantRC    int
	}{
		{"warm: nothing missing", false, 0, "install --quiet", 0},
		{"cold: a tool is missing", true, 0, "install", 0},
		{"cold install fails", true, 1, "install", 1},
		{"warm install fails", false, 1, "install --quiet", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			log := filepath.Join(dir, "calls")
			missing := ""
			if tc.missing {
				missing = `echo "jq  1.7.1 (missing)  /ws/mise.toml  1.7.1"`
			}
			fake := "#!/bin/sh\n" +
				`if [ "$1" = ls ]; then ` + missing + "\nexit 0; fi\n" +
				`echo "$*" >> ` + shellWord(log) + "\nexit " + strconv.Itoa(tc.installRC) + "\n"
			if err := os.WriteFile(filepath.Join(dir, "mise"), []byte(fake), 0o755); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("bash", "-c", SetupBypassingShims(StepMiseInstall))
			cmd.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"))
			err := cmd.Run()
			rc := 0
			if ee, ok := err.(*exec.ExitError); ok {
				rc = ee.ExitCode()
			} else if err != nil {
				t.Fatal(err)
			}
			if rc != tc.wantRC {
				t.Errorf("step exit = %d, want %d", rc, tc.wantRC)
			}
			got, _ := os.ReadFile(log)
			if strings.TrimSpace(string(got)) != tc.wantArgs {
				t.Errorf("mise ran %q, want exactly one `mise %s`", strings.TrimSpace(string(got)), tc.wantArgs)
			}
		})
	}
}

// Stage (AR-L4, docs/reference/agent-program-runtimes.md) runs the bootstrap whatever the steps
// before it did, and its status is the one the wrapper needs: the refusal first, then the
// steps' failure, then the bootstrap's own. Run in BOTH shapes, the bare body macos-user runs
// and the container's `sh -c '…'` wrapping, so a quote that breaks the wrapping fails too.
func TestStageRunsTheBootstrapWhateverTheStepsDid(t *testing.T) {
	refused := "(exit " + strconv.Itoa(RefusedStatus) + ")"
	for _, tc := range []struct {
		name             string
		steps, bootstrap string
		wantRC           int
	}{
		{"all succeed", "true", "true", 0},
		{"a step fails, the bootstrap succeeds", "(exit 3)", "true", 3},
		{"a step fails, the bootstrap refuses", "(exit 3)", refused, RefusedStatus},
		{"a step fails, the bootstrap fails too", "(exit 3)", "(exit 4)", 3},
		{"the bootstrap fails", "true", "(exit 4)", 4},
		{"the bootstrap refuses", "true", refused, RefusedStatus},
	} {
		for _, shape := range []struct {
			name string
			body func(steps, bootstrap []string) string
		}{{"bare", Stage}, {"sh -c", StageBypassingShims}} {
			t.Run(tc.name+"/"+shape.name, func(t *testing.T) {
				dir := t.TempDir()
				ran := filepath.Join(dir, "bootstrap-ran")
				body := shape.body([]string{"true", tc.steps},
					[]string{"touch " + shellWord(ran), tc.bootstrap})
				err := exec.Command("bash", "-c", "("+body+")").Run()
				rc := 0
				if ee, ok := err.(*exec.ExitError); ok {
					rc = ee.ExitCode()
				} else if err != nil {
					t.Fatal(err)
				}
				if rc != tc.wantRC {
					t.Errorf("stage exit = %d, want %d:\n%s", rc, tc.wantRC, body)
				}
				if _, err := os.Stat(ran); err != nil {
					t.Errorf("the bootstrap did not run: %v\n%s", err, body)
				}
			})
		}
	}
}

// And the steps before the bootstrap stay joined with && among themselves: a failing step
// still skips the ones after it (on the container, a failed `mise install` still skips the
// venv step).
func TestStageKeepsTheStepsBeforeTheBootstrapJoined(t *testing.T) {
	dir := t.TempDir()
	after := filepath.Join(dir, "after")
	body := Stage([]string{"false", "touch " + shellWord(after)}, []string{"true"})
	_ = exec.Command("bash", "-c", "("+body+")").Run()
	if _, err := os.Stat(after); err == nil {
		t.Errorf("a step after a failing one ran; only the bootstrap stops depending on them:\n%s", body)
	}
}

// shellWord spells path as ONE double-quoted shell word, so a fixture path holding a space
// stays one argument. Double quotes and not shquote's single ones, because a stage body must
// carry no single quote: the container wraps it in `sh -c '…'` (bypassingShims), and these
// tests run it in that shape too.
func shellWord(path string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, `$`, `\$`, "`", "\\`").Replace(path) + `"`
}

// The generated shell hands `yolo internal log-append` the workspace, which it recovers from the
// log's path; a StartupLog that moved the log without startupLogWorkspace following it would
// send every provisioning line to the wrong directory.
func TestStartupLogWorkspaceInvertsStartupLog(t *testing.T) {
	for _, ws := range []string{"/workspace", "/Users/Shared/yolo/proj"} {
		if got := startupLogWorkspace(StartupLog(ws)); got != ws {
			t.Errorf("startupLogWorkspace(StartupLog(%q)) = %q", ws, got)
		}
		if s := Script(StartupLog(ws), Setup("true"), false); !strings.Contains(s, "yolo internal log-append "+ws+" startup.log") {
			t.Errorf("the script does not append to %s's log:\n%s", ws, s)
		}
	}
}

func fakeYoloDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	script := `#!/bin/sh
if [ "$1" != "internal" ] || [ "$2" != "log-append" ]; then
	exit 2
fi
ws="$3"
name="$4"
mode="$5"
log="$ws/.yolo/logs/$name"
case "$mode" in
--reset)
	if [ "${FAKE_YOLO_FAIL_RESET:-0}" != "0" ]; then
		exit "${FAKE_YOLO_FAIL_RESET}"
	fi
	mkdir -p "$(dirname "$log")" && cat > "$log"
	;;
--tee)
	if [ "${FAKE_YOLO_FAIL_TEE:-0}" != "0" ]; then
		exit "${FAKE_YOLO_FAIL_TEE}"
	fi
	tee -a "$log"
	;;
*)
	if [ "${FAKE_YOLO_FAIL_APPEND:-0}" != "0" ]; then
		exit "${FAKE_YOLO_FAIL_APPEND}"
	fi
	cat >> "$log"
	;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "yolo"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func runStageWithFakeYolo(t *testing.T, setup string, stdin *os.File, extraEnv ...string) (rc int, stdout, stderr, log string) {
	t.Helper()
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash on PATH; the stage script is bash")
	}
	logPath := StartupLog(t.TempDir())
	if err := os.MkdirAll(filepath.Dir(logPath), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bash, "-c", Script(logPath, setup, false)+"; echo TARGET-REACHED")
	cmd.Env = append(os.Environ(), "PATH="+fakeYoloDir(t)+":"+os.Getenv("PATH"))
	cmd.Env = append(cmd.Env, extraEnv...)
	if stdin != nil {
		cmd.Stdin = stdin
	}
	var out, errb strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &errb
	err = cmd.Run()
	if ee, ok := err.(*exec.ExitError); ok {
		rc = ee.ExitCode()
	} else if err != nil {
		t.Fatalf("the stage script could not be run: %v", err)
	}
	body, _ := os.ReadFile(logPath)
	return rc, out.String(), errb.String(), string(body)
}

func TestInterruptedWriterWithFailedSetupAndWritableLog(t *testing.T) {
	rc, stdout, stderr, log := runStageWithFakeYolo(t, Setup("exit 141"), nil, "FAKE_YOLO_FAIL_TEE=1")
	if rc != StageInterruptedStatus {
		t.Errorf("rc = %d, want StageInterruptedStatus (%d); stderr:\n%s", rc, StageInterruptedStatus, stderr)
	}
	if strings.Contains(stdout, "TARGET-REACHED") {
		t.Errorf("the target ran after an interrupted provisioning stage:\n%s", stdout)
	}
	if !strings.Contains(stderr, "Provisioning interrupted — run yolo again to continue.") {
		t.Errorf("stderr does not report interrupt with yolo next step:\n%s", stderr)
	}
	for _, forbidden := range []string{"Provisioning log could not be written", "permissions", "disk space"} {
		if strings.Contains(stderr, forbidden) {
			t.Errorf("stderr must not mention %q when the log is writable:\n%s", forbidden, stderr)
		}
	}
	if !strings.Contains(log, FailedMarker) {
		t.Errorf("expected FailedMarker in writable log:\n%s", log)
	}
}

func TestInterruptedWriterWithSucceededSetupAndWritableLog(t *testing.T) {
	rc, stdout, stderr, log := runStageWithFakeYolo(t, Setup("true"), nil, "FAKE_YOLO_FAIL_TEE=143")
	if rc != StageInterruptedStatus {
		t.Errorf("rc = %d, want StageInterruptedStatus (%d); stderr:\n%s", rc, StageInterruptedStatus, stderr)
	}
	if strings.Contains(stdout, "TARGET-REACHED") {
		t.Errorf("the target ran after an interrupted provisioning stage:\n%s", stdout)
	}
	if !strings.Contains(stderr, "Provisioning interrupted — run yolo again to continue.") {
		t.Errorf("stderr does not report interrupt with yolo next step:\n%s", stderr)
	}
	for _, forbidden := range []string{"Provisioning log could not be written", "permissions", "disk space"} {
		if strings.Contains(stderr, forbidden) {
			t.Errorf("stderr must not mention %q when the log is writable:\n%s", forbidden, stderr)
		}
	}
	if strings.Contains(log, FailedMarker) {
		t.Errorf("probe line must not contain FailedMarker when setup succeeded:\n%s", log)
	}
	if !strings.Contains(log, "PROVISIONING INTERRUPTED (writer exit 143)") {
		t.Errorf("expected non-empty interrupt probe line in log:\n%s", log)
	}
}

func TestGenuinelyUnwritableLogStillExitsStageLogFailedStatus(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup string
		env   []string
	}{
		{
			name:  "failed reset",
			setup: Setup("true"),
			env:   []string{"FAKE_YOLO_FAIL_RESET=1"},
		},
		{
			name:  "failed marker append when setup failed",
			setup: Setup("exit 1"),
			env:   []string{"FAKE_YOLO_FAIL_APPEND=1"},
		},
		{
			name:  "failed tee and failed marker append when setup failed",
			setup: Setup("exit 141"),
			env:   []string{"FAKE_YOLO_FAIL_TEE=1", "FAKE_YOLO_FAIL_APPEND=1"},
		},
		{
			name:  "failed tee and failed probe append when setup succeeded",
			setup: Setup("true"),
			env:   []string{"FAKE_YOLO_FAIL_TEE=1", "FAKE_YOLO_FAIL_APPEND=1"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rc, stdout, stderr, _ := runStageWithFakeYolo(t, tc.setup, nil, tc.env...)
			if rc != StageLogFailedStatus {
				t.Errorf("rc = %d, want StageLogFailedStatus (%d); stderr:\n%s", rc, StageLogFailedStatus, stderr)
			}
			if strings.Contains(stdout, "TARGET-REACHED") {
				t.Errorf("the target ran despite an unwritable log:\n%s", stdout)
			}
			if !strings.Contains(stderr, "Provisioning log could not be written") {
				t.Errorf("stderr missing logFailure message:\n%s", stderr)
			}
		})
	}
}

func TestRefusalWinsOverFailingWriterAndUnwritableLog(t *testing.T) {
	rc, stdout, stderr, _ := runStageWithFakeYolo(
		t,
		Setup("exit "+strconv.Itoa(RefusedStatus)),
		nil,
		"FAKE_YOLO_FAIL_TEE=1",
		"FAKE_YOLO_FAIL_APPEND=1",
	)
	if rc != StageRefusedStatus {
		t.Errorf("rc = %d, want StageRefusedStatus (%d); stderr:\n%s", rc, StageRefusedStatus, stderr)
	}
	if strings.Contains(stdout, "TARGET-REACHED") {
		t.Errorf("the target ran after RefusedStatus:\n%s", stdout)
	}
	if !strings.Contains(stderr, "refused the launch") {
		t.Errorf("stderr missing refusal message:\n%s", stderr)
	}
	if strings.Contains(stderr, "Provisioning log could not be written") {
		t.Errorf("refusal must win over logFailure:\n%s", stderr)
	}
}

// Every timed step appends `<phase>\t<program>\t<ms>\t<rc>` to the file Script exports, keeps the
// step's own exit status (the refusal's included), and is inert when the log is unwritable.
func TestTimedStepsAppendPerfLinesAndKeepTheirStatus(t *testing.T) {
	dir := t.TempDir()
	ws := filepath.Join(dir, "ws")
	if err := os.MkdirAll(filepath.Dir(StartupLog(ws)), 0o755); err != nil {
		t.Fatal(err)
	}
	perf := ProvisionPerfLog(ws)
	run := func(body string, env ...string) int {
		cmd := exec.Command("sh", "-c", body)
		cmd.Env = append([]string{"PATH=" + os.Getenv("PATH")}, env...)
		err := cmd.Run()
		if ee, ok := err.(*exec.ExitError); ok {
			return ee.ExitCode()
		}
		if err != nil {
			t.Fatal(err)
		}
		return 0
	}
	if rc := run(TimedStep("mise_install", "-", "true"), PerfLogEnv+"="+perf); rc != 0 {
		t.Fatalf("rc = %d", rc)
	}
	if rc := run(TimedStep("bootstrap", "-", "(exit "+strconv.Itoa(RefusedStatus)+")"), PerfLogEnv+"="+perf); rc != RefusedStatus {
		t.Fatalf("rc = %d, want the refusal status %d to survive the timing", rc, RefusedStatus)
	}
	if rc := run(StepToolSkills("/w", ""), PerfLogEnv+"="+perf); rc != 0 {
		t.Fatalf("tool_skills rc = %d", rc)
	}
	got, err := os.ReadFile(perf)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(got)), "\n")
	if len(lines) != 3 {
		t.Fatalf("want 3 lines, got %q", got)
	}
	for i, want := range []struct{ phase, rc string }{{"mise_install", "0"}, {"bootstrap", "78"}, {"tool_skills", "0"}} {
		f := strings.Split(lines[i], "\t")
		if len(f) != 4 || f[0] != want.phase || f[1] != "-" || f[3] != want.rc {
			t.Errorf("line %d = %q, want %s\t-\t<ms>\t%s", i, lines[i], want.phase, want.rc)
		}
		if _, err := strconv.Atoi(f[2]); err != nil {
			t.Errorf("line %d duration %q is not integer ms", i, f[2])
		}
	}
	// A log that cannot be written never fails the step; without the variable nothing is written.
	if rc := run(TimedStep("mise_install", "-", "true"), PerfLogEnv+"="+filepath.Join(dir, "no", "such", "dir", "x")); rc != 0 {
		t.Errorf("an unwritable perf log failed the step: rc=%d", rc)
	}
	before, _ := os.ReadFile(perf)
	run(TimedStep("mise_install", "-", "true"))
	if after, _ := os.ReadFile(perf); string(after) != string(before) {
		t.Errorf("a step with no %s wrote anyway", PerfLogEnv)
	}
}

// Script is what exports the file's path, beside startup.log, to the whole stage.
func TestScriptExportsThePerfLogBesideTheStartupLog(t *testing.T) {
	ws := "/ws"
	got := Script(StartupLog(ws), Setup("true"), false)
	if !strings.Contains(got, "(export "+PerfLogEnv+"="+ProvisionPerfLog(ws)+"; true)") {
		t.Errorf("Script does not export %s for the stage:\n%s", PerfLogEnv, got)
	}
}
