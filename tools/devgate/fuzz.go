package main

import (
	"flag"
	"fmt"
	"io"
	"os/exec"
	"sort"
	"strings"
)

type multiStringFlag []string

func (m *multiStringFlag) String() string { return strings.Join(*m, ",") }
func (m *multiStringFlag) Set(v string) error {
	*m = append(*m, v)
	return nil
}

func listFuzzTargets(root, pkg string) ([]string, bool) {
	cmd := exec.Command("go", "test", "-short", "-list", "^Fuzz", pkg)
	cmd.Dir = root
	out, err := cmd.CombinedOutput()
	if err != nil {
		return nil, false
	}
	var targets []string
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "Fuzz") {
			targets = append(targets, line)
		}
	}
	return targets, true
}

func runFuzzCmd(args []string, outw, errw io.Writer) int {
	fs := flag.NewFlagSet("fuzz", flag.ContinueOnError)
	fs.SetOutput(errw)
	fuzztime := fs.String("fuzztime", "10s", "fuzz duration per target")
	var pkgs multiStringFlag
	fs.Var(&pkgs, "pkg", "restrict to package (repeatable)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	root, err := repoRoot()
	if err != nil {
		fmt.Fprintf(errw, "run-fuzz: %v\n", err)
		return 1
	}
	selected, err := packagePatterns(root, nil)
	if err != nil {
		fmt.Fprintf(errw, "run-fuzz: %v\n", err)
		return 1
	}
	if len(pkgs) > 0 {
		allowed := map[string]bool{}
		for _, p := range selected {
			allowed[p] = true
		}
		var unknown []string
		for _, p := range pkgs {
			if !allowed[p] {
				unknown = append(unknown, p)
			}
		}
		if len(unknown) > 0 {
			sort.Strings(unknown)
			fmt.Fprintf(errw, "run-fuzz: requested package is not selected by Git-visible Go files: %s\n", strings.Join(unknown, ", "))
			return 1
		}
		selected = pkgs
	}
	var failed []string
	for _, pkg := range selected {
		targets, ok := listFuzzTargets(root, pkg)
		if !ok {
			failed = append(failed, pkg+" (listing targets)")
			continue
		}
		for _, target := range targets {
			fmt.Fprintf(outw, "== fuzz %s %s (%s)\n", pkg, target, *fuzztime)
			rc := runLeakGateCmd([]string{
				"go", "test", "-short", "-timeout=30m", "-run=^$",
				"-fuzz=^" + target + "$", "-fuzztime=" + *fuzztime, pkg,
			}, outw, errw)
			if rc != 0 {
				failed = append(failed, pkg+" "+target)
			}
		}
	}
	if len(failed) > 0 {
		fmt.Fprintln(errw, "run-fuzz: FAILED targets:")
		for _, f := range failed {
			fmt.Fprintln(errw, "  "+f)
		}
		fmt.Fprintln(errw, "Reproduce one with `go test -short -run='^FuzzName/<hash>$' <pkg>` against <pkg>/testdata/fuzz/.")
		return 1
	}
	return 0
}
