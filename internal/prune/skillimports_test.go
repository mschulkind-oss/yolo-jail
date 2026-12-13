package prune

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/skillimports"
)

func runGitSkillImportTest(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	if dir != "" {
		cmd.Dir = dir
	}
	cmd.Env = skillimports.IsolatedGitEnv()
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, out)
	}
	return string(out)
}

func ageAllLooseObjects(t *testing.T, objDir string, mtime time.Time) {
	t.Helper()
	objectsDir := filepath.Join(objDir, "objects")
	err := filepath.WalkDir(objectsDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		if d.IsDir() {
			return nil
		}
		if strings.HasSuffix(d.Name(), ".lock") {
			return nil
		}
		// Chmod writable briefly if git wrote 0444 loose objects, then chtimes.
		_ = os.Chmod(path, 0o644)
		if err := os.Chtimes(path, mtime, mtime); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestPruneSkillImportsLosslessCompaction(t *testing.T) {
	base := t.TempDir()
	if realBase, err := filepath.EvalSymlinks(base); err == nil {
		base = realBase
	}
	skillImportsDir := filepath.Join(base, "skill-imports")
	partDir := filepath.Join(skillImportsDir, "yolo-ws-11111111")
	objDir := filepath.Join(partDir, "objects.git")
	recordsDir := filepath.Join(partDir, "records")
	if err := os.MkdirAll(recordsDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// Create a source repo with two unrelated commits: cKeep (referenced in records/) and cDrop (unreferenced).
	srcRepo := filepath.Join(base, "src.git")
	work := filepath.Join(base, "work")
	runGitSkillImportTest(t, "", "init", "--bare", "--template=", srcRepo)
	runGitSkillImportTest(t, "", "clone", srcRepo, work)
	runGitSkillImportTest(t, work, "config", "user.name", "test")
	runGitSkillImportTest(t, work, "config", "user.email", "test@example.test")

	if err := os.WriteFile(filepath.Join(work, "SKILL.md"), []byte("keep\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitSkillImportTest(t, work, "add", "SKILL.md")
	runGitSkillImportTest(t, work, "commit", "-m", "keep")
	cKeep := runGitSkillImportTest(t, work, "rev-parse", "HEAD")
	cKeep = cKeep[:len(cKeep)-1]
	runGitSkillImportTest(t, work, "push", "origin", "HEAD:refs/heads/keep")

	runGitSkillImportTest(t, work, "checkout", "--orphan", "drop-branch")
	if err := os.WriteFile(filepath.Join(work, "SKILL.md"), []byte("drop\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitSkillImportTest(t, work, "add", "SKILL.md")
	runGitSkillImportTest(t, work, "commit", "-m", "drop")
	cDrop := runGitSkillImportTest(t, work, "rev-parse", "HEAD")
	cDrop = cDrop[:len(cDrop)-1]
	runGitSkillImportTest(t, work, "push", "origin", "HEAD:refs/heads/drop")

	// Initialize objects.git and fetch both commits with --no-tags (no refs created, matching skillimports).
	runGitSkillImportTest(t, "", "init", "--bare", "--template=", objDir)
	runGitSkillImportTest(t, "", "--git-dir", objDir, "fetch", "--no-tags", srcRepo, cKeep)
	runGitSkillImportTest(t, "", "--git-dir", objDir, "fetch", "--no-tags", srcRepo, cDrop)
	// Remove FETCH_HEAD so cDrop is genuinely unreferenced by any ref.
	_ = os.Remove(filepath.Join(objDir, "FETCH_HEAD"))

	// Age all loose objects past 14 days so git gc --prune=14.days.ago would delete unreferenced ones.
	ageAllLooseObjects(t, objDir, time.Now().Add(-20*24*time.Hour))

	// Write a record referencing cKeep only.
	recData, err := json.Marshal(map[string]any{
		"version":      1,
		"handle":       "acme",
		"git":          "https://example.test/acme/skills.git",
		"ref":          "main",
		"resolved_ref": "refs/heads/main",
		"repo":         "example.test/acme/skills",
		"commit":       cKeep,
		"access_class": "anonymous",
		"resolved_at":  time.Now().UTC(),
	})
	if err != nil {
		t.Fatal(err)
	}
	recFile := filepath.Join(recordsDir, hex.EncodeToString([]byte("acme"))+".json")
	if err := os.WriteFile(recFile, recData, 0o600); err != nil {
		t.Fatal(err)
	}

	// Keep partition alive by leaving workspace.json absent (legacy partition).
	res := PruneSkillImports(skillImportsDir, map[string]struct{}{}, true, "", time.Now(), true, nil)
	if res.Declined != "" {
		t.Fatalf("Declined = %q", res.Declined)
	}
	if res.Compacted != 1 {
		t.Fatalf("Compacted = %d, want 1", res.Compacted)
	}

	// Verify keep ref was created for cKeep and not for cDrop, then run full gc --prune=14.days.ago
	// (which --auto triggers once loose-object thresholds are met) to prove cKeep survives.
	keepRefs := runGitSkillImportTest(t, "", "--git-dir", objDir, "for-each-ref", "--format=%(refname)", "refs/yolo-keep/")
	if keepRefs != "refs/yolo-keep/"+cKeep+"\n" {
		t.Fatalf("refs/yolo-keep/ = %q, want refs/yolo-keep/%s", keepRefs, cKeep)
	}
	runGitSkillImportTest(t, "", "--git-dir", objDir, "gc", "--quiet", "--prune=14.days.ago")

	// cKeep MUST still exist in objects.git.
	cmdKeep := exec.Command("git", "--git-dir", objDir, "cat-file", "-e", cKeep+"^{commit}")
	cmdKeep.Env = skillimports.IsolatedGitEnv()
	if err := cmdKeep.Run(); err != nil {
		t.Fatalf("recorded commit %s was lost during compaction: %v", cKeep, err)
	}

	// cDrop MUST have been pruned (>14 days old and unreferenced).
	cmdDrop := exec.Command("git", "--git-dir", objDir, "cat-file", "-e", cDrop+"^{commit}")
	cmdDrop.Env = skillimports.IsolatedGitEnv()
	if err := cmdDrop.Run(); err == nil {
		t.Errorf("unreferenced old commit %s was not pruned", cDrop)
	}
}

func TestPruneSkillImportsOrphanPartitionAndUnmountedParent(t *testing.T) {
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	oldTime := now.Add(-20 * 24 * time.Hour)
	recentTime := now.Add(-5 * 24 * time.Hour)

	skillImportsDir := filepath.Join(t.TempDir(), "skill-imports")
	if err := os.MkdirAll(skillImportsDir, 0o755); err != nil {
		t.Fatal(err)
	}

	makePart := func(name, wsPath string, withBreadcrumb bool, mtime time.Time) string {
		dir := filepath.Join(skillImportsDir, name)
		if err := os.MkdirAll(filepath.Join(dir, "records"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "dummy.bin"), []byte("123456"), 0o644); err != nil {
			t.Fatal(err)
		}
		if withBreadcrumb {
			data, _ := json.Marshal(skillimports.WorkspaceBreadcrumb{Workspace: wsPath})
			if err := os.WriteFile(filepath.Join(dir, skillimports.WorkspaceBreadcrumbFile), data, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		_ = os.Chtimes(filepath.Join(dir, "dummy.bin"), mtime, mtime)
		_ = os.Chtimes(filepath.Join(dir, "records"), mtime, mtime)
		if withBreadcrumb {
			_ = os.Chtimes(filepath.Join(dir, skillimports.WorkspaceBreadcrumbFile), mtime, mtime)
		}
		_ = os.Chtimes(dir, mtime, mtime)
		return dir
	}

	// 1. Orphan with accessible parent and ENOENT workspace, >14d old -> REAPED.
	accessibleParent := t.TempDir()
	deletedWS := filepath.Join(accessibleParent, "deleted-repo")
	makePart("yolo-orphan-11111111", deletedWS, true, oldTime)

	// 2. Unmounted parent (parent dir itself does not exist) -> PROTECTED.
	unmountedParent := filepath.Join(t.TempDir(), "unmounted-drive", "deleted-repo")
	makePart("yolo-unmounted-22222222", unmountedParent, true, oldTime)

	// 3. Existing workspace -> PROTECTED.
	existingWS := t.TempDir()
	makePart("yolo-livews-33333333", existingWS, true, oldTime)

	// 4. Orphan with accessible parent, but matching live/tracked container -> PROTECTED.
	deletedWithContainer := filepath.Join(accessibleParent, "container-repo")
	makePart("yolo-tracked-44444444", deletedWithContainer, true, oldTime)

	// 5. Orphan within 14d grace -> PROTECTED.
	deletedRecent := filepath.Join(accessibleParent, "recent-repo")
	makePart("yolo-recent-55555555", deletedRecent, true, recentTime)

	// 6. Legacy partition without workspace.json -> PROTECTED.
	makePart("yolo-legacy-66666666", "", false, oldTime)

	known := map[string]struct{}{
		"yolo-tracked-44444444-podman-self": {},
	}

	dry := PruneSkillImports(skillImportsDir, known, true, "", now, false, nil)
	if dry.Declined != "" {
		t.Fatalf("dry Declined = %q", dry.Declined)
	}
	var dryNames []string
	for _, r := range dry.Removed {
		dryNames = append(dryNames, r.Name)
	}
	if !slices.Equal(dryNames, []string{"yolo-orphan-11111111"}) {
		t.Fatalf("dry removed = %v, want [yolo-orphan-11111111]", dryNames)
	}

	applied := PruneSkillImports(skillImportsDir, known, true, "", now, true, nil)
	if applied.Declined != "" {
		t.Fatalf("apply Declined = %q", applied.Declined)
	}
	var appNames []string
	for _, r := range applied.Removed {
		if r.Err == nil {
			appNames = append(appNames, r.Name)
		}
	}
	if !slices.Equal(appNames, []string{"yolo-orphan-11111111"}) {
		t.Fatalf("apply removed = %v, want [yolo-orphan-11111111]", appNames)
	}

	if _, err := os.Stat(filepath.Join(skillImportsDir, "yolo-orphan-11111111")); !os.IsNotExist(err) {
		t.Error("yolo-orphan-11111111 still exists after apply")
	}
	for _, kept := range []string{
		"yolo-unmounted-22222222",
		"yolo-livews-33333333",
		"yolo-tracked-44444444",
		"yolo-recent-55555555",
		"yolo-legacy-66666666",
	} {
		if _, err := os.Stat(filepath.Join(skillImportsDir, kept)); err != nil {
			t.Errorf("%s was removed unexpectedly: %v", kept, err)
		}
	}

	// Unreadable dir (non-directory path) must decline fail-closed.
	badRoot := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(badRoot, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	declined := PruneSkillImports(badRoot, known, true, "", now, true, nil)
	if declined.Declined == "" || len(declined.Removed) != 0 {
		t.Fatalf("badRoot: Declined=%q Removed=%v, want declined and 0 removed", declined.Declined, declined.Removed)
	}
}
