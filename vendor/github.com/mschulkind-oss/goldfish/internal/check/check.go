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

// ProbeConfig optionally customizes L2 discovery and L3 explain/why probe cases.
type ProbeConfig struct {
	DiscoveryArgs []string      `json:"discovery_args,omitempty"`
	Probes        []ExplainCase `json:"probes,omitempty"`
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
	Binary  string
	Level   int // 1, 2, or 3
	Probes  *ProbeConfig
	Timeout time.Duration
}

// Finding is the result of one conformance check.
type Finding struct {
	ID     string `json:"id"`
	Level  int    `json:"level"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
	Fix    string `json:"fix,omitempty"`
}

// Report is the single typed value projected into human table, JSON, and exit code.
type Report struct {
	Binary   string    `json:"binary"`
	Level    int       `json:"level"`
	OK       bool      `json:"ok"`
	Passed   int       `json:"passed"`
	Failed   int       `json:"failed"`
	Findings []Finding `json:"findings"`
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

	rep := Report{
		Binary: opts.Binary,
		Level:  opts.Level,
	}

	add := func(f Finding) {
		rep.Findings = append(rep.Findings, f)
		if f.OK {
			rep.Passed++
		} else {
			rep.Failed++
		}
	}

	binPath, err := exec.LookPath(opts.Binary)
	if err != nil {
		add(Finding{
			ID:     "binary-resolvable",
			Level:  1,
			OK:     false,
			Detail: fmt.Sprintf("could not find binary %q: %v", opts.Binary, err),
			Fix:    "Pass a binary on PATH or an explicit path (e.g., ./mytool).",
		})
		rep.OK = false
		return rep
	}

	// --- Level 1: Self-Documenting & Honest ---
	runL1(ctx, binPath, opts.Timeout, add)

	// --- Level 2: Machine-Discoverable ---
	if opts.Level >= 2 {
		runL2(ctx, binPath, opts.Probes, opts.Timeout, add)
	}

	// --- Level 3: Governed Preflight & Handoff ---
	if opts.Level >= 3 {
		runL3(ctx, binPath, opts.Probes, opts.Timeout, add)
	}

	rep.OK = rep.Failed == 0
	return rep
}

type isolatedResult struct {
	stdout   string
	stderr   string
	exitCode int
	written  []string
	runErr   error
}

func runIsolated(ctx context.Context, bin string, args []string, timeout time.Duration, useCallerCwd bool) isolatedResult {
	base, err := os.MkdirTemp("", "goldfish-*")
	if err != nil {
		return isolatedResult{runErr: err}
	}
	defer os.RemoveAll(base)

	cwd := filepath.Join(base, "cwd")
	home := filepath.Join(base, "home")
	if err := os.MkdirAll(cwd, 0o755); err != nil {
		return isolatedResult{runErr: err}
	}
	if err := os.MkdirAll(home, 0o755); err != nil {
		return isolatedResult{runErr: err}
	}

	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(runCtx, bin, args...)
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
		stdout: outBuf.String(),
		stderr: errBuf.String(),
	}
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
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

func runL1(ctx context.Context, bin string, timeout time.Duration, add func(Finding)) {
	res := runIsolated(ctx, bin, []string{"--help"}, timeout, false)
	if res.runErr != nil {
		add(Finding{
			ID:     "l1-help-exec",
			Level:  1,
			OK:     false,
			Detail: fmt.Sprintf("running --help failed: %v", res.runErr),
			Fix:    "Ensure the binary is executable and responds to --help without hanging.",
		})
		return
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
		add(Finding{
			ID:     "l1-help-usage",
			Level:  1,
			OK:     false,
			Detail: fmt.Sprintf("--help exit=%d stdout_bytes=%d has_usage=%v", res.exitCode, len(res.stdout), hasUsage),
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
		add(Finding{
			ID:     "l1-help-no-side-effects",
			Level:  1,
			OK:     false,
			Detail: fmt.Sprintf("--help wrote files in isolated dirs: %v", res.written),
			Fix:    "Do not create config, cache, or dot-folders during --help.",
		})
	}

	// 4. Concrete examples present in --help.
	low := strings.ToLower(res.stdout)
	hasExamples := strings.Contains(low, "example") || strings.Contains(res.stdout, filepath.Base(bin)+" ")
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
	unkRes := runIsolated(ctx, bin, []string{"__goldfish_nonexistent_subcommand_xyz"}, timeout, false)
	if unkRes.runErr == nil && unkRes.exitCode != 0 && len(unkRes.written) == 0 {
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
		add(Finding{
			ID:     "l1-unknown-subcommand-nonzero",
			Level:  1,
			OK:     false,
			Detail: fmt.Sprintf("unknown subcommand wrote files in isolated dirs: %v", unkRes.written),
			Fix:    "Reject unknown subcommands before creating any config, cache, or state files.",
		})
	}
}

func runL2(ctx context.Context, bin string, probes *ProbeConfig, timeout time.Duration, add func(Finding)) {
	discArgs := []string{"__schema"}
	if probes != nil && len(probes.DiscoveryArgs) > 0 {
		discArgs = probes.DiscoveryArgs
	}

	res := runIsolated(ctx, bin, discArgs, timeout, false)
	if res.runErr != nil {
		add(Finding{
			ID:     "l2-discovery-exec",
			Level:  2,
			OK:     false,
			Detail: fmt.Sprintf("running %v failed: %v", discArgs, res.runErr),
			Fix:    "Implement `<tool> __schema` (CLI Schema v1) or configure discovery_args (e.g., `docs --output json`).",
		})
		return
	}

	if res.exitCode != 0 {
		add(Finding{
			ID:     "l2-discovery-json",
			Level:  2,
			OK:     false,
			Detail: fmt.Sprintf("%v exited %d (stderr: %s)", discArgs, res.exitCode, strings.TrimSpace(res.stderr)),
			Fix:    "Implement `<tool> __schema` (CLI Schema v1) or `docs --output json` exiting 0 with valid JSON on stdout.",
		})
		return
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

	var obj map[string]any
	if err := json.Unmarshal([]byte(res.stdout), &obj); err != nil {
		add(Finding{
			ID:     "l2-discovery-json",
			Level:  2,
			OK:     false,
			Detail: fmt.Sprintf("%v stdout is not a valid JSON object: %v", discArgs, err),
			Fix:    "Emit strict UTF-8 JSON object to stdout and route diagnostics to stderr.",
		})
		return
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
}

func runL3(ctx context.Context, bin string, probes *ProbeConfig, timeout time.Duration, add func(Finding)) {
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
		res := runIsolated(ctx, bin, tc.Args, timeout, tc.UseCallerCwd)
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
				hRes := runIsolated(ctx, bin, helpArgs, timeout, false)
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
