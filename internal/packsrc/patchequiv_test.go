package packsrc

// patchequiv_test.go pins the patch-equivalence witness (PF-D99, amended 2026-12-03, OQ-R34) on both paths that
// choose a copy: a patch branch given as a local checkout (patchbranchcopy.go) and a pack's `local` clone
// (localcopy.go). Each case fails when its call site is deleted.

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
)

// The patch branch as a checkout. The local branch is origin/mine plus local.txt "x"; origin gains an unrelated
// commit and an equivalent of local.txt "x" (a rebase's rewrite of it), so the local tip was never origin's.
func TestAStaleLocalPatchBranchWhoseCommitsAreAllOnOriginBuildsOriginAndOffersBranchF(t *testing.T) {
	f := newCheckoutFixture(t)
	local := f.localMine(t, "origin/mine", 1)
	f.push(t, map[int]string{10: "ten", 12: "twelve"})
	tip := commitFile(t, f.pusher, "local.txt", "x\n")
	gitIn(t, f.pusher, "push", "-q", "origin", "mine")
	before := userRefs(t, f.machine)
	r := f.launch(t).Record.PatchBranch
	if r.Commit != tip || r.Copy != "origin" || !r.Rewritten || !r.ByPatch || r.Diverged() || !r.Loud() {
		t.Fatalf("resolved = %+v, want origin's %s, the local %s stale by patch-equivalence, loud", r, tip, local)
	}
	wantLine(t, r, f.now, "mine  origin "+shortCommit(tip), "local branch is stale", "patch-equivalent",
		"`git -C "+shquote.Quote(f.machine)+" branch -f -- mine origin/mine`")
	if line := r.Line(f.now); strings.Contains(line, "force-with-lease") {
		t.Errorf("the line offers the force-push that would destroy origin's rewrite: %q", line)
	}
	if after := userRefs(t, f.machine); after != before {
		t.Errorf("a launch changed the user's repository:\nbefore %s\nafter %s", before, after)
	}
}

func TestAGenuinelyDivergedPatchBranchBuildsLocalNamesItsUniqueCommitsAndOffersNoForcePush(t *testing.T) {
	f := newCheckoutFixture(t)
	local := f.localMine(t, "origin/mine", 1)
	f.push(t, map[int]string{10: "ten", 12: "twelve"})
	f.push(t, map[int]string{10: "ten", 12: "twelve", 14: "fourteen"})
	r := f.launch(t).Record.PatchBranch
	if r.Commit != local || r.Copy != "local" || r.Rewritten || !r.Diverged() || r.PushSafe {
		t.Fatalf("resolved = %+v, want the local %s, genuinely diverged", r, local)
	}
	wantLine(t, r, f.now, "mine  local "+shortCommit(local), "diverged from origin",
		"only on the local branch: "+shortCommit(local)+" c local.txt",
		"`git -C "+shquote.Quote(f.machine)+" branch -f -- mine origin/mine`")
	if line := r.Line(f.now); strings.Contains(line, "force-with-lease") {
		t.Errorf("a genuine divergence offers a force-push: %q", line)
	}
}

func TestALocalPatchBranchAheadByPatchBuildsLocalAndOffersTheForcePush(t *testing.T) {
	f := newCheckoutFixture(t)
	local := f.localMine(t, "origin/mine", 2) // local.txt "x", then "xx"
	commitFile(t, f.pusher, "local.txt", "x\n")
	gitIn(t, f.pusher, "commit", "-q", "--amend", "-m", "the same change, reworded") // else it is the local branch's own first commit
	gitIn(t, f.pusher, "push", "-q", "origin", "mine")
	r := f.launch(t).Record.PatchBranch
	if r.Commit != local || r.Copy != "local" || r.Rewritten || !r.Diverged() || !r.PushSafe {
		t.Fatalf("resolved = %+v, want the local %s, diverged with every origin commit on the local branch", r, local)
	}
	wantLine(t, r, f.now, "mine  local "+shortCommit(local), "patch-equivalent",
		"`git -C "+shquote.Quote(f.machine)+" push --force-with-lease -- origin mine`")
}

// A pack's `local` clone, over the same three cases.
func TestAStaleLocalCloneWhoseCommitsAreAllOnOriginRunsOriginAndOffersReset(t *testing.T) {
	f := newLocalCopyFixture(t)
	commitFile(t, f.clone, "mine.md", "mine")
	f.push(t, "theirs.md")
	tip := commitFile(t, f.pusher, "mine.md", "mine")
	gitIn(t, f.pusher, "push", "-q", "origin", "main")
	out := f.launch(t, f.source, f.clone)
	line, warn := out.LocalLine()
	d := out.Local
	if d.Copy != CopyOrigin || d.Relation != relRewritten || !warn || d.OriginCommit != tip {
		t.Fatalf("decision = %+v, want origin's %s, rewritten, warned", d, tip)
	}
	for _, want := range []string{"patch-equivalent on origin", "nothing in it is unpushed", "git -C " + shquote.QuoteDisplay(f.clone) + " reset --hard origin/main"} {
		if !strings.Contains(line, want) {
			t.Errorf("line %q lacks %q", line, want)
		}
	}
	if strings.Contains(line, "force-with-lease") {
		t.Errorf("the line offers a force-push: %q", line)
	}
}

func TestAGenuinelyDivergedLocalCloneRunsItNamesItsUniqueCommitsAndOffersNoForcePush(t *testing.T) {
	f := newLocalCopyFixture(t)
	f.push(t, "theirs.md")
	commitFile(t, f.clone, "mine.md", "mine")
	out := f.launch(t, f.source, f.clone)
	line, warn := out.LocalLine()
	if out.Local.Copy != CopyWorkingTree || out.Local.Relation != relDiverged || !warn {
		t.Fatalf("decision = %+v, want the working tree, diverged, warned", out.Local)
	}
	for _, want := range []string{"diverged from origin", "only in the clone: ", " c mine.md", "reset --hard origin/main"} {
		if !strings.Contains(line, want) {
			t.Errorf("line %q lacks %q", line, want)
		}
	}
	if strings.Contains(line, "force-with-lease") {
		t.Errorf("a genuine divergence offers a force-push: %q", line)
	}
}

func TestALocalCloneAheadByPatchRunsItAndOffersTheForcePush(t *testing.T) {
	f := newLocalCopyFixture(t)
	commitFile(t, f.clone, "mine.md", "mine")
	commitFile(t, f.clone, "mine.md", "mine2")
	commitFile(t, f.pusher, "mine.md", "mine")
	gitIn(t, f.pusher, "commit", "-q", "--amend", "-m", "the same change, reworded") // else it is the clone's own first commit
	gitIn(t, f.pusher, "push", "-q", "origin", "main")
	out := f.launch(t, f.source, f.clone)
	line, warn := out.LocalLine()
	if out.Local.Copy != CopyWorkingTree || out.Local.Relation != relDiverged || !warn {
		t.Fatalf("decision = %+v, want the working tree, diverged, warned", out.Local)
	}
	for _, want := range []string{"patch-equivalent", "if you rebased: git -C " + shquote.QuoteDisplay(f.clone) + " push --force-with-lease -- origin main"} {
		if !strings.Contains(line, want) {
			t.Errorf("line %q lacks %q", line, want)
		}
	}
}

// patchEquivalence itself, over one repository holding both sides, with no network and no mirror fetch.
func TestPatchEquivalenceReadsEachSideOfADivergence(t *testing.T) {
	repo := gitRepo(t, map[string]string{"a.txt": "a\n"})
	base := gitIn(t, repo, "rev-parse", "HEAD")
	branch := func(name string, commits ...[2]string) string {
		gitIn(t, repo, "checkout", "-q", "-B", name, base)
		tip := base
		for _, c := range commits {
			tip = commitFile(t, repo, c[0], c[1])
		}
		return tip
	}
	s := &Store{Dir: t.TempDir()}
	b := budget{ctx: t.Context(), d: LocalCopyDeadline}
	compare := func(local, remote string) patchEquiv {
		return s.patchEquivalence(b, filepath.Join(repo, ".git"), "", local, remote)
	}

	l := branch("l1", [2]string{"x.txt", "x\n"})
	r := branch("r1", [2]string{"y.txt", "y\n"}, [2]string{"x.txt", "x\n"})
	if pe := compare(l, r); !pe.LocalCovered || pe.RemoteCovered || len(pe.Unique) != 0 {
		t.Errorf("stale local: %+v, want the local side covered only", pe)
	}
	l = branch("l2", [2]string{"x.txt", "x\n"}, [2]string{"x.txt", "xx\n"})
	_ = branch("r2", [2]string{"x.txt", "x\n"})
	gitIn(t, repo, "commit", "-q", "--amend", "-m", "the same change, reworded") // else the commit is l2's own first
	r = gitIn(t, repo, "rev-parse", "HEAD")
	pe := compare(l, r)
	if pe.LocalCovered || !pe.RemoteCovered || len(pe.Unique) != 1 || !strings.HasSuffix(pe.Unique[0], " c x.txt") {
		t.Errorf("local ahead by patch: %+v, want the remote side covered and one unique local commit", pe)
	}
	l = branch("l3", [2]string{"x.txt", "x\n"})
	r = branch("r3", [2]string{"y.txt", "y\n"})
	if pe := compare(l, r); pe.LocalCovered || pe.RemoteCovered || len(pe.Unique) != 1 {
		t.Errorf("genuine divergence: %+v, want neither side covered", pe)
	}
}
