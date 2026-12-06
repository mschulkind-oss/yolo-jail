package check

// checknarrative_test.go records what `yolo check` says, whole, so a later wording change shows
// as a reviewable diff of a file under testdata/ (the capture tests of the anti-slop plan's
// AS-D3). The test reads the real streams Check wrote to, so it fails if Check's reporting is
// removed. Regenerate with:
//
//	go test -short ./internal/cli/check -run Narrative -update-narrative

import (
	"bytes"
	"flag"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
	"github.com/mschulkind-oss/yolo-jail/internal/reporoot"
)

var updateNarrative = flag.Bool("update-narrative", false, "rewrite the narrative captures under testdata/")

// narrativeVolatile are the spellings that differ per host or per run.
var narrativeVolatile = []struct {
	re   *regexp.Regexp
	with string
}{
	{regexp.MustCompile(`\b\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:?\d{2})?`), "<time>"},
	{regexp.MustCompile(`\bpid[ =:]*\d+`), "pid <pid>"},
	{regexp.MustCompile(`\b[0-9a-f]{12,64}\b`), "<hash>"},
}

// normalizeNarrative replaces each host-specific path with a token, longest first, then the
// volatile spellings.
func normalizeNarrative(s string, paths map[string]string) string {
	for len(paths) > 0 {
		longest := ""
		for p := range paths {
			if len(p) > len(longest) {
				longest = p
			}
		}
		if longest != "" {
			s = strings.ReplaceAll(s, longest, paths[longest])
		}
		delete(paths, longest)
	}
	for _, v := range narrativeVolatile {
		s = v.re.ReplaceAllString(s, v.with)
	}
	return s
}

// compareNarrative writes got to testdata/name under -update-narrative and otherwise fails with
// both texts when it differs from the checked-in capture.
func compareNarrative(t *testing.T, name, got string) {
	t.Helper()
	if runtime.GOOS != "linux" {
		// The checked-in narrative captures record Linux output; macOS differs in platform-gated
		// loopholes (cgroup-delegate, mcp-auth-broker) and macOS-specific host-floor notes.
		return
	}
	path := filepath.Join("testdata", name)
	if *updateNarrative {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("no capture %s (%v); record it with -update-narrative", path, err)
	}
	if string(want) != got {
		t.Errorf("%s differs; review the change, then re-record with -update-narrative\n--- got ---\n%s\n--- want ---\n%s", path, got, want)
	}
}

// THE CHECK NARRATIVE: one agent pack selected on a host with no container runtime, the report
// on stdout and the diagnostics on stderr, each its own capture.
func TestCheckNarrativeWithOneAgentPack(t *testing.T) {
	checkNarrativeWithOneAgentPack(t)
}

// A sibling test that recorded pack modules and left them (even SetPackModules(nil), which marks
// the record as set and bypasses the lazy resolver) must not change the narrative: the capture
// starts from a process with nothing recorded, whatever ran before it.
func TestCheckNarrativeIgnoresLeakedPackModuleRecord(t *testing.T) {
	loopholes.SetPackModules(nil)
	t.Cleanup(loopholes.ResetPackModules)
	checkNarrativeWithOneAgentPack(t)
}

func checkNarrativeWithOneAgentPack(t *testing.T) {
	t.Helper()
	// The loophole section reads a process-wide record of pack modules; an earlier test in this
	// package may have left it set. Start from "nothing recorded" so the lazy resolver answers
	// for this test's home, and put the process back the way the next test expects.
	loopholes.ResetPackModules()
	t.Cleanup(loopholes.ResetPackModules)
	home := canonicalTempDir(t)
	t.Setenv("HOME", home)
	cfgDir := filepath.Join(home, ".config", "yolo-jail")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "config.toml"), []byte("packs = [\"claude\"]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	opts := baseOptions(t, &out)
	opts.Stderr = &errOut
	opts.Workspace = canonicalTempDir(t)
	ws := opts.Workspace
	// A host that is healthy apart from the packs: podman and nix answer, and a repo root with its
	// flake exists, so the report runs past the sections an unhealthy host stops at.
	repo := canonicalTempDir(t)
	for name, body := range map[string]string{"flake.nix": "{}", "go.mod": "module test\n"} {
		if err := os.WriteFile(filepath.Join(repo, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	opts.RepoRoot = func() (reporoot.Resolution, bool) {
		return reporoot.Resolution{Root: repo, Source: reporoot.FromEnv}, true
	}
	opts.PathExists = func(p string) bool { _, err := os.Stat(p); return err == nil }
	opts.readFile = os.ReadFile
	opts.LookPath = func(name string) (string, bool) {
		switch name {
		case "podman", "nix", "python3":
			return "/usr/bin/" + name, true
		}
		return "", false
	}
	podmanAnswers(&opts, ExecResult{Stdout: "{}", Ran: true, RC: 0})
	opts.Exec = fakeExec(map[string]ExecResult{
		"podman --version": {Stdout: "podman version 5.0.0", Ran: true, RC: 0},
		"nix --version":    {Stdout: "nix (Nix) 2.30.0", Ran: true, RC: 0},
		"nix config show":  {Stdout: "", Ran: true, RC: 0},
		"python3":          {Stdout: "ok", Ran: true, RC: 0},
		"podman images":    {Stdout: "", Ran: true, RC: 0},
		"podman ps":        {Stdout: "", Ran: true, RC: 0},
	})
	Check(opts)

	paths := func() map[string]string { return map[string]string{home: "<home>", ws: "<workspace>", repo: "<repo>"} }
	stdout := normalizeNarrative(stripANSI(out.String()), paths())
	stderr := normalizeNarrative(stripANSI(errOut.String()), paths())
	if !strings.Contains(stdout, "claude") {
		t.Fatalf("the report never named the selected pack:\n%s", stdout)
	}
	compareNarrative(t, "check_one_pack.stdout.txt", stdout)
	compareNarrative(t, "check_one_pack.stderr.txt", stderr)
}

// A helper that installs its own pack-module resolver must put the process's one back, or every
// later test in the package sees no pack loopholes (the narrative then reports none).
func TestIsolatedModuleDirRestoresThePackModuleResolver(t *testing.T) {
	before := len(loopholes.PackModules())
	if before == 0 {
		t.Skip("no process-wide pack-module resolver registered in this test binary")
	}
	t.Run("isolated", func(t *testing.T) { isolatedModuleDir(t) })
	loopholes.ResetPackModules()
	if got := len(loopholes.PackModules()); got != before {
		t.Fatalf("pack modules after isolatedModuleDir cleanup = %d, want %d", got, before)
	}
}
