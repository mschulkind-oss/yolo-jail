package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTCBPatternsAndTrailer(t *testing.T) {
	pats := parseTCBPatterns("# comment\n/internal/ghbroker/ @user\n/internal/paths/workspacescope.go @user\n")
	if !isTCBPath("internal/ghbroker/foo.go", pats) {
		t.Errorf("expected prefix match for internal/ghbroker/foo.go")
	}
	if isTCBPath("internal/ghbroker_other/foo.go", pats) {
		t.Errorf("unexpected prefix match for internal/ghbroker_other/foo.go")
	}
	if !isTCBPath("internal/paths/workspacescope.go", pats) {
		t.Errorf("expected exact match for internal/paths/workspacescope.go")
	}
	if !hasTCBTrailer("feat: x\n\nTCB-Audit: TestFoo\n") {
		t.Errorf("expected TCB-Audit trailer to match")
	}
	if hasTCBTrailer("feat: x\n\nTCB-Audit:   \n") {
		t.Errorf("empty TCB-Audit trailer should not match")
	}
}

func TestGovulncheckWaiversAndReachability(t *testing.T) {
	dir := t.TempDir()
	waivers := filepath.Join(dir, "waivers.toml")
	today := time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC)

	stream := `{"osv":{"id":"GO-2026-0001","aliases":["CVE-2026-1111"]}}` + "\n" +
		`{"finding":{"osv":"GO-2026-0001","fixed_version":"v1.2.3","trace":[{"package":"example.com/p","function":"Run"}]}}` + "\n" +
		`{"finding":{"osv":"GO-2026-0002","trace":[{"module":"example.com/m"}]}}` + "\n"

	code, report, err := judgeGovulncheck(stream, waivers, today)
	if err != nil {
		t.Fatal(err)
	}
	if code != 1 || len(report) != 1 || !strings.Contains(report[0], "GO-2026-0001") {
		t.Fatalf("expected GO-2026-0001 failure, got code=%d report=%v", code, report)
	}

	if err := os.WriteFile(waivers, []byte("[[waiver]]\nid = \"CVE-2026-1111\"\nreason = \"ok\"\nexpires = \"2026-12-31\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, report, err = judgeGovulncheck(stream, waivers, today)
	if err != nil {
		t.Fatal(err)
	}
	if code != 0 || len(report) != 0 {
		t.Fatalf("expected waived pass, got code=%d report=%v", code, report)
	}

	if err := os.WriteFile(waivers, []byte("[[waiver]]\nid = \"CVE-2026-1111\"\nreason = \"old\"\nexpires = \"2026-12-01\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, report, err = judgeGovulncheck(stream, waivers, today)
	if err != nil || code != 1 || len(report) == 0 || !strings.Contains(report[0], "expired") {
		t.Fatalf("expected expired waiver failure, got code=%d report=%v err=%v", code, report, err)
	}
}

func TestDecideRerunUnacquired(t *testing.T) {
	run := ghRun{ID: 10, Conclusion: "failure", HeadSHA: "abc123", HeadBranch: "main", RunNumber: 5, RunAttempt: 1}
	jobs := []ghJob{
		{ID: 1, Name: "check-macos", Conclusion: "failure"},
		{ID: 2, Name: "lint", Conclusion: "success"},
	}
	anns := func(j ghJob) ([]ghAnnotation, error) {
		if j.ID == 1 {
			return []ghAnnotation{{Message: "The job was not acquired by Runner of type hosted"}}, nil
		}
		return nil, nil
	}
	rerun, reason, err := decideRerun(run, jobs, anns, &run)
	if err != nil || !rerun {
		t.Fatalf("expected rerun=true, got %v (%q) err=%v", rerun, reason, err)
	}

	superseded := ghRun{ID: 11, HeadSHA: "def456", RunNumber: 6}
	rerun, reason, err = decideRerun(run, jobs, anns, &superseded)
	if err != nil || rerun || !strings.Contains(reason, "newer") {
		t.Fatalf("expected superseded skip, got %v (%q) err=%v", rerun, reason, err)
	}

	run.RunAttempt = maxRunAttempt
	rerun, _, err = decideRerun(run, jobs, anns, &run)
	if err != nil || rerun {
		t.Fatalf("expected max attempt skip")
	}
}
