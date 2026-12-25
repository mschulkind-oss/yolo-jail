package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

const shortTestTimeout = "3h"

func repoRoot() (string, error) {
	wd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	if out, err := exec.Command("git", "-C", wd, "rev-parse", "--show-toplevel").Output(); err == nil {
		return strings.TrimSpace(string(out)), nil
	}
	return wd, nil
}

func hasGitMetadata(root string) bool {
	for _, k := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR"} {
		if os.Getenv(k) != "" {
			return true
		}
	}
	cur := root
	for {
		if _, err := os.Lstat(filepath.Join(cur, ".git")); err == nil {
			return true
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return false
		}
		cur = parent
	}
}

func gitGoFiles(root string) ([]string, error) {
	cmd := exec.Command("git", "-C", root, "ls-files", "-z", "--cached", "--others", "--exclude-standard",
		"--", "*.go", ":(exclude)vendor/**")
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git-aware Go package selection failed in a Git checkout: %w", err)
	}
	var files []string
	for _, part := range bytes.Split(out, []byte{0}) {
		if len(part) > 0 {
			files = append(files, string(part))
		}
	}
	return files, nil
}

func eligibleSource(rel string) bool {
	if !strings.HasSuffix(rel, ".go") {
		return false
	}
	base := filepath.Base(rel)
	if strings.HasPrefix(base, ".") || strings.HasPrefix(base, "_") {
		return false
	}
	dir := filepath.Dir(rel)
	if dir == "." {
		return true
	}
	for _, part := range strings.Split(filepath.ToSlash(dir), "/") {
		if part == "testdata" || part == "vendor" || strings.HasPrefix(part, ".") || strings.HasPrefix(part, "_") {
			return false
		}
	}
	return true
}

type goListPkg struct {
	ImportPath   string   `json:"ImportPath"`
	Dir          string   `json:"Dir"`
	GoFiles      []string `json:"GoFiles"`
	CgoFiles     []string `json:"CgoFiles"`
	TestGoFiles  []string `json:"TestGoFiles"`
	XTestGoFiles []string `json:"XTestGoFiles"`
	Error        *struct {
		Err string `json:"Err"`
	} `json:"Error"`
}

func listedPackages(root string, env []string, patterns ...string) ([]string, error) {
	args := append([]string{"list", "-e", "-json=ImportPath,Dir,GoFiles,CgoFiles,TestGoFiles,XTestGoFiles,Error"}, patterns...)
	cmd := exec.Command("go", args...)
	cmd.Dir = root
	if len(env) > 0 {
		cmd.Env = env
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return nil, fmt.Errorf("%s", msg)
	}
	dec := json.NewDecoder(&stdout)
	seen := map[string]bool{}
	var selected []string
	for {
		var pkg goListPkg
		if err := dec.Decode(&pkg); err == io.EOF {
			break
		} else if err != nil {
			return nil, err
		}
		if pkg.Error != nil {
			if strings.HasPrefix(pkg.Error.Err, "build constraints exclude all Go files") {
				continue
			}
			return nil, fmt.Errorf("go list %s: %s", pkg.ImportPath, pkg.Error.Err)
		}
		if len(pkg.GoFiles)+len(pkg.CgoFiles)+len(pkg.TestGoFiles)+len(pkg.XTestGoFiles) == 0 {
			continue
		}
		rel, err := filepath.Rel(root, pkg.Dir)
		if err != nil {
			return nil, err
		}
		pat := "."
		if rel != "." {
			pat = "./" + filepath.ToSlash(rel)
		}
		if !seen[pat] {
			seen[pat] = true
			selected = append(selected, pat)
		}
	}
	sort.Strings(selected)
	return selected, nil
}

func packagePatterns(root string, env []string) ([]string, error) {
	absRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		absRoot, err = filepath.Abs(root)
		if err != nil {
			return nil, err
		}
	}
	if !hasGitMetadata(absRoot) {
		return listedPackages(absRoot, env, "./...")
	}
	files, err := gitGoFiles(absRoot)
	if err != nil {
		return nil, err
	}
	candidatesMap := map[string]bool{}
	for _, p := range files {
		if !eligibleSource(p) {
			continue
		}
		dir := filepath.Dir(p)
		nested := false
		for cur := dir; cur != "." && cur != ""; cur = filepath.Dir(cur) {
			if _, err := os.Stat(filepath.Join(absRoot, cur, "go.mod")); err == nil {
				nested = true
				break
			}
		}
		if nested {
			continue
		}
		pat := "."
		if dir != "." {
			pat = "./" + filepath.ToSlash(dir)
		}
		candidatesMap[pat] = true
	}
	if len(candidatesMap) == 0 {
		return nil, nil
	}
	var candidates []string
	for k := range candidatesMap {
		candidates = append(candidates, k)
	}
	sort.Strings(candidates)
	return listedPackages(absRoot, env, candidates...)
}

func runPackagesCmd(args []string, outw, errw io.Writer) int {
	root, err := repoRoot()
	if err != nil {
		fmt.Fprintf(errw, "go package selection: %v\n", err)
		return 1
	}
	if len(args) > 0 && args[0] == "run" {
		return runPackagesRun(root, args[1:], errw)
	}
	if len(args) > 0 {
		fmt.Fprintln(errw, "go package selection: expected subcommand: run")
		return 1
	}
	pkgs, err := packagePatterns(root, nil)
	if err != nil {
		fmt.Fprintf(errw, "go package selection: %v\n", err)
		return 1
	}
	for _, p := range pkgs {
		fmt.Fprintln(outw, p)
	}
	return 0
}

func runPackagesRun(root string, args []string, errw io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(errw, "usage: devgate packages run [--leak-gate] [--batch-size N] <command> [args ...] [-- <selected package> ...]")
		return 1
	}
	batchSize := 0
	leakGate := false
	for len(args) > 0 {
		if args[0] == "--leak-gate" {
			leakGate = true
			args = args[1:]
			continue
		}
		var raw string
		if args[0] == "--batch-size" {
			if len(args) < 2 {
				fmt.Fprintln(errw, "go package selection: --batch-size requires a positive integer")
				return 1
			}
			raw = args[1]
			args = args[2:]
		} else if strings.HasPrefix(args[0], "--batch-size=") {
			raw = strings.TrimPrefix(args[0], "--batch-size=")
			args = args[1:]
		} else {
			break
		}
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			fmt.Fprintf(errw, "go package selection: invalid --batch-size: %q\n", raw)
			return 1
		}
		batchSize = n
	}
	run := func(argv []string) int {
		if leakGate {
			return runLeakGateInDir(root, argv, os.Stdout, errw)
		}
		return execPassthrough(root, argv)
	}
	var command, requested []string
	splitIdx := -1
	for i, a := range args {
		if a == "--" {
			splitIdx = i
			break
		}
	}
	if splitIdx >= 0 {
		command = args[:splitIdx]
		requested = args[splitIdx+1:]
	} else {
		command = args
	}
	if len(command) == 0 {
		fmt.Fprintln(errw, "go package selection: a command is required before --")
		return 1
	}
	if !hasGitMetadata(root) && requested == nil {
		return run(append(append([]string(nil), command...), "./..."))
	}
	packages, err := packagePatterns(root, nil)
	if err != nil {
		fmt.Fprintf(errw, "go package selection: %v\n", err)
		return 1
	}
	if splitIdx >= 0 {
		allowed := map[string]bool{}
		for _, p := range packages {
			allowed[p] = true
		}
		var unknown []string
		for _, r := range requested {
			if !allowed[r] {
				unknown = append(unknown, r)
			}
		}
		if len(unknown) > 0 {
			sort.Strings(unknown)
			fmt.Fprintf(errw, "go package selection: requested package is not selected by Git-visible Go files: %s\n", strings.Join(unknown, ", "))
			return 1
		}
		packages = requested
	}
	if len(packages) == 0 {
		fmt.Fprintln(errw, "go package selection: no Go packages selected from Git-visible Go files")
		return 1
	}
	var sharded []string
	if isGoTestShortCommand(command) {
		packages, sharded = splitShardedShortPackages(packages)
	}
	runBatches := func(packages []string) int {
		if batchSize <= 0 || len(packages) <= batchSize {
			return run(append(append([]string(nil), command...), packages...))
		}
		exitCode := 0
		for i := 0; i < len(packages); i += batchSize {
			end := i + batchSize
			if end > len(packages) {
				end = len(packages)
			}
			rc := run(append(append([]string(nil), command...), packages[i:end]...))
			if rc != 0 && exitCode == 0 {
				exitCode = rc
			}
		}
		return exitCode
	}
	exitCode := 0
	if len(packages) > 0 {
		exitCode = runBatches(packages)
	}
	if len(sharded) > 0 {
		timeout := goTestTimeout(command, shortTestTimeout)
		for _, pkg := range sharded {
			shards, err := shardCount(pkg)
			if err != nil {
				fmt.Fprintf(errw, "go package selection: %v\n", err)
				return 1
			}
			if rc := runShardedShortPackage(root, pkg, shards, timeout, leakGate, os.Stdout, errw); rc != 0 && exitCode == 0 {
				exitCode = rc
			}
		}
	}
	return exitCode
}

func execPassthrough(dir string, argv []string) int {
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = dir
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			return exitErr.ExitCode()
		}
		return 1
	}
	return 0
}
