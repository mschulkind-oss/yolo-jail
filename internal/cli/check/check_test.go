package check

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/reporoot"
	"github.com/mschulkind-oss/yolo-jail/internal/version"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
)

// ansiRe strips SGR sequences so the golden compares the semantic text.
var ansiRe = regexp.MustCompile(`\x1b\[[0-9;]*m`)

func stripANSI(s string) string { return ansiRe.ReplaceAllString(s, "") }

// fakeExec builds an Exec seam that matches on the joined argv (with a prefix
// fallback so "podman info …" matches "podman info") and returns canned
// results; unmatched calls degrade as "not ran" (the missing-binary branch),
// which is the safe default for a golden fixture.
func fakeExec(cases map[string]ExecResult) func([]string, string, []string, time.Duration) ExecResult {
	return func(argv []string, dir string, env []string, timeout time.Duration) ExecResult {
		key := strings.Join(argv, " ")
		if r, ok := cases[key]; ok {
			return r
		}
		// Prefix match on the first two tokens (so "podman info" etc. match).
		for k, r := range cases {
			if strings.HasPrefix(key, k) {
				return r
			}
		}
		return ExecResult{Ran: false}
	}
}

// canonicalTempDir mints t.TempDir() with its symlinks resolved. On macOS
// the temp root sits under /var, a link to /private/var, and production
// code that canonicalizes a path (resource-group mappings, a pack program's
// resolved identity) would otherwise disagree with the fixture's spelling.
func canonicalTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// baseOptions returns Options wired for a deterministic in-jail no-runtime
// fixture: no binaries on PATH, no subprocesses succeed, a fixed clock, and an
// isolated temp workspace/home so filesystem probes are stable.
func baseOptions(t *testing.T, out *bytes.Buffer) Options {
	t.Helper()
	ws := canonicalTempDir(t)
	return Options{
		Build:             false,
		SkipEnsureStorage: true,
		Version:           "9.9.9-test",
		Now:               func() time.Time { return time.Unix(1_700_000_000, 0).UTC() },
		Getenv:            func(k string) string { return "" },
		LookPath:          func(string) (string, bool) { return "", false },
		Exec:              func([]string, string, []string, time.Duration) ExecResult { return ExecResult{Ran: false} },
		Stdout:            out,
		Color:             false,
		// Force the TTY gate open so the Color field alone governs styling over
		// the test buffer (Color=false stays plain; a Color=true case gets ANSI).
		IsTTYStdout:         func() bool { return true },
		IsMacOS:             false,
		Machine:             "x86_64",
		Workspace:           ws,
		RepoRoot:            func() (reporoot.Resolution, bool) { return reporoot.Resolution{}, false },
		PathExists:          func(string) bool { return false },
		readFile:            func(string) ([]byte, error) { return nil, os.ErrNotExist },
		inspectGraphicsPath: func(string, string, string) error { return os.ErrNotExist },
		BuildImage:          func(string, []any) (string, []string) { return "", nil },
		AccessRW:            func(string) bool { return false },
		NodeGID:             func(string) (int, string, bool) { return 0, "", false },
		InUserGroups:        func(int) bool { return false },
	}
}

// normHome replaces the volatile temp $HOME in the output with a stable token
// so the golden is host-independent.
func normHome(s string) string {
	home, _ := os.UserHomeDir()
	if home != "" {
		s = strings.ReplaceAll(s, home, "$HOME")
	}
	return s
}

// TestCheckNoRuntimeGolden pins the ANSI-stripped full output for the
// no-runtime, not-in-jail, no-repo-root host state.
func TestCheckNoRuntimeGolden(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	var out bytes.Buffer
	opts := baseOptions(t, &out)
	// Not in jail; no runtime; repo root unresolved.
	exit := Check(opts)

	got := normHome(stripANSI(out.String()))
	want := noRuntimeGolden
	if got != want {
		t.Errorf("golden mismatch:\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
	// No runtime + no repo root => at least the two FAILs (runtime, repo root),
	// so exit must be 1.
	if exit != 1 {
		t.Errorf("exit = %d, want 1", exit)
	}
}

func TestCheckJSONDisclosesScopeOnAnEarlyFailure(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	var out bytes.Buffer
	opts := baseOptions(t, &out)
	opts.Format = "json"
	if exit := Check(opts); exit != 1 {
		t.Fatalf("Check exit = %d, want 1", exit)
	}
	var report Report
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatalf("unmarshal check report: %v\n%s", err, out.String())
	}
	if report.Scope.Sources != "machine+workspace" || len(report.Scope.NotChecked) != 1 || report.Scope.NotChecked[0].Area != "Disk usage" || len(report.Scope.NotReached) == 0 {
		t.Fatalf("early-failure JSON scope = %+v", report.Scope)
	}
}

// TestCheckVersionLineCarriesTheBuildIdentity pins the Version line a real check prints (no
// injected Version): the build stamp and commit beside the version, and the binary's own
// version beside a YOLO_VERSION override (version.CheckLine), while the JSON report's
// "version" stays the version alone.
func TestCheckVersionLineCarriesTheBuildIdentity(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	for _, override := range []string{"", "9.9.9"} {
		t.Setenv("YOLO_VERSION", override)
		var out bytes.Buffer
		opts := baseOptions(t, &out)
		opts.Version = ""
		Check(opts)
		want := "Version: " + version.CheckLine("")
		if !strings.Contains(stripANSI(out.String()), "\n"+want+"\n") {
			t.Errorf("YOLO_VERSION=%q: no %q line:\n%s", override, want, out.String())
		}
		if !strings.Contains(want, "build stamp ") || !strings.Contains(want, ", commit ") ||
			(override != "" && !strings.Contains(want, "YOLO_VERSION override; binary ")) {
			t.Errorf("YOLO_VERSION=%q: the Version line lacks the build identity: %q", override, want)
		}
	}
}

// TestColorStripsToPlain asserts the golden invariant: the ANSI-styled output,
// stripped of SGR, is byte-identical to the Color=false output. This is what
// lets the golden pin Color=false while the CLI runs Color=true.
func TestColorStripsToPlain(t *testing.T) {
	var plain, colored bytes.Buffer

	// Share one HOME + workspace so the storage-path lines are identical between
	// the two runs; only the Color flag differs.
	home := t.TempDir()
	t.Setenv("HOME", home)
	ws := t.TempDir()

	mk := func(out *bytes.Buffer, color bool) Options {
		o := baseOptions(t, out)
		o.Workspace = ws
		o.Color = color
		return o
	}
	Check(mk(&plain, false))
	Check(mk(&colored, true))

	if got := stripANSI(colored.String()); got != plain.String() {
		t.Errorf("stripped colored output != plain output\n--- stripped ---\n%s\n--- plain ---\n%s", got, plain.String())
	}
	if !strings.Contains(colored.String(), "\x1b[") {
		t.Error("colored output has no ANSI sequences")
	}
}

// TestColorGatedOnTTY is the regression for check's leak to a pipe
// (docs/reference/cli-color.md): Color=true must NOT emit ANSI when Stdout is
// not a terminal (a pipe/redirect), so captured/greppable `yolo check` output
// stays clean. The IsTTYStdout seam reports false → the reporter strips.
func TestColorGatedOnTTY(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	var out bytes.Buffer
	o := baseOptions(t, &out)
	o.Color = true                               // color requested…
	o.IsTTYStdout = func() bool { return false } // …but not a terminal.
	Check(o)
	if strings.Contains(out.String(), "\x1b[") {
		t.Errorf("Color=true + non-TTY leaked ANSI to a pipe:\n%q", out.String())
	}
}

// TestColorHonorsNoColor is the NO_COLOR half of the gate, driven through Check
// itself: color requested and a terminal, but a non-empty NO_COLOR in the
// injected environment still leaves the report plain (https://no-color.org).
// The control run must color, or the veto assertion would pass on a report that
// never colored at all.
func TestColorHonorsNoColor(t *testing.T) {
	run := func(noColor string) string {
		t.Setenv("HOME", t.TempDir())
		var out bytes.Buffer
		o := baseOptions(t, &out)
		o.Color = true
		o.IsTTYStdout = func() bool { return true }
		o.Getenv = func(k string) string {
			if k == "NO_COLOR" {
				return noColor
			}
			return ""
		}
		Check(o)
		return out.String()
	}
	if got := run(""); !strings.Contains(got, "\x1b[") {
		t.Fatalf("control: Color=true on a terminal with NO_COLOR unset rendered no ANSI:\n%q", got)
	}
	if got := run("1"); strings.Contains(got, "\x1b[") {
		t.Errorf("NO_COLOR=1 did not disable check's color — its gate no longer consults "+
			"tty.Color:\n%q", got)
	}
}

// TestExitCodePolarity checks the 0/1 exit contract on a clean fixture (a live
// podman + resolvable repo + valid config => no failures => exit 0 is hard to
// fabricate without a real repo; instead assert the no-fail path returns 0 by
// stubbing every section to pass). We approximate: a fixture with a live
// podman, a repo root with flake.nix + entrypoint, --no-build, in-jail (so the
// in-jail skips dominate) yields 0.
func TestExitCodeCleanInJail(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	var out bytes.Buffer
	opts := baseOptions(t, &out)

	// Build a fake repo root with flake.nix + go.mod (the checkout marker).
	repo := t.TempDir()
	must(t, os.WriteFile(filepath.Join(repo, "flake.nix"), []byte("{}"), 0o644))
	must(t, os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module test\n"), 0o644))
	opts.RepoRoot = func() (reporoot.Resolution, bool) {
		return reporoot.Resolution{Root: repo, Source: reporoot.FromEnv}, true
	}
	opts.PathExists = func(p string) bool {
		_, err := os.Stat(p)
		return err == nil
	}
	// In jail: YOLO_VERSION set => most host-side sections skip with PASS.
	opts.Getenv = func(k string) string {
		if k == "YOLO_VERSION" {
			return "0.1.0-test"
		}
		return ""
	}
	// Live podman + nix present.
	opts.LookPath = func(name string) (string, bool) {
		switch name {
		case "podman", "nix", "python3":
			return "/usr/bin/" + name, true
		}
		return "", false
	}
	podmanAnswers(&opts, ExecResult{Stdout: "{}", Ran: true, RC: 0})
	opts.Exec = fakeExec(map[string]ExecResult{
		"podman --version": {Stdout: "podman version 5.0.0", Ran: true, RC: 0},
		"nix --version":    {Stdout: "nix (Nix) 2.30.0", Ran: true, RC: 0},
		"nix config show":  {Stdout: "", Ran: true, RC: 0},
		// Entrypoint dry-run: succeed (exit 0, prints ok).
		"python3":       {Stdout: "ok", Ran: true, RC: 0},
		"podman images": {Stdout: "", Ran: true, RC: 0},
		"podman ps":     {Stdout: "", Ran: true, RC: 0},
	})

	exit := Check(opts)
	got := stripANSI(out.String())
	if strings.Contains(got, "[FAIL]") {
		t.Errorf("unexpected FAIL in clean in-jail run:\n%s", got)
	}
	if exit != 0 {
		t.Errorf("exit = %d, want 0\n%s", exit, got)
	}
}

// TestCheckAccumulatedFailEarlyExit is the regression for the re-audit §C gap:
// when config is VALID (passes the Merged-Configuration validation gate) but a
// prior non-validation failure occurred (repo-root unresolved), Check() must
// short-circuit right after Merged Configuration instead of proceeding into the
// Entrypoint Dry-Run and the Image section's real `nix build`. Before the fix,
// check ran those sections on an unhealthy host.
func TestCheckAccumulatedFailEarlyExit(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	var out bytes.Buffer
	opts := baseOptions(t, &out)

	// Valid config path: a live podman so the Merged-Configuration validation
	// produces NO errors (no "runtime not found" fail)...
	opts.LookPath = func(name string) (string, bool) {
		if name == "podman" || name == "nix" {
			return "/usr/bin/" + name, true
		}
		return "", false
	}
	podmanAnswers(&opts, ExecResult{Stdout: "{}", Ran: true, RC: 0})
	opts.Exec = fakeExec(map[string]ExecResult{
		"podman --version": {Stdout: "podman version 5.0.0", Ran: true, RC: 0},
	})
	// ...but repo root is UNRESOLVED → a non-validation FAIL accumulates before
	// the gate. (baseOptions already sets RepoRoot -> ("", false).)

	exit := Check(opts)
	got := stripANSI(out.String())

	if exit != 1 {
		t.Errorf("exit = %d, want 1 (accumulated fail)", exit)
	}
	// The repo-root fail must be present...
	if !strings.Contains(got, "yolo cannot find its build files") {
		t.Errorf("expected the repo-root FAIL in output:\n%s", got)
	}
	// ...and the run must STOP at the Summary right after Merged Configuration —
	// never reaching the Entrypoint Dry-Run or the Image/nix-build sections.
	for _, forbidden := range []string{"Entrypoint Dry-Run", "Image", "nix build"} {
		if strings.Contains(got, forbidden) {
			t.Errorf("check reached %q section — accumulated-fail gate did not short-circuit:\n%s", forbidden, got)
		}
	}
	// The tail must be the fail summary.
	if !strings.Contains(got, "Summary") || !strings.Contains(got, "failed") {
		t.Errorf("expected a fail Summary at the tail:\n%s", got)
	}
}

// TestRuntimeStoppedHintIsActionable: when a runtime is installed but its
// daemon/VM is down, the Container Runtime section's hint must lead with the
// actual start command. On macOS a not-connected podman means the VM is down,
// so the hint is `podman machine start` while still pointing at `podman info`
// for anything else; on Linux (daemonless) it is only the `podman info`
// diagnostic.
func TestRuntimeStoppedHintIsActionable(t *testing.T) {
	run := func(t *testing.T, isMacOS bool) string {
		t.Helper()
		var out bytes.Buffer
		opts := baseOptions(t, &out)
		opts.IsMacOS = isMacOS
		if isMacOS {
			opts.Getenv = setupGetenv("podman-self")
		}
		opts.LookPath = func(name string) (string, bool) {
			if name == "podman" {
				return "/usr/bin/podman", true
			}
			return "", false
		}
		// podman is installed (version OK) but the liveness probe fails — VM/socket
		// down. No runtime becomes connectable, so the section FAILs with the hint. On
		// Linux that is the readiness gate's answer; on macOS the one-shot `podman info`.
		stopped := ExecResult{Stdout: "", Stderr: "cannot connect", Ran: true, RC: 1}
		podmanAnswers(&opts, stopped)
		opts.Exec = fakeExec(map[string]ExecResult{
			"podman --version": {Stdout: "podman version 5.0.0", Ran: true, RC: 0},
			"podman info":      stopped,
		})
		r := newReporter(&out, false)
		opts.sectionContainerRuntime(r)
		return stripANSI(out.String())
	}

	mac := run(t, true)
	if !strings.Contains(mac, "installed but not started") {
		t.Errorf("macOS: expected the 'installed but not started' FAIL, got:\n%s", mac)
	}
	if !strings.Contains(mac, "podman machine start") {
		t.Errorf("macOS: expected the actionable 'podman machine start' hint, got:\n%s", mac)
	}
	if !strings.Contains(mac, "podman info") {
		t.Errorf("macOS: 'podman info' is still useful for triage — must be kept, got:\n%s", mac)
	}

	linux := run(t, false)
	if !strings.Contains(linux, "installed but not started") {
		t.Errorf("linux: expected the 'installed but not started' FAIL, got:\n%s", linux)
	}
	if strings.Contains(linux, "podman machine start") {
		t.Errorf("linux: podman is daemonless — must NOT suggest 'podman machine start', got:\n%s", linux)
	}
	if !strings.Contains(linux, "podman info") {
		t.Errorf("linux: expected the 'podman info' diagnostic hint, got:\n%s", linux)
	}
}

// TestRuntimeStoppedIsOneRow: with no runtime answering, one stopped podman is ONE finding. It
// used to be two — a "[WARN] podman: … (not connected)" carrying the start hint, then the
// "[FAIL] Container runtime installed but not started (podman)" carrying the same hint again —
// one cause counted as a warning and a failure (HE-D2). The [FAIL] now names the version the
// [WARN] named and leads its note with the fix.
//
// The second case is the one the [WARN] still exists for: another runtime works, and the
// offline one is the runtime of the setup YOLO_SETUP named, which is a finding of its own.
func TestRuntimeStoppedIsOneRow(t *testing.T) {
	stopped := ExecResult{Stdout: "", Stderr: "cannot connect", Ran: true, RC: 1}

	t.Run("nothing answers", func(t *testing.T) {
		var out bytes.Buffer
		opts := baseOptions(t, &out)
		opts.LookPath = func(name string) (string, bool) { return "/usr/bin/" + name, name == "podman" }
		podmanAnswers(&opts, stopped)
		opts.Exec = fakeExec(map[string]ExecResult{
			"podman --version": {Stdout: "podman version 5.0.0", Ran: true, RC: 0},
		})
		r := newReporter(&out, false)
		opts.sectionContainerRuntime(r)
		got := stripANSI(out.String())
		if r.failed != 1 || r.warned != 0 {
			t.Errorf("failed=%d warned=%d, want 1/0 — one stopped runtime is one finding:\n%s",
				r.failed, r.warned, got)
		}
		if !strings.Contains(got, "[FAIL] Container runtime installed but not started "+
			"(podman: podman version 5.0.0)") {
			t.Errorf("the FAIL must name the runtime and the version the WARN used to:\n%s", got)
		}
		if !strings.Contains(got, "-> podman: Run 'podman info' to diagnose") {
			t.Errorf("the FAIL's note must lead with the fix:\n%s", got)
		}
		if strings.Count(got, "Run 'podman info' to diagnose") != 1 {
			t.Errorf("the hint must be printed once:\n%s", got)
		}
	})

	t.Run("another runtime answers and the selected one does not", func(t *testing.T) {
		var out bytes.Buffer
		opts := baseOptions(t, &out)
		opts.IsMacOS = true // apple-container-self is a Mac's setup
		opts.Getenv = func(k string) string {
			if k == "YOLO_SETUP" {
				return "apple-container-self"
			}
			return ""
		}
		opts.LookPath = func(name string) (string, bool) { return "/usr/bin/" + name, true }
		podmanAnswers(&opts, ExecResult{Stdout: "{}", Ran: true, RC: 0})
		opts.Exec = fakeExec(map[string]ExecResult{
			"podman --version":        {Stdout: "podman version 5.0.0", Ran: true, RC: 0},
			"container --version":     {Stdout: "container CLI version 0.5.0", Ran: true, RC: 0},
			"container system status": stopped,
		})
		r := newReporter(&out, false)
		opts.sectionContainerRuntime(r)
		got := stripANSI(out.String())
		if r.failed != 0 || r.warned != 1 {
			t.Errorf("failed=%d warned=%d, want 0/1 — the selected runtime being down is its "+
				"own finding while podman works:\n%s", r.failed, r.warned, got)
		}
		if !strings.Contains(got, "[WARN] container: container CLI version 0.5.0 (not connected)") {
			t.Errorf("the selected, offline runtime must still WARN:\n%s", got)
		}
	})
}

// sectionOf returns the text of one section of a rendered report: from its header line to
// the next line that starts in column zero (the next header, or the Summary).
func sectionOf(t *testing.T, report, header string) string {
	t.Helper()
	i := strings.Index(report, "\n"+header+"\n")
	if i < 0 {
		t.Fatalf("no %q section in the report:\n%s", header, report)
	}
	body := report[i+len(header)+2:]
	for j, line := range strings.SplitAfter(body, "\n") {
		if line != "" && line != "\n" && line[0] != ' ' {
			return strings.Join(strings.SplitAfter(body, "\n")[:j], "")
		}
	}
	return body
}

// TestStoppedRuntimeIsOneFailInTheWholeReport pins HE-D2 at the level the user reads: the
// whole report, not the Container Runtime section alone. Merged Configuration resolves the
// runtime a second time (runtimeForCheck) and used to add its own [FAIL] for the same stopped
// podman, worded "No container runtime found on PATH" while podman was on PATH. So the report
// counted one cause twice, and one of the two was false. The Container Runtime section is the
// finding; Merged Configuration now prints a dim line pointing back at it.
//
// The no-runtime-installed case is the same shape ("No container runtime installed" and
// "No container runtime found on PATH"), and the golden pins that one.
func TestStoppedRuntimeIsOneFailInTheWholeReport(t *testing.T) {
	stopped := ExecResult{Stdout: "", Stderr: "cannot connect", Ran: true, RC: 125}
	for _, tc := range []struct{ name, yoloRuntime string }{
		{"auto-detected", ""},
		{"selected by YOLO_SETUP", "podman-self"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			var out bytes.Buffer
			opts := baseOptions(t, &out)
			opts.Getenv = func(k string) string {
				if k == "YOLO_SETUP" {
					return tc.yoloRuntime
				}
				return ""
			}
			opts.LookPath = func(name string) (string, bool) { return "/usr/bin/" + name, name == "podman" }
			podmanAnswers(&opts, stopped)
			opts.Exec = fakeExec(map[string]ExecResult{
				"podman --version": {Stdout: "podman version 5.8.6", Ran: true, RC: 0},
			})
			if rc := Check(opts); rc != 1 {
				t.Errorf("exit = %d, want 1 — a stopped runtime still fails the check", rc)
			}
			got := stripANSI(out.String())
			merged := sectionOf(t, got, "Merged Configuration")
			if strings.Contains(merged, "[FAIL]") {
				t.Errorf("Merged Configuration must not FAIL a second time on the stopped runtime:\n%s", got)
			}
			if strings.Contains(got, "No container runtime found on PATH") {
				t.Errorf("podman IS on PATH; the report must not say otherwise:\n%s", got)
			}
			if !strings.Contains(merged, "- No runtime available — see Container Runtime above") {
				t.Errorf("Merged Configuration must point back at the finding:\n%s", got)
			}
			if c := strings.Count(got, "installed but not started"); c != 1 {
				t.Errorf("the stopped runtime is named %d times as a finding, want 1:\n%s", c, got)
			}
		})
	}
}

// TestNativeRuntimeErrorStillFailsMergedConfig: the pointer-back applies only to a container
// runtime being unavailable. A Seatbelt setup named on a non-Mac is a config finding the
// Container Runtime section never makes, so it keeps its own [FAIL] even when that section
// failed too, in the words the launch refuses it with (setup.Buildable).
func TestNativeRuntimeErrorStillFailsMergedConfig(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	var out bytes.Buffer
	opts := baseOptions(t, &out)
	opts.Getenv = func(k string) string {
		if k == "YOLO_SETUP" {
			return "seatbelt-yolo-account"
		}
		return ""
	}
	Check(opts)
	merged := sectionOf(t, stripANSI(out.String()), "Merged Configuration")
	if !strings.Contains(merged, `[FAIL] setup "seatbelt-yolo-account" uses Seatbelt, which only macOS has.`) {
		t.Errorf("a native-runtime error is its own finding and must still FAIL:\n%s", out.String())
	}
}

// TestRuntimeUnavailableMessageIsTrue: when Merged Configuration does report the runtime
// itself (the Container Runtime section found one working that runtimeForCheck does not
// accept), the message must not claim nothing is on PATH when something is.
func TestRuntimeUnavailableMessageIsTrue(t *testing.T) {
	var out bytes.Buffer
	opts := baseOptions(t, &out)
	opts.LookPath = func(name string) (string, bool) { return "/usr/bin/" + name, name == "podman" }
	podmanAnswers(&opts, ExecResult{Ran: true, RC: 125})
	opts.Exec = fakeExec(map[string]ExecResult{})
	_, msg, unavailable := opts.resolveRuntimeForCheck(jsonx.NewOrderedMap())
	if !unavailable {
		t.Errorf("a stopped podman is a runtime-availability error")
	}
	if msg != "Runtime 'podman' for setup podman-self is not connected" {
		t.Errorf("msg = %q", msg)
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// ensure jsonx import stays used (config-shaped helpers referenced in other
// tests may drop it; keep a trivial reference).
var _ = jsonx.NewOrderedMap

// THE PREFLIGHT MUST READ WHAT THE LAUNCH READS. `yolo check` used to parse
// `yolo-jail.jsonc` alone (LoadJSONCWithIncludes) while a launch composes it
// with `yolo-jail.local.jsonc` (config.LoadWorkspaceConfig, local wins). So an
// unknown key in the local file PASSED check and then REFUSED the launch —
// and that refusal ends with "Run `yolo check` for a full preflight", pointing
// at the tool that had just cleared it (measured 2026-09-08).
//
// This fails if the load reverts to the single-file form.
func TestCheckReadsTheWorkspaceLocalOverride(t *testing.T) {
	var out bytes.Buffer
	o := baseOptions(t, &out)
	o.PathExists = func(p string) bool {
		_, err := os.Stat(p)
		return err == nil
	}
	if err := os.WriteFile(filepath.Join(o.Workspace, "yolo-jail.jsonc"),
		[]byte(`{"network": {"mode": "bridge"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(o.Workspace, "yolo-jail.local.jsonc"),
		[]byte(`{"definitely_not_a_key": true}`), 0o644); err != nil {
		t.Fatal(err)
	}

	Check(o)
	got := out.String()
	if !strings.Contains(got, "definitely_not_a_key") {
		t.Errorf("check did not read yolo-jail.local.jsonc — a key the LAUNCH refuses "+
			"passed the preflight:\n%s", got)
	}
	// And it says which files it read, so a local override that contributed keys
	// is named rather than silently folded in.
	if !strings.Contains(got, "yolo-jail.local.jsonc") {
		t.Errorf("check did not name the local override it parsed:\n%s", got)
	}
}

func TestCheckRefusesWorkspaceScopeBreach(t *testing.T) {
	home := canonicalTempDir(t)
	t.Setenv("HOME", home)
	stateSub := filepath.Join(home, ".local", "share", "yolo-jail", "home")
	cfgDir := filepath.Join(home, ".config", "yolo-jail")
	must(t, os.MkdirAll(stateSub, 0o755))
	must(t, os.MkdirAll(cfgDir, 0o755))

	cases := []struct {
		name     string
		ws       string
		wantWhat string
	}{
		{"workspace is HOME", home, "IS your home directory"},
		{"workspace contains state dir", filepath.Join(home, ".local", "share"), "CONTAINS yolo's own state directory"},
		{"workspace inside state dir", stateSub, "is INSIDE yolo's own state directory"},
		{"workspace is user config dir", cfgDir, "IS yolo's user config directory"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			opts := baseOptions(t, &out)
			opts.Workspace = tc.ws
			rc := Check(opts)
			if rc != 1 {
				t.Fatalf("Check(%q) = %d, want 1", tc.ws, rc)
			}
			got := stripANSI(out.String())
			for _, want := range []string{"there is no valid workspace here", tc.wantWhat, "project directory"} {
				if !strings.Contains(got, want) {
					t.Errorf("output missing %q:\n%s", want, got)
				}
			}
			for _, unwanted := range []string{"Loopholes", "bind-mounts :rw"} {
				if strings.Contains(got, unwanted) {
					t.Errorf("output should not reach %q on workspace scope breach:\n%s", unwanted, got)
				}
			}
		})
	}

	t.Run("json format", func(t *testing.T) {
		var out bytes.Buffer
		opts := baseOptions(t, &out)
		opts.Workspace = home
		opts.Format = "json"
		if rc := Check(opts); rc != 1 {
			t.Fatalf("Check(%q, json) = %d, want 1", home, rc)
		}
		var report Report
		if err := json.Unmarshal(out.Bytes(), &report); err != nil {
			t.Fatalf("unmarshal check report: %v\n%s", err, out.String())
		}
		if report.Failed != 1 || len(report.Findings) != 1 || report.Findings[0].Section != "Workspace" {
			t.Fatalf("unexpected JSON report: %+v", report)
		}
		if len(report.Scope.NotReached) == 0 {
			t.Fatalf("expected non-empty Scope.NotReached: %+v", report.Scope)
		}
	})
}

func TestCheckWarnsWhenWorkspaceEmptyListResetsUserList(t *testing.T) {
	runCase := func(t *testing.T, userTOML, wsName, wsBody string, runConfigCheck bool) (string, string) {
		t.Helper()
		home := canonicalTempDir(t)
		t.Setenv("HOME", home)
		t.Setenv("YOLO_VERSION", "")
		t.Setenv("YOLO_USER_LAYER", "")
		cfgDir := filepath.Join(home, ".config", "yolo-jail")
		must(t, os.MkdirAll(cfgDir, 0o755))
		must(t, os.WriteFile(filepath.Join(cfgDir, "config.toml"), []byte(userTOML), 0o644))
		// Host files a mount or env.files entry may name so missing-file errors do not mask warnings.
		must(t, os.WriteFile(filepath.Join(home, "token"), []byte("tok"), 0o644))
		must(t, os.WriteFile(filepath.Join(home, "user.env"), []byte("A=1\n"), 0o644))

		var out bytes.Buffer
		opts := baseOptions(t, &out)
		opts.PathExists = func(p string) bool { _, err := os.Stat(p); return err == nil }
		if wsName != "" {
			must(t, os.WriteFile(filepath.Join(opts.Workspace, wsName), []byte(wsBody), 0o644))
		}
		if runConfigCheck {
			ConfigCheck(opts)
		} else {
			Check(opts)
		}
		return opts.Workspace, stripANSI(out.String())
	}

	userMounts := "mounts = [{ host = \"~/token\", at = \"/ctx/token\", mode = \"ro\" }]\n"

	t.Run("yolo check does not warn on additive list mounts = []", func(t *testing.T) {
		_, got := runCase(t, userMounts, "yolo-jail.toml", "mounts = []\n", false)
		if strings.Contains(got, "resets a non-empty user-scope list") {
			t.Errorf("unexpected reset warning for additive mounts = []:\n%s", got)
		}
	})

	t.Run("yolo config check does not warn on additive list mounts = []", func(t *testing.T) {
		_, got := runCase(t, userMounts, "yolo-jail.toml", "mounts = []\n", true)
		if strings.Contains(got, "resets a non-empty user-scope list") {
			t.Errorf("unexpected reset warning for additive mounts = []:\n%s", got)
		}
	})

	t.Run("no warning on additive list install.nix = []", func(t *testing.T) {
		userNix := "[install]\nnix = [\"ripgrep\"]\n"
		_, got := runCase(t, userNix, "yolo-jail.toml", "[install]\nnix = []\n", true)
		if strings.Contains(got, "resets a non-empty user-scope list") {
			t.Errorf("unexpected reset warning for additive install.nix = []:\n%s", got)
		}
	})

	t.Run("no warning on additive list env.files = []", func(t *testing.T) {
		userEnv := "[env]\nfiles = [\"~/user.env\"]\n"
		_, got := runCase(t, userEnv, "yolo-jail.toml", "[env]\nfiles = []\n", true)
		if strings.Contains(got, "resets a non-empty user-scope list") {
			t.Errorf("unexpected reset warning for additive env.files = []:\n%s", got)
		}
	})

	t.Run("warns on cross-scope-clearable security.blocked_tools = []", func(t *testing.T) {
		userSecurity := "[security]\nblocked_tools = [\"grep\"]\n"
		wsSecurity := "[security]\nblocked_tools = []\n"
		for _, configCheck := range []bool{false, true} {
			ws, got := runCase(t, userSecurity, "yolo-jail.toml", wsSecurity, configCheck)
			want := "[WARN] " + filepath.Join(ws, "yolo-jail.toml") + ":2:17: config.security.blocked_tools: workspace [] resets a non-empty user-scope list (effective value is []) (also written at ~/.config/yolo-jail/config.toml:2:17)"
			if !strings.Contains(got, want) {
				t.Errorf("configCheck=%v: expected warning %q in output:\n%s", configCheck, want, got)
			}
		}
	})

	t.Run("no warning when user list is unset or empty", func(t *testing.T) {
		for _, userBody := range []string{"", "mounts = []\n", "[security]\nblocked_tools = []\n"} {
			_, got := runCase(t, userBody, "yolo-jail.toml", "mounts = []\n[security]\nblocked_tools = []\n", true)
			if strings.Contains(got, "resets a non-empty user-scope list") {
				t.Errorf("unexpected reset warning for user=%q:\n%s", userBody, got)
			}
		}
	})

	t.Run("no warning when workspace list is non-empty", func(t *testing.T) {
		_, got := runCase(t, "[security]\nblocked_tools = [\"grep\"]\n", "yolo-jail.toml", "[security]\nblocked_tools = [\"find\"]\n", true)
		if strings.Contains(got, "resets a non-empty user-scope list") {
			t.Errorf("unexpected reset warning for non-empty workspace list:\n%s", got)
		}
	})

	t.Run("no warning for JSONC empty list which does not reset", func(t *testing.T) {
		_, got := runCase(t, "[security]\nblocked_tools = [\"grep\"]\n", "yolo-jail.jsonc", `{"security": {"blocked_tools": []}}`+"\n", true)
		if strings.Contains(got, "resets a non-empty user-scope list") {
			t.Errorf("unexpected reset warning for JSONC []:\n%s", got)
		}
	})
}
