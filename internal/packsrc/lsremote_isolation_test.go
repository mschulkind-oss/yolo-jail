package packsrc

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// lsremote_isolation_test.go pins the repo-less `git ls-remote` probes (remoteDefaultBranch and
// probeBranches) against the caller's working directory: each runs in a fresh, empty directory of
// its own, with discovery capped at that directory's parent, so no repository the caller sits in,
// the TMPDIR or the store points into is ever read.

// ceilingEntries returns the GIT_CEILING_DIRECTORIES entries in env, in order.
func ceilingEntries(env []string) []string {
	var got []string
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, "GIT_CEILING_DIRECTORIES="); ok {
			got = append(got, v)
		}
	}
	return got
}

// TestLsRemoteRunsInAFreshEmptyDirectory pins cmd.Dir: a new, empty, absolute directory for each
// invocation, under the temporary directory, with no --git-dir in the arguments.
func TestLsRemoteRunsInAFreshEmptyDirectory(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	cmd1, cleanup1, err := s.gitCmdOutsideRepo(context.Background(), "ls-remote", "--", "x")
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup1()
	cmd2, cleanup2, err := s.gitCmdOutsideRepo(context.Background(), "ls-remote", "--", "x")
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup2()

	if !filepath.IsAbs(cmd1.Dir) {
		t.Fatalf("cmd.Dir %q is not absolute", cmd1.Dir)
	}
	if cmd1.Dir == cmd2.Dir {
		t.Fatalf("two invocations share cmd.Dir %q; each must get its own directory", cmd1.Dir)
	}
	if cmd1.Dir == s.Dir || cmd1.Dir == os.TempDir() {
		t.Fatalf("cmd.Dir %q is the store or the temporary directory itself", cmd1.Dir)
	}
	entries, err := os.ReadDir(cmd1.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("cmd.Dir %q is not empty: %v", cmd1.Dir, entries)
	}
	for _, a := range cmd1.Args {
		if strings.HasPrefix(a, "--git-dir") {
			t.Fatalf("repo-less ls-remote passes %q: %v", a, cmd1.Args)
		}
	}
}

// TestLsRemoteRemovesItsDirectoryOnCleanup pins the cleanup: the directory is gone once the
// command's cleanup has run.
func TestLsRemoteRemovesItsDirectoryOnCleanup(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	cmd, cleanup, err := s.gitCmdOutsideRepo(context.Background(), "ls-remote", "--", "x")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(cmd.Dir); err != nil {
		t.Fatalf("cmd.Dir %q does not exist before cleanup: %v", cmd.Dir, err)
	}
	cleanup()
	if _, err := os.Stat(cmd.Dir); !os.IsNotExist(err) {
		t.Fatalf("cmd.Dir %q survives cleanup (stat err %v)", cmd.Dir, err)
	}
}

// TestLsRemoteSetsGitCeilingToTheDirectoryParent pins GIT_CEILING_DIRECTORIES: it names the
// directory's parent (and its symlink-resolved parent when that differs), replaces any inherited
// entry, and appears exactly once.
func TestLsRemoteSetsGitCeilingToTheDirectoryParent(t *testing.T) {
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Join(t.TempDir(), "inherited"))
	s := &Store{Dir: t.TempDir()}
	cmd, cleanup, err := s.gitCmdOutsideRepo(context.Background(), "ls-remote", "--", "x")
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()

	parent := filepath.Dir(cmd.Dir)
	resolved, err := filepath.EvalSymlinks(parent)
	if err != nil {
		t.Fatal(err)
	}
	got := ceilingEntries(cmd.Env)
	if len(got) != 1 {
		t.Fatalf("want exactly one GIT_CEILING_DIRECTORIES, got %q", got)
	}
	want := []string{parent}
	if resolved != parent {
		want = append(want, resolved)
	}
	if got[0] != strings.Join(want, string(os.PathListSeparator)) {
		t.Fatalf("GIT_CEILING_DIRECTORIES = %q, want %q", got[0], want)
	}
}

// TestLsRemoteIsolatedWhenTMPDIRAndCwdAreInARepository pins non-repository isolation: with TMPDIR
// and the working directory both inside a git repository, git run the way ls-remote runs does
// not find that repository.
func TestLsRemoteIsolatedWhenTMPDIRAndCwdAreInARepository(t *testing.T) {
	repo := gitRepo(t, map[string]string{"f": "x"})
	tmp := filepath.Join(repo, "tmp")
	if err := os.Mkdir(tmp, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", tmp)
	t.Chdir(repo)

	s := &Store{Dir: t.TempDir()}
	cmd, cleanup, err := s.gitCmdOutsideRepo(context.Background(), "rev-parse", "--absolute-git-dir")
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("git found a repository from an isolated directory: %s", out)
	}
	if !strings.Contains(string(out), "not a git repository") {
		t.Fatalf("want 'not a git repository', got %v: %s", err, out)
	}
}

// TestLsRemoteIgnoresAHostileConfigInTheCallersWorkingDirectory pins immunity to a hostile
// .git/config: the caller's repository rewrites the probed URL to a path that does not exist, and
// ls-remote still answers from the real remote, because the repository's config is never read.
func TestLsRemoteIgnoresAHostileConfigInTheCallersWorkingDirectory(t *testing.T) {
	remote := gitRepo(t, map[string]string{"pack.json": `{"name":"p"}`})
	hostile := gitRepo(t, map[string]string{"f": "x"})
	decoy := filepath.Join(t.TempDir(), "does-not-exist")
	cfg := filepath.Join(hostile, ".git", "config")
	body, err := os.ReadFile(cfg)
	if err != nil {
		t.Fatal(err)
	}
	rewrite := "\n[url \"" + decoy + "\"]\n\tinsteadOf = " + remote + "\n"
	if err := os.WriteFile(cfg, append(body, rewrite...), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(hostile)

	s := &Store{Dir: t.TempDir(), Env: gitTestEnv()}
	b, cancel := s.newBudget()
	defer cancel()
	ref, _, err := s.remoteDefaultBranch(b, remote)
	if err != nil {
		t.Fatalf("the hostile config in the working directory changed the probe: %v", err)
	}
	if !strings.HasPrefix(ref, "refs/heads/") {
		t.Fatalf("remoteDefaultBranch = %q, want a refs/heads/ ref", ref)
	}
}
