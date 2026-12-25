package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// shardedShortPackages lists packages whose compiled test binary runs as parallel shards.
// Each of these runs serially for 3.5-21 minutes unsharded (blowing the 540s PreToolUse
// offer-check deadline and stalling heavy test-fast).
var shardedShortPackages = map[string]int{
	"./internal/callbroker":    8,
	"./internal/cli":           8,
	"./internal/cli/check":     4,
	"./internal/cli/run":       8,
	"./internal/config":        4,
	"./internal/configmigrate": 4,
}

// shardsEnv overrides the shard count of every sharded package when it holds a positive integer.
const shardsEnv = "YOLO_DEVGATE_RUN_SHARDS"

// testRunRegexMaxBytes keeps each -test.run argument far below Linux's 128 KiB MAX_ARG_STRLEN.
const testRunRegexMaxBytes = 48 * 1024

func splitShardedShortPackages(pkgs []string) (regular, sharded []string) {
	for _, p := range pkgs {
		if _, ok := shardedShortPackages[p]; ok {
			sharded = append(sharded, p)
		} else {
			regular = append(regular, p)
		}
	}
	return regular, sharded
}

// shardCount is the requested shard count for a sharded package, before the CPU clamp.
func shardCount(pkg string) (int, error) {
	raw := os.Getenv(shardsEnv)
	if raw == "" {
		return shardedShortPackages[pkg], nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 {
		return 0, fmt.Errorf("%s must be a positive integer, got %q", shardsEnv, raw)
	}
	return n, nil
}

// buildTestRunRegexChunks packs names into ^(a|b|...)$ regexes of at most maxBytes each.
// A single name longer than maxBytes cannot be split, so it gets a chunk of its own.
func buildTestRunRegexChunks(names []string, maxBytes int) []string {
	const prefix, suffix = "^(", ")$"
	var chunks []string
	var cur []string
	size := len(prefix) + len(suffix)
	for _, name := range names {
		q := regexp.QuoteMeta(name)
		add := len(q)
		if len(cur) > 0 {
			add++ // the '|' separator
		}
		if len(cur) > 0 && size+add > maxBytes {
			chunks = append(chunks, prefix+strings.Join(cur, "|")+suffix)
			cur = nil
			size = len(prefix) + len(suffix)
			add = len(q)
		}
		cur = append(cur, q)
		size += add
	}
	if len(cur) > 0 {
		chunks = append(chunks, prefix+strings.Join(cur, "|")+suffix)
	}
	return chunks
}

// goFlagName returns the flag name of a go command argument ("-run=x" and "--run" both give
// "run"), or "" when the argument is not a flag.
func goFlagName(arg string) string {
	if !strings.HasPrefix(arg, "-") {
		return ""
	}
	name := strings.TrimLeft(arg, "-")
	if i := strings.IndexByte(name, '='); i >= 0 {
		name = name[:i]
	}
	return name
}

// isGoTestShortCommand reports whether command is `go test -short ...` that runs the package's
// tests. A flag that selects a different set of tests or a different action disqualifies it.
func isGoTestShortCommand(command []string) bool {
	if len(command) < 2 || command[0] != "go" || command[1] != "test" {
		return false
	}
	short := false
	for _, arg := range command[2:] {
		switch goFlagName(arg) {
		case "short":
			short = true
		case "run", "list", "c", "bench":
			return false
		}
	}
	return short
}

// goTestTimeout returns the -timeout value of a go test command, or def when it has none.
func goTestTimeout(command []string, def string) string {
	for i, arg := range command {
		if goFlagName(arg) != "timeout" {
			continue
		}
		if j := strings.IndexByte(arg, '='); j >= 0 {
			return arg[j+1:]
		}
		if i+1 < len(command) {
			return command[i+1]
		}
	}
	return def
}

// runShardedShortPackage compiles pkg's test binary once, lists its top-level tests, and runs
// them as up to shards parallel processes. Each shard runs in pkg's directory, as go test does.
// With leakGate, each shard runs under its own leak gate.
func runShardedShortPackage(root, pkg string, shards int, timeout string, leakGate bool, outw, errw io.Writer) int {
	shards = max(1, min(shards, runtime.GOMAXPROCS(0)))
	pkgDir := filepath.Join(root, strings.TrimPrefix(pkg, "./"))

	tmp, err := os.MkdirTemp(privateTmpBase(os.Getenv("TMPDIR")), "devgate-shard.")
	if err != nil {
		fmt.Fprintf(errw, "%s: sharding: %v\n", pkg, err)
		return 1
	}
	defer os.RemoveAll(tmp)
	bin := filepath.Join(tmp, "test.bin")
	build := exec.Command("go", "test", "-mod=vendor", "-trimpath", "-c", "-o", bin, pkg)
	build.Dir = root
	if out, err := build.CombinedOutput(); err != nil {
		fmt.Fprintf(errw, "%s: compile test binary: %v\n%s", pkg, err, out)
		return 1
	}

	list := exec.Command(bin, "-test.list", "^(Test|Example|Fuzz)")
	list.Dir = pkgDir
	listOut, err := list.Output()
	if err != nil {
		fmt.Fprintf(errw, "%s: list tests: %v\n", pkg, err)
		return 1
	}
	var names []string
	for _, line := range strings.Split(string(listOut), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			names = append(names, line)
		}
	}
	if len(names) == 0 {
		fmt.Fprintf(outw, "ok  \t%s [no tests]\n", pkg)
		return 0
	}

	var buckets [][]string
	for _, b := range partitionTests(names, nil, shards) {
		if len(b) > 0 {
			buckets = append(buckets, b)
		}
	}

	var mu sync.Mutex
	write := func(w io.Writer, format string, args ...any) {
		mu.Lock()
		defer mu.Unlock()
		fmt.Fprintf(w, format, args...)
	}
	write(outw, "devgate: sharding %s across %d shards (%d tests)\n", pkg, len(buckets), len(names))

	rcs := make([]int, len(buckets))
	var wg sync.WaitGroup
	for i, bucket := range buckets {
		wg.Add(1)
		go func(idx int, bucket []string) {
			defer wg.Done()
			start := time.Now()
			label := fmt.Sprintf("%s [shard %d/%d]", pkg, idx+1, len(buckets))
			var buf bytes.Buffer
			rc := 0
			for _, chunk := range buildTestRunRegexChunks(bucket, testRunRegexMaxBytes) {
				argv := []string{bin, "-test.short", "-test.paniconexit0", "-test.timeout=" + timeout, "-test.run=" + chunk}
				if rc = runShardArgv(pkgDir, argv, leakGate, &buf); rc != 0 {
					break
				}
			}
			elapsed := time.Since(start).Round(time.Millisecond)
			if rc != 0 {
				write(errw, "FAIL\t%s\t%s\n%s", label, elapsed, buf.String())
			} else {
				write(outw, "ok  \t%s\t%s\n", label, elapsed)
			}
			rcs[idx] = rc
		}(i, bucket)
	}
	wg.Wait()

	for _, rc := range rcs {
		if rc != 0 {
			return rc
		}
	}
	return 0
}

// syncWriter serializes writes to a shared io.Writer across concurrent sharded packages.
type syncWriter struct {
	mu *sync.Mutex
	w  io.Writer
}

func (s *syncWriter) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.w.Write(p)
}

// runShardedShortPackages runs each sharded package, overlapping up to 2 packages concurrently
// when enough CPUs are available so multi-package offer-checks stay well under the 540s wall.
func runShardedShortPackages(root string, pkgs []string, timeout string, leakGate bool, outw, errw io.Writer) int {
	if len(pkgs) == 0 {
		return 0
	}
	counts := make([]int, len(pkgs))
	for i, pkg := range pkgs {
		n, err := shardCount(pkg)
		if err != nil {
			fmt.Fprintf(errw, "devgate: %v\n", err)
			return 1
		}
		counts[i] = n
	}
	maxConcurrent := 1
	if len(pkgs) > 1 && runtime.GOMAXPROCS(0) >= 8 {
		maxConcurrent = 2
	}
	var outMu sync.Mutex
	sout := &syncWriter{mu: &outMu, w: outw}
	serr := &syncWriter{mu: &outMu, w: errw}
	sem := make(chan struct{}, maxConcurrent)
	rcs := make([]int, len(pkgs))
	var wg sync.WaitGroup
	for i, pkg := range pkgs {
		wg.Add(1)
		sem <- struct{}{}
		go func(idx int, pkg string, shards int) {
			defer wg.Done()
			defer func() { <-sem }()
			rcs[idx] = runShardedShortPackage(root, pkg, shards, timeout, leakGate, sout, serr)
		}(i, pkg, counts[i])
	}
	wg.Wait()
	for _, rc := range rcs {
		if rc != 0 {
			return rc
		}
	}
	return 0
}

// runShardArgv runs one shard command in dir, writing its output to out.
func runShardArgv(dir string, argv []string, leakGate bool, out io.Writer) int {
	if leakGate {
		return runLeakGateInDir(dir, argv, out, out)
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = dir
	cmd.Stdout = out
	cmd.Stderr = out
	if err := cmd.Run(); err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			return exitErr.ExitCode()
		}
		return 1
	}
	return 0
}
