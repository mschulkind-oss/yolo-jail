package packload

import (
	"path/filepath"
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
