package check

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/mschulkind-oss/goldfish/pkg/decision"
)

var ansiRe = regexp.MustCompile(`\x1b\[[0-9;]*[a-zA-Z]`)

// ProbeConfig optionally customizes L2 discovery, L3 explain/why probes,
// interpreted command argv, and optional good-citizen shutdown probes.
type ProbeConfig struct {
	Argv          []string      `json:"argv,omitempty"`
	DiscoveryArgs []string      `json:"discovery_args,omitempty"`
	Probes        []ExplainCase `json:"probes,omitempty"`
	ShutdownProbe *ShutdownCase `json:"shutdown_probe,omitempty"`
}

// ShutdownCase defines an optional long-running probe used under --good-citizen
// to verify clean SIGTERM exit and zero orphaned child processes.
type ShutdownCase struct {
	Args         []string `json:"args"`
	WaitMS       int      `json:"wait_ms,omitempty"`
	GraceMS      int      `json:"grace_ms,omitempty"`
	UseCallerCwd bool     `json:"use_caller_cwd,omitempty"`
}

// ExplainCase defines one L3 black-box preflight/refusal probe invocation.
type ExplainCase struct {
	Name             string   `json:"name"`
	Args             []string `json:"args"`
	ExpectDecision   string   `json:"expect_decision,omitempty"`
	ExpectLayer      string   `json:"expect_layer,omitempty"`
	ExpectActor      string   `json:"expect_actor,omitempty"`
	AllowNonZeroExit bool     `json:"allow_non_zero_exit,omitempty"`
	UseCallerCwd     bool     `json:"use_caller_cwd,omitempty"`
}

// Options configures a black-box conformance run against a target binary.
type Options struct {
	Binary          string
	Args            []string // Optional prefix args for interpreted CLIs (e.g., python3 script.py)
	Level           int      // 1, 2, or 3
	Probes          *ProbeConfig
	Timeout         time.Duration
	GoodCitizen     bool   // Run opt-in advisory good-citizen probes
	GoldfishVersion string // Reported in Report.GoldfishVersion
}

// Finding is the result of one conformance check.
type Finding struct {
	ID       string `json:"id"`
	Level    int    `json:"level"`
	Advisory bool   `json:"advisory,omitempty"`
	OK       bool   `json:"ok"`
	Detail   string `json:"detail"`
	Fix      string `json:"fix,omitempty"`
}

// Report is the single typed value projected into human table, JSON, and exit code.
type Report struct {
	SchemaVersion   int       `json:"schema_version"`
	GoldfishVersion string    `json:"goldfish_version,omitempty"`
	Binary          string    `json:"binary"`
	Level           int       `json:"level"`
	OK              bool      `json:"ok"`
	Passed          int       `json:"passed"`
	Failed          int       `json:"failed"`
	AdvisoryPassed  int       `json:"advisory_passed,omitempty"`
	AdvisoryWarned  int       `json:"advisory_warned,omitempty"`
	Findings        []Finding `json:"findings"`
}

// BatchReport aggregates multiple Report results for multi-binary check runs.
type BatchReport struct {
	SchemaVersion   int      `json:"schema_version"`
	GoldfishVersion string   `json:"goldfish_version,omitempty"`
	Level           int      `json:"level"`
	OK              bool     `json:"ok"`
	TotalBinaries   int      `json:"total_binaries"`
	PassedBinaries  int      `json:"passed_binaries"`
	FailedBinaries  int      `json:"failed_binaries"`
	PassedFindings  int      `json:"passed_findings"`
	FailedFindings  int      `json:"failed_findings"`
	AdvisoryPassed  int      `json:"advisory_passed,omitempty"`
	AdvisoryWarned  int      `json:"advisory_warned,omitempty"`
	Reports         []Report `json:"reports"`
}

// Run executes black-box conformance checks at the requested level (1..3).
func Run(ctx context.Context, opts Options) Report {
	if opts.Level < 1 {
		opts.Level = 1
	}
	if opts.Level > 3 {
		opts.Level = 3
	}
	if opts.Timeout <= 0 {
		opts.Timeout = 10 * time.Second
	}

	binary := opts.Binary
	prefixArgs := opts.Args
	if binary == "" && opts.Probes != nil && len(opts.Probes.Argv) > 0 {
		binary = opts.Probes.Argv[0]
		prefixArgs = opts.Probes.Argv[1:]
	}

	displayBinary := binary
	if len(prefixArgs) > 0 {
		displayBinary = binary + " " + strings.Join(prefixArgs, " ")
	}

	rep := Report{
		SchemaVersion:   1,
		GoldfishVersion: opts.GoldfishVersion,
		Binary:          displayBinary,
		Level:           opts.Level,
	}

	add := func(f Finding) {
		rep.Findings = append(rep.Findings, f)
		if f.Advisory {
			if f.OK {
				rep.AdvisoryPassed++
			} else {
				rep.AdvisoryWarned++
			}
			return
		}
		if f.OK {
			rep.Passed++
		} else {
			rep.Failed++
		}
	}

	binPath, err := exec.LookPath(binary)
	if err != nil {
		add(Finding{
			ID:     "binary-resolvable",
			Level:  1,
			OK:     false,
			Detail: fmt.Sprintf("could not find binary %q: %v", binary, err),
			Fix:    "Pass a binary on PATH, an explicit path (e.g., ./mytool), or '-- <cmd> <args...>' for interpreted CLIs.",
		})
		rep.OK = false
		return rep
	}
	if absPath, absErr := filepath.Abs(binPath); absErr == nil {
		binPath = absPath
	}
	resolvedPrefix := resolvePrefixArgs(prefixArgs)

	// --- Level 1: Self-Documenting & Honest ---
	helpExitCode, helpExecErr := runL1(ctx, binPath, resolvedPrefix, opts.Timeout, add)

	// --- Level 2: Machine-Discoverable ---
	var matchedDiscArgs []string
	if opts.Level >= 2 {
		matchedDiscArgs = runL2(ctx, binPath, resolvedPrefix, opts.Probes, opts.Timeout, add)
	}

	// --- Level 3: Governed Preflight & Handoff ---
	if opts.Level >= 3 {
		runL3(ctx, binPath, resolvedPrefix, opts.Probes, opts.Timeout, add)
	}

	// --- Optional Good Citizen Advisory Probes ---
	if opts.GoodCitizen {
		runGoodCitizen(ctx, binPath, resolvedPrefix, matchedDiscArgs, helpExitCode, helpExecErr, opts.Probes, opts.Timeout, add)
	}

	rep.OK = rep.Failed == 0
	return rep
}

// resolvePrefixArgs resolves relative file paths in command prefix arguments
// (such as "config/auto-review/pr_precheck.py" in "python3 config/.../pr_precheck.py")
// to absolute paths so they remain valid inside isolated temporary cwds.
func resolvePrefixArgs(args []string) []string {
	if len(args) == 0 {
		return nil
	}
	out := make([]string, len(args))
	for i, a := range args {
		if a != "" && !strings.HasPrefix(a, "-") && !filepath.IsAbs(a) {
			if _, err := os.Stat(a); err == nil {
				if abs, absErr := filepath.Abs(a); absErr == nil {
					out[i] = abs
					continue
				}
			}
		}
		out[i] = a
	}
	return out
}

type isolatedResult struct {
	stdout   string
	stderr   string
	exitCode int
	written  []string
	runErr   error
	timedOut bool
}

func runIsolated(ctx context.Context, bin string, prefixArgs, args []string, timeout time.Duration, useCallerCwd bool) isolatedResult {
	return runIsolatedWithOpts(ctx, bin, prefixArgs, args, timeout, useCallerCwd, false)
}

func runIsolatedWithOpts(ctx context.Context, bin string, prefixArgs, args []string, timeout time.Duration, useCallerCwd, readOnlyHome bool) isolatedResult {
	base, err := os.MkdirTemp("", "goldfish-*")
	if err != nil {
		return isolatedResult{runErr: err}
	}
	defer func() {
		if readOnlyHome {
			_ = os.Chmod(filepath.Join(base, "home"), 0o755)
		}
		_ = os.RemoveAll(base)
	}()

	cwd := filepath.Join(base, "cwd")
	home := filepath.Join(base, "home")
	if err := os.MkdirAll(cwd, 0o755); err != nil {
		return isolatedResult{runErr: err}
	}
	if err := os.MkdirAll(home, 0o755); err != nil {
		return isolatedResult{runErr: err}
	}
	if readOnlyHome {
		if err := os.Chmod(home, 0o555); err != nil {
			return isolatedResult{runErr: err}
		}
	}

	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	fullArgs := append(append([]string{}, prefixArgs...), args...)
	cmd := exec.CommandContext(runCtx, bin, fullArgs...)
	if !useCallerCwd {
		cmd.Dir = cwd
	}
	cmd.Env = replaceEnv(os.Environ(), map[string]string{
		"HOME":            home,
		"XDG_CONFIG_HOME": home,
		"XDG_CACHE_HOME":  home,
		"XDG_DATA_HOME":   home,
		"XDG_STATE_HOME":  home,
		"NO_COLOR":        "1",
	})

	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	err = cmd.Run()

	res := isolatedResult{
		stdout:   outBuf.String(),
		stderr:   errBuf.String(),
		timedOut: runCtx.Err() == context.DeadlineExceeded,
	}
	if err != nil {
		if res.timedOut {
			res.exitCode = -1
		} else if exitErr, ok := err.(*exec.ExitError); ok {
			res.exitCode = exitErr.ExitCode()
		} else {
			res.runErr = err
		}
	}

	if !useCallerCwd {
		res.written = append(res.written, listDirEntries(cwd, "cwd")...)
	}
	res.written = append(res.written, listDirEntries(home, "home")...)
	return res
}

func firstLinePreview(s string) string {
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			if len(line) > 80 {
				return line[:77] + "..."
			}
			return line
		}
	}
	return ""
}

func isYoloLauncher(bin string, written []string) bool {
	if strings.Contains(bin, "/.yolo/bin/launch/") {
		return true
	}
	for _, w := range written {
		if w == "home/.local" {
			return true
		}
	}
	return false
}

func runL1(ctx context.Context, bin string, prefixArgs []string, timeout time.Duration, add func(Finding)) (int, error) {
	res := runIsolated(ctx, bin, prefixArgs, []string{"--help"}, timeout, false)
	if res.timedOut {
		add(Finding{
			ID:     "l1-help-exec",
			Level:  1,
			OK:     false,
			Detail: fmt.Sprintf("--help timed out after %s", timeout),
			Fix:    "Ensure --help prints usage quickly and exits without blocking.",
		})
		return -1, context.DeadlineExceeded
	}
	if res.runErr != nil {
		add(Finding{
			ID:     "l1-help-exec",
			Level:  1,
			OK:     false,
			Detail: fmt.Sprintf("running --help failed: %v", res.runErr),
			Fix:    "Ensure the binary is executable and responds to --help without hanging.",
		})
		return -1, res.runErr
	}

	// 1. --help exits 0 and writes non-empty usage to stdout.
	hasUsage := strings.Contains(strings.ToLower(res.stdout), "usage")
	if res.exitCode == 0 && strings.TrimSpace(res.stdout) != "" && hasUsage {
		add(Finding{
			ID:     "l1-help-usage",
			Level:  1,
			OK:     true,
			Detail: "--help exited 0 and printed usage text to stdout",
		})
	} else {
		preview := firstLinePreview(res.stdout)
		detail := fmt.Sprintf("--help exit=%d stdout_bytes=%d has_usage=%v (checks case-insensitive \"usage\")", res.exitCode, len(res.stdout), hasUsage)
		if preview != "" {
			detail += fmt.Sprintf("; first_line=%q", preview)
		}
		if len(res.stdout) == 0 && len(res.stderr) > 0 {
			detail += fmt.Sprintf("; stderr_bytes=%d stderr_first_line=%q (help text appears to be written to stderr instead of stdout)", len(res.stderr), firstLinePreview(res.stderr))
		}
		add(Finding{
			ID:     "l1-help-usage",
			Level:  1,
			OK:     false,
			Detail: detail,
			Fix:    "Make --help print conventional Usage: help text to stdout and exit 0.",
		})
	}

	// 2. No ANSI escapes on stdout when non-TTY / NO_COLOR=1.
	if !ansiRe.MatchString(res.stdout) {
		add(Finding{
			ID:     "l1-help-no-ansi",
			Level:  1,
			OK:     true,
			Detail: "--help emitted no ANSI escape sequences when piped with NO_COLOR=1",
		})
	} else {
		add(Finding{
			ID:     "l1-help-no-ansi",
			Level:  1,
			OK:     false,
			Detail: "--help emitted ANSI escape sequences on non-TTY stdout under NO_COLOR=1",
			Fix:    "Disable color when stdout is not a TTY or NO_COLOR is set.",
		})
	}

	// 3. Zero side effects in isolated HOME / cwd.
	if len(res.written) == 0 {
		add(Finding{
			ID:     "l1-help-no-side-effects",
			Level:  1,
			OK:     true,
			Detail: "--help wrote zero files to isolated HOME and cwd",
		})
	} else {
		fix := "Do not create config, cache, or dot-folders during --help."
		if isYoloLauncher(bin, res.written) {
			fix = fmt.Sprintf("Target resolved to a launcher wrapper writing into $HOME/.local; probe the compiled binary directly (e.g., ./%s or ~/.local/bin/%s).", filepath.Base(bin), filepath.Base(bin))
		}
		add(Finding{
			ID:     "l1-help-no-side-effects",
			Level:  1,
			OK:     false,
			Detail: fmt.Sprintf("--help wrote files in isolated dirs: %v", res.written),
			Fix:    fix,
		})
	}

	// 4. Concrete examples present in --help.
	low := strings.ToLower(res.stdout)
	hasExamples := strings.Contains(low, "example") || strings.Contains(res.stdout, filepath.Base(bin)+" ")
	if !hasExamples && len(prefixArgs) > 0 {
		scriptBase := filepath.Base(prefixArgs[len(prefixArgs)-1])
		hasExamples = strings.Contains(res.stdout, scriptBase+" ")
	}
	if hasExamples {
		add(Finding{
			ID:     "l1-help-examples",
			Level:  1,
			OK:     true,
			Detail: "--help includes concrete invocation examples",
		})
	} else {
		add(Finding{
			ID:     "l1-help-examples",
			Level:  1,
			OK:     false,
			Detail: "--help does not appear to include concrete invocation examples",
			Fix:    "Add an Examples: section with at least two runnable invocations.",
		})
	}

	// 5. Unknown subcommand exits non-zero (never false-green on typos).
	unkRes := runIsolated(ctx, bin, prefixArgs, []string{"__goldfish_nonexistent_subcommand_xyz"}, timeout, false)
	if unkRes.timedOut {
		add(Finding{
			ID:     "l1-unknown-subcommand-nonzero",
			Level:  1,
			OK:     false,
			Detail: fmt.Sprintf("unknown subcommand timed out after %s", timeout),
			Fix:    "Reject unknown subcommands immediately and exit non-zero.",
		})
	} else if unkRes.runErr == nil && unkRes.exitCode != 0 && len(unkRes.written) == 0 {
		add(Finding{
			ID:     "l1-unknown-subcommand-nonzero",
			Level:  1,
			OK:     true,
			Detail: fmt.Sprintf("unknown subcommand exited non-zero (%d) with zero side effects", unkRes.exitCode),
		})
	} else if unkRes.runErr != nil {
		add(Finding{
			ID:     "l1-unknown-subcommand-nonzero",
			Level:  1,
			OK:     false,
			Detail: fmt.Sprintf("unknown subcommand probe failed to run: %v", unkRes.runErr),
			Fix:    "Exit non-zero cleanly when given an unknown subcommand.",
		})
	} else if unkRes.exitCode == 0 {
		add(Finding{
			ID:     "l1-unknown-subcommand-nonzero",
			Level:  1,
			OK:     false,
			Detail: "unknown subcommand exited 0 (false-green on invalid verb)",
			Fix:    "Return a non-zero exit code (e.g., 2) when invoked with an unknown subcommand.",
		})
	} else {
		fix := "Reject unknown subcommands before creating any config, cache, or state files."
		if isYoloLauncher(bin, unkRes.written) {
			fix = fmt.Sprintf("Target resolved to a launcher wrapper writing into $HOME/.local; probe the compiled binary directly (e.g., ./%s or ~/.local/bin/%s).", filepath.Base(bin), filepath.Base(bin))
		}
		add(Finding{
			ID:     "l1-unknown-subcommand-nonzero",
			Level:  1,
			OK:     false,
			Detail: fmt.Sprintf("unknown subcommand wrote files in isolated dirs: %v", unkRes.written),
			Fix:    fix,
		})
	}
	return res.exitCode, res.runErr
}

func runL2(ctx context.Context, bin string, prefixArgs []string, probes *ProbeConfig, timeout time.Duration, add func(Finding)) []string {
	candidates := [][]string{
		{"__schema"},
		{"docs", "--output", "json"},
		{"docs", "--json"},
		{"--schema"},
	}
	if probes != nil && len(probes.DiscoveryArgs) > 0 {
		candidates = [][]string{probes.DiscoveryArgs}
	}

	var discArgs []string
	var res isolatedResult
	var obj map[string]any
	var attempts []string
	matched := false

	for _, cand := range candidates {
		r := runIsolated(ctx, bin, prefixArgs, cand, timeout, false)
		if r.timedOut {
			attempts = append(attempts, fmt.Sprintf("%v timed out after %s", cand, timeout))
			continue
		}
		if r.runErr != nil {
			attempts = append(attempts, fmt.Sprintf("%v exec_err=%v", cand, r.runErr))
			continue
		}
		if r.exitCode != 0 {
			errPreview := firstLinePreview(r.stderr)
			if errPreview != "" {
				attempts = append(attempts, fmt.Sprintf("%v exit=%d (%s)", cand, r.exitCode, errPreview))
			} else {
				attempts = append(attempts, fmt.Sprintf("%v exit=%d", cand, r.exitCode))
			}
			continue
		}
		var parsed map[string]any
		if err := json.Unmarshal([]byte(r.stdout), &parsed); err != nil {
			attempts = append(attempts, fmt.Sprintf("%v exit=0 invalid_json=%v", cand, err))
			continue
		}
		discArgs = cand
		res = r
		obj = parsed
		matched = true
		break
	}

	if !matched {
		add(Finding{
			ID:     "l2-discovery-json",
			Level:  2,
			OK:     false,
			Detail: fmt.Sprintf("all discovery probes failed: %s", strings.Join(attempts, "; ")),
			Fix:    "Implement `<tool> __schema` (CLI Schema v1), `docs --output json`, or `--schema` exiting 0 with valid JSON on stdout (single-verb scripts may target Level 1).",
		})
		return nil
	}

	if ansiRe.MatchString(res.stdout) {
		add(Finding{
			ID:     "l2-discovery-no-ansi",
			Level:  2,
			OK:     false,
			Detail: fmt.Sprintf("%v emitted ANSI escapes on JSON stdout", discArgs),
			Fix:    "Never emit ANSI escape sequences or banners to stdout in JSON mode.",
		})
	}

	// If using CLI Schema v1 (__schema), verify required root keys.
	if len(discArgs) == 1 && discArgs[0] == "__schema" {
		var missing []string
		if v, ok := obj["schemaVersion"].(float64); !ok || v != 1 {
			missing = append(missing, "schemaVersion=1")
		}
		if s, ok := obj["name"].(string); !ok || strings.TrimSpace(s) == "" {
			missing = append(missing, "name")
		}
		if s, ok := obj["version"].(string); !ok || strings.TrimSpace(s) == "" {
			missing = append(missing, "version")
		}
		if len(missing) > 0 {
			add(Finding{
				ID:     "l2-cli-schema-v1",
				Level:  2,
				OK:     false,
				Detail: fmt.Sprintf("__schema missing required CLI Schema v1 root fields: %v", missing),
				Fix:    "Include schemaVersion: 1, name, and version in __schema output.",
			})
		} else {
			add(Finding{
				ID:     "l2-cli-schema-v1",
				Level:  2,
				OK:     true,
				Detail: "__schema returned valid CLI Schema v1 root object",
			})
		}
	} else {
		add(Finding{
			ID:     "l2-discovery-json",
			Level:  2,
			OK:     true,
			Detail: fmt.Sprintf("%v returned a valid JSON object", discArgs),
		})
	}

	if len(res.written) == 0 {
		add(Finding{
			ID:     "l2-discovery-no-side-effects",
			Level:  2,
			OK:     true,
			Detail: fmt.Sprintf("%v wrote zero files to isolated HOME and cwd", discArgs),
		})
	} else {
		add(Finding{
			ID:     "l2-discovery-no-side-effects",
			Level:  2,
			OK:     false,
			Detail: fmt.Sprintf("%v wrote files in isolated dirs: %v", discArgs, res.written),
			Fix:    "Discovery commands must be strictly read-only and never write dot-folders or caches.",
		})
	}
	return discArgs
}

func runL3(ctx context.Context, bin string, prefixArgs []string, probes *ProbeConfig, timeout time.Duration, add func(Finding)) {
	if probes == nil || len(probes.Probes) == 0 {
		add(Finding{
			ID:     "l3-probes-configured",
			Level:  3,
			OK:     false,
			Detail: "Level 3 requested but no explain/why probes were configured",
			Fix:    "Pass --probes <file.json> with at least one L3 DecisionEnvelope probe case.",
		})
		return
	}

	binBase := filepath.Base(bin)
	for _, tc := range probes.Probes {
		idPrefix := "l3-probe-" + sanitizeID(tc.Name)
		res := runIsolated(ctx, bin, prefixArgs, tc.Args, timeout, tc.UseCallerCwd)
		if res.runErr != nil {
			add(Finding{
				ID:     idPrefix,
				Level:  3,
				OK:     false,
				Detail: fmt.Sprintf("probe %q (%v) exec error: %v", tc.Name, tc.Args, res.runErr),
				Fix:    "Ensure the explain/why probe command executes without crashing or timing out.",
			})
			continue
		}
		if res.exitCode != 0 && !tc.AllowNonZeroExit {
			add(Finding{
				ID:     idPrefix + "-exit",
				Level:  3,
				OK:     false,
				Detail: fmt.Sprintf("probe %q exited %d (set allow_non_zero_exit: true for refusal probes)", tc.Name, res.exitCode),
				Fix:    "Return exit 0 for allow/preflight or mark refusal probes with allow_non_zero_exit: true.",
			})
		}

		if len(res.written) > 0 {
			add(Finding{
				ID:     idPrefix + "-readonly",
				Level:  3,
				OK:     false,
				Detail: fmt.Sprintf("probe %q mutated isolated dirs: %v", tc.Name, res.written),
				Fix:    "Preflight (explain/why) commands must be strictly read-only.",
			})
		}

		env, errs := decision.ParseAndValidate([]byte(res.stdout))
		if len(errs) > 0 {
			add(Finding{
				ID:     idPrefix + "-envelope",
				Level:  3,
				OK:     false,
				Detail: fmt.Sprintf("probe %q DecisionEnvelope invalid: %s", tc.Name, strings.Join(errs, "; ")),
				Fix:    "Conform stdout JSON to schemas/decision-envelope.schema.json.",
			})
			continue
		}

		var expectErrs []string
		if tc.ExpectDecision != "" && env.Decision != tc.ExpectDecision {
			expectErrs = append(expectErrs, fmt.Sprintf("decision=%q want %q", env.Decision, tc.ExpectDecision))
		}
		if tc.ExpectLayer != "" && env.Layer != tc.ExpectLayer {
			expectErrs = append(expectErrs, fmt.Sprintf("layer=%q want %q", env.Layer, tc.ExpectLayer))
		}
		if tc.ExpectActor != "" && env.Actor != tc.ExpectActor {
			expectErrs = append(expectErrs, fmt.Sprintf("actor=%q want %q", env.Actor, tc.ExpectActor))
		}
		if len(expectErrs) > 0 {
			add(Finding{
				ID:     idPrefix + "-expect",
				Level:  3,
				OK:     false,
				Detail: fmt.Sprintf("probe %q mismatch: %s", tc.Name, strings.Join(expectErrs, "; ")),
				Fix:    "Align emitted decision/layer/actor with the actual boundary and next mover.",
			})
			continue
		}

		add(Finding{
			ID:     idPrefix + "-envelope",
			Level:  3,
			OK:     true,
			Detail: fmt.Sprintf("probe %q emitted valid DecisionEnvelope (decision=%s layer=%s actor=%s)", tc.Name, env.Decision, env.Layer, env.Actor),
		})

		// Hint-truth check for agent_next commands targeting this binary or PATH executables.
		for idx, hint := range env.AgentNext {
			fields := strings.Fields(hint)
			if len(fields) == 0 {
				continue
			}
			hintID := fmt.Sprintf("%s-hint-%d", idPrefix, idx)
			if fields[0] == binBase || fields[0] == bin {
				// Probe `<bin> <subcommand...> --help` for leading literal verb tokens.
				sub := leadingSubcommands(fields[1:])
				helpArgs := append(sub, "--help")
				hRes := runIsolated(ctx, bin, prefixArgs, helpArgs, timeout, false)
				if hRes.runErr == nil && hRes.exitCode == 0 {
					add(Finding{
						ID:     hintID,
						Level:  3,
						OK:     true,
						Detail: fmt.Sprintf("agent_next[%d] %q resolved cleanly (%v)", idx, hint, helpArgs),
					})
				} else {
					add(Finding{
						ID:     hintID,
						Level:  3,
						OK:     false,
						Detail: fmt.Sprintf("agent_next[%d] %q failed --help check (%v exit=%d)", idx, hint, helpArgs, hRes.exitCode),
						Fix:    "Ensure every command named in agent_next actually exists and supports --help.",
					})
				}
			} else if _, err := exec.LookPath(fields[0]); err != nil {
				add(Finding{
					ID:     hintID,
					Level:  3,
					OK:     false,
					Detail: fmt.Sprintf("agent_next[%d] %q references executable %q not found on PATH", idx, hint, fields[0]),
					Fix:    "Ensure every executable named in agent_next exists on PATH.",
				})
			} else {
				add(Finding{
					ID:     hintID,
					Level:  3,
					OK:     true,
					Detail: fmt.Sprintf("agent_next[%d] executable %q found on PATH", idx, fields[0]),
				})
			}
		}
	}
}

func runGoodCitizen(ctx context.Context, bin string, prefixArgs, matchedDiscArgs []string, helpExitCode int, helpExecErr error, probes *ProbeConfig, timeout time.Duration, add func(Finding)) {
	// 1. Read-only 0555 HOME & XDG_CACHE_HOME degradation probe.
	var roOK bool
	var roDetail string
	roFix := "Degrade gracefully on EROFS/EPERM when HOME or XDG_CACHE_HOME is mounted read-only (see GOOD-CITIZEN.md §1)."
	if helpExecErr != nil || helpExitCode != 0 {
		roOK = false
		roDetail = fmt.Sprintf("skipped: baseline --help already exited %d under writable HOME (fix l1-help-usage first)", helpExitCode)
		roFix = "Fix --help under normal writable HOME before evaluating read-only HOME/XDG_CACHE_HOME degradation."
	} else {
		roHelp := runIsolatedWithOpts(ctx, bin, prefixArgs, []string{"--help"}, timeout, false, true)
		roOK = !roHelp.timedOut && roHelp.runErr == nil && roHelp.exitCode == 0
		roDetail = "--help succeeded with read-only (0555) HOME and XDG_CACHE_HOME"
		if !roOK {
			if roHelp.timedOut {
				roDetail = fmt.Sprintf("--help timed out after %s under read-only (0555) HOME/XDG_CACHE_HOME", timeout)
			} else {
				roDetail = fmt.Sprintf("--help failed under read-only (0555) HOME/XDG_CACHE_HOME (exit=%d err=%v stderr=%q)", roHelp.exitCode, roHelp.runErr, firstLinePreview(roHelp.stderr))
			}
		} else if len(matchedDiscArgs) > 0 {
			roDisc := runIsolatedWithOpts(ctx, bin, prefixArgs, matchedDiscArgs, timeout, false, true)
			if roDisc.timedOut || roDisc.runErr != nil || roDisc.exitCode != 0 {
				roOK = false
				if roDisc.timedOut {
					roDetail = fmt.Sprintf("%v timed out after %s under read-only (0555) HOME/XDG_CACHE_HOME", matchedDiscArgs, timeout)
				} else {
					roDetail = fmt.Sprintf("%v failed under read-only (0555) HOME/XDG_CACHE_HOME (exit=%d err=%v stderr=%q)", matchedDiscArgs, roDisc.exitCode, roDisc.runErr, firstLinePreview(roDisc.stderr))
				}
			} else {
				roDetail = fmt.Sprintf("--help and %v succeeded with read-only (0555) HOME and XDG_CACHE_HOME", matchedDiscArgs)
			}
		}
	}
	add(Finding{
		ID:       "gc-readonly-cache-home",
		Level:    0,
		Advisory: true,
		OK:       roOK,
		Detail:   roDetail,
		Fix:      roFix,
	})

	// 2. Advisory doctor --json capability check.
	docCandidates := [][]string{{"doctor", "--json"}, {"doctor", "--output", "json"}}
	docOK := false
	var docAttempts []string
	for _, cand := range docCandidates {
		r := runIsolated(ctx, bin, prefixArgs, cand, timeout, false)
		if r.timedOut {
			docAttempts = append(docAttempts, fmt.Sprintf("%v timed out after %s", cand, timeout))
			continue
		}
		if r.runErr != nil {
			docAttempts = append(docAttempts, fmt.Sprintf("%v exec_err=%v", cand, r.runErr))
			continue
		}
		var obj map[string]any
		if err := json.Unmarshal([]byte(r.stdout), &obj); err != nil {
			if r.exitCode != 0 {
				docAttempts = append(docAttempts, fmt.Sprintf("%v exit=%d", cand, r.exitCode))
			} else {
				docAttempts = append(docAttempts, fmt.Sprintf("%v invalid_json=%v", cand, err))
			}
			continue
		}
		if ansiRe.MatchString(r.stdout) {
			docAttempts = append(docAttempts, fmt.Sprintf("%v emitted ANSI", cand))
			continue
		}
		docOK = true
		detail := fmt.Sprintf("%v returned a clean JSON capability/health object", cand)
		if r.exitCode != 0 {
			detail = fmt.Sprintf("%v returned a clean JSON capability/health object (exit=%d, unhealthy in isolated HOME)", cand, r.exitCode)
		}
		add(Finding{
			ID:       "gc-doctor-json",
			Level:    0,
			Advisory: true,
			OK:       true,
			Detail:   detail,
		})
		break
	}
	if !docOK {
		add(Finding{
			ID:       "gc-doctor-json",
			Level:    0,
			Advisory: true,
			OK:       false,
			Detail:   fmt.Sprintf("no doctor JSON surface detected (%s)", strings.Join(docAttempts, "; ")),
			Fix:      "For batch/jailed CLIs, consider adding `doctor --json` reporting required vs. optional capabilities (see GOOD-CITIZEN.md §4).",
		})
	}

	// 3. Advisory paths --json / info --json storage visibility check.
	pathCandidates := [][]string{
		{"paths", "--json"},
		{"paths", "--output", "json"},
		{"info", "--json"},
		{"info", "--output", "json"},
	}
	pathsOK := false
	var pathsAttempts []string
	for _, cand := range pathCandidates {
		r := runIsolated(ctx, bin, prefixArgs, cand, timeout, false)
		if r.timedOut {
			pathsAttempts = append(pathsAttempts, fmt.Sprintf("%v timed out after %s", cand, timeout))
			continue
		}
		if r.runErr != nil {
			pathsAttempts = append(pathsAttempts, fmt.Sprintf("%v exec_err=%v", cand, r.runErr))
			continue
		}
		if r.exitCode != 0 {
			pathsAttempts = append(pathsAttempts, fmt.Sprintf("%v exit=%d", cand, r.exitCode))
			continue
		}
		if len(r.written) > 0 {
			pathsAttempts = append(pathsAttempts, fmt.Sprintf("%v wrote files: %v", cand, r.written))
			continue
		}
		var obj map[string]any
		if err := json.Unmarshal([]byte(r.stdout), &obj); err != nil {
			pathsAttempts = append(pathsAttempts, fmt.Sprintf("%v invalid_json=%v", cand, err))
			continue
		}
		if ansiRe.MatchString(r.stdout) {
			pathsAttempts = append(pathsAttempts, fmt.Sprintf("%v emitted ANSI", cand))
			continue
		}
		pathsOK = true
		add(Finding{
			ID:       "gc-paths-json",
			Level:    0,
			Advisory: true,
			OK:       true,
			Detail:   fmt.Sprintf("%v returned a clean JSON storage/paths object with zero side effects", cand),
		})
		break
	}
	if !pathsOK {
		add(Finding{
			ID:       "gc-paths-json",
			Level:    0,
			Advisory: true,
			OK:       false,
			Detail:   fmt.Sprintf("no read-only paths/info JSON surface detected (%s)", strings.Join(pathsAttempts, "; ")),
			Fix:      "For tools with implicit storage, consider exposing `paths --json` or `info --json` reporting canonical data vs. cache/state paths (see GOOD-CITIZEN.md §1).",
		})
	}

	// 4. Optional SIGTERM process-group reaping probe when configured in goldfish.json.
	if probes != nil && probes.ShutdownProbe != nil && len(probes.ShutdownProbe.Args) > 0 {
		probeSIGTERMReaping(ctx, bin, prefixArgs, probes.ShutdownProbe, add)
	}
}

func leadingSubcommands(tokens []string) []string {
	var out []string
	for _, t := range tokens {
		if strings.HasPrefix(t, "-") || strings.HasPrefix(t, "<") || strings.HasPrefix(t, "[") || strings.Contains(t, "/") || strings.Contains(t, ":") {
			break
		}
		out = append(out, t)
		// Usually 1-2 verb tokens max; keep it to the first verb for black-box safety.
		if len(out) == 1 {
			break
		}
	}
	return out
}

func replaceEnv(env []string, overrides map[string]string) []string {
	out := make([]string, 0, len(env)+len(overrides))
	for _, entry := range env {
		k, _, _ := strings.Cut(entry, "=")
		if _, replaced := overrides[k]; !replaced {
			out = append(out, entry)
		}
	}
	for k, v := range overrides {
		out = append(out, k+"="+v)
	}
	return out
}

func listDirEntries(dir, label string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		out = append(out, label+"/"+e.Name())
	}
	return out
}

func sanitizeID(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	res := strings.Trim(b.String(), "-")
	if res == "" {
		return "case"
	}
	return res
}
