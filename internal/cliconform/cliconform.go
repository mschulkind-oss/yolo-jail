// Package cliconform is the shared Goldfish conformance harness for yolo's
// user-facing binaries. Each binary's own test calls Check with the binary's
// checked-in goldfish.json, so the probe specs are exercised on every
// `go test -short` run and cannot rot unnoticed.
//
// It builds the binary offline (the repository's vendor/ tree is used
// automatically), then asserts four things through the goldfish clitest
// package: zero side effects on read-only verbs, zero ANSI on a non-TTY with
// NO_COLOR set, every command hint in --help resolving via --help, and the
// goldfish black-box level (JSON discovery and exit codes).
package cliconform

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/goldfish/pkg/clitest"
)

// Spec says what one binary is held to.
type Spec struct {
	// Package is the go package path to build, relative to the test's working
	// directory (for example "." from a cmd/<bin> test).
	Package string
	// Name is the binary's name; it is also the first word of its hints.
	Name string
	// GoldfishJSON is the path of the checked-in probe spec.
	GoldfishJSON string
	// Level is the goldfish level the binary claims (1 or 2).
	Level int
	// ReadOnly lists argument vectors that must exit 0 with no side effects.
	ReadOnly [][]string
	// PassThrough marks a wrapper that forwards every argument to another
	// program (yolo-log), so `<bin> <verb> --help` belongs to that program and
	// a hint resolves through the binary's own --help only.
	PassThrough bool
}

type probeFile struct {
	DiscoveryArgs []string `json:"discovery_args"`
	Probes        []struct {
		Name             string   `json:"name"`
		Args             []string `json:"args"`
		ExpectDecision   string   `json:"expect_decision"`
		ExpectLayer      string   `json:"expect_layer"`
		ExpectActor      string   `json:"expect_actor"`
		AllowNonZeroExit bool     `json:"allow_non_zero_exit"`
		UseCallerCwd     bool     `json:"use_caller_cwd"`
	} `json:"probes"`
}

// Build compiles the binary named by spec into a fresh test temp dir.
func Build(t *testing.T, spec Spec) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), spec.Name)
	out, err := exec.Command("go", "build", "-o", bin, spec.Package).CombinedOutput()
	if err != nil {
		t.Fatalf("go build %s: %v\n%s", spec.Package, err, out)
	}
	return bin
}

// Check runs the whole conformance set for spec.
func Check(t *testing.T, spec Spec) {
	t.Helper()
	bin := Build(t, spec)

	raw, err := os.ReadFile(spec.GoldfishJSON)
	if err != nil {
		t.Fatalf("read probe spec: %v", err)
	}
	var pf probeFile
	if err := json.Unmarshal(raw, &pf); err != nil {
		t.Fatalf("%s is not valid JSON: %v", spec.GoldfishJSON, err)
	}
	cfg := &clitest.ProbeConfig{DiscoveryArgs: pf.DiscoveryArgs}
	for _, p := range pf.Probes {
		cfg.Probes = append(cfg.Probes, clitest.ExplainCase{
			Name: p.Name, Args: p.Args, ExpectDecision: p.ExpectDecision,
			ExpectLayer: p.ExpectLayer, ExpectActor: p.ExpectActor,
			AllowNonZeroExit: p.AllowNonZeroExit, UseCallerCwd: p.UseCallerCwd,
		})
	}
	clitest.AssertConformance(t, clitest.ConformanceOptions{
		Binary: bin, Level: spec.Level, Probes: cfg, Timeout: 20 * time.Second,
	})

	readOnly := append([][]string{{"--help"}}, spec.ReadOnly...)
	for _, args := range readOnly {
		stdout, stderr, code := clitest.AssertZeroSideEffects(t, bin, args...)
		if code != 0 {
			t.Errorf("%s %v exited %d, want 0 (stderr=%q)", spec.Name, args, code, stderr)
		}
		clitest.AssertNoANSI(t, stdout)
		clitest.AssertNoANSI(t, stderr)
	}

	help, _, _ := clitest.AssertZeroSideEffects(t, bin, "--help")
	hints := HelpHints(help, spec.Name)
	if len(hints) == 0 {
		t.Errorf("%s --help prints no runnable example", spec.Name)
	}
	if spec.PassThrough {
		for i, h := range hints {
			hints[i] = strings.Fields(h)[0]
		}
	}
	clitest.AssertHintsResolve(t, bin, hints)
}

var comment = regexp.MustCompile(`\s+#.*$`)

// HelpHints returns the command lines under the "Examples:" heading of help
// that start with name, trailing comments removed.
func HelpHints(help, name string) []string {
	var hints []string
	in := false
	for _, line := range strings.Split(help, "\n") {
		trim := strings.TrimSpace(line)
		switch {
		case trim == "Examples:":
			in = true
		case in && trim == "":
			if len(hints) > 0 {
				in = false
			}
		case in && strings.HasPrefix(trim, name+" "), in && trim == name:
			hints = append(hints, comment.ReplaceAllString(trim, ""))
		}
	}
	return hints
}
