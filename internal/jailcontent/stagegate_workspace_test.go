package jailcontent

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/hostskills"
)

// TestStagingGateWorkspaceRowMatchesAndRebuilds: a workspace skill is hashed by content. An unchanged
// launch matches (the record is not rewritten), a same-size edit rebuilds, and a new skill rebuilds.
func TestStagingGateWorkspaceRowMatchesAndRebuilds(t *testing.T) {
	f := newWSFixture(t)
	targets(t, map[string][]string{"claude": {".claude/skills"}})
	f.file(t, ".agents/skills/lint/SKILL.md", "v1")
	launch := func() string {
		t.Helper()
		staging, _, err := PrepareSkillsWith("ws-gate-row", &WorkspaceSkills{Root: f.ws, Dirs: []string{".agents/skills"}})
		must(t, err)
		return staging
	}
	staging := launch()
	before, err := os.Stat(stagingRecordFile(staging))
	must(t, err)
	launch()
	after, err := os.Stat(stagingRecordFile(staging))
	must(t, err)
	if !os.SameFile(before, after) {
		t.Fatal("an unchanged workspace rebuilt: the record was rewritten")
	}
	claude := filepath.Join(staging, SkillStagingName("claude"), "lint", "SKILL.md")
	f.file(t, ".agents/skills/lint/SKILL.md", "v2") // same size: only the content differs
	launch()
	if got, _ := os.ReadFile(claude); string(got) != "v2" {
		t.Fatalf("a same-size workspace edit was not restaged: %q", got)
	}
	f.file(t, ".agents/skills/new/SKILL.md", "n")
	launch()
	if _, err := os.Stat(filepath.Join(staging, SkillStagingName("claude"), "new", "SKILL.md")); err != nil {
		t.Fatalf("a new workspace skill did not reach the staged tree: %v", err)
	}
}

// TestStagingGateImportedRootPathStaysOutOfTheDigest: an imported skill is projected into a new
// directory on each entry. The same content at a new real path still matches.
func TestStagingGateImportedRootPathStaysOutOfTheDigest(t *testing.T) {
	f := newWSFixture(t)
	targets(t, map[string][]string{"claude": {".claude/skills"}})
	importedRoot := func() string {
		root := realTempDir(t)
		must(t, os.WriteFile(filepath.Join(root, "SKILL.md"), []byte("imported"), 0o644))
		return root
	}
	launch := func(root string) string {
		t.Helper()
		staging, _, err := PrepareSkillsWith("ws-gate-import", &WorkspaceSkills{Root: f.ws, Imported: []ImportedWorkspaceSkill{
			{Handle: "acme", Name: "review", Root: root},
		}})
		must(t, err)
		return staging
	}
	staging := launch(importedRoot())
	before, err := os.Stat(stagingRecordFile(staging))
	must(t, err)
	launch(importedRoot())
	after, err := os.Stat(stagingRecordFile(staging))
	must(t, err)
	if !os.SameFile(before, after) {
		t.Fatal("an imported skill's real path reached the digest: the second entry rebuilt")
	}
}

// TestStagingGatePackSourceAtANewPathMatches: the same pack content at a new path is a match, because
// paths stay out of the digest and no notice names the directory.
func TestStagingGatePackSourceAtANewPathMatches(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	first := filepath.Join(home, "pack-a")
	second := filepath.Join(home, "pack-b")
	for _, dir := range []string{first, second} {
		must(t, os.MkdirAll(filepath.Join(dir, "my-skill"), 0o755))
		must(t, os.WriteFile(filepath.Join(dir, "my-skill", "SKILL.md"), []byte("same"), 0o644))
	}
	withSkillTargets(t, ".claude/skills")
	withPackSkillDirs(t, first)
	staging, _, err := PrepareSkillsWithToolSkills("gate-moved", nil, nil, nil)
	must(t, err)
	before, err := os.Stat(stagingRecordFile(staging))
	must(t, err)
	withPackSkillDirs(t, second)
	if _, _, err := PrepareSkillsWithToolSkills("gate-moved", nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(stagingRecordFile(staging))
	must(t, err)
	if !os.SameFile(before, after) {
		t.Fatal("a moved pack source with the same content rebuilt")
	}
}

// TestStagingMatchChecksNoticeNamedDirectories is check 4 on its own: a recorded notice that names a
// recorded directory matches only when this entry's directory list is the recorded one.
func TestStagingMatchChecksNoticeNamedDirectories(t *testing.T) {
	staging := t.TempDir()
	recorded := []string{"/packs/one", "/packs/two"}
	rep := &WorkspaceSkillsReport{PackNotices: []PackSkillNotice{{Name: "child", Detail: "withheld at /packs/two/child"}}}
	writeStagingRecord(staging, "digest", recorded, rep, nil)
	if _, ok := stagingMatch(staging, "digest", recorded, nil); !ok {
		t.Fatal("the recorded directory list did not match itself")
	}
	if _, ok := stagingMatch(staging, "digest", []string{"/packs/one", "/packs/moved"}, nil); ok {
		t.Fatal("a notice named a recorded directory, and the list differed, yet the entry matched")
	}
	quiet := &WorkspaceSkillsReport{PackNotices: []PackSkillNotice{{Name: "child", Detail: "withheld"}}}
	writeStagingRecord(staging, "digest", recorded, quiet, nil)
	if _, ok := stagingMatch(staging, "digest", []string{"/packs/moved"}, nil); !ok {
		t.Fatal("no notice named a recorded directory, yet a changed list did not match")
	}
}

// TestStagingGateForcesRebuildForAGeneratedLayer: a layer this gate does not hash yet is never a match.
func TestStagingGateForcesRebuildForAGeneratedLayer(t *testing.T) {
	builtin, err := prepareBuiltinSkillSet(nil, false)
	must(t, err)
	layer, err := stageWorkspaceLayer(nil)
	must(t, err)
	defer layer.close()
	plan := []hostskills.Destination{{Dir: "~/.claude/skills", Layers: []hostskills.Layer{{Pack: "p", Generated: true}}}}
	targets := []SkillTarget{{Staging: "skills-claude", Dest: ".claude/skills"}}
	if _, ok := stagingDigest(plan, targets, false, layer, nil, builtin); ok {
		t.Fatal("a generated layer was gated, but the gate does not hash it yet")
	}
}
