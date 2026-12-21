package packsrc

import (
	"path/filepath"
	"testing"
	"time"
)

// TestSkillPayloadGroupsOverlapAndKeepRequestOrder holds one repo's mirror lock so its group
// blocks, then requires the other repo's group to finish and record its pair while the first is
// still blocked (the groups overlap), and the results to come back in request order with both
// pairs in the shared record (no lost update). A later warm resolve reads the same commits.
func TestSkillPayloadGroupsOverlapAndKeepRequestOrder(t *testing.T) {
	repoA := gitRepo(t, map[string]string{"skills/a/SKILL.md": "a"})
	repoB := gitRepo(t, map[string]string{"skills/b/SKILL.md": "b"})
	s := &Store{Dir: t.TempDir(), Env: gitTestEnv()}
	t.Cleanup(func() { unsealSkillFixture(t, s.Dir) })
	lock := filepath.Join(t.TempDir(), SkillsLockName)
	a := SkillRequest{Label: "A", Source: "git+file://" + repoA + "//skills/a?ref=main"}
	b := SkillRequest{Label: "B", Source: "git+file://" + repoB + "//skills/b?ref=main"}
	addrA, _ := Parse(a.Source)
	addrB, _ := Parse(b.Source)
	unlock, err := s.lockMirror(addrA.Repo, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if unlock != nil {
			unlock()
		}
	}()
	waiting := make(chan struct{}, 1)
	reached := make(chan struct{}, 2)
	done := make(chan []SkillPayloadResult, 1)
	go func() {
		done <- s.ResolveSkillPayloads([]SkillRequest{a, b}, SkillResolveOptions{LockPath: lock,
			Waiting: func(string) {
				select {
				case waiting <- struct{}{}:
				default:
				}
			},
			// Now is read by a group once it holds its mirror lock and has loaded the record.
			Now: func() time.Time { reached <- struct{}{}; return time.Now() }})
	}()
	<-waiting // A's group is blocked on the mirror lock
	<-reached // B's group got past its own lock while A's is still blocked
	unlock()
	unlock = nil
	got := <-done
	if len(got) != 2 || got[0].Repo != addrA.Repo || got[1].Repo != addrB.Repo {
		t.Fatalf("results out of request order: %+v", got)
	}
	for _, r := range got {
		if r.State != SkillReady {
			t.Fatalf("not ready: %+v", r)
		}
	}
	warm := s.ReadSkillPayloads([]SkillRequest{a, b}, lock)
	if warm[0].Commit != got[0].Commit || warm[1].Commit != got[1].Commit || warm[0].State != SkillReady || warm[1].State != SkillReady {
		t.Fatalf("shared record lost a pair: resolved %+v, read %+v", got, warm)
	}
}
