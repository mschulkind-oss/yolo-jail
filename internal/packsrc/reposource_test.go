package packsrc

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// materializeRepoPaths checks source's pack out with repoPaths, as a caller that declares them would,
// and returns the resolved tree.
func materializeRepoPaths(t *testing.T, store *Store, source string, repoPaths []string) *Resolved {
	t.Helper()
	if o := refreshOne(t, store, source, time.Unix(1_800_000_000, 0)); o.Err != nil {
		t.Fatalf("refreshing %s: %v", source, o.Err)
	}
	a := mustParse(t, source)
	res, err := store.Resolve(a, "p")
	if err != nil {
		t.Fatalf("resolving %s: %v", source, err)
	}
	b, cancel := store.newBudget()
	defer cancel()
	unlock, err := store.lockMirror(a.Repo, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	got, err := store.materializeRepo(b, a, res.Commit, repoPaths)
	if err != nil {
		t.Fatalf("materializing %s with repo paths %v: %v", source, repoPaths, err)
	}
	return got
}

func TestMaterializeRepoPathsKeysADistinctTree(t *testing.T) {
	repo := gitRepo(t, map[string]string{
		"packs/p/pack.json": `{"name":"p"}`,
		"tools/x.txt":       "tool",
		"other/y.txt":       "other",
	})
	source := "git+file://" + repo + "//packs/p?ref=main"
	store := &Store{Dir: t.TempDir(), Getenv: noStagedTree}
	plain := materializeRepoPaths(t, store, source, nil)
	withRepo := materializeRepoPaths(t, store, source, []string{"tools"})

	if plain.RepoRoot == withRepo.RepoRoot {
		t.Fatalf("a checkout with repo paths shares the tree %s of one without them", plain.RepoRoot)
	}
	if !exists(filepath.Join(withRepo.RepoRoot, "tools", "x.txt")) {
		t.Errorf("the repo path tools/ was not checked out in %s", withRepo.RepoRoot)
	}
	if exists(filepath.Join(withRepo.RepoRoot, "other")) {
		t.Errorf("a directory no repo path names was checked out")
	}
	if !exists(filepath.Join(withRepo.RepoRoot, "packs", "p", "pack.json")) {
		t.Errorf("the pack subdirectory was not checked out alongside the repo path")
	}
}

func TestTreeDirPathsIsUnchangedWithoutRepoPaths(t *testing.T) {
	store := &Store{Dir: t.TempDir()}
	a := Addr{Kind: KindGit, Repo: "https://example.test/r.git", Path: "packs/p"}
	if got, want := store.treeDirPaths(a, "abc", nil), store.treeDir(a, "abc"); got != want {
		t.Errorf("an empty repo path list moved the key: %s, want %s", got, want)
	}
	if got, want := store.treeDirPaths(a, "abc", []string{"tools", "shared"}),
		store.treeDirPaths(a, "abc", []string{"shared", "tools", "tools"}); got != want {
		t.Errorf("the key depends on the order or repetition of repo paths: %s and %s", got, want)
	}
	if store.treeDirPaths(a, "abc", []string{"tools"}) == store.treeDir(a, "abc") {
		t.Errorf("a checkout with a repo path shares the key of one without")
	}
}

func TestResolvedRepoRootIsEmptyForABareFileSource(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "pack.json"), []byte(`{"name":"p"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	a := mustParse(t, "file://"+dir)
	store := &Store{Dir: t.TempDir(), Getenv: noStagedTree}
	res, err := store.Materialize(a, "")
	if err != nil {
		t.Fatal(err)
	}
	if res.RepoRoot != "" {
		t.Errorf("a bare file:// source names repository root %q; it must name none (OQ-RSM2)", res.RepoRoot)
	}
}

func TestPlanCommittedTreeIncludesARepoPath(t *testing.T) {
	f := newLocalCopyFixture(t)
	write(t, filepath.Join(f.clone, "packs", "p", "pack.json"), `{"name":"p"}`)
	write(t, filepath.Join(f.clone, "tools", "x.txt"), "tool")
	write(t, filepath.Join(f.clone, "other", "y.txt"), "other")
	gitIn(t, f.clone, "add", "-A")
	gitIn(t, f.clone, "commit", "-qm", "repo paths")
	b, cancel := f.store.newBudget()
	defer cancel()

	with, err := f.store.planCommittedTree(b, f.clone, "packs/p", "", "main", true, []string{"tools"})
	if err != nil {
		t.Fatal(err)
	}
	got := committedRels(with)
	if !slices.Contains(got, ".yolo-repo-sources/tools/x.txt") || !slices.Contains(got, "pack.json") {
		t.Errorf("committed plan = %v; want the pack file and .yolo-repo-sources/tools/x.txt", got)
	}
	if slices.Contains(got, "other/y.txt") {
		t.Errorf("committed plan includes a path no repo path names: %v", got)
	}

	without, err := f.store.planCommittedTree(b, f.clone, "packs/p", "", "main", true, nil)
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(committedRels(without), ".yolo-repo-sources/tools/x.txt") {
		t.Errorf("a plan with no repo paths includes the repo path")
	}
}

func TestPlanCommittedTreeRefusesARepoLinkThatLeavesTheClone(t *testing.T) {
	f := newLocalCopyFixture(t)
	write(t, filepath.Join(f.clone, "packs", "p", "pack.json"), `{"name":"p"}`)
	write(t, filepath.Join(f.clone, "tools", "x.txt"), "tool")
	if err := os.Symlink("../../../outside", filepath.Join(f.clone, "tools", "escape")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../x.txt", filepath.Join(f.clone, "tools", "inside")); err != nil {
		t.Fatal(err)
	}
	gitIn(t, f.clone, "add", "-A")
	gitIn(t, f.clone, "commit", "-qm", "links")
	b, cancel := f.store.newBudget()
	defer cancel()

	plan, err := f.store.planCommittedTree(b, f.clone, "packs/p", "", "main", true, []string{"tools"})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.escapes) != 1 || !containsSub(plan.escapes[0], "tools/escape") {
		t.Errorf("escapes = %v; want exactly tools/escape refused", plan.escapes)
	}
	if !slices.Contains(committedRels(plan), ".yolo-repo-sources/tools/inside") {
		t.Errorf("a link inside the clone was refused: %v", committedRels(plan))
	}
}

func TestPlanCommittedTreeSkipsARepoGitlink(t *testing.T) {
	f := newLocalCopyFixture(t)
	write(t, filepath.Join(f.clone, "packs", "p", "pack.json"), `{"name":"p"}`)
	write(t, filepath.Join(f.clone, "tools", "x.txt"), "tool")
	gitIn(t, f.clone, "add", "packs/p/pack.json", "tools/x.txt")
	sha := gitIn(t, f.clone, "rev-parse", "HEAD")
	gitIn(t, f.clone, "update-index", "--add", "--cacheinfo", "160000,"+sha+",tools/sub")
	gitIn(t, f.clone, "commit", "-qm", "gitlink")
	write(t, filepath.Join(f.clone, "tools", "sub", "inner.md"), "inner")
	b, cancel := f.store.newBudget()
	defer cancel()

	plan, err := f.store.planCommittedTree(b, f.clone, "packs/p", "", "main", true, []string{"tools"})
	if err != nil {
		t.Fatal(err)
	}
	got := committedRels(plan)
	if slices.Contains(got, "tools/sub/inner.md") {
		t.Errorf("a repo path staged the contents of a submodule: %v", got)
	}
	if !slices.Contains(got, ".yolo-repo-sources/tools/x.txt") {
		t.Errorf("control: tools/x.txt must stage: %v", got)
	}
}

func TestPlanWorkingTreeIncludesARepoPath(t *testing.T) {
	f := newLocalCopyFixture(t)
	write(t, filepath.Join(f.clone, "packs", "p", "pack.json"), `{"name":"p"}`)
	gitIn(t, f.clone, "add", "-A")
	gitIn(t, f.clone, "commit", "-qm", "pack")
	write(t, filepath.Join(f.clone, "tools", "x.txt"), "tool")
	write(t, filepath.Join(f.clone, "other", "y.txt"), "other")
	b, cancel := f.store.newBudget()
	defer cancel()

	plan, err := f.store.planWorkingTree(b, f.clone, "packs/p", "", []string{"tools"})
	if err != nil {
		t.Fatal(err)
	}
	got := workingRels(plan)
	if !slices.Contains(got, ".yolo-repo-sources/tools/x.txt") {
		t.Errorf("working plan = %v; want the untracked repo path at .yolo-repo-sources/tools/x.txt", got)
	}
	if slices.Contains(got, "other/y.txt") {
		t.Errorf("working plan includes a path no repo path names: %v", got)
	}
}

func TestPlanWorkingTreeRefusesARepoLinkThatLeavesTheClone(t *testing.T) {
	f := newLocalCopyFixture(t)
	write(t, filepath.Join(f.clone, "packs", "p", "pack.json"), `{"name":"p"}`)
	gitIn(t, f.clone, "add", "-A")
	gitIn(t, f.clone, "commit", "-qm", "pack")
	write(t, filepath.Join(f.clone, "tools", "x.txt"), "tool")
	if err := os.Symlink("../../../outside", filepath.Join(f.clone, "tools", "escape")); err != nil {
		t.Fatal(err)
	}
	b, cancel := f.store.newBudget()
	defer cancel()

	plan, err := f.store.planWorkingTree(b, f.clone, "packs/p", "", []string{"tools"})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.escapes) != 1 || !containsSub(plan.escapes[0], "tools/escape") {
		t.Errorf("escapes = %v; want exactly tools/escape refused", plan.escapes)
	}
}

func committedRels(p committedPlan) []string {
	var out []string
	for _, f := range p.files {
		out = append(out, f.rel)
	}
	slices.Sort(out)
	return out
}

func workingRels(p wtPlan) []string {
	var out []string
	for _, f := range p.files {
		out = append(out, f.rel)
	}
	slices.Sort(out)
	return out
}

func containsSub(s, sub string) bool {
	return strings.Contains(s, sub)
}

func TestStagedRelPlacesARepoSourceBesideThePackFiles(t *testing.T) {
	cases := []struct {
		name, p, addr, scope, want string
	}{
		{"pack file under the address", "packs/p/pack.json", "packs/p", "packs/p", "pack.json"},
		{"repo source outside the scope", "tools/x.txt", "packs/p", "packs/p", ".yolo-repo-sources/tools/x.txt"},
		{"no address and no scope", "pack.json", "", "", "pack.json"},
		{"repo source beside a subdirectory pack", "tools/x.txt", "packs/p", "packs/p/sub", "sub/.yolo-repo-sources/tools/x.txt"},
	}
	for _, c := range cases {
		if got := stagedRel(c.p, c.addr, c.scope); got != c.want {
			t.Errorf("%s: stagedRel(%q) = %q; want %q", c.name, c.p, got, c.want)
		}
	}
}

func TestMaterializeWithRepoPathsRefusesALocalPack(t *testing.T) {
	store := &Store{}
	_, err := store.MaterializeWithRepoPaths(Addr{Path: t.TempDir()}, "abc", []string{"tools"})
	if err == nil || !strings.Contains(err.Error(), "names no repository") {
		t.Errorf("err = %v; want a local pack refused for naming no repository", err)
	}
}

// refreshedCommit refreshes source and returns its address and the commit the refresh decided.
func refreshedCommit(t *testing.T, store *Store, source string) (Addr, string) {
	t.Helper()
	if o := refreshOne(t, store, source, time.Unix(1_800_000_000, 0)); o.Err != nil {
		t.Fatalf("refreshing %s: %v", source, o.Err)
	}
	a := mustParse(t, source)
	res, err := store.Resolve(a, "p")
	if err != nil {
		t.Fatalf("resolving %s: %v", source, err)
	}
	return a, res.Commit
}

// assertNoRepoPathTree fails when a refused checkout left its tree, or a staging directory, behind.
func assertNoRepoPathTree(t *testing.T, store *Store, a Addr, commit string, repoPaths []string) {
	t.Helper()
	if tree := store.treeDirPaths(a, commit, repoPaths); exists(tree) {
		t.Errorf("a refused checkout left its tree %s behind", tree)
	}
	entries, _ := os.ReadDir(filepath.Join(store.Dir, "trees"))
	for _, e := range entries {
		if strings.Contains(e.Name(), ".staging-") {
			t.Errorf("a refused checkout left staging directory %s behind", e.Name())
		}
	}
}

func TestMaterializeWithRepoPathsRefusesAMissingRepoPath(t *testing.T) {
	repo := gitRepo(t, map[string]string{
		"packs/p/pack.json": `{"name":"p"}`,
		"tools/x.txt":       "tool",
	})
	store := &Store{Dir: t.TempDir(), Getenv: noStagedTree}
	a, commit := refreshedCommit(t, store, "git+file://"+repo+"//packs/p?ref=main")

	_, err := store.MaterializeWithRepoPaths(a, commit, []string{"nope"})
	if err == nil || !strings.Contains(err.Error(), "nope") {
		t.Fatalf("err = %v; want a missing repository path named nope refused", err)
	}
	if !strings.Contains(err.Error(), commit[:8]) {
		t.Errorf("err = %v; want the commit named", err)
	}
	assertNoRepoPathTree(t, store, a, commit, []string{"nope"})
}

func TestMaterializeWithRepoPathsRefusesAGitlinkRepoPath(t *testing.T) {
	repo := gitRepo(t, map[string]string{
		"packs/p/pack.json": `{"name":"p"}`,
		"tools/x.txt":       "tool",
	})
	sha := gitIn(t, repo, "rev-parse", "HEAD")
	gitIn(t, repo, "update-index", "--add", "--cacheinfo", "160000,"+sha+",tools/sub")
	gitIn(t, repo, "commit", "-qm", "gitlink")
	store := &Store{Dir: t.TempDir(), Getenv: noStagedTree}
	a, commit := refreshedCommit(t, store, "git+file://"+repo+"//packs/p?ref=main")

	_, err := store.MaterializeWithRepoPaths(a, commit, []string{"tools/sub"})
	if err == nil || !strings.Contains(err.Error(), "tools/sub") || !strings.Contains(err.Error(), "submodule") {
		t.Fatalf("err = %v; want a gitlink repo path refused as a submodule", err)
	}
	assertNoRepoPathTree(t, store, a, commit, []string{"tools/sub"})
}

func TestResolveExistingWithRepoPathsHitsOnlyACompleteTree(t *testing.T) {
	repo := gitRepo(t, map[string]string{
		"packs/p/pack.json": `{"name":"p"}`,
		"tools/x.txt":       "tool",
	})
	store := &Store{Dir: t.TempDir(), Getenv: noStagedTree}
	a, commit := refreshedCommit(t, store, "git+file://"+repo+"//packs/p?ref=main")

	if _, err := store.ResolveExistingWithRepoPaths(a, commit, []string{"tools"}); !errors.Is(err, ErrNotFetched) {
		t.Fatalf("before checkout: err = %v; want ErrNotFetched", err)
	}
	made, err := store.MaterializeWithRepoPaths(a, commit, []string{"tools"})
	if err != nil {
		t.Fatal(err)
	}
	hit, err := store.ResolveExistingWithRepoPaths(a, commit, []string{"tools"})
	if err != nil {
		t.Fatalf("after checkout: %v", err)
	}
	if hit.Root != made.Root || hit.RepoRoot != made.RepoRoot {
		t.Errorf("hit = %+v; want the materialized checkout %+v", hit, made)
	}
	if _, err := store.ResolveExistingWithRepoPaths(a, commit, []string{"other"}); !errors.Is(err, ErrNotFetched) {
		t.Errorf("a repo path with no checkout: err = %v; want ErrNotFetched", err)
	}
}

func TestReadCommittedManifestIgnoresUncommittedEdits(t *testing.T) {
	f := newLocalCopyFixture(t)
	write(t, filepath.Join(f.clone, "packs", "p", "pack.toml"), "name = \"committed\"\n")
	gitIn(t, f.clone, "add", "-A")
	gitIn(t, f.clone, "commit", "-qm", "manifest")
	write(t, filepath.Join(f.clone, "packs", "p", "pack.toml"), "name = \"dirty\"\n")
	a := Addr{Path: "packs/p", Ref: "refs/heads/main"}

	name, data, ok, err := f.store.ReadCommittedManifest(f.clone, a, "")
	if err != nil || !ok {
		t.Fatalf("ok = %v, err = %v; want the committed manifest", ok, err)
	}
	if name != "pack.toml" || string(data) != "name = \"committed\"\n" {
		t.Errorf("name = %q, data = %q; want the committed pack.toml", name, data)
	}
}

func TestReadCommittedManifestReportsNoneAtTheTip(t *testing.T) {
	f := newLocalCopyFixture(t)
	write(t, filepath.Join(f.clone, "packs", "p", "README.md"), "no manifest yet\n")
	gitIn(t, f.clone, "add", "-A")
	gitIn(t, f.clone, "commit", "-qm", "pack without a manifest")
	write(t, filepath.Join(f.clone, "packs", "p", "pack.toml"), "name = \"dirty\"\n")
	a := Addr{Path: "packs/p", Ref: "refs/heads/main"}

	_, data, ok, err := f.store.ReadCommittedManifest(f.clone, a, "")
	if err != nil || ok || data != nil {
		t.Errorf("ok = %v, data = %q, err = %v; want no manifest at the tip", ok, data, err)
	}
}

func TestReadCommittedManifestPrefersTOMLOverJSON(t *testing.T) {
	f := newLocalCopyFixture(t)
	write(t, filepath.Join(f.clone, "packs", "p", "pack.json"), `{"name":"json"}`)
	write(t, filepath.Join(f.clone, "packs", "p", "pack.toml"), "name = \"toml\"\n")
	gitIn(t, f.clone, "add", "-A")
	gitIn(t, f.clone, "commit", "-qm", "manifests")
	a := Addr{Path: "packs/p", Ref: "refs/heads/main"}

	name, _, ok, err := f.store.ReadCommittedManifest(f.clone, a, "")
	if err != nil || !ok || name != "pack.toml" {
		t.Errorf("name = %q, ok = %v, err = %v; want pack.toml by precedence", name, ok, err)
	}
}

func TestPlanCommittedTreeExcludesReservedSegments(t *testing.T) {
	f := newLocalCopyFixture(t)
	write(t, filepath.Join(f.clone, "packs", "p", "pack.json"), `{"name":"p"}`)
	write(t, filepath.Join(f.clone, "packs", "p", ".yolo", "state.json"), "{}")
	write(t, filepath.Join(f.clone, "packs", "p", "node_modules", "pkg", "i.js"), "x")
	gitIn(t, f.clone, "add", "-A")
	gitIn(t, f.clone, "commit", "-qm", "reserved")
	b, cancel := f.store.newBudget()
	defer cancel()

	plan, err := f.store.planCommittedTree(b, f.clone, "packs/p", "", "main", true, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := committedRels(plan)
	if !slices.Equal(got, []string{"pack.json"}) {
		t.Errorf("committed plan = %v; want only pack.json", got)
	}
}

func TestPlanWorkingTreeExcludesReservedSegments(t *testing.T) {
	f := newLocalCopyFixture(t)
	write(t, filepath.Join(f.clone, "packs", "p", "pack.json"), `{"name":"p"}`)
	gitIn(t, f.clone, "add", "-A")
	gitIn(t, f.clone, "commit", "-qm", "pack")
	write(t, filepath.Join(f.clone, "packs", "p", ".yolo", "state.json"), "{}")
	write(t, filepath.Join(f.clone, "packs", "p", "node_modules", "pkg", "i.js"), "x")
	b, cancel := f.store.newBudget()
	defer cancel()

	plan, err := f.store.planWorkingTree(b, f.clone, "packs/p", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	got := workingRels(plan)
	if !slices.Equal(got, []string{"pack.json"}) {
		t.Errorf("working plan = %v; want only pack.json", got)
	}
}

func TestPlanCommittedTreeRefusesAPreExistingRepoSourcesDir(t *testing.T) {
	f := newLocalCopyFixture(t)
	write(t, filepath.Join(f.clone, "packs", "p", "pack.json"), `{"name":"p"}`)
	write(t, filepath.Join(f.clone, "packs", "p", ".yolo-repo-sources", "evil.txt"), "x")
	gitIn(t, f.clone, "add", "-A")
	gitIn(t, f.clone, "commit", "-qm", "reserved dir")
	b, cancel := f.store.newBudget()
	defer cancel()

	_, err := f.store.planCommittedTree(b, f.clone, "packs/p", "", "main", true, nil)
	if err == nil || !strings.Contains(err.Error(), ".yolo-repo-sources") {
		t.Errorf("err = %v; want a committed .yolo-repo-sources entry refused by name", err)
	}
}

func TestPlanWorkingTreeRefusesAPreExistingRepoSourcesDir(t *testing.T) {
	f := newLocalCopyFixture(t)
	write(t, filepath.Join(f.clone, "packs", "p", "pack.json"), `{"name":"p"}`)
	gitIn(t, f.clone, "add", "-A")
	gitIn(t, f.clone, "commit", "-qm", "pack")
	write(t, filepath.Join(f.clone, "packs", "p", ".yolo-repo-sources", "evil.txt"), "x")
	b, cancel := f.store.newBudget()
	defer cancel()

	_, err := f.store.planWorkingTree(b, f.clone, "packs/p", "", nil)
	if err == nil || !strings.Contains(err.Error(), ".yolo-repo-sources") {
		t.Errorf("err = %v; want an untracked .yolo-repo-sources entry refused by name", err)
	}
}
