package run

// launchnarrative_test.go records what a launch says, whole, so a later wording change shows as a
// reviewable diff of a file under testdata/ (the capture tests of the anti-slop plan's AS-D3).
// Each test drives Run to the runtime's `run` with a fake runtime first on PATH, as
// envshadow_test.go's containerLaunchOut does, and reads the streams Run actually wrote: the
// terminal's stderr and stdout and the workspace's launch.log, as separate captures. Deleting a
// disclosure's call site changes the capture and fails the test. Regenerate with:
//
//	go test -short ./internal/cli/run -run Narrative -update-narrative
//
// A COLD launch is the first one on a machine whose HOME and workspace hold nothing; a WARM one
// is the second launch in that same HOME and workspace.

import (
	"bytes"
	"flag"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/image"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	yoloruntime "github.com/mschulkind-oss/yolo-jail/internal/runtime"
	"github.com/mschulkind-oss/yolo-jail/internal/testtmp"
)

var updateNarrative = flag.Bool("update-narrative", false, "rewrite the narrative captures under testdata/")

var narrativeVolatile = []struct {
	re   *regexp.Regexp
	with string
}{
	{regexp.MustCompile(`\S*/(?:embedded-packs|` + regexp.QuoteMeta(packload.TestSharedCachePrefix) + `\d+)/[0-9a-f]+`), "<embedded-packs>"},
	{regexp.MustCompile(`\byolo-\d+-[0-9a-f]{8}-`), "yolo-<n>-<id>-"},
	{regexp.MustCompile(`L-\d{8}T\d{6}Z-[0-9a-f]+`), "<launch-id>"},
	{regexp.MustCompile(`\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:?\d{2})?`), "<time>"},
	{regexp.MustCompile(`\bpid[ =:]*\d+`), "pid <pid>"},
	{regexp.MustCompile(`\b[0-9a-f]{12,64}\b`), "<hash>"},
	{regexp.MustCompile(`\b\d+(\.\d+)?m?s\b`), "<duration>"},
}

// normalizeNarrative replaces each host-specific path with its token, longest path first, then
// the volatile spellings.
func normalizeNarrative(s string, tokens map[string]string) string {
	paths := make([]string, 0, len(tokens))
	for p := range tokens {
		if p != "" {
			paths = append(paths, p)
		}
	}
	sort.Slice(paths, func(i, j int) bool { return len(paths[i]) > len(paths[j]) })
	for _, p := range paths {
		s = strings.ReplaceAll(s, p, tokens[p])
	}
	for _, v := range narrativeVolatile {
		s = v.re.ReplaceAllString(s, v.with)
	}
	return narrativeSlowPhase.ReplaceAllString(s, "")
}

// narrativeSlowPhase is a phase's progress line ("Staging packs…", "Staging packs: done (<duration>)"),
// which a launch prints only when the phase ran a second or more: whether it appears depends on
// the machine's speed, so the capture leaves it out.
var narrativeSlowPhase = regexp.MustCompile(`(?m)^.*(…|: done \(<duration>\))\n`)

// compareNarrative rewrites testdata/name under -update-narrative and otherwise fails, showing
// both texts, when got differs from the checked-in capture.
func compareNarrative(t *testing.T, name, got string) {
	t.Helper()
	if runtime.GOOS != "linux" {
		// The checked-in narrative captures record Linux output; macOS differs in platform-gated
		// loopholes, keychain certificate counts, and prebuilt arch paths.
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

// narrativeStreams are one launch's three records.
type narrativeStreams struct{ stdout, stderr, launchLog, repoRoot string }

// narrativeLaunch runs one podman launch in ws through Run and returns what it wrote.
func narrativeLaunch(t *testing.T, ws, bin string) narrativeStreams {
	t.Helper()
	t.Setenv("PATH", bin+":/bin:/usr/bin")
	var stdout, stderr bytes.Buffer
	o := dispatchOptions(t, ws, "podman", &stdout, &stderr, nil)
	repo, _ := o.RepoRoot()
	o.PathExists = func(p string) bool { return p == filepath.Join(prebuiltBinDir(repo.Root), "yolo-entrypoint") }
	o.Exec = func([]string, string, []string, time.Duration) ExecResult { return ExecResult{Ran: true, RC: 0} }
	o.autoLoad = func(image.AutoLoadOptions) image.LoadResult { return image.LoadResult{OK: true, Ref: goldenImageRef} }
	o.Getenv = func(k string) string {
		switch k {
		case "YOLO_SETUP":
			return testSetupForRuntime("podman")
		case "YOLO_NO_AUTO_IMAGE_REAP":
			return "1"
		}
		return ""
	}
	t.Cleanup(func() { _ = os.RemoveAll(hostServiceSocketsDir(yoloruntime.FromWorkspace(ws), false)) })
	Run(*o)
	log, _ := os.ReadFile(filepath.Join(ws, ".yolo", "logs", LaunchLogName))
	return narrativeStreams{stdout.String(), stderr.String(), string(log), repo.Root}
}

// THE LAUNCH NARRATIVE: a cold and a warm launch with the claude pack selected. The launch.log
// capture holds only the run block of its own launch, so the warm one is not the cold one's tail.
func TestLaunchNarrativeColdAndWarmWithOneAgentPack(t *testing.T) {
	hostLauncher(t)
	packHome(t)
	// A home short enough for the keeper's control socket: under a longer one the launch also warns
	// that host services cannot change while the jail runs, and the capture would follow TMPDIR.
	home, err := os.MkdirTemp(testtmp.ShortDir(), "yln-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	if home, err = filepath.EvalSymlinks(home); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	writeUserConfigTOML(t, home, "packs = [\"claude\"]\n")
	ws := evalTempDir(t)
	bin := evalTempDir(t)
	if err := os.WriteFile(filepath.Join(bin, "podman"), []byte("#!/bin/sh\nexit 3\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, phase := range []string{"cold", "warm"} {
		got := narrativeLaunch(t, ws, bin)
		tokens := map[string]string{home: "<home>", ws: "<workspace>", bin: "<bin>"}
		tokens[got.repoRoot] = "<repo>"
		out := normalizeNarrative(got.stderr, tokens)
		if !strings.Contains(out, "claude") {
			t.Fatalf("%s: the launch never named the selected pack:\n%s", phase, out)
		}
		if strings.TrimSpace(got.launchLog) == "" {
			t.Fatalf("%s: the launch wrote no launch.log", phase)
		}
		assertRoutineLinesOffStderr(t, phase, out, got.launchLog)
		compareNarrative(t, "launch_"+phase+".stderr.txt", out)
		compareNarrative(t, "launch_"+phase+".stdout.txt", normalizeNarrative(got.stdout, tokens))
		compareNarrative(t, "launch_"+phase+".launch.log.txt", lastRunBlock(normalizeNarrative(got.launchLog, tokens)))
	}
}

// lastRunBlock is the final "=== yolo launch" block of a launch.log.
func lastRunBlock(s string) string {
	if i := strings.LastIndex(s, launchRunPrefix); i >= 0 {
		return s[i:]
	}
	return s
}

// demotedRoutineLines are the healthy launch's routine progress lines (AS-D1): each belongs in
// launch.log and not on the terminal. A disclosure, a warning or a stop is never listed here.
var demotedRoutineLines = []string{"Resource limits:", "(needed by "}

// assertRoutineLinesOffStderr fails when a demoted routine line is on stderr, or is missing from
// launch.log.
func assertRoutineLinesOffStderr(t *testing.T, phase, stderr, launchLog string) {
	t.Helper()
	for _, l := range demotedRoutineLines {
		if strings.Contains(stderr, l) {
			t.Errorf("%s: routine line %q is back on stderr; it belongs in launch.log (AS-D1):\n%s", phase, l, stderr)
		}
		if !strings.Contains(launchLog, l) {
			t.Errorf("%s: routine line %q is missing from launch.log:\n%s", phase, l, launchLog)
		}
	}
}

// launchStreamBuffer is a terminal buffer that also takes the launch.log half (LogWriter) into
// the same text, for a test that reads a routine progress line a healthy launch keeps off the
// terminal (AS-D1): the pack a closure joined, the resource limits.
type launchStreamBuffer struct{ lockedBuffer }

func (b *launchStreamBuffer) WriteLog(p []byte) (int, error) { return b.Write(p) }
