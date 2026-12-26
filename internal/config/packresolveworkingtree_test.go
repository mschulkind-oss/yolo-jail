package config

// packresolveworkingtree_test.go pins the CALL SITE of the working-tree staging
// (docs/reference/local-pack-clones.md#where-the-decision-lives, LPC-D14): config.ResolvePack, the one resolver every
// notch and verb stages through, reads a `local` pack's launch record and stages the clone's files. The record is
// left by a real packsrc.Store.Refresh; deleting ResolvePack's consultation of it, or the record, fails these.

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/testsupport"
)

// localClonePack makes an origin repository holding a pack, a clone of it with an untracked file, and the launch
// record a real Refresh leaves for an entry that names the clone; it returns the entry and the clone.
func localClonePack(t *testing.T, link, target string) (PackEntry, string) {
	t.Helper()
	files := map[string]string{"pack.json": `{"name":"loc"}`}
	links := map[string]string{}
	if link != "" {
		links[link] = target
	}
	origin := gitPackRepo(t, files, links)
	clone := filepath.Join(t.TempDir(), "clone")
	cmd := exec.Command("git", "clone", "-q", origin, clone)
	cmd.Env = testsupport.HermeticGitEnv(packsrc.CleanGitEnv(os.Environ()))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git clone: %v\n%s", err, out)
	}
	if err := os.WriteFile(filepath.Join(clone, "note.md"), []byte("uncommitted"), 0o644); err != nil {
		t.Fatal(err)
	}
	source := "git+file://" + origin + "?ref=main"
	entry := PackEntry{Source: source, Name: "loc", Local: clone, LocalDirty: true}
	store := &packsrc.Store{Dir: paths.PacksDir(), Getenv: noPackRoot}
	outs, err := store.Refresh([]packsrc.RefreshPack{entry.RefreshSpec(false)}, packsrc.RefreshOptions{LockPath: packsrc.LockPath(paths.UserConfigPath())})
	if err != nil || outs[0].Err != nil || outs[0].Local == nil || outs[0].Local.Copy != packsrc.CopyWorkingTree {
		t.Fatalf("refresh = %+v, %v: want a decision that runs the working tree", outs, err)
	}
	return entry, clone
}

func TestResolvePackStagesALocalClonesWorkingTree(t *testing.T) {
	useProfileKeysHome(t)
	entry, _ := localClonePack(t, "", "")
	dest := filepath.Join(t.TempDir(), "loc")
	res, err := ResolvePack(entry, ResolvePackSpec{Dest: dest, Getenv: noPackRoot})
	if err != nil {
		t.Fatal(err)
	}
	if res.WorkingTree == nil || res.WorkingTreeFallback != "" || res.Commit != "" {
		t.Errorf("WorkingTree %+v fallback %q commit %q, want the working tree, no fallback, no commit",
			res.WorkingTree, res.WorkingTreeFallback, res.Commit)
	}
	if b, err := os.ReadFile(filepath.Join(dest, "note.md")); err != nil || string(b) != "uncommitted" {
		t.Errorf("the untracked file did not reach the staged tree: %q, %v", b, err)
	}
	if _, err := os.Stat(filepath.Join(dest, ".git")); err == nil {
		t.Errorf(".git was staged")
	}
	// Declaration mode and the read-only resolver agree.
	for _, spec := range []ResolvePackSpec{{Getenv: noPackRoot}, {Getenv: noPackRoot, ReadOnlyStore: true}} {
		r, err := ResolvePack(entry, spec)
		if err != nil || r.WorkingTree == nil {
			t.Errorf("spec %+v: %+v, %v, want the working tree too", spec, r.WorkingTree, err)
		}
	}
}

// Default (LocalDirty == false) stages only the committed branch tip, ignoring uncommitted edits and untracked files.
func TestResolvePackDefaultsLocalCloneToCommittedBranchTip(t *testing.T) {
	useProfileKeysHome(t)
	origin := gitPackRepo(t, map[string]string{"pack.json": `{"name":"loc"}`}, nil)
	clone := filepath.Join(t.TempDir(), "clone")
	cmd := exec.Command("git", "clone", "-q", origin, clone)
	cmd.Env = testsupport.HermeticGitEnv(packsrc.CleanGitEnv(os.Environ()))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git clone: %v\n%s", err, out)
	}
	if err := os.WriteFile(filepath.Join(clone, "pack.json"), []byte(`{"name":"dirty-edit"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(clone, "untracked.md"), []byte("uncommitted"), 0o644); err != nil {
		t.Fatal(err)
	}
	entry := PackEntry{Source: "git+file://" + origin + "?ref=main", Name: "loc", Local: clone}
	store := &packsrc.Store{Dir: paths.PacksDir(), Getenv: noPackRoot}
	outs, err := store.Refresh([]packsrc.RefreshPack{entry.RefreshSpec(false)}, packsrc.RefreshOptions{LockPath: packsrc.LockPath(paths.UserConfigPath())})
	if err != nil || outs[0].Err != nil || outs[0].Local == nil || outs[0].Local.Copy != packsrc.CopyWorkingTree {
		t.Fatalf("refresh = %+v, %v: want committed branch tip decision", outs, err)
	}
	dest := filepath.Join(t.TempDir(), "loc")
	res, err := ResolvePack(entry, ResolvePackSpec{Dest: dest, Getenv: noPackRoot})
	if err != nil {
		t.Fatal(err)
	}
	if res.WorkingTree == nil || res.WorkingTreeFallback != "" {
		t.Fatalf("WorkingTree %+v fallback %q, want committed branch tip staged", res.WorkingTree, res.WorkingTreeFallback)
	}
	if b, err := os.ReadFile(filepath.Join(dest, "pack.json")); err != nil || string(b) != `{"name":"loc"}` {
		t.Errorf("pack.json = %q, %v; want committed content, not dirty edit", b, err)
	}
	if _, err := os.Stat(filepath.Join(dest, "untracked.md")); err == nil {
		t.Errorf("untracked.md was staged despite dirty = false")
	}
}

// Without a record the same entry stages origin's copy: the record is what the resolver reads.
func TestResolvePackWithoutARecordStagesOriginsCopy(t *testing.T) {
	useProfileKeysHome(t)
	entry, _ := localClonePack(t, "", "")
	recs, _ := filepath.Glob(filepath.Join(paths.PacksDir(), "checks", "local-*.json"))
	if len(recs) != 1 {
		t.Fatalf("records = %v, want one", recs)
	}
	if err := os.Remove(recs[0]); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(t.TempDir(), "loc")
	res, err := ResolvePack(entry, ResolvePackSpec{Dest: dest, Getenv: noPackRoot})
	if err != nil {
		t.Fatal(err)
	}
	if res.WorkingTree != nil || res.Commit == "" {
		t.Errorf("WorkingTree %+v commit %q, want origin's copy", res.WorkingTree, res.Commit)
	}
	if _, err := os.Stat(filepath.Join(dest, "note.md")); err == nil {
		t.Errorf("the clone's untracked file reached a pack the record does not run")
	}
}

// A link that leaves the pack is not followed: origin's held copy runs and the resolution says why.
func TestResolvePackFallsToOriginForAnEscapingLink(t *testing.T) {
	useProfileKeysHome(t)
	entry, clone := localClonePack(t, "", "")
	secret := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(secret, []byte("HOST SECRET"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(clone, "leak")); err != nil {
		t.Fatal(err)
	}
	// The record was taken before the link: this launch reads the clone as it is now, at staging.
	dest := filepath.Join(t.TempDir(), "loc")
	res, err := ResolvePack(entry, ResolvePackSpec{Dest: dest, Getenv: noPackRoot})
	if err != nil {
		t.Fatal(err)
	}
	if res.WorkingTree != nil || !strings.Contains(res.WorkingTreeFallback, "leak") {
		t.Errorf("WorkingTree %+v fallback %q, want origin's copy and a fallback naming the link", res.WorkingTree, res.WorkingTreeFallback)
	}
	if _, err := os.Lstat(filepath.Join(dest, "leak")); err == nil {
		t.Errorf("the outward link was staged")
	}
}

// A subdir the clone's working tree lacks (the clone is stale: origin has the directory) is refused naming the
// clone and the update, not a bare "real directory ancestry" (LPC-D18).
func TestAMissingSubdirInALocalClonesWorkingTreeNamesTheCloneAndTheFix(t *testing.T) {
	useProfileKeysHome(t)
	entry, clone := localClonePack(t, "", "")
	entry.Subdir = "yolo-packs/tillr"
	_, err := ResolvePack(entry, ResolvePackSpec{Getenv: noPackRoot})
	if err == nil {
		t.Fatal("a subdir the clone lacks was accepted")
	}
	for _, want := range []string{"the clone's working tree at " + clone, `no directory "yolo-packs"`,
		"git -C " + clone + " pull", "reset --hard origin/main"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q lacks %q", err, want)
		}
	}
	if strings.Contains(err.Error(), "real directory ancestry") {
		t.Errorf("error still says %q: %v", "real directory ancestry", err)
	}
}

// STAGE mode copies from the working tree into spec.Dest before returning, so it must never
// leak a snapshot into the process-lifetime pack tree (packload.ProcessPackDir).
func TestResolvePackStageModeDoesNotLeakIntoProcessPackDir(t *testing.T) {
	useProfileKeysHome(t)
	entry, _ := localClonePack(t, "", "")
	packload.ReleaseEmbedded()
	t.Cleanup(packload.ReleaseEmbedded)

	dest := filepath.Join(t.TempDir(), "loc")
	res, err := ResolvePack(entry, ResolvePackSpec{Dest: dest, Getenv: noPackRoot})
	if err != nil {
		t.Fatal(err)
	}
	if res.WorkingTree == nil {
		t.Fatalf("WorkingTree = nil, want local clone working tree")
	}
	if loc := packload.ProcessTreeLocation(); loc != "" {
		t.Fatalf("STAGE mode leaked working tree into process pack tree %q", loc)
	}
}

// Long-lived host brokers (git-broker, gh-broker) call BrokeredGrantKindsWithNotes on every
// request. With a selected `local` pack clone, repeated calls must neither leak snapshots into
// packload.ProcessPackDir (/tmp/yolo-embedded-lease-*) nor leave temporary staging directories behind.
func TestBrokeredGrantKindsWithNotesDoesNotLeakLocalCloneIntoProcessPackDir(t *testing.T) {
	useProfileKeysHome(t)
	origin := gitPackRepo(t, map[string]string{"pack.json": `{"name":"loc"}`}, nil)
	clone := filepath.Join(t.TempDir(), "clone")
	cmd := exec.Command("git", "clone", "-q", origin, clone)
	cmd.Env = testsupport.HermeticGitEnv(packsrc.CleanGitEnv(os.Environ()))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git clone: %v\n%s", err, out)
	}
	gitURL := "https://example.invalid/fixture/loc"
	if err := os.WriteFile(filepath.Join(clone, "note.md"), []byte("uncommitted"), 0o644); err != nil {
		t.Fatal(err)
	}
	store := &packsrc.Store{Dir: paths.PacksDir(), Getenv: noPackRoot}
	if err := store.SaveLocalCopyRecord(packsrc.LocalCopyDecision{
		Name: "fixture/loc", Ref: "main", Clone: clone, Copy: packsrc.CopyWorkingTree,
	}); err != nil {
		t.Fatalf("SaveLocalCopyRecord: %v", err)
	}

	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	packload.ReleaseEmbedded()
	t.Cleanup(packload.ReleaseEmbedded)

	userTOML := "packs = [\"git\", { git = \"" + gitURL + "\", ref = \"main\", local = \"" + clone + "\" }]\n\n[allow.git]\nalways = [\"fetch\"]\non_request = [\"push\"]\n"
	userTOMLPath := filepath.Join(filepath.Dir(paths.UserConfigPath()), "config.toml")
	if err := os.MkdirAll(filepath.Dir(userTOMLPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(userTOMLPath, []byte(userTOML), 0o600); err != nil {
		t.Fatal(err)
	}

	for i := range 2 {
		kinds, canonical, notes, err := BrokeredGrantKindsWithNotes("git")
		if err != nil {
			t.Fatalf("call %d: BrokeredGrantKindsWithNotes: %v", i+1, err)
		}
		if !canonical || len(kinds) == 0 {
			t.Fatalf("call %d: kinds=%v canonical=%v notes=%v, want canonical git grant kinds", i+1, kinds, canonical, notes)
		}
	}
	if loc := packload.ProcessTreeLocation(); loc != "" {
		t.Fatalf("BrokeredGrantKindsWithNotes leaked working tree into process pack tree %q", loc)
	}
	leftovers, err := filepath.Glob(filepath.Join(tmp, "yolo-readable-broker-pack-*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(leftovers) != 0 {
		t.Fatalf("BrokeredGrantKindsWithNotes left temporary directories behind: %v", leftovers)
	}
}

// Long-lived callers of UserScopeSelectedPacksWithNotesScoped (callbroker, brokercore) must not
// leak local-clone snapshots into packload.ProcessPackDir and must remove their temporary staging
// directories when cleanup runs.
func TestUserScopeSelectedPacksWithNotesScopedCleansUpLocalCloneWorkingTree(t *testing.T) {
	useProfileKeysHome(t)
	origin := gitPackRepo(t, map[string]string{"pack.json": `{"name":"loc"}`}, nil)
	clone := filepath.Join(t.TempDir(), "clone")
	cmd := exec.Command("git", "clone", "-q", origin, clone)
	cmd.Env = testsupport.HermeticGitEnv(packsrc.CleanGitEnv(os.Environ()))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git clone: %v\n%s", err, out)
	}
	gitURL := "https://example.invalid/fixture/loc"
	if err := os.WriteFile(filepath.Join(clone, "note.md"), []byte("uncommitted"), 0o644); err != nil {
		t.Fatal(err)
	}
	store := &packsrc.Store{Dir: paths.PacksDir(), Getenv: noPackRoot}
	if err := store.SaveLocalCopyRecord(packsrc.LocalCopyDecision{
		Name: "fixture/loc", Ref: "main", Clone: clone, Copy: packsrc.CopyWorkingTree, LocalDirty: true,
	}); err != nil {
		t.Fatalf("SaveLocalCopyRecord: %v", err)
	}

	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	packload.ReleaseEmbedded()
	t.Cleanup(packload.ReleaseEmbedded)

	userTOML := "packs = [\"git\", { git = \"" + gitURL + "\", ref = \"main\", local = \"" + clone + "\", dirty = true }]\n"
	userTOMLPath := filepath.Join(filepath.Dir(paths.UserConfigPath()), "config.toml")
	if err := os.MkdirAll(filepath.Dir(userTOMLPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(userTOMLPath, []byte(userTOML), 0o600); err != nil {
		t.Fatal(err)
	}

	packs, _, problems, complete, cleanup := UserScopeSelectedPacksWithNotesScoped()
	if !complete || len(problems) != 0 {
		cleanup()
		t.Fatalf("complete=%t problems=%v, want complete selection", complete, problems)
	}
	if loc := packload.ProcessTreeLocation(); loc != "" {
		cleanup()
		t.Fatalf("UserScopeSelectedPacksWithNotesScoped leaked into process pack tree %q", loc)
	}
	var cloneRoot string
	for _, p := range packs {
		if p != nil && p.Name == "fixture/loc" {
			cloneRoot = p.Root
		}
	}
	if cloneRoot == "" {
		cleanup()
		t.Fatalf("fixture/loc not found in selected packs")
	}
	if _, err := os.Stat(filepath.Join(cloneRoot, "note.md")); err != nil {
		cleanup()
		t.Fatalf("staged working tree not readable before cleanup: %v", err)
	}
	cleanup()
	leftovers, err := filepath.Glob(filepath.Join(tmp, "yolo-selected-packs-*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(leftovers) != 0 {
		t.Fatalf("cleanup left temporary directories behind: %v", leftovers)
	}
}

// DECLARATION-mode ResolvePack (Dest == "") only reads the pack's declaration, so repeated calls
// with a `local` clone must never leak working-tree snapshots into packload.ProcessPackDir
// (yolo-embedded-lease-*) or leave yolo-pack-workingtree-* dirs behind; ResolvePackForProcess
// still leases its snapshot in ProcessPackDir so callers can keep reading Pack.Root.
func TestResolvePackDeclarationModeDoesNotLeakIntoProcessPackDir(t *testing.T) {
	useProfileKeysHome(t)
	entry, _ := localClonePack(t, "", "")
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	packload.ReleaseEmbedded()
	t.Cleanup(packload.ReleaseEmbedded)

	for i := range 3 {
		res, err := ResolvePack(entry, ResolvePackSpec{ReadOnlyStore: true, Getenv: noPackRoot})
		if err != nil {
			t.Fatalf("call %d: ResolvePack: %v", i+1, err)
		}
		if res.WorkingTree == nil || res.Pack == nil {
			t.Fatalf("call %d: WorkingTree=%v Pack=%v, want local clone declaration", i+1, res.WorkingTree, res.Pack)
		}
	}
	if loc := packload.ProcessTreeLocation(); loc != "" {
		t.Fatalf("DECLARATION mode leaked working tree into process pack tree %q", loc)
	}
	if leftovers, err := filepath.Glob(filepath.Join(tmp, "yolo-pack-workingtree-*")); err != nil || len(leftovers) != 0 {
		t.Fatalf("DECLARATION mode left temporary directories behind: %v (err=%v)", leftovers, err)
	}

	res, err := ResolvePackForProcess(entry, ResolvePackSpec{ReadOnlyStore: true, Getenv: noPackRoot})
	if err != nil {
		t.Fatalf("ResolvePackForProcess: %v", err)
	}
	if res.Pack == nil {
		t.Fatalf("ResolvePackForProcess returned nil Pack")
	}
	if _, err := os.Stat(filepath.Join(res.Pack.Root, "pack.json")); err != nil {
		t.Fatalf("ResolvePackForProcess Pack.Root not readable after return: %v", err)
	}
	if loc := packload.ProcessTreeLocation(); loc == "" {
		t.Fatalf("ResolvePackForProcess did not lease working tree in process pack tree")
	}
}

func TestResolvePackForProcessSharesLocalCloneSnapshotsAndKeepsOriginFallbackInPlace(t *testing.T) {
	useProfileKeysHome(t)
	entry, clone := localClonePack(t, "", "")
	packload.ReleaseEmbedded()
	t.Cleanup(packload.ReleaseEmbedded)
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	resolve := func() ResolvedPack {
		t.Helper()
		res, err := ResolvePackForProcess(entry, ResolvePackSpec{ReadOnlyStore: true, Getenv: noPackRoot})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	first := resolve()
	if first.Pack.SourceRoot != clone {
		t.Fatalf("snapshot source = %s, want stable clone %s", first.Pack.SourceRoot, clone)
	}
	if got := first.Pack.SourcePath(filepath.Join(first.Pack.Root, "note.md")); got != filepath.Join(clone, "note.md") {
		t.Fatalf("snapshot edit path = %s", got)
	}
	for range 20 {
		got := resolve()
		if got.Pack.Root != first.Pack.Root || got.WorkingTree.Root != first.Pack.Root {
			t.Fatalf("duplicate local-clone staging: %+v", got)
		}
	}
	if entries, err := unsharedTempEntries(tmp); err != nil || len(entries) != 0 {
		t.Fatalf("local-clone TMPDIR writes: %v, %v", entries, err)
	}
	if err := os.WriteFile(filepath.Join(clone, "note.md"), []byte("edited snapshot"), 0644); err != nil {
		t.Fatal(err)
	}
	edited := resolve()
	if edited.Pack.Root == first.Pack.Root {
		t.Fatal("local-clone edit reused stale snapshot")
	}
	// If the clone cannot run, the unfiltered origin stays in its stable checkout;
	// it must not acquire a process-lifetime copy a spawned host daemon could outlive.
	if err := os.Symlink(filepath.Join(t.TempDir(), "missing"), filepath.Join(clone, "escape")); err != nil {
		t.Fatal(err)
	}
	fallback := resolve()
	if fallback.WorkingTree != nil || fallback.WorkingTreeFallback == "" {
		t.Fatalf("expected origin fallback: %+v", fallback)
	}
	if strings.HasPrefix(fallback.Pack.Root, packload.StagedPacksDir()+string(filepath.Separator)) {
		t.Fatalf("unfiltered origin copied into process store: %s", fallback.Pack.Root)
	}
}

func TestResolvePackForProcessLocalCloneSourceIncludesSubdir(t *testing.T) {
	useProfileKeysHome(t)
	entry, clone := localClonePack(t, "", "")
	nested := filepath.Join(clone, "nested")
	if err := os.Mkdir(nested, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nested, "pack.json"), []byte(`{"name":"loc"}`), 0644); err != nil {
		t.Fatal(err)
	}
	entry.Subdir = "nested"
	packload.ReleaseEmbedded()
	t.Cleanup(packload.ReleaseEmbedded)
	result, err := ResolvePackForProcess(entry, ResolvePackSpec{ReadOnlyStore: true, Getenv: noPackRoot})
	if err != nil {
		t.Fatal(err)
	}
	if result.Pack.SourceRoot != nested {
		t.Fatalf("snapshot source = %s, want clone subdir %s", result.Pack.SourceRoot, nested)
	}
	if _, err := os.Stat(filepath.Join(result.Pack.SourceRoot, "pack.json")); err != nil {
		t.Fatalf("returned source provenance is not readable: %v", err)
	}
}
