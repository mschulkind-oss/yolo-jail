package packload

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packstage"
)

// A repo-relative source is hashed from the repository it was planned from, not the pack directory,
// so the process tree's content key follows the bytes packstage will copy.
func TestStagedSourcePathReadsRepoSourcesFromTheRepository(t *testing.T) {
	spec := packstage.Spec{Root: "/pack", RepoRoot: "/repo", RepoSources: []string{"tools/x.txt"}}
	pathOf := stagedSourcePath(spec)
	if got, want := pathOf(".yolo-repo-sources/tools/x.txt"), filepath.Join("/repo", "tools", "x.txt"); got != want {
		t.Errorf("repo source path = %q, want %q", got, want)
	}
	if got, want := pathOf("skill/SKILL.md"), filepath.Join("/pack", "skill", "SKILL.md"); got != want {
		t.Errorf("pack file path = %q, want %q", got, want)
	}
}

// A pre-staged source already sits in the pack directory, so it is read from there.
func TestStagedSourcePathReadsAPreStagedSourceFromThePack(t *testing.T) {
	spec := packstage.Spec{Root: "/pack", RepoRoot: "/repo", AllowPreStagedRepoSources: true}
	if got, want := stagedSourcePath(spec)(".yolo-repo-sources/tools/x.txt"), filepath.Join("/pack", ".yolo-repo-sources", "tools", "x.txt"); got != want {
		t.Errorf("pre-staged source path = %q, want %q", got, want)
	}
}

// A host process tree written before the v2 upgrade is never served for a pack with a repo-relative
// source: ProcessPackDir misses the v1 directory and stages .yolo-repo-sources/ under v2.
func TestProcessPackDirUpgradeMissesAPreUpgradeV1Tree(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(base, "repo")
	packDir := filepath.Join(base, "pack")
	for path, body := range map[string]string{
		filepath.Join(repo, "shared", "rules", "a.md"): "rules\n",
		filepath.Join(packDir, "pack.toml"):            "name = \"v1upgrade\"\ndescription = \"x\"\n\n[[files]]\nfrom = \"//shared/rules\"\nto = \"pi/rules\"\n",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	const slug = "v1upgrade"
	spec := packstage.Spec{Root: packDir, RepoRoot: repo, RepoSources: PlanRepoSourcesFromRoot(packDir)}

	// The v1 key hashes the same fields as the v2 key, under the v1 format and the content identity
	// (no immutable id for a mutable local source).
	check, err := packstage.Check(spec)
	if err != nil {
		t.Fatal(err)
	}
	content, err := hashSelectedFiles(check.Staged, stagedSourcePath(spec))
	if err != nil {
		t.Fatal(err)
	}
	keyInput, _ := json.Marshal(struct {
		Format, Root, Identity, Slug string
		Only, Exclude                []string
		Follow                       bool
	}{"yolo-staged-packs/v1", packDir, content, slug, nil, nil, false})
	h := sha256.Sum256(keyInput)
	base1, err := stagedPackBase()
	if err != nil {
		t.Fatal(err)
	}
	v1Final := filepath.Join(base1, hex.EncodeToString(h[:16]))
	t.Cleanup(func() { _ = os.RemoveAll(v1Final) })
	if err := os.MkdirAll(filepath.Join(v1Final, slug), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(v1Final, slug, "pack.toml"), []byte("name = \"v1upgrade\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	dest, _, err := ProcessPackDir(spec, slug, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if strings.HasPrefix(dest, v1Final+string(filepath.Separator)) {
		t.Fatalf("upgrade served the v1 tree %s", dest)
	}
	if _, err := os.Stat(filepath.Join(dest, ".yolo-repo-sources", "shared", "rules", "a.md")); err != nil {
		t.Errorf("v2 tree lacks its repo-relative source: %v", err)
	}
}
