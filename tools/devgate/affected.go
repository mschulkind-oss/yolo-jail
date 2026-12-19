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
const affectedMaxPackages = 25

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

func selectAffected(root string, paths []string) (string, []string, string) {
	for _, p := range paths {
		if isAffectedGlobal(p) {
			return "all", nil, ""
		}
	}
	var relevant []string
	for _, p := range paths {
		if strings.HasSuffix(p, ".go") || underGoDir(root, p) {
			relevant = append(relevant, p)
		}
	}
	if len(relevant) == 0 {
		return "skip", nil, ""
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
		return "all", nil, ""
	}
	return selectAffectedFromGraph(graph, relevant)
}

func selectAffectedFromGraph(graph map[string]graphPkg, paths []string) (string, []string, string) {
	dirs := map[string]string{}
	for ip, p := range graph {
		dirs[p.Rel] = ip
	}
	changedProd := map[string]bool{}
	changedTestOnly := map[string]bool{}
	for _, p := range paths {
		if d := ownerDir(p, dirs); d != "" {
			ip := dirs[d]
			if strings.HasSuffix(p, "_test.go") {
				changedTestOnly[ip] = true
			} else {
				changedProd[ip] = true
			}
		}
	}
	for ip := range changedProd {
		delete(changedTestOnly, ip)
	}
	if len(changedProd)+len(changedTestOnly) == 0 {
		return "skip", nil, ""
	}
	hit := affectedPackages(graph, changedProd)
	for ip := range changedTestOnly {
		hit[ip] = true
	}
	note := ""
	if len(hit) > affectedMaxPackages {
		transitiveCount := len(hit)
		hit = map[string]bool{}
		for ip := range changedProd {
			hit[ip] = true
		}
		for ip := range changedTestOnly {
			hit[ip] = true
		}
		var importers []string
		for ip, p := range graph {
			if hit[ip] {
				continue
			}
			imports := append(append(append([]string(nil), p.Imports...), p.TestImports...), p.XTestImports...)
			for _, imported := range imports {
				if changedProd[imported] {
					importers = append(importers, ip)
					break
				}
			}
		}
		sort.Strings(importers)
		for _, ip := range importers {
			if len(hit) >= affectedMaxPackages {
				break
			}
			hit[ip] = true
		}
		note = fmt.Sprintf("go-affected: hub fanout capped (%d transitive -> %d direct+1-hop; full suite runs in heavy test-fast)", transitiveCount, len(hit))
	}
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
	return "some", pkgs, note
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
	mode, pkgs, note := selectAffected(root, paths)
	if note != "" {
		fmt.Fprintln(outw, note)
	}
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
		argv := append([]string{"go", "test", "-mod=vendor", "-short", "-trimpath", "-timeout=" + shortTestTimeout}, pkgs[i:end]...)
		if code := runLeakGateCmd(argv, outw, errw); code != 0 && rc == 0 {
			rc = code
		}
	}
	return rc
}
