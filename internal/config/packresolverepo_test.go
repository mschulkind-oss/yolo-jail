package config

// packresolverepo_test.go pins how the resolver carries a pack's repo-relative sources (`from = "//..."`):
// a fetched subdirectory pack reads them from its checkout of the commit, and a `local` clone reads them
// from its working tree, which the snapshot already holds under .yolo-repo-sources/.

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/testsupport"
)

// repoSourcePackRepo is a repository whose subdirectory pack names one file of the repository as a
// repo-relative source: tools/pack reads tools/shared/note.txt.
func repoSourcePackRepo(t *testing.T) string {
	t.Helper()
	return gitPackRepo(t, map[string]string{
		"tools/pack/pack.toml":  "name = \"sub\"\ndescription = \"d\"\n\n[[files]]\nfrom = \"//tools/shared/note.txt\"\nto = \"note.txt\"\n",
		"tools/shared/note.txt": "shared text\n",
	}, nil)
}

func TestResolvePackFetchedSubdirPackRecordsItsRepoSources(t *testing.T) {
	useProfileKeysHome(t)
	source := "git+file://" + repoSourcePackRepo(t) + "//tools/pack?ref=main"
	syncFetchedPack(t, source)
	entry := PackEntry{Source: source, Name: "sub"}
	dest := filepath.Join(t.TempDir(), "sub")
	res, err := ResolvePack(entry, ResolvePackSpec{Dest: dest, Getenv: noPackRoot})
	if err != nil {
		t.Fatal(err)
	}
	if res.RepoRoot == "" || len(res.RepoSources) != 1 || res.RepoSources[0] != "tools/shared/note.txt" {
		t.Fatalf("RepoRoot %q RepoSources %v, want the checkout and tools/shared/note.txt", res.RepoRoot, res.RepoSources)
	}
	if res.PreStagedRepoSources {
		t.Errorf("a fetched pack's sources are staged by packstage, not pre-staged")
	}
	b, err := os.ReadFile(filepath.Join(dest, ".yolo-repo-sources", "tools", "shared", "note.txt"))
	if err != nil || string(b) != "shared text\n" {
		t.Errorf("the repo-relative source did not reach the staged tree: %q, %v", b, err)
	}
}

func TestResolvePackFetchedSubdirPackRefusesToMaterializeReadOnly(t *testing.T) {
	useProfileKeysHome(t)
	source := "git+file://" + repoSourcePackRepo(t) + "//tools/pack?ref=main"
	syncFetchedPack(t, source)
	_, err := ResolvePack(PackEntry{Source: source, Name: "sub"}, ResolvePackSpec{ReadOnlyStore: true, Getenv: noPackRoot})
	if err == nil || !strings.Contains(err.Error(), "next host launch") {
		t.Fatalf("read-only resolve err = %v, want the next-launch refusal", err)
	}
}

func TestResolvePackLocalCloneStagesItsRepoSourcesFromTheSnapshot(t *testing.T) {
	useProfileKeysHome(t)
	origin := gitPackRepo(t, map[string]string{
		"pack/pack.toml":  "name = \"loc\"\ndescription = \"d\"\n\n[[files]]\nfrom = \"//shared/note.txt\"\nto = \"note.txt\"\n",
		"shared/note.txt": "shared text\n",
	}, nil)
	clone := filepath.Join(t.TempDir(), "clone")
	cmd := exec.Command("git", "clone", "-q", origin, clone)
	cmd.Env = testsupport.HermeticGitEnv(packsrc.CleanGitEnv(os.Environ()))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git clone: %v\n%s", err, out)
	}
	source := "git+file://" + origin + "?ref=main"
	entry := PackEntry{Source: source, Name: "loc", Local: clone, LocalDirty: true, Subdir: "pack"}
	store := &packsrc.Store{Dir: paths.PacksDir(), Getenv: noPackRoot}
	outs, err := store.Refresh([]packsrc.RefreshPack{entry.RefreshSpec(false)}, packsrc.RefreshOptions{LockPath: packsrc.LockPath(paths.UserConfigPath())})
	if err != nil || outs[0].Err != nil || outs[0].Local == nil || outs[0].Local.Copy != packsrc.CopyWorkingTree {
		t.Fatalf("refresh = %+v, %v: want a decision that runs the working tree", outs, err)
	}
	dest := filepath.Join(t.TempDir(), "loc")
	res, err := ResolvePack(entry, ResolvePackSpec{Dest: dest, Getenv: noPackRoot})
	if err != nil {
		t.Fatal(err)
	}
	if res.WorkingTree == nil || res.RepoRoot != clone || !res.PreStagedRepoSources || len(res.RepoSources) != 1 {
		t.Fatalf("WorkingTree %+v RepoRoot %q PreStaged %v RepoSources %v", res.WorkingTree, res.RepoRoot, res.PreStagedRepoSources, res.RepoSources)
	}
	if b, err := os.ReadFile(filepath.Join(dest, ".yolo-repo-sources", "shared", "note.txt")); err != nil || string(b) != "shared text\n" {
		t.Errorf("the local clone's repo source did not reach the staged tree: %q, %v", b, err)
	}
}

func TestResolvePackBareFileSourceRefusesARepoSourceNamingSourceAndSubdir(t *testing.T) {
	useProfileKeysHome(t)
	dir := t.TempDir()
	writeFileIn(t, filepath.Join(dir, "pack.toml"), "name = \"bare\"\ndescription = \"d\"\n\n[[files]]\nfrom = \"//shared/note.txt\"\nto = \"agent/note.txt\"\n")
	if err := os.MkdirAll(filepath.Join(dir, "shared"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFileIn(t, filepath.Join(dir, "shared", "note.txt"), "shared text\n")
	_, err := ResolvePack(PackEntry{Source: "file://" + dir, Name: "bare"}, ResolvePackSpec{Dest: filepath.Join(t.TempDir(), "bare"), Getenv: noPackRoot})
	if err == nil || !strings.Contains(err.Error(), "source") || !strings.Contains(err.Error(), "subdir") {
		t.Fatalf("err = %v, want a refusal naming source and subdir", err)
	}
}

func TestResolvePackFileSourceWithSubdirStagesItsRepoSourcesFromTheRepository(t *testing.T) {
	useProfileKeysHome(t)
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, "packs", "foo"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "shared"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFileIn(t, filepath.Join(repo, "packs", "foo", "pack.toml"), "name = \"foo\"\ndescription = \"d\"\n\n[[files]]\nfrom = \"//shared/note.txt\"\nto = \"note.txt\"\n")
	writeFileIn(t, filepath.Join(repo, "shared", "note.txt"), "shared text\n")
	entry := PackEntry{Source: "file://" + filepath.ToSlash(repo), Name: "foo", Subdir: "packs/foo"}
	dest := filepath.Join(t.TempDir(), "foo")
	res, err := ResolvePack(entry, ResolvePackSpec{Dest: dest, Getenv: noPackRoot})
	if err != nil {
		t.Fatal(err)
	}
	if res.RepoRoot != repo || len(res.RepoSources) != 1 || res.RepoSources[0] != "shared/note.txt" || res.PreStagedRepoSources {
		t.Fatalf("RepoRoot %q RepoSources %v PreStaged %v, want %q and shared/note.txt", res.RepoRoot, res.RepoSources, res.PreStagedRepoSources, repo)
	}
	if b, err := os.ReadFile(filepath.Join(dest, ".yolo-repo-sources", "shared", "note.txt")); err != nil || string(b) != "shared text\n" {
		t.Errorf("the repository source did not reach the staged tree: %q, %v", b, err)
	}
}
