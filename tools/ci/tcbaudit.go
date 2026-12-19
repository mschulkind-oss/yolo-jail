package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	tcbTrailerRe = regexp.MustCompile(`(?m)^TCB-Audit:[ \t]*\S`)
	zeroSHARe    = regexp.MustCompile(`^0+$`)
)

func parseTCBPatterns(text string) []string {
	var pats []string
	for _, line := range strings.Split(text, "\n") {
		if idx := strings.IndexByte(line, '#'); idx >= 0 {
			line = line[:idx]
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		pats = append(pats, strings.TrimLeft(fields[0], "/"))
	}
	return pats
}

func isTCBPath(path string, patterns []string) bool {
	for _, p := range patterns {
		if strings.HasSuffix(p, "/") {
			if strings.HasPrefix(path, p) {
				return true
			}
		} else if path == p {
			return true
		}
	}
	return false
}

func hasTCBTrailer(text string) bool {
	return tcbTrailerRe.MatchString(text)
}

func gitCmd(cwd string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = cwd
	out, err := cmd.Output()
	return string(out), err
}

func resolveTCBBase(cwd, base, head string) (string, error) {
	if !zeroSHARe.MatchString(base) {
		return base, nil
	}
	for _, ref := range []string{"origin/main", "main"} {
		out, err := gitCmd(cwd, "merge-base", ref, head)
		if err == nil {
			return strings.TrimSpace(out), nil
		}
	}
	return "", fmt.Errorf("check-tcb-audit: base is all zeros and neither origin/main nor main exists; fetch main (actions/checkout with fetch-depth: 0) and re-run")
}

type tcbOffender struct {
	SHA     string
	Subject string
	Paths   []string
}

func findTCBOffenders(cwd, base, head string, patterns []string) ([]tcbOffender, error) {
	revsOut, err := gitCmd(cwd, "rev-list", "--no-merges", base+".."+head)
	if err != nil {
		return nil, err
	}
	var bad []tcbOffender
	for _, sha := range strings.Fields(revsOut) {
		filesOut, err := gitCmd(cwd, "diff-tree", "--root", "-r", "--no-commit-id", "--name-only", sha)
		if err != nil {
			return nil, err
		}
		var hit []string
		for _, f := range strings.Split(strings.TrimRight(filesOut, "\n"), "\n") {
			if f != "" && isTCBPath(f, patterns) {
				hit = append(hit, f)
			}
		}
		if len(hit) == 0 {
			continue
		}
		body, err := gitCmd(cwd, "log", "-1", "--format=%B", sha)
		if err != nil {
			return nil, err
		}
		if !hasTCBTrailer(body) {
			subj, err := gitCmd(cwd, "log", "-1", "--format=%s", sha)
			if err != nil {
				return nil, err
			}
			bad = append(bad, tcbOffender{
				SHA:     sha,
				Subject: strings.TrimSpace(subj),
				Paths:   hit,
			})
		}
	}
	return bad, nil
}

func runTCBAudit(args []string, outw, errw io.Writer) int {
	fs := flag.NewFlagSet("tcb-audit", flag.ContinueOnError)
	fs.SetOutput(errw)
	base := fs.String("base", "", "base commit SHA")
	head := fs.String("head", "", "head commit SHA")
	prBodyFile := fs.String("pr-body-file", "", "PR body file")
	codeowners := fs.String("codeowners", filepath.Join(".github", "CODEOWNERS"), "CODEOWNERS file")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *base == "" || *head == "" {
		fmt.Fprintln(errw, "tcb-audit: --base and --head are required")
		return 2
	}
	rawCO, err := os.ReadFile(*codeowners)
	if err != nil {
		fmt.Fprintf(errw, "tcb-audit: %v\n", err)
		return 1
	}
	patterns := parseTCBPatterns(string(rawCO))
	if *prBodyFile != "" {
		rawPR, err := os.ReadFile(*prBodyFile)
		if err != nil {
			fmt.Fprintf(errw, "tcb-audit: %v\n", err)
			return 1
		}
		if hasTCBTrailer(string(rawPR)) {
			fmt.Fprintln(outw, "check-tcb-audit: the pull request body carries a TCB-Audit trailer; range accepted.")
			return 0
		}
	}
	resolvedBase, err := resolveTCBBase(".", *base, *head)
	if err != nil {
		fmt.Fprintln(errw, err)
		return 1
	}
	bad, err := findTCBOffenders(".", resolvedBase, *head, patterns)
	if err != nil {
		fmt.Fprintf(errw, "tcb-audit: %v\n", err)
		return 1
	}
	if len(bad) == 0 {
		fmt.Fprintln(outw, "check-tcb-audit: ok")
		return 0
	}
	for _, b := range bad {
		short := b.SHA
		if len(short) > 12 {
			short = short[:12]
		}
		fmt.Fprintf(outw, "%s %s: touches TCB path(s) %s without a TCB-Audit trailer\n", short, b.Subject, strings.Join(b.Paths, ", "))
	}
	fmt.Fprintln(outw, "Add a line `TCB-Audit: <the invariant or breakout check you ran>` to each commit message above, or to the pull request body to cover the whole range.")
	return 1
}
