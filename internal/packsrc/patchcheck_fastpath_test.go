package packsrc

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestUnchangedCheckSkipsRedundantGitSubprocesses(t *testing.T) {
	t.Run("patch series", func(t *testing.T) {
		u := newPatchedUpstream(t)
		w := u.want(t, "main", "")
		first := u.check(t, w, false)

		git, ran, _ := recordingGit(t)
		u.store.Git = git
		u.now = u.now.Add(time.Minute)
		second := u.check(t, w, false)

		if !second.Ran {
			t.Fatal("expected second check to run probe")
		}
		if ran("ls-remote") != 1 || ran("fetch") != 0 {
			t.Errorf("git runs: ls-remote=%d fetch=%d, want 1/0", ran("ls-remote"), ran("fetch"))
		}
		// Only tagSnapshot in probeBranches runs for-each-ref (1); classifyRefAnd, ensureBase,
		// and versionsContainingOnBranch are all skipped.
		if ran("for-each-ref") > 1 || ran("merge-base") != 0 {
			t.Errorf("expected unchanged check to skip redundant git: for-each-ref=%d merge-base=%d",
				ran("for-each-ref"), ran("merge-base"))
		}
		if listLabels(second.Record.Check.List) != listLabels(first.Record.Check.List) {
			t.Errorf("list = %q, want %q", listLabels(second.Record.Check.List), listLabels(first.Record.Check.List))
		}
		if second.Record.Check.Tip != first.Record.Check.Tip {
			t.Errorf("tip = %q, want %q", second.Record.Check.Tip, first.Record.Check.Tip)
		}
	})

	t.Run("patch branch", func(t *testing.T) {
		u := newPatchedUpstream(t)
		repo := filepath.Join(t.TempDir(), "pb")
		gitIn(t, filepath.Dir(repo), "clone", "-q", u.repo, repo)
		gitIn(t, repo, "checkout", "-q", "-b", "mine", u.base)
		commitFile(t, repo, "patch.txt", "p1\n")
		packDir := filepath.Join(repo, "packs", "tool")
		if err := os.MkdirAll(packDir, 0o755); err != nil {
			t.Fatal(err)
		}
		w := PatchedWant{
			Owner:          "forkpack/tool",
			Source:         u.source("main"),
			PatchBranch:    "../..?ref=mine",
			PatchBranchDir: packDir,
		}
		first := u.check(t, w, false)
		if first.Record.Check.PatchBranch == nil || first.Record.Check.PatchBranch.Base == "" {
			t.Fatalf("expected resolved patch branch base, got %+v", first.Record.Check.PatchBranch)
		}

		git, ran, _ := recordingGit(t)
		u.store.Git = git
		u.now = u.now.Add(time.Minute)
		second := u.check(t, w, false)

		if !second.Ran {
			t.Fatal("expected second check to run probe")
		}
		if ran("merge-base") != 0 {
			t.Errorf("expected unchanged patch branch check to skip merge-base, got %d", ran("merge-base"))
		}
		if second.Record.Check.PatchBranch == nil || second.Record.Check.PatchBranch.Base != first.Record.Check.PatchBranch.Base {
			t.Errorf("patch branch base = %+v, want %q", second.Record.Check.PatchBranch, first.Record.Check.PatchBranch.Base)
		}
		if listLabels(second.Record.Check.List) != listLabels(first.Record.Check.List) {
			t.Errorf("list = %q, want %q", listLabels(second.Record.Check.List), listLabels(first.Record.Check.List))
		}
	})
}
