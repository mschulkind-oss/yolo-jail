package cli

import (
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
)

// patchedChildEnv names the one test a child of this binary runs for patchedTestInChild. Not a
// YOLO_ name: testsupport.ScrubYoloEnv clears those in the child's TestMain before the test reads it.
const patchedChildEnv = "CLI_TEST_PATCHED_CHILD"

// patchedTemplateEnv hands a child the parent's patchedTemplate (its directory and base commit,
// newline-separated), so the template's git runs happen once per package run, not once per child.
const patchedTemplateEnv = "CLI_TEST_PATCHED_TEMPLATE"

// singletonInheritEnv is testsupport.IsolateHostSingletons' inherit variable. A child is handed it
// EMPTY, so each child makes a host-singleton directory of its own: children run side by side,
// and two tests ensuring the same host singleton must not meet in one directory.
const singletonInheritEnv = "TESTSUPPORT_HOST_SINGLETON_DIR"

// patchedGitVersionEnv hands a child the parent's `git version` answer (packsrc.PrimeGitVersion):
// packsrc asks git once per process, and a child per test would otherwise ask once per test.
const patchedGitVersionEnv = "CLI_TEST_PATCHED_GIT_VERSION"

// patchedParentGitVersion is the parent's `git version` answer, asked once.
var patchedParentGitVersion = sync.OnceValue(func() string {
	v, _ := (&packsrc.Store{}).GitVersion()
	return v
})

// patchedChildTimeout bounds one patched-fork test's child process (patchedTestInChild). It is a
// hang detector, not a budget: the slowest of these tests takes seconds.
const patchedChildTimeout = 10 * time.Minute

// patchedTestInChild runs the calling test in a child of this test binary, in parallel with the
// package's other patched-fork tests, and reports true in the parent, which must then return:
//
//	if patchedTestInChild(t) {
//		return
//	}
//
// In the child it reports false and the test body runs there, alone in its process.
//
// WHY A PROCESS: newPatchedFixture sets HOME, XDG_CONFIG_HOME and YOLO_VERSION with t.Setenv
// (every path the verbs resolve reads HOME, through internal/paths) and swaps package-level seams
// (patchedCheckStart, programRefresh, hostApplyFromPackUpdate, sharedPreparationSpawn), and its
// callers swap many more. Each is process-wide, so in one process these tests can only run one at
// a time, and t.Setenv refuses t.Parallel outright. A child per test owns its environment and its
// seams outright, so the hundreds of tests that make the fixture run side by side and none of
// them shares state with another. The production code under test is unchanged.
//
// It is the FIRST statement of a test, so nothing in the parent runs ahead of the child.
func patchedTestInChild(t *testing.T) bool {
	t.Helper()
	if os.Getenv(patchedChildEnv) != "" {
		// The child (or a helper process a child's test starts): the test runs here.
		if v := os.Getenv(patchedGitVersionEnv); v != "" {
			packsrc.PrimeGitVersion(v)
		}
		return false
	}
	t.Parallel()
	patchedTemplate.once.Do(func() { makePatchedTemplate(t) })
	if patchedTemplate.dir == "" {
		t.Fatalf("the patched-fork template upstream could not be made: %s", patchedTemplate.problem)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("finding this test binary: %v", err)
	}
	args := []string{"-test.run=^" + regexp.QuoteMeta(t.Name()) + "$", "-test.v", "-test.count=1"}
	if testing.Short() {
		args = append(args, "-test.short")
	}
	// One test's child gets at most patchedChildTimeout: a hang fails it with the child's stacks
	// in the output, rather than holding the package run until the binary's own deadline.
	timeout := patchedChildTimeout
	if deadline, ok := t.Deadline(); ok && time.Until(deadline) < timeout {
		timeout = time.Until(deadline)
	}
	args = append(args, "-test.timeout="+timeout.String())
	cmd := exec.Command(exe, args...)
	cmd.Env = append(os.Environ(),
		patchedChildEnv+"="+t.Name(),
		patchedTemplateEnv+"="+patchedTemplate.dir+"\n"+patchedTemplate.base,
		patchedGitVersionEnv+"="+patchedParentGitVersion(),
		singletonInheritEnv+"=")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s failed in its child process: %v\n%s", t.Name(), err, out)
	}
	switch s := string(out); {
	case strings.Contains(s, "--- PASS: "+t.Name()+" "):
	case strings.Contains(s, "--- SKIP: "+t.Name()+" "):
		t.Skipf("skipped in its child process:\n%s", out)
	default:
		t.Fatalf("the child process ran no %s:\n%s", t.Name(), out)
	}
	return true
}

// adoptPatchedTemplate takes the parent's patchedTemplate in a child (patchedTestInChild) and
// reports whether there was one. The parent made it and removes it; the child only reads it.
func adoptPatchedTemplate() bool {
	dir, base, ok := strings.Cut(os.Getenv(patchedTemplateEnv), "\n")
	if !ok || dir == "" || base == "" {
		return false
	}
	patchedTemplate.dir, patchedTemplate.base = dir, base
	return true
}

// eventGuard bounds a wait on an event that a patched-fork test expects to happen: only a hang
// reaches it, and it turns that hang into a red test. It is generous on purpose — these tests run
// side by side in child processes (patchedTestInChild), and a short budget the code had to beat
// on a loaded machine failed tests that were only slow (AGENTS.md, "Tests are event-driven, not
// timed").
const eventGuard = 2 * time.Minute

// tagCommit's ref is the tag git reads: `git rev-parse <tag>` names the commit, and `git tag -d`
// deletes it, as for a tag `git tag` made.
func TestTagCommitMakesTheTagGitReads(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	f := &patchedFixture{repo: t.TempDir()}
	upstreamGit(t, f.repo, "init", "-q", "-b", "main")
	head := f.commit(t, "v1.0.0", nil)
	if got := upstreamGit(t, f.repo, "rev-parse", "v1.0.0^{commit}"); got != head {
		t.Fatalf("git reads tag v1.0.0 as %q, want the commit %q", got, head)
	}
	upstreamGit(t, f.repo, "tag", "-d", "v1.0.0")
	if out := upstreamGit(t, f.repo, "tag", "--list"); out != "" {
		t.Fatalf("git tag -d left %q", out)
	}
}
