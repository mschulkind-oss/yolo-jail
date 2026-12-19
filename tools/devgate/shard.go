package main

import (
	"bufio"
	"bytes"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	shardResultRe = regexp.MustCompile(`^(?:\S+Z )?--- (?:PASS|FAIL|SKIP): (Test\S+) \(([0-9.]+)s\)\s*$`)
	failTopRe     = regexp.MustCompile(`^--- FAIL:\s+(Test\S+)`)
	failAnyRe     = regexp.MustCompile(`^\s*--- FAIL:\s+(\S+)`)
)

func readDurationTable(path string) (map[string]int, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	table := map[string]int{}
	for idx, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 2 {
			return nil, fmt.Errorf("%s:%d: expected `<TestName> <seconds>`, got %q", path, idx+1, line)
		}
		sec, err := strconv.Atoi(fields[1])
		if err != nil || sec < 0 {
			return nil, fmt.Errorf("%s:%d: expected non-negative integer seconds, got %q", path, idx+1, line)
		}
		table[fields[0]] = sec
	}
	return table, nil
}

func partitionTests(tests []string, table map[string]int, total int) [][]string {
	defaultWeight := 1.0
	if len(table) > 0 {
		sum := 0.0
		for _, v := range table {
			sum += float64(v)
		}
		defaultWeight = sum / float64(len(table))
	}
	seen := map[string]bool{}
	var uniq []string
	for _, t := range tests {
		t = strings.TrimSpace(t)
		if t != "" && !seen[t] {
			seen[t] = true
			uniq = append(uniq, t)
		}
	}
	weight := func(t string) float64 {
		if v, ok := table[t]; ok {
			return float64(v)
		}
		return defaultWeight
	}
	sort.Slice(uniq, func(i, j int) bool {
		wi, wj := weight(uniq[i]), weight(uniq[j])
		if wi != wj {
			return wi > wj
		}
		return uniq[i] < uniq[j]
	})
	type bin struct {
		load  float64
		idx   int
		items []string
	}
	bins := make([]bin, total)
	for i := range bins {
		bins[i].idx = i
	}
	for _, t := range uniq {
		best := 0
		for i := 1; i < len(bins); i++ {
			if bins[i].load < bins[best].load || (bins[i].load == bins[best].load && bins[i].idx < bins[best].idx) {
				best = i
			}
		}
		bins[best].load += weight(t)
		bins[best].items = append(bins[best].items, t)
	}
	out := make([][]string, total)
	for i := range bins {
		sort.Strings(bins[i].items)
		out[i] = bins[i].items
	}
	return out
}

func median(vals []float64) float64 {
	cp := append([]float64(nil), vals...)
	sort.Float64s(cp)
	n := len(cp)
	if n%2 == 1 {
		return cp[n/2]
	}
	return (cp[n/2-1] + cp[n/2]) / 2.0
}

func runShardCmd(args []string, inr io.Reader, outw, errw io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(errw, "usage: devgate shard <select|durations> [args...]")
		return 2
	}
	switch args[0] {
	case "select":
		fs := flag.NewFlagSet("shard select", flag.ContinueOnError)
		fs.SetOutput(errw)
		durationsPath := fs.String("durations", "", "durations table file")
		total := fs.Int("total", 0, "total shards")
		index := fs.Int("index", 0, "1-based shard index")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		if *durationsPath == "" || *total < 1 || *index < 1 || *index > *total {
			fmt.Fprintf(errw, "shard select: invalid --durations/%d/%d\n", *total, *index)
			return 2
		}
		table, err := readDurationTable(*durationsPath)
		if err != nil {
			fmt.Fprintln(errw, err)
			return 1
		}
		var tests []string
		sc := bufio.NewScanner(inr)
		for sc.Scan() {
			if line := strings.TrimSpace(sc.Text()); line != "" {
				tests = append(tests, line)
			}
		}
		bins := partitionTests(tests, table, *total)
		for _, t := range bins[*index-1] {
			fmt.Fprintln(outw, t)
		}
		return 0

	case "durations":
		if len(args) < 2 {
			fmt.Fprintln(errw, "usage: devgate shard durations <log...>")
			return 2
		}
		seen := map[string][]float64{}
		for _, p := range args[1:] {
			raw, err := os.ReadFile(p)
			if err != nil {
				fmt.Fprintf(errw, "shard durations: %v\n", err)
				return 1
			}
			for _, line := range strings.Split(string(raw), "\n") {
				m := shardResultRe.FindStringSubmatch(strings.TrimRight(line, "\r"))
				if m != nil {
					v, _ := strconv.ParseFloat(m[2], 64)
					seen[m[1]] = append(seen[m[1]], v)
				}
			}
		}
		if len(seen) == 0 {
			fmt.Fprintln(errw, "no `--- PASS|FAIL|SKIP: TestX (Ns)` line in any log")
			return 1
		}
		var names []string
		for k := range seen {
			names = append(names, k)
		}
		sort.Strings(names)
		fmt.Fprintln(outw, "# Median duration in seconds of each integration test.")
		for _, n := range names {
			fmt.Fprintf(outw, "%s %d\n", n, int(math.Round(median(seen[n]))))
		}
		return 0

	default:
		fmt.Fprintf(errw, "shard: unknown subcommand %q\n", args[0])
		return 2
	}
}

func runIntegrationShardsCmd(args []string, outw, errw io.Writer) int {
	fs := flag.NewFlagSet("integration-shards", flag.ContinueOnError)
	fs.SetOutput(errw)
	shardsFlag := fs.Int("shards", 4, "concurrent shard count")
	durationsFlag := fs.String("durations", "", "durations table")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *shardsFlag < 1 {
		fmt.Fprintf(errw, "integration-shards: --shards must be >= 1, got %d\n", *shardsFlag)
		return 2
	}
	extraGoArgs := fs.Args()
	if len(extraGoArgs) > 0 && extraGoArgs[0] == "--" {
		extraGoArgs = extraGoArgs[1:]
	}
	root, err := repoRoot()
	if err != nil {
		fmt.Fprintf(errw, "integration-shards: %v\n", err)
		return 1
	}
	durPath := *durationsFlag
	if durPath == "" {
		switch runtime.GOOS {
		case "darwin":
			durPath = filepath.Join(root, ".github", "nightly-macos-durations.txt")
		case "linux":
			durPath = filepath.Join(root, ".github", "linux-integration-durations.txt")
		default:
			fmt.Fprintf(errw, "integration-shards: unsupported OS %q; pass --durations\n", runtime.GOOS)
			return 1
		}
	}
	table, err := readDurationTable(durPath)
	if err != nil {
		fmt.Fprintf(errw, "integration-shards: %v\n", err)
		return 1
	}
	listCmd := exec.Command("go", "test", "-list", ".*", "./integration")
	listCmd.Dir = root
	listOut, err := listCmd.CombinedOutput()
	if err != nil {
		fmt.Fprintf(errw, "failed to list integration tests: %s\n", strings.TrimSpace(string(listOut)))
		return 1
	}
	var tests []string
	for _, line := range strings.Split(string(listOut), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "Test") {
			tests = append(tests, line)
		}
	}
	if len(tests) == 0 {
		fmt.Fprintln(errw, "error: `go test -list '.*' ./integration` returned no tests")
		return 1
	}
	effective := *shardsFlag
	if len(tests) < effective {
		effective = len(tests)
	}
	bins := partitionTests(tests, table, effective)
	var shards [][]string
	for _, b := range bins {
		if len(b) > 0 {
			shards = append(shards, b)
		}
	}
	fmt.Fprintf(outw, "Running %d integration tests across %d shard(s) (durations: %s)\n", len(tests), len(shards), durPath)

	type shardRes struct {
		idx     int
		rc      int
		elapsed time.Duration
		log     string
		tests   []string
	}
	results := make([]shardRes, len(shards))
	env := os.Environ()
	if os.Getenv("YOLO_TEST_REAL_PACK_INSTALLS") == "" {
		env = append(env, "YOLO_TEST_REAL_PACK_INSTALLS=1")
	}
	var wg sync.WaitGroup
	for i, sTests := range shards {
		wg.Add(1)
		go func(idx int, list []string) {
			defer wg.Done()
			start := time.Now()
			cmdArgs := []string{"test", "-count=1", "-timeout", "0", "-run", "^(" + strings.Join(list, "|") + ")$"}
			cmdArgs = append(cmdArgs, extraGoArgs...)
			cmdArgs = append(cmdArgs, "./integration")
			cmd := exec.Command("go", cmdArgs...)
			cmd.Dir = root
			cmd.Env = env
			var buf bytes.Buffer
			cmd.Stdout = &buf
			cmd.Stderr = &buf
			rc := 0
			if err := cmd.Run(); err != nil {
				rc = 1
				if exitErr, ok := err.(*exec.ExitError); ok {
					rc = exitErr.ExitCode()
				}
			}
			results[idx] = shardRes{idx: idx + 1, rc: rc, elapsed: time.Since(start), log: buf.String(), tests: list}
		}(i, sTests)
	}
	wg.Wait()

	fmt.Fprintln(outw, "\nShard summary:")
	anyFailed := false
	for _, r := range results {
		status := "PASS"
		if r.rc != 0 {
			status = fmt.Sprintf("FAIL (exit %d)", r.rc)
			anyFailed = true
		}
		fmt.Fprintf(outw, "  shard %d/%d: %s (%.1fs, %d tests)\n", r.idx, len(shards), status, r.elapsed.Seconds(), len(r.tests))
	}
	if anyFailed {
		for _, r := range results {
			if r.rc != 0 && strings.TrimSpace(r.log) != "" {
				fmt.Fprintf(outw, "\n--- shard %d/%d log ---\n%s\n", r.idx, len(shards), strings.TrimRight(r.log, "\n"))
			}
		}
		return 1
	}
	return 0
}
