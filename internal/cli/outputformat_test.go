package cli

// outputformat_test.go is enforcement item 4 of
// docs/reference/self-documenting-cli.md: every state-reporting command accepts
// `--format json` and emits valid, ANSI-free JSON.
//
// It DISPATCHES THROUGH THE REGISTRY rather than calling the engines, because
// the engines were never the risk. Each of these commands has three links —
// parse the flag, carry it into the engine's Options/Deps, encode at the end —
// and a test that hands an engine a Format field it constructed itself passes
// with the middle link deleted. Measured: removing `deps.Format = format` from
// runLoopholes leaves every loopholes-package test green.

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/outfmt"
)

// TestParseOutputFormatSpellings pins the accepted forms and the refusal.
func TestParseOutputFormatSpellings(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want string
		ok   bool
	}{
		{"default is text", []string{"ps"}, "text", true},
		{"separate value", []string{"ps", "--format", "json"}, "json", true},
		{"glued value", []string{"ps", "--format=json"}, "json", true},
		{"explicit text", []string{"ps", "--format", "text"}, "text", true},
		{"bare --json shorthand", []string{"ps", "--json"}, "json", true},
		// The shorthand exists because `yolo stores --json` shipped it first; an
		// agent that learned it there must not be told it is wrong here.
		{"shorthand alongside other flags", []string{"prune", "--apply", "--json"}, "json", true},
		// Refused, not ignored: silently printing prose to something that asked
		// for JSON is the failure the value parse exists to prevent.
		{"unknown value", []string{"ps", "--format", "yaml"}, "yaml", false},
		{"unknown glued value", []string{"ps", "--format=xml"}, "xml", false},
		{"missing value", []string{"ps", "--format"}, "text", false},
		// After `--` belongs to an inner command.
		{"stops at dash-dash", []string{"ps", "--", "--format", "json"}, "text", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var errw bytes.Buffer
			got, ok := parseOutputFormat("ps", tc.args, &errw)
			if got != tc.want || ok != tc.ok {
				t.Errorf("parseOutputFormat(%q) = (%q, %v), want (%q, %v)",
					tc.args, got, ok, tc.want, tc.ok)
			}
			// A refusal must SAY something — an exit 2 with a silent stderr is
			// indistinguishable from a crash.
			if !ok && strings.TrimSpace(errw.String()) == "" {
				t.Error("refused the format without writing a reason to stderr")
			}
			if ok && errw.Len() != 0 {
				t.Errorf("accepted the format but wrote to stderr: %q", errw.String())
			}
		})
	}
}

// formatFamily are the commands this file drives end-to-end. Each entry is the
// argv after the subcommand token, so a group's reporting verb is named.
//
// `prune` and `check` are deliberately absent from THIS list and covered in
// their own packages instead: prune walks the whole disk and check runs a nix
// image build, so dispatching either here would put minutes into
// `just test-fast`. Their documents are asserted over injected seams —
// internal/prune/jsonreport_test.go and internal/cli/check/jsonreport_test.go —
// and the flag plumbing they share with these three is what this file pins.
var formatFamily = []struct {
	name string
	argv []string
	// userConfig, when set, is written as the probe's user config before it runs.
	userConfig string
}{
	{"ps", []string{"ps"}, ""},
	{"loopholes list", []string{"loopholes", "list"}, ""},
	{"loopholes status", []string{"loopholes", "status"}, ""},
	{"broker status", []string{"broker", "status"}, ""},
	// `host apply` joins the family by POSTURE rather than by verb (report-tiers.md's machine
	// consumers / OQ-RO4): its default is a dry run whose whole output is "what would change",
	// which is a state report however much the verb's name says otherwise. Its ACTING posture is
	// in TestActingVerbsRefuseJSONRatherThanIgnoreIt below, which is the other half of that
	// ruling. Twice: under `host_management: "own"`, where the verb surveys the home, and on a
	// FRESH home with no user config at all — the unset key is `none` since the `assert`
	// retirement (OQ-CO14), the verb refuses before it surveys anything, and its document says so
	// (outcome `refused`) rather than leaving stdout empty.
	{"host apply", []string{"host", "apply"}, hostOwnUserConfig},
	{"host apply on a fresh home", []string{"host", "apply"}, ""},
}

// hostOwnUserConfig is a user config declaring the one `host_management` value under which
// `yolo host apply` surveys the home.
const hostOwnUserConfig = `{"host_management":"own"}`

// writeProbeUserConfig writes cfg as home's user config, or nothing when cfg is "".
func writeProbeUserConfig(t *testing.T, home, cfg string) {
	t.Helper()
	if cfg != "" {
		writeFile(t, filepath.Join(home, ".config", "yolo-jail", "config.jsonc"), cfg)
	}
}

// TestStateReportingCommandsEmitParseableJSON dispatches each command for real
// with `--format json` and requires the whole of stdout to decode.
//
// The probes run against empty temp trees for cwd and $HOME, so they find no
// config, no jails and no broker — and every one of them must still produce a
// DOCUMENT. That is the property worth pinning: "nothing to report" and
// "nothing was written" are the same bytes to a consumer, and the second is a
// bug it cannot diagnose.
func TestStateReportingCommandsEmitParseableJSON(t *testing.T) {
	for _, tc := range formatFamily {
		t.Run(tc.name, func(t *testing.T) {
			cwd, home := t.TempDir(), t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("XDG_CONFIG_HOME", home+"/.config")
			t.Chdir(cwd)
			writeProbeUserConfig(t, home, tc.userConfig)
			// A stand-in runtime that lists no containers: `ps` asks the machine's podman, and
			// a jail another process starts or stops between this test's two calls made the
			// two documents differ (seen while other suites ran in the same podman).
			stubRuntime := t.TempDir()
			if err := os.WriteFile(filepath.Join(stubRuntime, "podman"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", stubRuntime+string(os.PathListSeparator)+os.Getenv("PATH"))

			stdout, _ := captureDispatch(t, append(tc.argv, "--format", "json"))

			if strings.TrimSpace(stdout) == "" {
				t.Fatal("emitted nothing on stdout; `--format json` must always " +
					"produce a document, including when there is nothing to report")
			}
			if strings.Contains(stdout, "\x1b[") {
				t.Error("emitted ANSI escapes; JSON output must be plain")
			}
			// PARSED, not matched. json.Valid over the whole stream also catches
			// a stray human line printed before or after the document.
			var v any
			if err := json.Unmarshal([]byte(stdout), &v); err != nil {
				t.Fatalf("output did not parse as JSON: %v\n--- got ---\n%s", err, stdout)
			}
			// The `--json` shorthand must reach the same place.
			shorthand, _ := captureDispatch(t, append(tc.argv, "--json"))
			if shorthand != stdout {
				t.Errorf("`--json` and `--format json` disagree\n--- --json ---\n%s\n"+
					"--- --format json ---\n%s", shorthand, stdout)
			}
		})
	}
}

// TestStateReportingCommandsRefuseAnUnknownFormat: misuse is machine-detectable
// (exit 2, stderr) and stdout stays EMPTY — the half that matters. A command
// that refused on stderr and then printed its human report anyway would hand a
// parser prose with a non-zero exit, which is the trap in a friendlier disguise.
func TestStateReportingCommandsRefuseAnUnknownFormat(t *testing.T) {
	for _, tc := range formatFamily {
		t.Run(tc.name, func(t *testing.T) {
			cwd, home := t.TempDir(), t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("XDG_CONFIG_HOME", home+"/.config")
			t.Chdir(cwd)
			writeProbeUserConfig(t, home, tc.userConfig)

			rc, stdout, stderr := captureDispatchRC(t, append(tc.argv, "--format", "yaml"))
			if rc != 2 {
				t.Errorf("exit = %d, want 2 for an unknown --format", rc)
			}
			if strings.TrimSpace(stdout) != "" {
				t.Errorf("printed a report despite refusing the format:\n%s", stdout)
			}
			if !strings.Contains(stderr, "yaml") {
				t.Errorf("the refusal does not name the rejected value:\n%s", stderr)
			}
		})
	}
}

// TestActingVerbsRefuseJSONRatherThanIgnoreIt covers the verbs inside these
// groups that do NOT report state. `yolo broker restart` cycles a daemon and
// `yolo loopholes enable` is retired and refuses; neither has a document to give, and accepting the flag to ignore it would answer a
// request for machine-readable output with prose.
//
// These probes carry `--format json` on a verb that acts, so the refusal must
// come BEFORE the action — asserted by requiring exit 2 with empty stdout, which
// a restart-then-refuse would fail.
func TestActingVerbsRefuseJSONRatherThanIgnoreIt(t *testing.T) {
	for _, argv := range [][]string{
		{"loopholes", "enable", "journal"},
		{"loopholes", "disable", "journal"},
		// The POSTURE half of the same rule: `yolo host apply` reports in its default posture and
		// ACTS with --assert, so the refusal is keyed on the posture rather than on the verb
		// (report-tiers.md's machine consumers). Nothing is written here — the refusal is above the
		// render, which "exit 2 with empty stdout" is the visible half of. Run under `own`, the
		// contract under which the render would otherwise write (OQ-CO14).
		{"host", "apply", "--assert"},
	} {
		t.Run(strings.Join(argv, " "), func(t *testing.T) {
			cwd, home := t.TempDir(), t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("XDG_CONFIG_HOME", home+"/.config")
			t.Chdir(cwd)
			if argv[0] == "host" {
				writeProbeUserConfig(t, home, hostOwnUserConfig)
			}

			rc, stdout, stderr := captureDispatchRC(t, append(argv, "--format", "json"))
			if rc != 2 {
				t.Errorf("exit = %d, want 2 — an acting verb must refuse the flag, "+
					"not ignore it", rc)
			}
			if strings.TrimSpace(stdout) != "" {
				t.Errorf("wrote to stdout while refusing:\n%s", stdout)
			}
			if !strings.Contains(stderr, "--format json") {
				t.Errorf("the refusal does not name the flag it refused:\n%s", stderr)
			}
		})
	}
}

// captureDispatch runs args through dispatchNative with stdout/stderr redirected
// to temp files, returning both. args[0] is the subcommand.
//
// Temp FILES, not pipes, for the reason probeHelp gives: a command that writes
// more than a pipe buffer holds would block instead of returning.
func captureDispatch(t *testing.T, args []string) (stdout, stderr string) {
	t.Helper()
	_, stdout, stderr = captureDispatchRC(t, args)
	return stdout, stderr
}

func captureDispatchRC(t *testing.T, args []string) (rc int, stdout, stderr string) {
	t.Helper()
	dir := t.TempDir()
	outPath, errPath := dir+"/stdout", dir+"/stderr"
	outF, err := os.Create(outPath)
	if err != nil {
		t.Fatalf("create stdout capture: %v", err)
	}
	errF, err := os.Create(errPath)
	if err != nil {
		t.Fatalf("create stderr capture: %v", err)
	}
	oldOut, oldErr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = outF, errF
	func() {
		defer func() {
			os.Stdout, os.Stderr = oldOut, oldErr
			outF.Close()
			errF.Close()
		}()
		rc = dispatchNative(args[0], args)
	}()
	ob, _ := os.ReadFile(outPath)
	eb, _ := os.ReadFile(errPath)
	return rc, string(ob), string(eb)
}

// TestPruneOptionsWiring and TestCheckOptionsWiring pin the two commands the
// dispatch tests above cannot drive.
//
// `prune` walks the whole disk and `check` runs a nix image build, so neither
// can be invoked in `just test-fast`. Their `--format` plumbing is therefore one
// assignment inside an assembly function — pruneOptions / checkOptions — and
// these tests inspect the assembly, which is the same seam
// TestStoresOptionsWiring and TestPruneOptionsWireTheCaptureReader already use
// for the same reason.
//
// MUTATION: delete the `opts.Format = …` line in either function and the
// matching case here fails. That is the whole point — before the assignment
// moved onto these seams, deleting it left every suite in the repo green.
// TestPruneAsksTheSelectedSetupsRuntime: prune's runtime is the selected setup's backend, so
// YOLO_SETUP=apple-container-self points it at Apple Container even on Linux, where prune's own
// platform probe would answer podman. It fails if pruneOptions stops injecting DetectRuntime.
func TestPruneAsksTheSelectedSetupsRuntime(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("YOLO_RUNTIME", "")
	t.Setenv("YOLO_SETUP", "apple-container-self")
	if got := pruneOptions([]string{"prune"}).DetectRuntime(); got != "container" {
		t.Errorf("prune under YOLO_SETUP=apple-container-self asks %q, want container", got)
	}
}

func TestPruneOptionsWiring(t *testing.T) {
	if got := pruneOptions([]string{"prune"}).Format; got != outfmt.Text {
		t.Errorf("default format = %q, want %q — a bare `yolo prune` must print "+
			"the human report", got, outfmt.Text)
	}
	for _, args := range [][]string{
		{"prune", "--format", "json"},
		{"prune", "--format=json"},
		{"prune", "--json"},
		{"prune", "--apply", "--json"},
	} {
		if got := pruneOptions(args).Format; got != outfmt.JSON {
			t.Errorf("pruneOptions(%q).Format = %q, want %q — the flag never reaches "+
				"the engine", args, got, outfmt.JSON)
		}
	}
}

func TestCheckOptionsWiring(t *testing.T) {
	t.Setenv("YOLO_VERSION", "")
	opts, ok := checkOptions([]string{"check"}, io.Discard)
	if !ok {
		t.Fatal("a bare `yolo check` was refused")
	}
	if opts.Format != outfmt.Text {
		t.Errorf("default format = %q, want %q", opts.Format, outfmt.Text)
	}
	if !opts.Build {
		t.Error("host `yolo check` must keep its default image build")
	}
	if opts.CaptureSnapshot == nil {
		t.Error("checkOptions did not inject the capture-store snapshot; the store-maintenance section would never run")
	}
	t.Setenv("YOLO_VERSION", "test-jail")
	inJail, ok := checkOptions([]string{"check"}, io.Discard)
	if !ok || inJail.Build {
		t.Errorf("in-jail `yolo check` default Build=%t, ok=%t; want skipped", inJail.Build, ok)
	}
	inJailBuild, ok := checkOptions([]string{"check", "--build"}, io.Discard)
	if !ok || !inJailBuild.Build {
		t.Errorf("explicit in-jail --build Build=%t, ok=%t; want enabled", inJailBuild.Build, ok)
	}
	t.Setenv("YOLO_VERSION", "")
	for _, args := range [][]string{
		{"check", "--format", "json"},
		{"check", "--format=json"},
		{"check", "--json"},
		// Alongside check's own flags, in either order: --no-build is the one an
		// agent actually pairs it with.
		{"check", "--no-build", "--format", "json"},
		{"doctor", "--json", "--no-build"},
	} {
		opts, ok := checkOptions(args, io.Discard)
		if !ok {
			t.Errorf("checkOptions(%q) refused a valid format", args)
			continue
		}
		if opts.Format != outfmt.JSON {
			t.Errorf("checkOptions(%q).Format = %q, want %q", args, opts.Format, outfmt.JSON)
		}
	}
	// check's own flags must still be parsed alongside the new one — a format
	// parse that swallowed the rest of argv would pass every assertion above.
	opts, _ = checkOptions([]string{"check", "--no-build", "--json"}, io.Discard)
	if opts.Build {
		t.Error("--no-build was lost when --json was present")
	}
	// And misuse is refused rather than silently ignored.
	if _, ok := checkOptions([]string{"check", "--format", "yaml"}, io.Discard); ok {
		t.Error("checkOptions accepted --format yaml")
	}
	// Stdin, because the orphan-cleanup prompt reads it and nothing assigned it until
	// 2026-09-16: check.Options.Stdin was nil on every real invocation, so the prompt
	// printed, answered itself "N", and the report then prescribed the command it had
	// just declined. This is the assembly line the doc comment above exists for — the
	// engine cannot be driven end-to-end here, so only inspecting the options catches
	// its deletion.
	opts, _ = checkOptions([]string{"check"}, io.Discard)
	if opts.Stdin == nil {
		t.Error("checkOptions leaves Stdin nil, so `yolo check`'s orphan-cleanup prompt " +
			"can never read an answer and always declines")
	}
	if opts.Stdin != os.Stdin {
		t.Errorf("checkOptions wired Stdin to %T, want the process's own os.Stdin", opts.Stdin)
	}
	// PackAdd, the pack-switch nudge's "Add it to packs?" answer: nil makes the nudge
	// unreachable (check/packnudge.go asks only when it is set). Funcs compare by code
	// pointer.
	if opts.PackAdd == nil {
		t.Fatal("checkOptions leaves PackAdd nil, so the pack-switch nudge never asks")
	}
	if reflect.ValueOf(opts.PackAdd).Pointer() != reflect.ValueOf(packAddInProcess).Pointer() {
		t.Error("checkOptions wired PackAdd to something other than packAddInProcess")
	}
}
