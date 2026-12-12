package entrypoint

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestRootSearchIgnoreExcludesTillrAndYolo(t *testing.T) {
	ignoreBytes, err := os.ReadFile(filepath.Join(repoRoot(t), ".ignore"))
	if err != nil {
		t.Fatalf("read root .ignore: %v", err)
	}

	entries := map[string]bool{}
	for _, line := range strings.Split(string(ignoreBytes), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		entries[line] = true
	}
	for _, required := range []string{".tillr/", ".yolo/"} {
		if !entries[required] {
			t.Errorf("root .ignore does not contain %q", required)
		}
	}

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".ignore"), ignoreBytes, 0o644); err != nil {
		t.Fatalf("write fixture .ignore: %v", err)
	}

	fixtureFiles := []string{
		filepath.Join(".tillr", "needle.txt"),
		filepath.Join(".yolo", "needle.txt"),
		filepath.Join("sub", ".tillr", "needle.txt"),
		filepath.Join("sub", ".yolo", "needle.txt"),
		filepath.Join("sub", "needle.txt"),
	}
	for _, rel := range fixtureFiles {
		full := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", rel, err)
		}
		if err := os.WriteFile(full, []byte("needle\n"), 0o644); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
	}

	parseLines := func(out []byte) []string {
		var got []string
		for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			got = append(got, filepath.ToSlash(strings.TrimPrefix(line, "./")))
		}
		slices.Sort(got)
		return got
	}

	want := []string{"sub/needle.txt"}

	t.Run("rg", func(t *testing.T) {
		bin, err := exec.LookPath("rg")
		if err != nil {
			t.Skipf("rg not in PATH: %v", err)
		}
		cmd := exec.Command(bin, "-l", "--hidden", "--no-ignore-vcs", "needle")
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("rg failed: %v\n%s", err, out)
		}
		got := parseLines(out)
		if !slices.Equal(got, want) {
			t.Errorf("rg output = %v, want %v", got, want)
		}
	})

	t.Run("fd", func(t *testing.T) {
		bin, err := exec.LookPath("fd")
		if err != nil {
			t.Skipf("fd not in PATH: %v", err)
		}
		cmd := exec.Command(bin, "-H", "--no-ignore-vcs", "needle")
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("fd failed: %v\n%s", err, out)
		}
		got := parseLines(out)
		if !slices.Equal(got, want) {
			t.Errorf("fd output = %v, want %v", got, want)
		}
	})
}
