package run

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// runMiseActivate runs miseActivate under a bash whose PATH starts at start, with a fake `mise`
// first on that PATH. The fake prints mimicOut as its `mise env -s bash` output, so the test
// decides exactly what mise prepends. It returns PATH's entries after activation, minus the
// fake's own dir.
func runMiseActivate(t *testing.T, home, start string, mimicOut string) []string {
	t.Helper()
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash is required to run miseActivate")
	}
	fake := filepath.Join(t.TempDir(), "fakebin")
	if err := os.MkdirAll(fake, 0o755); err != nil {
		t.Fatal(err)
	}
	// printf is a shell builtin: the fake must not need PATH to find cat, which the start PATH
	// may not carry.
	script := "#!/bin/sh\nprintf '%s\\n' '" + strings.ReplaceAll(mimicOut, "'", `'\''`) + "'\n"
	if err := os.WriteFile(filepath.Join(fake, "mise"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bash, "-c", miseActivate+`; printf '%s' "$PATH"`)
	cmd.Env = []string{"HOME=" + home, "PATH=" + fake + ":" + start}
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("miseActivate failed: %v", err)
	}
	var entries []string
	for _, d := range strings.Split(string(out), ":") {
		if d != fake { // the fake mise's own dir is the test's scaffolding, not PATH under test
			entries = append(entries, d)
		}
	}
	return entries
}

// TestMiseActivateKeepsTheBlockerDirOnceAtTheHead: after activation, ~/.yolo/bin/block appears
// exactly once and the head is block, live, launch, in that order, even when the starting PATH
// holds block twice and no mise is active.
func TestMiseActivateKeepsTheBlockerDirOnceAtTheHead(t *testing.T) {
	home := t.TempDir()
	block := filepath.Join(home, ".yolo", "bin", "block")
	live := filepath.Join(home, ".yolo", "bin", "live")
	launch := filepath.Join(home, ".yolo", "bin", "launch")
	start := strings.Join([]string{block, block, live, launch, "/usr/bin"}, ":")

	got := runMiseActivate(t, home, start, "")

	want := []string{block, live, launch, "/usr/bin"}
	assertPathHead(t, got, want)
}

// TestMiseActivateNormalizesTheHeadAfterMisePrepends: `mise env` prepends tool dirs, and may
// prepend the anchors themselves in the wrong order. After activation the head must still be
// block, live, launch, ahead of every mise tool dir, with each anchor once.
func TestMiseActivateNormalizesTheHeadAfterMisePrepends(t *testing.T) {
	home := t.TempDir()
	block := filepath.Join(home, ".yolo", "bin", "block")
	live := filepath.Join(home, ".yolo", "bin", "live")
	launch := filepath.Join(home, ".yolo", "bin", "launch")
	tool := "/home/agent/.local/share/mise/installs/node/20/bin"
	start := strings.Join([]string{block, live, launch, "/usr/bin"}, ":")
	mimic := `export PATH="` + tool + `:` + launch + `:` + live + `:` + block + `:$PATH";`

	got := runMiseActivate(t, home, start, mimic)

	want := []string{block, live, launch, tool, "/usr/bin"}
	assertPathHead(t, got, want)
}

// TestMiseActivatePutsAnchorsAheadOfAToolDirWithNoAnchors: a mise tool dir prepended over a
// PATH with no anchors at all still gets the anchors in front of it, and the tool dir keeps its
// place relative to the rest of PATH.
func TestMiseActivatePutsAnchorsAheadOfAToolDirWithNoAnchors(t *testing.T) {
	home := t.TempDir()
	block := filepath.Join(home, ".yolo", "bin", "block")
	live := filepath.Join(home, ".yolo", "bin", "live")
	launch := filepath.Join(home, ".yolo", "bin", "launch")
	tool := "/mise/tool/bin"
	start := "/usr/local/bin:/usr/bin"
	mimic := `export PATH="` + tool + `:$PATH";`

	got := runMiseActivate(t, home, start, mimic)

	want := []string{block, live, launch, tool, "/usr/local/bin", "/usr/bin"}
	assertPathHead(t, got, want)
}

// assertPathHead requires got to begin with want, and each anchor dir to appear exactly once.
func assertPathHead(t *testing.T, got, want []string) {
	t.Helper()
	for i, w := range want {
		if i >= len(got) || got[i] != w {
			t.Fatalf("PATH = %v, want it to begin %v", got, want)
		}
	}
	counts := map[string]int{}
	for _, d := range got {
		counts[d]++
	}
	for _, anchor := range want[:3] {
		if counts[anchor] != 1 {
			t.Errorf("%s appears %d times on PATH, want exactly once: %v", anchor, counts[anchor], got)
		}
	}
}
