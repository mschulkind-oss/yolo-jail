package jailcontent

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// stagegateFixture stages one local pack skill for claude and returns what a test needs to
// re-stage and inspect it.
func stagegateFixture(t *testing.T) (home, skillFile, claudeStaging string) {
	t.Helper()
	home = t.TempDir()
	t.Setenv("HOME", home)
	localPack := filepath.Join(home, ".config", "yolo-jail", "local", "skills")
	must(t, os.MkdirAll(filepath.Join(localPack, "my-skill"), 0o755))
	skillFile = filepath.Join(localPack, "my-skill", "SKILL.md")
	must(t, os.WriteFile(skillFile, []byte("host skill"), 0o644))
	withPackSkillDirs(t, localPack)
	withSkillTargets(t, ".claude/skills")
	staging, err := PrepareSkills("gate-test", home, []string{"claude"})
	if err != nil {
		t.Fatal(err)
	}
	return home, skillFile, filepath.Join(staging, "skills-claude")
}

func stagingRecordFile(staging string) string { return filepath.Join(staging, stagingRecordName) }

// TestStagingGateMatchSkipsRestaging pins the production path: a second entry with nothing changed
// keeps the record file (the rebuild would rename a new one over it) and returns the same report.
func TestStagingGateMatchSkipsRestaging(t *testing.T) {
	stagegateFixture(t)
	staging, first, err := PrepareSkillsWithToolSkills("gate-test", nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(stagingRecordFile(staging))
	if err != nil {
		t.Fatalf("first composition wrote no record: %v", err)
	}
	_, second, err := PrepareSkillsWithToolSkills("gate-test", nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(stagingRecordFile(staging))
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(before, after) {
		t.Error("an unchanged entry rebuilt: the record was rewritten")
	}
	if !reflect.DeepEqual(first, second) {
		t.Errorf("a match returned a different report:\nfirst  %+v\nsecond %+v", first, second)
	}
}

// TestStagingGateRebuildsOnSameSizeEdit: an edit to a pack source's skill that keeps its size must
// rebuild, because the digest hashes the source's bytes, not its size or time.
func TestStagingGateRebuildsOnSameSizeEdit(t *testing.T) {
	_, skillFile, claude := stagegateFixture(t)
	if _, _, err := PrepareSkillsWithToolSkills("gate-test", nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	must(t, os.WriteFile(skillFile, []byte("HOST skill"), 0o644))
	if _, _, err := PrepareSkillsWithToolSkills("gate-test", nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(claude, "my-skill", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "HOST skill" {
		t.Errorf("same-size edit was not restaged: staged %q", data)
	}
}

// TestStagingGateRebuildsOnDamagedStaging: an added, removed or edited staged entry is not a match.
func TestStagingGateRebuildsOnDamagedStaging(t *testing.T) {
	_, _, claude := stagegateFixture(t)
	if _, _, err := PrepareSkillsWithToolSkills("gate-test", nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	must(t, os.WriteFile(filepath.Join(claude, "STALE"), []byte("x"), 0o644))
	must(t, os.WriteFile(filepath.Join(claude, "my-skill", "SKILL.md"), []byte("damaged"), 0o644))
	if _, _, err := PrepareSkillsWithToolSkills("gate-test", nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(claude, "STALE")); !os.IsNotExist(err) {
		t.Error("an added staged entry survived: the damaged tree was kept")
	}
	data, _ := os.ReadFile(filepath.Join(claude, "my-skill", "SKILL.md"))
	if string(data) != "host skill" {
		t.Errorf("an edited staged file was kept: %q", data)
	}
}

// TestStagingGateRebuildsWithoutAUsableRecord: a missing or corrupt record is a rebuild, and the
// rebuild writes a good record again.
func TestStagingGateRebuildsWithoutAUsableRecord(t *testing.T) {
	_, _, _ = stagegateFixture(t)
	staging, _, err := PrepareSkillsWithToolSkills("gate-test", nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, corrupt := range []func() error{
		func() error { return os.Remove(stagingRecordFile(staging)) },
		func() error { return os.WriteFile(stagingRecordFile(staging), []byte("{not json"), 0o644) },
	} {
		if err := corrupt(); err != nil {
			t.Fatal(err)
		}
		if _, _, err := PrepareSkillsWithToolSkills("gate-test", nil, nil, nil); err != nil {
			t.Fatal(err)
		}
		if _, ok := readStagingRecord(staging); !ok {
			t.Fatal("a rebuild did not write a usable record")
		}
	}
}
