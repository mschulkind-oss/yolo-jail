package packload

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
)

// stagedSkillRow is one sourced skill row bound to a resolved payload for StageSkillPayloads.
type stagedSkillRow struct {
	repo, commit, payload string
	state                 packsrc.SkillState
}

func stagingPack(rows []stagedSkillRow) *Pack {
	contributes := make([]packdecl.Contribution, len(rows))
	bound := map[int]SourcedSkill{}
	for i, r := range rows {
		contributes[i] = packdecl.Contribution{Kind: packdecl.KindSkills, Source: "git+https://example.invalid/" + r.repo + "//skills/x?ref=main", As: fmt.Sprintf("skill%d", i)}
		bound[i] = SourcedSkill{
			Row:     i,
			By:      contributes[i],
			Plan:    &packsrc.SkillRowPlan{},
			Outcome: packsrc.SkillPayloadResult{Repo: r.repo, Commit: r.commit, Payload: r.payload, State: r.state},
		}
	}
	return &Pack{Name: "owner", Decl: &packdecl.Manifest{Contributes: contributes}, sourcedSkills: bound}
}

func writeStagingPayload(t *testing.T, body string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "payload")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(body), 0644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func writableTempDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Cleanup(func() {
		_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
			if err == nil && d.IsDir() {
				_ = os.Chmod(p, 0o700)
			}
			return nil
		})
	})
	return dir
}

func TestStageSkillPayloadsCopiesEachDistinctPayloadOnce(t *testing.T) {
	// Six distinct payloads exceed skillPayloadCopyLimit, so copies overlap; the
	// repeated first commit must still share one copy.
	var rows []stagedSkillRow
	for i := range 6 {
		src := writeStagingPayload(t, fmt.Sprintf("body %d", i))
		rows = append(rows, stagedSkillRow{repo: fmt.Sprintf("repo%d", i), commit: strings.Repeat("a", 40), payload: src, state: packsrc.SkillReady})
	}
	rows = append(rows, rows[0])
	p := stagingPack(rows)
	tree, reading := writableTempDir(t), t.TempDir()
	if err := StageSkillPayloads([]*Pack{p}, tree, reading); err != nil {
		t.Fatal(err)
	}
	for i, row := range p.SourcedSkillRows() {
		id := packsrc.SkillPayloadIdentity(rows[i].repo, rows[i].commit)
		wantLocation := filepath.ToSlash(filepath.Join(SkillPayloadTreeDir, id))
		if row.PayloadLocation != wantLocation {
			t.Fatalf("row %d location %q, want %q", i, row.PayloadLocation, wantLocation)
		}
		if row.PayloadRoot != filepath.Join(reading, wantLocation) {
			t.Fatalf("row %d reads %q, want the reading notch %q", i, row.PayloadRoot, filepath.Join(reading, wantLocation))
		}
		body, err := os.ReadFile(filepath.Join(tree, wantLocation, "SKILL.md"))
		if err != nil {
			t.Fatal(err)
		}
		want := fmt.Sprintf("body %d", i%6)
		if string(body) != want {
			t.Fatalf("row %d staged %q, want %q", i, body, want)
		}
	}
}

func TestStageSkillPayloadsReportsFirstFailingRowInRegistrationOrder(t *testing.T) {
	good := writeStagingPayload(t, "good")
	missing := filepath.Join(t.TempDir(), "absent")
	commit := strings.Repeat("b", 40)

	// The copy of row 0 fails; row 1 is not ready. Row 0 is first in registration
	// order, so its copy error is the one reported.
	p := stagingPack([]stagedSkillRow{
		{repo: "broken", commit: commit, payload: missing, state: packsrc.SkillReady},
		{repo: "pending", commit: commit, payload: good, state: packsrc.SkillNotFetched},
	})
	err := StageSkillPayloads([]*Pack{p}, writableTempDir(t), t.TempDir())
	if err == nil {
		t.Fatal("staging a missing payload succeeded")
	}
	if strings.Contains(err.Error(), "pack owner skills[1]") {
		t.Fatalf("a later row's diagnostic masked the earlier copy failure: %v", err)
	}

	// A ready copy never masks a later row that cannot stage.
	p = stagingPack([]stagedSkillRow{
		{repo: "ready", commit: commit, payload: good, state: packsrc.SkillReady},
		{repo: "pending", commit: commit, payload: good, state: packsrc.SkillNotFetched},
	})
	err = StageSkillPayloads([]*Pack{p}, writableTempDir(t), t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "pack owner skills[1]") {
		t.Fatalf("want the not-fetched row diagnostic, got %v", err)
	}
}
