package packsrc

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// objectReadWrapper is a git that logs each plan listing (ls-tree) and blob read (cat-file --batch)
// to log and otherwise runs the real git. Reuse of a validated plan must not reach it.
func objectReadWrapper(t *testing.T, log string) string {
	t.Helper()
	wrapper := filepath.Join(t.TempDir(), "git")
	writeSkillFixture(t, filepath.Dir(wrapper), "git", "#!/bin/sh\ncase \" $* \" in *' ls-tree '*|*' cat-file --batch '*) printf '%s\\n' \"$*\" >> '"+log+"';; esac\nexec git \"$@\"\n", 0755)
	return wrapper
}

func objectReads(t *testing.T, log string) int {
	t.Helper()
	b, err := os.ReadFile(log)
	if os.IsNotExist(err) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Count(string(b), "\n")
}

func TestSkillWriterReusesPriorPlanWithoutObjectReads(t *testing.T) {
	repo := gitRepo(t, map[string]string{"skills/chosen/SKILL.md": "chosen"})
	s := &Store{Dir: t.TempDir(), Env: gitTestEnv()}
	t.Cleanup(func() { unsealSkillFixture(t, s.Dir) })
	row := SkillRequest{Label: "fixture", Source: "git+file://" + repo + "//skills/chosen?ref=main"}
	lock := filepath.Join(t.TempDir(), SkillsLockName)
	read := s.ResolveSkillPayloads([]SkillRequest{row}, SkillResolveOptions{LockPath: lock})
	if read[0].State != SkillReady || read[0].Plan == nil {
		t.Fatalf("initial: %+v", read[0])
	}
	log := filepath.Join(t.TempDir(), "objects")
	s.Git = objectReadWrapper(t, log)
	// The prior plan is taken from the read pass; the writer reuses it under the mirror lock.
	res := s.ResolveSkillPayloads([]SkillRequest{row}, SkillResolveOptions{LockPath: lock, Prior: read})
	if res[0].State != SkillReady || res[0].Plan == nil {
		t.Fatalf("writer: %+v", res[0])
	}
	if n := objectReads(t, log); n != 0 {
		t.Fatalf("writer re-read objects %d times with a matching prior plan", n)
	}
}

func TestSkillWriterRevalidatesWhenRowsChangedBetweenPasses(t *testing.T) {
	repo := gitRepo(t, map[string]string{"skills/chosen/SKILL.md": "chosen", "skills/other/SKILL.md": "other"})
	s := &Store{Dir: t.TempDir(), Env: gitTestEnv()}
	t.Cleanup(func() { unsealSkillFixture(t, s.Dir) })
	row := SkillRequest{Label: "fixture", Source: "git+file://" + repo + "//skills/chosen?ref=main"}
	other := SkillRequest{Label: "other", Source: "git+file://" + repo + "//skills/other?ref=main"}
	lock := filepath.Join(t.TempDir(), SkillsLockName)
	read := s.ResolveSkillPayloads([]SkillRequest{row}, SkillResolveOptions{LockPath: lock})
	if read[0].State != SkillReady {
		t.Fatalf("initial: %+v", read[0])
	}
	log := filepath.Join(t.TempDir(), "objects")
	s.Git = objectReadWrapper(t, log)
	// A second row joined the group after the read pass: the prior plan does not cover it.
	res := s.ResolveSkillPayloads([]SkillRequest{row, other}, SkillResolveOptions{LockPath: lock, Prior: read})
	for _, r := range res {
		if r.State != SkillReady {
			t.Fatalf("writer: %+v", r)
		}
	}
	if n := objectReads(t, log); n == 0 {
		t.Fatal("writer reused a plan that did not validate the changed rows")
	}
}

func TestSkillWriterRevalidatesWhenCommitChangedBetweenPasses(t *testing.T) {
	repo := gitRepo(t, map[string]string{"skills/chosen/SKILL.md": "chosen"})
	s := &Store{Dir: t.TempDir(), Env: gitTestEnv()}
	t.Cleanup(func() { unsealSkillFixture(t, s.Dir) })
	row := SkillRequest{Label: "fixture", Source: "git+file://" + repo + "//skills/chosen?ref=main"}
	lock := filepath.Join(t.TempDir(), SkillsLockName)
	read := s.ResolveSkillPayloads([]SkillRequest{row}, SkillResolveOptions{LockPath: lock})
	if read[0].State != SkillReady {
		t.Fatalf("initial: %+v", read[0])
	}
	// The branch moves between the passes: the writer's commit differs from the read pass's.
	commitFile(t, repo, "skills/chosen/SKILL.md", "moved")
	log := filepath.Join(t.TempDir(), "objects")
	s.Git = objectReadWrapper(t, log)
	res := s.ResolveSkillPayloads([]SkillRequest{row}, SkillResolveOptions{LockPath: lock, Force: true, Prior: read})
	if res[0].State != SkillReady {
		t.Fatalf("writer: %+v", res[0])
	}
	if res[0].Commit == read[0].Commit {
		t.Fatalf("writer kept the read pass commit %s", res[0].Commit)
	}
	if n := objectReads(t, log); n == 0 {
		t.Fatal("writer reused the read pass plan for a moved commit")
	}
}
