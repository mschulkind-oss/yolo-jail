package clitest

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/goldfish/internal/check"
)

var ansiRe = regexp.MustCompile(`\x1b\[[0-9;]*[a-zA-Z]`)

// ProbeConfig customizes L2 discovery and L3 preflight/refusal probes.
type ProbeConfig struct {
	DiscoveryArgs []string
	Probes        []ExplainCase
}

// ExplainCase defines one L3 black-box DecisionEnvelope probe invocation.
type ExplainCase struct {
	Name             string
	Args             []string
	ExpectDecision   string
	ExpectLayer      string
	ExpectActor      string
	AllowNonZeroExit bool
	UseCallerCwd     bool
}

// ConformanceOptions configures AssertConformance without exposing internal packages.
type ConformanceOptions struct {
	Binary  string
	Level   int // 1, 2, or 3
	Probes  *ProbeConfig
	Timeout time.Duration
}

// AssertZeroSideEffects runs bin with args in an isolated empty HOME, XDG_*,
// and working directory (with NO_COLOR=1) and fails the test if any file or
// directory is created. Returns stdout, stderr, and exitCode for further assertions.
func AssertZeroSideEffects(t testing.TB, bin string, args ...string) (string, string, int) {
	t.Helper()

	base := t.TempDir()
	cwd := filepath.Join(base, "cwd")
	home := filepath.Join(base, "home")
	if err := os.MkdirAll(cwd, 0o755); err != nil {
		t.Fatalf("clitest: mkdir cwd: %v", err)
	}
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatalf("clitest: mkdir home: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = cwd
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
	err := cmd.Run()

	exitCode := 0
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			exitCode = exitErr.ExitCode()
		} else {
			t.Fatalf("clitest: exec %s %v failed: %v", bin, args, err)
		}
	}

	var written []string
	written = append(written, listEntries(cwd, "cwd")...)
	written = append(written, listEntries(home, "home")...)
	if len(written) > 0 {
		t.Errorf("clitest: %s %v wrote files in isolated dirs: %v", bin, args, written)
	}

	return outBuf.String(), errBuf.String(), exitCode
}

// AssertNoANSI fails the test if output contains any ANSI escape sequences.
func AssertNoANSI(t testing.TB, output string) {
	t.Helper()
	if ansiRe.MatchString(output) {
		t.Errorf("clitest: unexpected ANSI escape sequence in output:\n%q", output)
	}
}

// AssertHintsResolve verifies that every CLI hint targeting bin resolves cleanly
// via `<bin> <subcommand> --help` (exit 0), and any external command exists on PATH.
func AssertHintsResolve(t testing.TB, bin string, hints []string) {
	t.Helper()
	binBase := filepath.Base(bin)
	for i, hint := range hints {
		fields := strings.Fields(hint)
		if len(fields) == 0 {
			t.Errorf("clitest: hints[%d] is empty", i)
			continue
		}
		if fields[0] == binBase || fields[0] == bin {
			sub := leadingVerb(fields[1:])
			helpArgs := append(sub, "--help")
			_, stderr, code := AssertZeroSideEffects(t, bin, helpArgs...)
			if code != 0 {
				t.Errorf("clitest: hints[%d] %q failed %v (exit=%d stderr=%q)", i, hint, helpArgs, code, strings.TrimSpace(stderr))
			}
		} else if _, err := exec.LookPath(fields[0]); err != nil {
			t.Errorf("clitest: hints[%d] %q references executable %q not found on PATH", i, hint, fields[0])
		}
	}
}

// AssertConformance runs the black-box L1-L3 conformance engine inside go test
// and fails the test with per-finding diagnostics if any check fails.
func AssertConformance(t testing.TB, opts ConformanceOptions) {
	t.Helper()

	var probes *check.ProbeConfig
	if opts.Probes != nil {
		probes = &check.ProbeConfig{
			DiscoveryArgs: opts.Probes.DiscoveryArgs,
		}
		for _, p := range opts.Probes.Probes {
			probes.Probes = append(probes.Probes, check.ExplainCase{
				Name:             p.Name,
				Args:             p.Args,
				ExpectDecision:   p.ExpectDecision,
				ExpectLayer:      p.ExpectLayer,
				ExpectActor:      p.ExpectActor,
				AllowNonZeroExit: p.AllowNonZeroExit,
				UseCallerCwd:     p.UseCallerCwd,
			})
		}
	}

	rep := check.Run(context.Background(), check.Options{
		Binary:  opts.Binary,
		Level:   opts.Level,
		Probes:  probes,
		Timeout: opts.Timeout,
	})
	if !rep.OK {
		for _, f := range rep.Findings {
			if !f.OK {
				t.Errorf("clitest conformance [%s]: %s (fix: %s)", f.ID, f.Detail, f.Fix)
			}
		}
	}
}

func leadingVerb(tokens []string) []string {
	if len(tokens) == 0 {
		return nil
	}
	tok := tokens[0]
	if strings.HasPrefix(tok, "-") || strings.HasPrefix(tok, "<") || strings.HasPrefix(tok, "[") || strings.Contains(tok, "/") || strings.Contains(tok, ":") {
		return nil
	}
	return []string{tok}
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

func listEntries(dir, label string) []string {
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
