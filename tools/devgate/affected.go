package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"sort"
	"strings"
)

const affectedBatchSize = 40

var affectedGlobalFiles = map[string]bool{
	"go.mod": true,
	"go.sum": true,
}

var affectedGlobalPrefixes = []string{"vendor/", "tools/devgate/"}

func isAffectedGlobal(path string) bool {
	if affectedGlobalFiles[path] {
		return true
	}
	for _, p := range affectedGlobalPrefixes {
		if strings.HasPrefix(path, p) {
			return true
		}
	}
	return false
}

func defaultAffectedBase(root, head string) string {
	headSHA, _ := gitTrimmed(root, "rev-parse", head)
	for _, ref := range []string{"origin/main", "main"} {
		base, err := gitTrimmed(root, "merge-base", head, ref)
		if err == nil && base != "" && base != headSHA {
			return base
		}
	}
	return head + "~1"
}

func changedPathNames(root, base, head string) ([]string, error) {
	out, err := exec.Command("git", "-C", root, "diff", "--name-only", "--no-renames", "-z", base, head).Output()
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, p := range bytes.Split(out, []byte{0}) {
		if len(p) > 0 {
			paths = append(paths, string(p))
		}
	}
	return paths, nil
}

func selectAffected(root string, paths []string) (string, []string) {
	for _, p := range paths {
		if isAffectedGlobal(p) {
			return "all", nil
		}
	}
	var relevant []string
	for _, p := range paths {
		if strings.HasSuffix(p, ".go") || underGoDir(root, p) {
			relevant = append(relevant, p)
		}
	}
	if len(relevant) == 0 {
		return "skip", nil
	}
	goos := os.Getenv("GOOS")
	if goos == "" {
		if out, err := exec.Command("go", "env", "GOOS").Output(); err == nil {
			goos = strings.TrimSpace(string(out))
		}
		if goos == "" {
			goos = runtime.GOOS
		}
	}
	graph := goGraph(root, goos)
	if graph == nil {
		return "all", nil
	}
	dirs := map[string]string{}
	for ip, p := range graph {
		dirs[p.Rel] = ip
	}
	changed := map[string]bool{}
	for _, p := range relevant {
		if d := ownerDir(p, dirs); d != "" {
			changed[dirs[d]] = true
		}
	}
	if len(changed) == 0 {
		return "skip", nil
	}
	hit := affectedPackages(graph, changed)
	var pkgs []string
	for ip := range hit {
		rel := graph[ip].Rel
		if rel == "." {
			pkgs = append(pkgs, ".")
		} else {
			pkgs = append(pkgs, "./"+rel)
		}
	}
	sort.Strings(pkgs)
	return "some", pkgs
}

func runAffectedCmd(args []string, outw, errw io.Writer) int {
	if len(args) > 2 {
		fmt.Fprintln(errw, "usage: devgate affected [base] [head]")
		return 2
	}
	root, err := repoRoot()
	if err != nil {
		fmt.Fprintf(errw, "go-affected: %v\n", err)
		return 1
	}
	head := "HEAD"
	if len(args) > 1 {
		head = args[1]
	}
	base := ""
	if len(args) > 0 {
		base = args[0]
	} else {
		base = defaultAffectedBase(root, head)
	}
	paths, err := changedPathNames(root, base, head)
	if err != nil {
		fmt.Fprintf(errw, "go-affected: %v\n", err)
		return 1
	}
	mode, pkgs := selectAffected(root, paths)
	if mode == "skip" {
		fmt.Fprintf(outw, "go-affected: no Go source or Go build input changed between %s and %s; skipping\n", base, head)
		return 0
	}
	if mode == "all" {
		pkgs, err = packagePatterns(root, nil)
		if err != nil {
			fmt.Fprintf(errw, "go-affected: %v\n", err)
			return 1
		}
	}
	if len(pkgs) == 0 {
		fmt.Fprintln(outw, "go-affected: no Go packages selected; skipping")
		return 0
	}
	fmt.Fprintf(outw, "go-affected: testing %d package(s) (%s)\n", len(pkgs), mode)
	rc := 0
	for i := 0; i < len(pkgs); i += affectedBatchSize {
		end := i + affectedBatchSize
		if end > len(pkgs) {
			end = len(pkgs)
		}
		argv := append([]string{"go", "test", "-short", "-trimpath", "-timeout=" + shortTestTimeout}, pkgs[i:end]...)
		if code := runLeakGateCmd(argv, outw, errw); code != 0 && rc == 0 {
			rc = code
		}
	}
	return rc
}
