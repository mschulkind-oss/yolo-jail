package config

// packresolverepo_test.go pins how the resolver carries a pack's repo-relative sources (`from = "//..."`):
// a fetched subdirectory pack reads them from its checkout of the commit, and a `local` clone reads them
// from its working tree, which the snapshot already holds under .yolo-repo-sources/.

import (
	"errors"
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
		"tools/pack/pack.toml":  "name = \"sub\"\ndescription = \"d\"\n\n[[files]]\nfrom = \"//tools/shared/note.txt\"\nto = \"agent/note.txt\"\n",
		"tools/shared/note.txt": "shared text\n",
	}, nil)
}

// cloneRepoForRepoSourceTest clones origin into a fresh directory, the `local` clone a launch runs from.
func cloneRepoForRepoSourceTest(t *testing.T, origin string) string {
	t.Helper()
	clone := filepath.Join(t.TempDir(), "clone")
	cmd := exec.Command("git", "clone", "-q", origin, clone)
	cmd.Env = testsupport.HermeticGitEnv(packsrc.CleanGitEnv(os.Environ()))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git clone: %v\n%s", err, out)
	}
	return clone
}

func mkdirForRepoSourceTest(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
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
	if len(res.Problems) != 0 {
		t.Fatalf("Problems = %v, want none: the launch's own staged tree must load", res.Problems)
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
	if !errors.Is(err, packsrc.ErrNotCheckedOut) {
		t.Fatalf("read-only resolve err = %v, want it to wrap packsrc.ErrNotCheckedOut", err)
	}
}

// TestResolvePackReadOnlyStoreFailsClosedWhenItsRepoSourcesAreMissing pins RSM-D5: the pack's own checkout
// is on disk but the checkout that holds its repository sources is not, so a read-only store refuses with
// packsrc.ErrNotFetched and writes nothing.
func TestResolvePackReadOnlyStoreFailsClosedWhenItsRepoSourcesAreMissing(t *testing.T) {
	useProfileKeysHome(t)
	source := "git+file://" + repoSourcePackRepo(t) + "//tools/pack?ref=main"
	syncFetchedPack(t, source)
	entry := PackEntry{Source: source, Name: "sub"}
	if _, err := ResolvePack(entry, ResolvePackSpec{Dest: filepath.Join(t.TempDir(), "host"), Getenv: noPackRoot}); err != nil {
		t.Fatalf("host launch: %v", err)
	}
	trees := filepath.Join(paths.PacksDir(), "trees")
	entries, err := os.ReadDir(trees)
	if err != nil {
		t.Fatal(err)
	}
	removed := 0
	for _, e := range entries {
		// The checkout keyed by repository sources holds tools/shared/note.txt at its root; the pack's own
		// checkout does not, since it has no repository sources.
		withSources := filepath.Join(trees, e.Name(), "tools", "shared", "note.txt")
		if _, err := os.Stat(withSources); err == nil {
			if err := os.RemoveAll(filepath.Join(trees, e.Name())); err != nil {
				t.Fatal(err)
			}
			removed++
		}
	}
	if removed != 1 {
		t.Fatalf("removed %d checkouts holding repository sources, want exactly one", removed)
	}
	_, err = ResolvePack(entry, ResolvePackSpec{ReadOnlyStore: true, Dest: filepath.Join(t.TempDir(), "jail"), Getenv: noPackRoot})
	if err == nil || !errors.Is(err, packsrc.ErrNotFetched) {
		t.Fatalf("read-only resolve err = %v, want it to wrap packsrc.ErrNotFetched", err)
	}
}

// TestResolvePackReadOnlyStoreReadsARepoSourcePackAfterAHostLaunchMaterializedIt pins RSM-D5: the checkout
// a host launch wrote (with its repository sources) resolves offline for a read-only store.
func TestResolvePackReadOnlyStoreReadsARepoSourcePackAfterAHostLaunchMaterializedIt(t *testing.T) {
	useProfileKeysHome(t)
	source := "git+file://" + repoSourcePackRepo(t) + "//tools/pack?ref=main"
	syncFetchedPack(t, source)
	entry := PackEntry{Source: source, Name: "sub"}
	if _, err := ResolvePack(entry, ResolvePackSpec{Dest: filepath.Join(t.TempDir(), "host"), Getenv: noPackRoot}); err != nil {
		t.Fatalf("host launch: %v", err)
	}
	dest := filepath.Join(t.TempDir(), "jail")
	res, err := ResolvePack(entry, ResolvePackSpec{ReadOnlyStore: true, Dest: dest, Getenv: noPackRoot})
	if err != nil {
		t.Fatalf("read-only resolve after the host launch: %v", err)
	}
	if len(res.Problems) != 0 || len(res.RepoSources) != 1 {
		t.Fatalf("Problems %v RepoSources %v, want none and tools/shared/note.txt", res.Problems, res.RepoSources)
	}
	if b, err := os.ReadFile(filepath.Join(dest, ".yolo-repo-sources", "tools", "shared", "note.txt")); err != nil || string(b) != "shared text\n" {
		t.Errorf("the read-only launch's repo source did not reach the staged tree: %q, %v", b, err)
	}
}

// TestResolvePackForProcessReadsARepoSourcePackCleanly pins the RSM-D3 process read: the shared process
// tree the host verbs read keeps .yolo-repo-sources/ and reports no problem.
func TestResolvePackForProcessReadsARepoSourcePackCleanly(t *testing.T) {
	useProfileKeysHome(t)
	source := "git+file://" + repoSourcePackRepo(t) + "//tools/pack?ref=main"
	syncFetchedPack(t, source)
	res, err := ResolvePackForProcess(PackEntry{Source: source, Name: "sub"}, ResolvePackSpec{Getenv: noPackRoot})
	if err != nil {
		t.Fatalf("ResolvePackForProcess: %v", err)
	}
	if len(res.Problems) != 0 || res.Pack == nil {
		t.Fatalf("Problems %v Pack %v, want a loaded pack with no problems", res.Problems, res.Pack != nil)
	}
	if b, err := os.ReadFile(filepath.Join(res.Pack.Root, ".yolo-repo-sources", "tools", "shared", "note.txt")); err != nil || string(b) != "shared text\n" {
		t.Errorf("the process read's repo source did not reach its tree: %q, %v", b, err)
	}
}

func TestResolvePackLocalCloneStagesItsRepoSourcesFromTheSnapshot(t *testing.T) {
	useProfileKeysHome(t)
	origin := gitPackRepo(t, map[string]string{
		"pack/pack.toml":  "name = \"loc\"\ndescription = \"d\"\n\n[[files]]\nfrom = \"//shared/note.txt\"\nto = \"agent/note.txt\"\n",
		"shared/note.txt": "shared text\n",
	}, nil)
	clone := cloneRepoForRepoSourceTest(t, origin)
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
	if len(res.Problems) != 0 {
		t.Fatalf("Problems = %v, want none", res.Problems)
	}
	if res.WorkingTree == nil || res.RepoRoot != clone || !res.PreStagedRepoSources || len(res.RepoSources) != 1 {
		t.Fatalf("WorkingTree %+v RepoRoot %q PreStaged %v RepoSources %v", res.WorkingTree, res.RepoRoot, res.PreStagedRepoSources, res.RepoSources)
	}
	if b, err := os.ReadFile(filepath.Join(dest, ".yolo-repo-sources", "shared", "note.txt")); err != nil || string(b) != "shared text\n" {
		t.Errorf("the local clone's repo source did not reach the staged tree: %q, %v", b, err)
	}
}

// TestResolvePackCleanLocalCloneIgnoresUncommittedEditsAndDirtyLocalPicksThemUp pins RSM-D5 and LPC-D19: a
// clean clone plans its repository sources from the committed tip's manifest, so an uncommitted edit to the
// canonical repository file or to the manifest's declared paths never reaches the staged tree; a dirty clone
// reads the working tree and picks both up.
func TestResolvePackCleanLocalCloneIgnoresUncommittedEditsAndDirtyLocalPicksThemUp(t *testing.T) {
	useProfileKeysHome(t)
	origin := gitPackRepo(t, map[string]string{
		"pack/pack.toml":  "name = \"loc\"\ndescription = \"d\"\n\n[[files]]\nfrom = \"//shared/note.txt\"\nto = \"agent/note.txt\"\n",
		"shared/note.txt": "shared text\n",
	}, nil)
	clone := cloneRepoForRepoSourceTest(t, origin)
	// Uncommitted edits: the canonical repository file, and a manifest that declares a new repository path.
	writeFileIn(t, filepath.Join(clone, "shared", "note.txt"), "dirty note\n")
	writeFileIn(t, filepath.Join(clone, "shared", "extra.txt"), "extra text\n")
	writeFileIn(t, filepath.Join(clone, "pack", "pack.toml"), "name = \"loc\"\ndescription = \"d\"\n\n[[files]]\nfrom = \"//shared/note.txt\"\nto = \"agent/note.txt\"\n\n[[files]]\nfrom = \"//shared/extra.txt\"\nto = \"agent/extra.txt\"\n")

	for _, tc := range []struct {
		name      string
		dirty     bool
		wantNote  string
		wantExtra bool
		wantPaths []string
	}{
		{name: "clean", dirty: false, wantNote: "shared text\n", wantExtra: false, wantPaths: []string{"shared/note.txt"}},
		{name: "dirty", dirty: true, wantNote: "dirty note\n", wantExtra: true, wantPaths: []string{"shared/extra.txt", "shared/note.txt"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			entry := PackEntry{Source: "git+file://" + origin + "?ref=main", Name: "loc", Local: clone, LocalDirty: tc.dirty, Subdir: "pack"}
			store := &packsrc.Store{Dir: paths.PacksDir(), Getenv: noPackRoot}
			outs, err := store.Refresh([]packsrc.RefreshPack{entry.RefreshSpec(false)}, packsrc.RefreshOptions{LockPath: packsrc.LockPath(paths.UserConfigPath())})
			if err != nil || outs[0].Err != nil || outs[0].Local == nil || outs[0].Local.Copy != packsrc.CopyWorkingTree {
				t.Fatalf("refresh = %+v, %v: want a decision that runs the clone's copy", outs, err)
			}
			dest := filepath.Join(t.TempDir(), tc.name)
			res, err := ResolvePack(entry, ResolvePackSpec{Dest: dest, Getenv: noPackRoot})
			if err != nil {
				t.Fatal(err)
			}
			if len(res.Problems) != 0 || res.WorkingTree == nil {
				t.Fatalf("Problems %v WorkingTree %+v, want a staged working tree with no problems", res.Problems, res.WorkingTree)
			}
			if strings.Join(res.RepoSources, ",") != strings.Join(tc.wantPaths, ",") {
				t.Fatalf("RepoSources %v, want %v", res.RepoSources, tc.wantPaths)
			}
			if b, err := os.ReadFile(filepath.Join(dest, ".yolo-repo-sources", "shared", "note.txt")); err != nil || string(b) != tc.wantNote {
				t.Errorf("repo source note = %q, %v; want %q", b, err, tc.wantNote)
			}
			_, err = os.Stat(filepath.Join(dest, ".yolo-repo-sources", "shared", "extra.txt"))
			if (err == nil) != tc.wantExtra {
				t.Errorf("shared/extra.txt staged = %v, want %v (stat err %v)", err == nil, tc.wantExtra, err)
			}
		})
	}
}

func TestResolvePackBareFileSourceRefusesARepoSourceNamingLocalOrPackAndSubdir(t *testing.T) {
	useProfileKeysHome(t)
	dir := t.TempDir()
	writeFileIn(t, filepath.Join(dir, "pack.toml"), "name = \"bare\"\ndescription = \"d\"\n\n[[files]]\nfrom = \"//shared/note.txt\"\nto = \"agent/note.txt\"\n")
	mkdirForRepoSourceTest(t, filepath.Join(dir, "shared"))
	writeFileIn(t, filepath.Join(dir, "shared", "note.txt"), "shared text\n")
	_, err := ResolvePack(PackEntry{Source: "file://" + dir, Name: "bare"}, ResolvePackSpec{Dest: filepath.Join(t.TempDir(), "bare"), Getenv: noPackRoot})
	if err == nil {
		t.Fatal("err = nil, want a refusal naming the TOML local or pack fields and subdir")
	}
	msg := err.Error()
	for _, want := range []string{`local = "<repo>"`, `pack = "<handle>"`, `subdir = "<pack-subdir>"`} {
		if !strings.Contains(msg, want) {
			t.Errorf("refusal %q does not name %s", msg, want)
		}
	}
	if strings.Contains(msg, "set source to") {
		t.Errorf("refusal %q still tells the user to set source to a repository", msg)
	}
}

func TestResolvePackFileSourceWithSubdirStagesItsRepoSourcesFromTheRepository(t *testing.T) {
	useProfileKeysHome(t)
	repo := t.TempDir()
	mkdirForRepoSourceTest(t, filepath.Join(repo, "packs", "foo"))
	mkdirForRepoSourceTest(t, filepath.Join(repo, "shared"))
	writeFileIn(t, filepath.Join(repo, "packs", "foo", "pack.toml"), "name = \"foo\"\ndescription = \"d\"\n\n[[files]]\nfrom = \"//shared/note.txt\"\nto = \"agent/note.txt\"\n")
	writeFileIn(t, filepath.Join(repo, "shared", "note.txt"), "shared text\n")
	entry := PackEntry{Source: "file://" + filepath.ToSlash(repo), Name: "foo", Subdir: "packs/foo"}
	dest := filepath.Join(t.TempDir(), "foo")
	res, err := ResolvePack(entry, ResolvePackSpec{Dest: dest, Getenv: noPackRoot})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Problems) != 0 {
		t.Fatalf("Problems = %v, want none", res.Problems)
	}
	if res.RepoRoot != repo || len(res.RepoSources) != 1 || res.RepoSources[0] != "shared/note.txt" || res.PreStagedRepoSources {
		t.Fatalf("RepoRoot %q RepoSources %v PreStaged %v, want %q and shared/note.txt", res.RepoRoot, res.RepoSources, res.PreStagedRepoSources, repo)
	}
	if b, err := os.ReadFile(filepath.Join(dest, ".yolo-repo-sources", "shared", "note.txt")); err != nil || string(b) != "shared text\n" {
		t.Errorf("the repository source did not reach the staged tree: %q, %v", b, err)
	}
}

// TestResolvePackNestedStagedTreeKeepsItsRepoSourcesVerbatim pins RSM-D3 for a nested launch: a
// YOLO_PACK_ROOT tree the launch staged already holds .yolo-repo-sources/, and resolves without a
// reserved-directory refusal or a repository root to seek.
func TestResolvePackNestedStagedTreeKeepsItsRepoSourcesVerbatim(t *testing.T) {
	useProfileKeysHome(t)
	root := t.TempDir()
	staged := filepath.Join(root, "nested")
	mkdirForRepoSourceTest(t, filepath.Join(staged, ".yolo-repo-sources", "shared"))
	writeFileIn(t, filepath.Join(staged, "pack.toml"), "name = \"nested\"\ndescription = \"d\"\n\n[[files]]\nfrom = \"//shared/note.txt\"\nto = \"agent/note.txt\"\n")
	writeFileIn(t, filepath.Join(staged, ".yolo-repo-sources", "shared", "note.txt"), "shared text\n")
	getenv := func(key string) string {
		if key == "YOLO_PACK_ROOT" {
			return root
		}
		return ""
	}
	dest := filepath.Join(t.TempDir(), "nested")
	res, err := ResolvePack(PackEntry{Source: "git+file:///yolo-no-such-repo?ref=main", Name: "nested"}, ResolvePackSpec{Dest: dest, Getenv: getenv})
	if err != nil {
		t.Fatalf("nested resolve: %v", err)
	}
	if res.StagedFrom == "" || !res.PreStagedRepoSources {
		t.Fatalf("StagedFrom %q PreStagedRepoSources %v, want the delivered tree and pre-staged sources", res.StagedFrom, res.PreStagedRepoSources)
	}
	if len(res.Problems) != 0 {
		t.Fatalf("Problems = %v, want none", res.Problems)
	}
	if b, err := os.ReadFile(filepath.Join(dest, ".yolo-repo-sources", "shared", "note.txt")); err != nil || string(b) != "shared text\n" {
		t.Errorf("the nested launch's .yolo-repo-sources did not survive into the staged tree: %q, %v", b, err)
	}
}

// TestResolvePackRefusesASourcePackRootCarryingRepoSourcesDirectory pins that the reserved directory is
// refused in a source pack's own tree: only a launch-staged tree may carry it.
func TestResolvePackRefusesASourcePackRootCarryingRepoSourcesDirectory(t *testing.T) {
	useProfileKeysHome(t)
	dir := t.TempDir()
	writeFileIn(t, filepath.Join(dir, "pack.toml"), "name = \"reserved\"\ndescription = \"d\"\n")
	mkdirForRepoSourceTest(t, filepath.Join(dir, ".yolo-repo-sources", "shared"))
	writeFileIn(t, filepath.Join(dir, ".yolo-repo-sources", "shared", "note.txt"), "planted\n")
	res, err := ResolvePack(PackEntry{Source: "file://" + dir, Name: "reserved"}, ResolvePackSpec{Dest: filepath.Join(t.TempDir(), "reserved"), Getenv: noPackRoot})
	msg := strings.Join(res.Problems, "; ")
	if err != nil {
		msg = err.Error()
	}
	if !strings.Contains(msg, ".yolo-repo-sources") {
		t.Fatalf("err %v Problems %v, want the reserved-directory refusal", err, res.Problems)
	}
}

// TestResolvePackNestedStagedTreeWithFiltersKeepsItsRepoSources pins RSM-D3 for a nested launch whose
// pack entry carries only or exclude. The launch that staged the tree already applied those filters to
// the repository paths it staged, so the nested read must neither refuse the reserved subtree nor drop
// it, in the copy (Dest), declaration, or process read.
func TestResolvePackNestedStagedTreeWithFiltersKeepsItsRepoSources(t *testing.T) {
	filters := map[string]PackEntry{
		"exclude": {Exclude: []string{"junk.txt"}},
		"only":    {Only: []string{"pack.toml", "shared/**"}},
	}
	for filterName, filter := range filters {
		for _, mode := range []string{"dest", "declaration", "process"} {
			t.Run(filterName+"/"+mode, func(t *testing.T) {
				useProfileKeysHome(t)
				root := t.TempDir()
				staged := filepath.Join(root, "nested")
				mkdirForRepoSourceTest(t, filepath.Join(staged, ".yolo-repo-sources", "shared"))
				writeFileIn(t, filepath.Join(staged, "pack.toml"), "name = \"nested\"\ndescription = \"d\"\n\n[[files]]\nfrom = \"//shared/note.txt\"\nto = \"agent/note.txt\"\n")
				writeFileIn(t, filepath.Join(staged, "junk.txt"), "junk\n")
				writeFileIn(t, filepath.Join(staged, ".yolo-repo-sources", "shared", "note.txt"), "shared text\n")
				getenv := func(key string) string {
					if key == "YOLO_PACK_ROOT" {
						return root
					}
					return ""
				}
				entry := filter
				entry.Source = "git+file:///yolo-no-such-repo?ref=main"
				entry.Name = "nested"
				spec := ResolvePackSpec{Getenv: getenv}
				var (
					res        ResolvedPack
					err        error
					sourceFile string
				)
				switch mode {
				case "dest":
					dest := filepath.Join(t.TempDir(), "nested")
					spec.Dest = dest
					res, err = ResolvePack(entry, spec)
					sourceFile = filepath.Join(dest, ".yolo-repo-sources", "shared", "note.txt")
				case "declaration":
					res, err = ResolvePack(entry, spec)
				case "process":
					res, err = ResolvePackForProcess(entry, spec)
					if err == nil && res.Pack != nil {
						sourceFile = filepath.Join(res.Pack.Root, ".yolo-repo-sources", "shared", "note.txt")
					}
				}
				if err != nil {
					t.Fatalf("nested resolve: %v", err)
				}
				if res.StagedFrom == "" || !res.PreStagedRepoSources {
					t.Fatalf("StagedFrom %q PreStagedRepoSources %v, want the delivered tree and pre-staged sources", res.StagedFrom, res.PreStagedRepoSources)
				}
				if len(res.Problems) != 0 {
					t.Fatalf("Problems = %v, want none", res.Problems)
				}
				if sourceFile == "" {
					return // declaration mode reads the filtered view in place; there is no tree to inspect
				}
				if b, err := os.ReadFile(sourceFile); err != nil || string(b) != "shared text\n" {
					t.Errorf("the nested launch's .yolo-repo-sources did not survive the filters: %q, %v", b, err)
				}
			})
		}
	}
}
