// Package workerbounds pins GOOD-CITIZEN §4.5's CPU-quota rule: a default worker count comes from
// runtime.GOMAXPROCS(0), never runtime.NumCPU, and go.mod declares a Go that follows a container's
// CPU quota (Go 1.25+).
package workerbounds

import (
	"bufio"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// numCPUUse is a reference to runtime.NumCPU in code that is not a default worker count. Each entry
// names why it is exempt; any other use fails the test.
var numCPUAllowed = map[string]string{
	// HostCPUs caps a declared resources.cpus at this Mac's CPU count; it sets no worker count.
	"internal/macosuser/orchestrator.go": "cap on declared cpus (host capacity, not a default)",
	// cpuCount is the base of a cgroup cpu_pct percentage, which is a share of the host's CPUs.
	"internal/cgd/cgd.go": "cgroup cpu_pct base (host capacity, not a worker count)",
	// numCPU sizes the Apple Container virtual machine's default memory and cpus (appliedResourceLimits in
	// backendcaps.go), a machine-size use that GOOD-CITIZEN §4.5.1 exempts; it is not a worker count.
	"internal/cli/run/helpers.go": "Apple Container VM sizing in appliedResourceLimits (machine size, not a worker count)",
}

var numCPURef = regexp.MustCompile(`\bruntime\.NumCPU\b|\bgoruntime\.NumCPU\b`)

func TestNoDefaultWorkerCountUsesNumCPU(t *testing.T) {
	root := filepath.Join("..", "..")
	var found []string
	for _, top := range []string{"internal", "cmd"} {
		err := filepath.WalkDir(filepath.Join(root, top), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			if _, ok := numCPUAllowed[rel]; ok {
				return nil
			}
			f, err := os.Open(path)
			if err != nil {
				return err
			}
			defer f.Close()
			sc := bufio.NewScanner(f)
			for line := 1; sc.Scan(); line++ {
				if numCPURef.MatchString(sc.Text()) {
					found = append(found, rel+":"+strconv.Itoa(line))
				}
			}
			return sc.Err()
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(found) > 0 {
		t.Fatalf("runtime.NumCPU used outside the exempt list (use runtime.GOMAXPROCS(0) for a default worker count, "+
			"or add the file to numCPUAllowed with its reason): %v", found)
	}
}

func TestGoDirectiveFollowsCPUQuota(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(line, "go "); ok {
			parts := strings.Split(strings.TrimSpace(v), ".")
			if len(parts) < 2 {
				t.Fatalf("go.mod go directive %q", line)
			}
			major, _ := strconv.Atoi(parts[0])
			minor, _ := strconv.Atoi(parts[1])
			if major < 1 || (major == 1 && minor < 25) {
				t.Fatalf("go.mod declares go %s; GOMAXPROCS follows the CPU quota only from Go 1.25", v)
			}
			return
		}
	}
	t.Fatal("go.mod has no go directive")
}
