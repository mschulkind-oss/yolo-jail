package packsrc

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// noGitStore is a store whose Git program records each invocation to log and fails. Nothing here
// runs the real Git, so the test holds in a lane with the Git shim active.
func noGitStore(t *testing.T) (*Store, string) {
	t.Helper()
	log := filepath.Join(t.TempDir(), "git.log")
	dir := t.TempDir()
	writeSkillFixture(t, dir, "git", "#!/bin/sh\necho \"$*\" >> '"+log+"'\nexit 1\n", 0755)
	return &Store{Dir: t.TempDir(), Git: filepath.Join(dir, "git")}, log
}

// withMirror makes repo's bare mirror exist (HEAD present), so a full validation reaches Git.
func withMirror(t *testing.T, s *Store, repo string) {
	t.Helper()
	m := s.mirrorPath(repo)
	if err := os.MkdirAll(m, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(m, "HEAD"), []byte("ref: refs/heads/main\n"), 0644); err != nil {
		t.Fatal(err)
	}
}

const noGitCommit = "1111111111111111111111111111111111111111"

// noGitPriorFixture returns a group for rows and a read-pass result for it whose plan validated rows.
func noGitPriorFixture(t *testing.T, rows []SkillRequest) (skillGroup, SkillPayloadResult) {
	t.Helper()
	groups, err := groupSkillRequests(rows)
	if err != nil || len(groups) != 1 {
		t.Fatalf("groups: %v %+v", err, groups)
	}
	g := groups[0]
	plan := &SkillPayloadPlan{}
	for _, r := range g.rows {
		plan.Rows = append(plan.Rows, SkillRowPlan{Request: r})
	}
	return g, SkillPayloadResult{Repo: g.addr.Repo, Ref: g.addr.Ref, Commit: noGitCommit, State: SkillReady, Plan: plan}
}

// TestPriorPlanReuseRunsNoGit pins the reuse decision without Git: the same repository, ref,
// commit and rows reuse the prior plan with no Git call, and every other case validates in full.
func TestPriorPlanReuseRunsNoGit(t *testing.T) {
	row := SkillRequest{Label: "fixture", Source: "git+file:///nonexistent/fixture.git//skills/chosen?ref=main"}
	other := SkillRequest{Label: "fixture", Source: "git+file:///nonexistent/fixture.git//skills/other?ref=main"}
	g, read := noGitPriorFixture(t, []SkillRequest{row})

	t.Run("same repo ref commit and rows reuse the plan", func(t *testing.T) {
		s, log := noGitStore(t)
		withMirror(t, s, g.addr.Repo)
		res := s.inspectSkillGroupPrior(g, noGitCommit, []SkillPayloadResult{read})
		if res.Plan != read.Plan {
			t.Fatalf("prior plan not reused: %+v", res)
		}
		if n := objectReads(t, log); n != 0 {
			t.Fatalf("reuse ran git %d times", n)
		}
	})

	for _, tc := range []struct {
		name   string
		rows   []SkillRequest
		prior  func(SkillPayloadResult) []SkillPayloadResult
		commit string
	}{
		{name: "different commit", rows: []SkillRequest{row}, commit: strings.Repeat("2", 40)},
		{name: "changed rows", rows: []SkillRequest{row, other}},
		{name: "another repository", rows: []SkillRequest{row}, prior: func(p SkillPayloadResult) []SkillPayloadResult {
			p.Repo = "git+file:///nonexistent/other.git"
			return []SkillPayloadResult{p}
		}},
		{name: "another ref", rows: []SkillRequest{row}, prior: func(p SkillPayloadResult) []SkillPayloadResult {
			p.Ref = "dev"
			return []SkillPayloadResult{p}
		}},
		{name: "absent plan", rows: []SkillRequest{row}, prior: func(p SkillPayloadResult) []SkillPayloadResult {
			p.Plan = nil
			return []SkillPayloadResult{p}
		}},
		{name: "no prior", rows: []SkillRequest{row}, prior: func(SkillPayloadResult) []SkillPayloadResult { return nil }},
	} {
		t.Run(tc.name+" validates in full", func(t *testing.T) {
			s, log := noGitStore(t)
			withMirror(t, s, g.addr.Repo)
			cg, _ := noGitPriorFixture(t, tc.rows)
			commit := noGitCommit
			if tc.commit != "" {
				commit = tc.commit
			}
			prior := []SkillPayloadResult{read}
			if tc.prior != nil {
				prior = tc.prior(read)
			}
			res := s.inspectSkillGroupPrior(cg, commit, prior)
			if n := objectReads(t, log); n == 0 {
				t.Fatalf("%s reused a plan without validating: %+v", tc.name, res)
			}
			if res.Plan == read.Plan {
				t.Fatalf("%s kept the prior plan", tc.name)
			}
		})
	}
}
