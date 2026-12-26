package packload

// packtree_test.go pins the pack-set half of a pack-tree program (docs/design/pack-buildable-programs.md
// §6.1, BG-D3): it is listed as a Fork with a Run, never as a fork, and its revision is its source
// directory's digest.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
)

func packTreeContribution() packdecl.Contribution {
	return packdecl.Contribution{
		Kind: packdecl.KindProgram, Bin: "board", Via: packdecl.ViaPack,
		From: "tools/board-cli", Build: "make", Run: "dist/board.js",
	}
}

// TestPackTreeProgramsListsOneAndForksListsNone is the hazard at the pack set: a pack-tree program
// is one Fork value with IsPackTree, no base and the pack's root — and Forks, which the fork pins,
// the fork rewrite and every fork route read, never lists it.
func TestPackTreeProgramsListsOneAndForksListsNone(t *testing.T) {
	p := claimPack(t, "fx", packTreeContribution())
	got := PackTreePrograms([]*Pack{p})
	if len(got) != 1 {
		t.Fatalf("PackTreePrograms = %+v, want one", got)
	}
	f := got[0]
	if !f.IsPackTree() || f.Base != "" || f.Root != p.Root || f.Source != "" {
		t.Errorf("pack-tree Fork = %+v, want IsPackTree, no Base, no Source, Root %s", f, p.Root)
	}
	if f.Key() != "fx/board" {
		t.Errorf("Key = %q, want fx/board", f.Key())
	}
	if f.BuildSource() != "pack:fx/tools/board-cli" {
		t.Errorf("BuildSource = %q, want pack:fx/tools/board-cli", f.BuildSource())
	}
	if f.PackTreeRecipe() != packdecl.PackTreeRecipe("tools/board-cli", "make", "dist/board.js") {
		t.Errorf("PackTreeRecipe = %q, not packdecl's for the declaration", f.PackTreeRecipe())
	}
	if f.SourceDir() != filepath.Join(p.Root, "tools", "board-cli") {
		t.Errorf("SourceDir = %q", f.SourceDir())
	}
	if f.Patched() || f.IsTree() || f.FollowsUpstream() || f.Npm() {
		t.Errorf("a pack-tree program reads as a patched fork, tree or npm source: %+v", f)
	}
	if !strings.Contains(f.Label(), "pack's tree") || strings.HasPrefix(f.Label(), "fork ") {
		t.Errorf("Label = %q, want a pack-tree program's, not a fork's", f.Label())
	}
	if hp := f.HoldPacks(); len(hp) != 1 || hp[0] != "fx" {
		t.Errorf("HoldPacks = %v, want [fx]: it forks no base", hp)
	}
	if forks := Forks([]*Pack{p}); len(forks) != 0 {
		t.Errorf("Forks lists a pack-tree program: %+v — it would take the fork route with no pin", forks)
	}
	// A fork is not a pack-tree program, and reads no pack-tree identity.
	fork := Forks([]*Pack{claimPack(t, "pi-matt", forkContribution("pi", "pi"))})[0]
	if fork.IsPackTree() || fork.BuildSource() != "" || fork.PackTreeRecipe() != "" || fork.SourceDir() != "" {
		t.Errorf("a fork reads as a pack-tree program: %+v", fork)
	}
}

func writeTree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for rel, body := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// TestPackTreeDigestIsTheSourceDirectorysContent: `.git` is left out, one byte or one exec bit is
// a new revision, an absent directory is "" with no error, and a file in its place is an error.
func TestPackTreeDigestIsTheSourceDirectorysContent(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "src")
	writeTree(t, dir, map[string]string{"VERSION": "1\n", "lib/a.sh": "echo a\n"})
	base, err := PackTreeDigest(dir)
	if err != nil || base == "" {
		t.Fatalf("PackTreeDigest = %q, %v", base, err)
	}

	writeTree(t, dir, map[string]string{".git/HEAD": "ref: refs/heads/main\n"})
	if got, _ := PackTreeDigest(dir); got != base {
		t.Errorf("a .git directory moved the digest: %s → %s", base, got)
	}
	// A fetched pack's store marker and usage metadata, which a `from: "."` source holds at its
	// root, are the store's, not the program's: the build's copy leaves them out, so the digest
	// must too.
	writeTree(t, dir, map[string]string{
		packsrc.TreeCompleteMarker: "",
		packsrc.TreeMetaFile:       `{"repo_slug":"r","last_used":"2026-12-11T00:00:00Z"}`,
	})
	if got, _ := PackTreeDigest(dir); got != base {
		t.Errorf("the pack store's completion marker/meta moved the digest: %s → %s", base, got)
	}

	writeTree(t, dir, map[string]string{"VERSION": "2\n"})
	byte1, _ := PackTreeDigest(dir)
	if byte1 == base {
		t.Error("a changed byte did not move the digest")
	}

	if err := os.Chmod(filepath.Join(dir, "lib", "a.sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	if exec, _ := PackTreeDigest(dir); exec == byte1 {
		t.Error("a changed exec bit did not move the digest")
	}

	if got, err := PackTreeDigest(filepath.Join(t.TempDir(), "absent")); got != "" || err != nil {
		t.Errorf("an absent source directory = %q, %v; want \"\" and no error", got, err)
	}
	file := filepath.Join(t.TempDir(), "file")
	writeTree(t, filepath.Dir(file), map[string]string{"file": "x"})
	if _, err := PackTreeDigest(file); err == nil {
		t.Error("a file in the source directory's place digested without an error")
	}

	// Fork.Digest reads the same directory under the pack's root.
	p := claimPack(t, "fx", packTreeContribution())
	writeTree(t, filepath.Join(p.Root, "tools", "board-cli"), map[string]string{"VERSION": "2\n"})
	f := PackTreePrograms([]*Pack{p})[0]
	want, _ := PackTreeDigest(filepath.Join(p.Root, "tools", "board-cli"))
	if got, err := f.Digest(); err != nil || got != want || got == "" {
		t.Errorf("Fork.Digest = %q, %v; want %q", got, err, want)
	}
}

// TestPackTreeDigestSkipsYoloGitMarkerAndIgnoresMtime pins that volatile workspace/VCS/store state
// (.yolo, .git, .yolo-pack-complete) and file/directory mtime changes do not change PackTreeDigest,
// and that PackTreeDigestSkip exposes the exact skipped set as a defensive copy.
func TestPackTreeDigestSkipsYoloGitMarkerAndIgnoresMtime(t *testing.T) {
	skip := PackTreeDigestSkip()
	for _, name := range []string{".git", ".yolo", packsrc.TreeCompleteMarker, packsrc.TreeMetaFile} {
		if !skip[name] {
			t.Errorf("PackTreeDigestSkip() missing %q: %v", name, skip)
		}
	}
	skip["mutated"] = true
	if PackTreeDigestSkip()["mutated"] {
		t.Error("mutating PackTreeDigestSkip() mutated packTreeDigestSkip")
	}

	dir := filepath.Join(t.TempDir(), "src")
	writeTree(t, dir, map[string]string{"VERSION": "1\n", "lib/a.sh": "echo a\n"})
	base, err := PackTreeDigest(dir)
	if err != nil || base == "" {
		t.Fatalf("PackTreeDigest = %q, %v", base, err)
	}

	// Mtime changes on files and directories must not move the digest.
	newTime := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	for _, rel := range []string{"VERSION", "lib/a.sh", "lib", "."} {
		if err := os.Chtimes(filepath.Join(dir, rel), newTime, newTime); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := PackTreeDigest(dir); err != nil || got != base {
		t.Errorf("mtime change moved PackTreeDigest: %s -> %s (err=%v)", base, got, err)
	}

	// .git changes must not move the digest.
	writeTree(t, dir, map[string]string{".git/HEAD": "ref: refs/heads/main\n", ".git/index": "idx1"})
	if got, err := PackTreeDigest(dir); err != nil || got != base {
		t.Errorf(".git creation moved PackTreeDigest: %s -> %s (err=%v)", base, got, err)
	}
	writeTree(t, dir, map[string]string{".git/HEAD": "ref: refs/heads/other\n", ".git/index": "idx2"})
	if got, err := PackTreeDigest(dir); err != nil || got != base {
		t.Errorf(".git mutation moved PackTreeDigest: %s -> %s (err=%v)", base, got, err)
	}

	// .yolo workspace state (e.g. launching yolo inside a pack-tree checkout or file:// pack)
	// must not move the digest.
	writeTree(t, dir, map[string]string{
		".yolo/logs/launch.log": "launch 1\n",
		".yolo/home/state":      "abc\n",
	})
	if got, err := PackTreeDigest(dir); err != nil || got != base {
		t.Errorf(".yolo creation moved PackTreeDigest: %s -> %s (err=%v)", base, got, err)
	}
	writeTree(t, dir, map[string]string{
		".yolo/logs/launch.log": "launch 2\n",
		".yolo/handover.md":     "notes\n",
	})
	if got, err := PackTreeDigest(dir); err != nil || got != base {
		t.Errorf(".yolo mutation moved PackTreeDigest: %s -> %s (err=%v)", base, got, err)
	}
}

// TestAPackTreeFootprintNamesItsTreeAndBuild: the claim keeps the program's own name, quotes its
// build line, and is review-worthy only when a build runs or a download is declared.
func TestAPackTreeFootprintNamesItsTreeAndBuild(t *testing.T) {
	built := claimPack(t, "fx", packTreeContribution())
	shipped := packTreeContribution()
	shipped.Build = ""
	plain := claimPack(t, "fy", shipped)
	for _, tc := range []struct {
		p      *Pack
		review bool
		want   string
	}{{built, true, "built by `make`"}, {plain, false, "pack tree: tools/board-cli"}} {
		var found bool
		for _, c := range FootprintOf(tc.p).Claims {
			if c.Kind != packdecl.KindProgram || c.Target != "board" {
				continue
			}
			found = true
			if c.ReviewWorthy != tc.review || !strings.Contains(c.Detail, tc.want) {
				t.Errorf("pack %s claim = %+v, want review %v and %q", tc.p.Name, c, tc.review, tc.want)
			}
		}
		if !found {
			t.Errorf("pack %s has no program claim on board", tc.p.Name)
		}
	}
}

// TestForkPackTreeRecipeFollowsPackCommitExceptWhereItMustNot (PKC-D4): a built pack-tree Fork keys on
// its PackCommit; a prebuilt keeps PackTreePrebuiltRecipe; a dev checkout override (PackTreeResolve
// clears PackCommit) keeps the legacy recipe, so it is invariant to the pack's commit.
func TestForkPackTreeRecipeFollowsPackCommitExceptWhereItMustNot(t *testing.T) {
	const a = "0123456789abcdef0123456789abcdef01234567"
	const b = "fedcba9876543210fedcba9876543210fedcba98"
	p := claimPack(t, "fx", packTreeContribution())
	p.Commit = a
	if err := os.MkdirAll(filepath.Join(p.Root, "tools", "board-cli"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p.Root, "tools", "board-cli", "main.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := PackTreePrograms([]*Pack{p})
	if len(got) != 1 {
		t.Fatalf("PackTreePrograms = %+v, want one", got)
	}
	pin := PackTreeResolve(got[0], "linux-amd64", false)
	if pin.Reason != "" {
		t.Fatalf("a present source did not build: %+v", pin)
	}
	if pin.Fork.PackTreeRecipe() != packdecl.PackTreeRecipeWithCommit("tools/board-cli", "make", "dist/board.js", a) {
		t.Errorf("built recipe = %s, want the commit-keyed one", pin.Fork.PackTreeRecipe())
	}
	other := got[0]
	other.PackCommit = b
	if PackTreeResolve(other, "linux-amd64", false).Fork.PackTreeRecipe() == pin.Fork.PackTreeRecipe() {
		t.Error("a commit change kept the built recipe")
	}

	override := got[0]
	override.Checkout = filepath.Join(p.Root, "tools", "board-cli")
	if r := PackTreeResolve(override, "linux-amd64", false).Fork.PackTreeRecipe(); r != packdecl.PackTreeRecipe("tools/board-cli", "make", "dist/board.js") {
		t.Errorf("checkout override recipe = %s, want the legacy one", r)
	}

	prebuilt := got[0]
	prebuilt.From = "tools/absent"
	prebuilt.Prebuilts = map[string]packdecl.PrebuiltBuild{"linux-amd64": {URL: "https://example.invalid/b", SHA256: strings.Repeat("a", 64)}}
	pre := PackTreeResolve(prebuilt, "linux-amd64", false)
	if pre.Fork.Prebuilt == nil || pre.Fork.PackTreeRecipe() != packdecl.PackTreePrebuiltRecipe("board") {
		t.Errorf("prebuilt recipe = %s, want PackTreePrebuiltRecipe", pre.Fork.PackTreeRecipe())
	}
}
