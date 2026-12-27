package packstage

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func writePack(t *testing.T, root string, files map[string]os.FileMode) {
	t.Helper()
	for rel, mode := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("content of "+rel), mode); err != nil {
			t.Fatal(err)
		}
	}
}

func TestStageCopiesTreeAndForcesMode(t *testing.T) {
	root, dest := t.TempDir(), t.TempDir()
	writePack(t, root, map[string]os.FileMode{
		"skills/rust-review/SKILL.md": 0o644,
		"AGENTS.md":                   0o600,
	})

	res, err := Stage(Spec{Root: root, Dest: dest})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Staged) != 2 {
		t.Errorf("staged = %v, want 2 files", res.Staged)
	}
	got := filepath.Join(dest, "skills", "rust-review", "SKILL.md")
	if data, err := os.ReadFile(got); err != nil || !strings.Contains(string(data), "SKILL.md") {
		t.Errorf("staged file missing/wrong: %v %s", err, data)
	}
	// Mode is normalized to 0o644 for a NON-executable source: the read/write bits are
	// yolo's decision, not the source repo's. Executability is the one bit that rides
	// through (TestStageShipsExecutables).
	fi, err := os.Stat(got)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o644 {
		t.Errorf("mode = %o, want 644", fi.Mode().Perm())
	}
}

// A pack SHIPS ITS TOOLS. An executable stages, and arrives executable — which is the
// whole point: a skill that tells an agent to run references/check.sh must be able to
// ship references/check.sh runnable.
//
// This replaces TestStageRefusesExecutableWithoutOptIn and its allow_exec twin, and the
// deletion is the subject rather than a side effect. Those pinned a gate that refused any
// executable unless the CONSUMER set `allow_exec`. It read as a trust boundary and was not
// one — `bash file.sh` never needed the bit — so it stopped nothing an adversary would do
// while failing on the honest case it kept meeting. The hazard it was groping at is real
// and is now refused where it lives: a destination on the jail's PATH, at the manifest
// (packdecl.appendJailPathProblems). Mode bits were the wrong instrument for it.
func TestStageShipsExecutables(t *testing.T) {
	root, dest := t.TempDir(), t.TempDir()
	writePack(t, root, map[string]os.FileMode{
		"skills/s/references/check.sh": 0o755,
	})

	res, err := Stage(Spec{Root: root, Dest: dest})
	if err != nil {
		t.Fatalf("staging an executable failed: %v", err)
	}
	if len(res.Staged) != 1 {
		t.Fatalf("staged = %v, want the one executable", res.Staged)
	}
	fi, err := os.Stat(filepath.Join(dest, "skills", "s", "references", "check.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o755 {
		t.Errorf("mode = %o, want 755: the bit must ride THROUGH to the staged file, or "+
			"the pack ships a script nothing can run", fi.Mode().Perm())
	}
}

// A non-executable file stays 0o644. Only the 0o111 bits come from the source, so a
// group- or world-writable file in someone else's repo does not widen the staged copy:
// what carries through is executability, not the source's whole mode.
func TestStageDoesNotInventExecBit(t *testing.T) {
	root, dest := t.TempDir(), t.TempDir()
	writePack(t, root, map[string]os.FileMode{
		"skills/s/SKILL.md": 0o666, // world-writable source
	})
	if _, err := Stage(Spec{Root: root, Dest: dest}); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(filepath.Join(dest, "skills", "s", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o644 {
		t.Errorf("mode = %o, want 644: staging must not invent an exec bit, and the "+
			"read/write bits stay yolo's decision", fi.Mode().Perm())
	}
}

// Rule 2: a pack comes from someone else's repo, so an escaping symlink must not
// stage a host secret into a mounted tree.
func TestStageRefusesEscapingSymlink(t *testing.T) {
	root, dest, outside := t.TempDir(), t.TempDir(), t.TempDir()
	secret := filepath.Join(outside, "id_ed25519")
	if err := os.WriteFile(secret, []byte("PRIVATE KEY"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "skills"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(root, "skills", "innocuous.md")); err != nil {
		t.Fatal(err)
	}

	_, err := Stage(Spec{Root: root, Dest: dest})
	if err == nil {
		t.Fatal("expected an error for a symlink escaping the pack root")
	}
	if !strings.Contains(err.Error(), "outside the pack") {
		t.Errorf("error %q does not explain the escape", err)
	}
	// And nothing leaked.
	if data, _ := os.ReadFile(filepath.Join(dest, "skills", "innocuous.md")); strings.Contains(string(data), "PRIVATE KEY") {
		t.Error("the escaping symlink's target was staged")
	}
}

// An IN-pack symlink is fine and is resolved to a plain file, so the staged tree
// does not depend on the pack's internal link layout.
func TestStageResolvesInPackSymlink(t *testing.T) {
	root, dest := t.TempDir(), t.TempDir()
	writePack(t, root, map[string]os.FileMode{"real.md": 0o644})
	if err := os.Symlink(filepath.Join(root, "real.md"), filepath.Join(root, "alias.md")); err != nil {
		t.Fatal(err)
	}
	res, err := Stage(Spec{Root: root, Dest: dest})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Staged) != 2 {
		t.Errorf("staged = %v, want both real.md and alias.md", res.Staged)
	}
	fi, err := os.Lstat(filepath.Join(dest, "alias.md"))
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		t.Error("staged alias.md is still a symlink; it must be a plain file")
	}
}

// `only` must take a whole DIRECTORY, which is what a user means by
// "skills/rust-*" — the literal file-only reading would silently stage nothing.
func TestStageOnlyMatchesDirectoryPrefix(t *testing.T) {
	root, dest := t.TempDir(), t.TempDir()
	writePack(t, root, map[string]os.FileMode{
		"skills/rust-review/SKILL.md":  0o644,
		"skills/rust-review/extra.md":  0o644,
		"skills/legacy-thing/SKILL.md": 0o644,
		"AGENTS.md":                    0o644,
	})

	res, err := Stage(Spec{Root: root, Dest: dest, Only: []string{"skills/rust-*"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Staged) != 2 {
		t.Errorf("staged = %v, want both files under skills/rust-review", res.Staged)
	}
	// Excluded is REPORTED, not silently dropped, so an `only` typo is diagnosable.
	if len(res.Excluded) != 2 {
		t.Errorf("excluded = %v, want the two non-matching files reported", res.Excluded)
	}
}

func TestStageExcludeAppliesAfterOnly(t *testing.T) {
	root, dest := t.TempDir(), t.TempDir()
	writePack(t, root, map[string]os.FileMode{
		"skills/a/SKILL.md": 0o644,
		"skills/b/SKILL.md": 0o644,
	})
	res, err := Stage(Spec{Root: root, Dest: dest,
		Only: []string{"skills/*"}, Exclude: []string{"skills/b"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Staged) != 1 || !strings.HasPrefix(res.Staged[0], "skills/a") {
		t.Errorf("staged = %v, want only skills/a", res.Staged)
	}
}

// Rule 3: the staging DIR's inode must survive, because a running jail's bind mount
// captured it — recreating the dir silently detaches the mount.
func TestStageClearsContentsButKeepsDirInode(t *testing.T) {
	root, dest := t.TempDir(), t.TempDir()
	writePack(t, root, map[string]os.FileMode{"new.md": 0o644})
	stale := filepath.Join(dest, "stale.md")
	if err := os.WriteFile(stale, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(dest)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := Stage(Spec{Root: root, Dest: dest}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Error("stale file survived staging")
	}
	after, err := os.Stat(dest)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(before, after) {
		t.Error("staging dir was recreated; a live bind mount would silently detach")
	}
}

// A pack's own .git must never be copied into the jail.
func TestStageSkipsGitMetadata(t *testing.T) {
	root, dest := t.TempDir(), t.TempDir()
	writePack(t, root, map[string]os.FileMode{
		"SKILL.md":    0o644,
		".git/config": 0o644,
	})
	res, err := Stage(Spec{Root: root, Dest: dest})
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range res.Staged {
		if strings.HasPrefix(s, ".git") {
			t.Errorf("staged VCS metadata: %v", res.Staged)
		}
	}
}

func TestStageRejectsMissingRoot(t *testing.T) {
	_, err := Stage(Spec{Root: filepath.Join(t.TempDir(), "nope"), Dest: t.TempDir()})
	if err == nil {
		t.Fatal("expected an error for a missing pack root")
	}
}

func buildLargePackTree(tb testing.TB, root string, totalFiles int) {
	tb.Helper()
	const dirs = 50
	for d := range dirs {
		dir := filepath.Join(root, fmt.Sprintf("pkg/sub-%02d/nested", d))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			tb.Fatal(err)
		}
	}
	payload := []byte("package sample\n// pack content for large-tree staging test\n")
	for i := range totalFiles {
		dir := filepath.Join(root, fmt.Sprintf("pkg/sub-%02d/nested", i%dirs))
		mode := os.FileMode(0o644)
		name := fmt.Sprintf("file-%04d.txt", i)
		if i%25 == 0 {
			mode = 0o755
			name = fmt.Sprintf("tool-%04d.sh", i)
		}
		if err := os.WriteFile(filepath.Join(dir, name), payload, mode); err != nil {
			tb.Fatal(err)
		}
	}
	// Add .git and node_modules trees that must not be staged.
	if err := os.MkdirAll(filepath.Join(root, ".git", "objects", "aa"), 0o755); err != nil {
		tb.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".git", "objects", "aa", "deadbeef"), []byte("git"), 0o644); err != nil {
		tb.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "ui", "node_modules", "pkg"), 0o755); err != nil {
		tb.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "ui", "node_modules", "pkg", "index.js"), []byte("nm"), 0o644); err != nil {
		tb.Fatal(err)
	}
	// Add an in-pack symlink that must resolve to a regular file in dest.
	if err := os.Symlink(filepath.Join("pkg", "sub-00", "nested", "tool-0000.sh"), filepath.Join(root, "run.sh")); err != nil {
		tb.Fatal(err)
	}
}

func TestStageLargePackTree(t *testing.T) {
	const totalFiles = 4500
	root, dest := t.TempDir(), t.TempDir()
	buildLargePackTree(t, root, totalFiles)

	res, err := Stage(Spec{Root: root, Dest: dest})
	if err != nil {
		t.Fatalf("Stage large pack tree: %v", err)
	}
	if want := totalFiles + 1; len(res.Staged) != want {
		t.Fatalf("staged count = %d, want %d", len(res.Staged), want)
	}
	if len(res.Skipped) != 1 || res.Skipped[0] != "ui/node_modules" {
		t.Errorf("skipped = %v, want [ui/node_modules]", res.Skipped)
	}
	// Verify a non-executable file, an executable file, and the resolved symlink.
	if fi, err := os.Stat(filepath.Join(dest, "pkg", "sub-01", "nested", "file-0001.txt")); err != nil || fi.Mode().Perm() != 0o644 {
		t.Errorf("regular file mode/err = %v, %v", fi, err)
	}
	if fi, err := os.Stat(filepath.Join(dest, "pkg", "sub-00", "nested", "tool-0000.sh")); err != nil || fi.Mode().Perm() != 0o755 {
		t.Errorf("executable file mode/err = %v, %v", fi, err)
	}
	if fi, err := os.Lstat(filepath.Join(dest, "run.sh")); err != nil || fi.Mode()&os.ModeSymlink != 0 || fi.Mode().Perm() != 0o755 {
		t.Errorf("staged symlink run.sh: mode=%v err=%v", fi, err)
	}
	if _, err := os.Stat(filepath.Join(dest, ".git")); !os.IsNotExist(err) {
		t.Errorf(".git was staged: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dest, "ui", "node_modules")); !os.IsNotExist(err) {
		t.Errorf("node_modules was staged: %v", err)
	}
}

func BenchmarkStageLargePackTree(b *testing.B) {
	const totalFiles = 4500
	root := b.TempDir()
	buildLargePackTree(b, root, totalFiles)
	b.ResetTimer()
	for b.Loop() {
		dest := b.TempDir()
		if _, err := Stage(Spec{Root: root, Dest: dest}); err != nil {
			b.Fatal(err)
		}
	}
}

func TestStageRepoSourcesLandUnderTheReservedDir(t *testing.T) {
	pack, repo, dest := t.TempDir(), t.TempDir(), t.TempDir()
	writePack(t, pack, map[string]os.FileMode{"AGENTS.md": 0o644})
	writePack(t, repo, map[string]os.FileMode{"tools/demo/main.go": 0o644, "tools/other/x.go": 0o644})

	res, err := Stage(Spec{Root: pack, Dest: dest, RepoRoot: repo, RepoSources: []string{"tools/demo"}})
	if err != nil {
		t.Fatal(err)
	}
	want := ".yolo-repo-sources/tools/demo/main.go"
	if !contains(res.Staged, want) {
		t.Errorf("staged = %v, want %s", res.Staged, want)
	}
	if _, err := os.Stat(filepath.Join(dest, filepath.FromSlash(want))); err != nil {
		t.Errorf("repo source not staged: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dest, ".yolo-repo-sources", "tools", "other")); err == nil {
		t.Errorf("an undeclared repo path was staged")
	}
}

func TestStageRepoSourceMissingFailsClosed(t *testing.T) {
	pack, repo := t.TempDir(), t.TempDir()
	writePack(t, pack, map[string]os.FileMode{"AGENTS.md": 0o644})
	_, err := Stage(Spec{Root: pack, Dest: t.TempDir(), RepoRoot: repo, RepoSources: []string{"tools/gone"}})
	if err == nil || !strings.Contains(err.Error(), "tools/gone") {
		t.Fatalf("err = %v, want a refusal naming tools/gone", err)
	}
}

func TestStageRepoSourceWithoutRepoRootFailsClosed(t *testing.T) {
	pack := t.TempDir()
	writePack(t, pack, map[string]os.FileMode{"AGENTS.md": 0o644})
	_, err := Stage(Spec{Root: pack, Dest: t.TempDir(), RepoSources: []string{"tools/demo"}})
	if err == nil {
		t.Fatal("err = nil, want a refusal naming the missing repository")
	}
	// OQ-RSM2 Option A: the refusal names the TOML forms that carry a repository boundary, and never
	// the retired "source and subdir" wording (that pair is not a valid TOML key set).
	for _, want := range []string{"no repository", `{ local = "<repo>", subdir = "<pack-subdir>" }`, `{ pack = "<handle>", subdir = "<pack-subdir>" }`} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want it to contain %q", err, want)
		}
	}
	if strings.Contains(err.Error(), "source and subdir") {
		t.Errorf("err = %v still names the retired source-and-subdir wording", err)
	}
}

// TestRepoSourceRefusesAReservedSegment pins RSM-D4: a declared path naming .git, .yolo, node_modules,
// or the staged-tree directory is refused by both Stage and Check under either symlink setting, at
// the first segment and nested. Each reserved directory exists in the repository, so the refusal can
// only come from the reserved-name rule, and nothing is staged.
func TestRepoSourceRefusesAReservedSegment(t *testing.T) {
	cases := []struct{ path, seg string }{
		{".git", ".git"},
		{"tools/.git", ".git"},
		{".yolo/state", ".yolo"},
		{"sub/.yolo", ".yolo"},
		{"node_modules/x", "node_modules"},
		{"tools/node_modules", "node_modules"},
		{".yolo-repo-sources/a", ".yolo-repo-sources"},
		{"tools/.yolo-repo-sources", ".yolo-repo-sources"},
	}
	ops := []struct {
		name string
		run  func(Spec) (*Result, error)
	}{{"Stage", Stage}, {"Check", Check}}
	for _, follow := range []bool{false, true} {
		for _, c := range cases {
			for _, op := range ops {
				t.Run(fmt.Sprintf("%s/%s/follow=%v", op.name, c.path, follow), func(t *testing.T) {
					pack, repo, dest := t.TempDir(), t.TempDir(), t.TempDir()
					writePack(t, pack, map[string]os.FileMode{"AGENTS.md": 0o644})
					writePack(t, repo, map[string]os.FileMode{c.path + "/f.txt": 0o644})
					spec := Spec{Root: pack, Dest: dest, RepoRoot: repo, RepoSources: []string{c.path}, FollowSymlinks: follow}
					_, err := op.run(spec)
					if err == nil {
						t.Fatalf("%s(%s) err = nil, want a refusal naming the reserved %s segment", op.name, c.path, c.seg)
					}
					if !strings.Contains(err.Error(), c.seg) || !strings.Contains(err.Error(), c.path) {
						t.Errorf("err = %v, want it to name %s and the %s segment", err, c.path, c.seg)
					}
					if _, statErr := os.Stat(filepath.Join(dest, repoSourcesDir)); statErr == nil {
						t.Errorf("%s staged %s despite refusing it", op.name, repoSourcesDir)
					}
				})
			}
		}
	}
}

func TestStageRepoSourceRefusesEscapingSymlink(t *testing.T) {
	pack, repo, outside := t.TempDir(), t.TempDir(), t.TempDir()
	writePack(t, pack, map[string]os.FileMode{"AGENTS.md": 0o644})
	writePack(t, repo, map[string]os.FileMode{"tools/demo/ok.go": 0o644})
	secret := filepath.Join(outside, "secret")
	if err := os.WriteFile(secret, []byte("s"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(repo, "tools", "demo", "key")); err != nil {
		t.Fatal(err)
	}
	_, err := Stage(Spec{Root: pack, Dest: t.TempDir(), RepoRoot: repo, RepoSources: []string{"tools/demo"}})
	if err == nil || !strings.Contains(err.Error(), "outside the pack") && !strings.Contains(err.Error(), "outside the repository") {
		t.Fatalf("err = %v, want a refusal of the escaping symlink", err)
	}
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func TestStageRefusesAPackThatCarriesTheRepoSourcesDir(t *testing.T) {
	pack := t.TempDir()
	writePack(t, pack, map[string]os.FileMode{"AGENTS.md": 0o644, ".yolo-repo-sources/tools/x.go": 0o644})

	_, err := Stage(Spec{Root: pack, Dest: t.TempDir()})
	if err == nil || !strings.Contains(err.Error(), "reserved for repository sources") {
		t.Fatalf("err = %v; want the pack refused for carrying %s", err, repoSourcesDir)
	}
}

func TestStageAcceptsAPreStagedRepoSourcesDirOnlyWhenAllowed(t *testing.T) {
	pack := t.TempDir()
	writePack(t, pack, map[string]os.FileMode{"AGENTS.md": 0o644, ".yolo-repo-sources/tools/x.go": 0o644})
	dest := t.TempDir()

	res, err := Stage(Spec{Root: pack, Dest: dest, AllowPreStagedRepoSources: true})
	if err != nil {
		t.Fatal(err)
	}
	if !contains(res.Staged, ".yolo-repo-sources/tools/x.go") {
		t.Errorf("staged = %v; want the pre-staged repo source carried through", res.Staged)
	}
}

// evalTempDir is t.TempDir with its symlinks resolved (macOS's /var is one), so a test that
// compares resolved paths against its own tree does not fail on the temp root's spelling.
func evalTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// mkfifo creates a named pipe at path, making its parent directory first.
func mkfifo(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mkfifo(path, 0o644); err != nil {
		t.Fatal(err)
	}
}

// A repo-relative directory symlink is a hard refusal under FollowSymlinks == false (RSM-D4), whether
// it sits inside a declared source or IS the declared source. It is never traversed or silently skipped.
func TestStageRepoSourceRefusesANestedDirectorySymlink(t *testing.T) {
	pack, repo := evalTempDir(t), evalTempDir(t)
	writePack(t, pack, map[string]os.FileMode{"AGENTS.md": 0o644})
	writePack(t, repo, map[string]os.FileMode{"tools/demo/main.go": 0o644, "tools/other/x.go": 0o644})
	if err := os.Symlink(filepath.Join(repo, "tools", "other"), filepath.Join(repo, "tools", "demo", "linked")); err != nil {
		t.Fatal(err)
	}
	spec := Spec{Root: pack, Dest: evalTempDir(t), RepoRoot: repo, RepoSources: []string{"tools/demo"}}
	if _, err := Stage(spec); err == nil || !strings.Contains(err.Error(), "directory symlink") {
		t.Fatalf("Stage err = %v, want a refusal of the nested directory symlink", err)
	}
	if _, err := Check(spec); err == nil || !strings.Contains(err.Error(), "directory symlink") {
		t.Fatalf("Check err = %v, want a refusal of the nested directory symlink", err)
	}
}

func TestStageRepoSourceRefusesADirectorySymlinkAsTheSource(t *testing.T) {
	pack, repo := evalTempDir(t), evalTempDir(t)
	writePack(t, pack, map[string]os.FileMode{"AGENTS.md": 0o644})
	writePack(t, repo, map[string]os.FileMode{"tools/other/x.go": 0o644})
	if err := os.Symlink(filepath.Join(repo, "tools", "other"), filepath.Join(repo, "tools", "alias")); err != nil {
		t.Fatal(err)
	}
	_, err := Stage(Spec{Root: pack, Dest: evalTempDir(t), RepoRoot: repo, RepoSources: []string{"tools/alias"}})
	if err == nil || !strings.Contains(err.Error(), "directory symlink") {
		t.Fatalf("err = %v, want a refusal of the directory symlink named as the source", err)
	}
}

// An in-repository file symlink materializes as a plain file, read through the repository's os.Root.
func TestStageRepoSourceMaterializesAnInRepoFileSymlink(t *testing.T) {
	pack, repo, dest := evalTempDir(t), evalTempDir(t), evalTempDir(t)
	writePack(t, pack, map[string]os.FileMode{"AGENTS.md": 0o644})
	writePack(t, repo, map[string]os.FileMode{"tools/demo/main.go": 0o644})
	if err := os.Symlink(filepath.Join(repo, "tools", "demo", "main.go"), filepath.Join(repo, "tools", "demo", "alias.go")); err != nil {
		t.Fatal(err)
	}
	if _, err := Stage(Spec{Root: pack, Dest: dest, RepoRoot: repo, RepoSources: []string{"tools/demo"}}); err != nil {
		t.Fatal(err)
	}
	staged := filepath.Join(dest, ".yolo-repo-sources", "tools", "demo", "alias.go")
	fi, err := os.Lstat(staged)
	if err != nil || !fi.Mode().IsRegular() {
		t.Fatalf("alias.go = %v, %v; want a plain regular file", fi, err)
	}
	if data, _ := os.ReadFile(staged); string(data) != "content of tools/demo/main.go" {
		t.Errorf("alias.go content = %q, want the target's bytes", data)
	}
}

// A dangling in-repo link names nothing and fails closed under FollowSymlinks == false.
func TestStageRepoSourceRefusesADanglingSymlink(t *testing.T) {
	pack, repo := evalTempDir(t), evalTempDir(t)
	writePack(t, pack, map[string]os.FileMode{"AGENTS.md": 0o644})
	writePack(t, repo, map[string]os.FileMode{"tools/demo/ok.go": 0o644})
	if err := os.Symlink(filepath.Join(repo, "tools", "demo", "gone"), filepath.Join(repo, "tools", "demo", "ghost.go")); err != nil {
		t.Fatal(err)
	}
	_, err := Stage(Spec{Root: pack, Dest: evalTempDir(t), RepoRoot: repo, RepoSources: []string{"tools/demo"}})
	if err == nil || !strings.Contains(err.Error(), "resolves to nothing") {
		t.Fatalf("err = %v, want a refusal of the dangling symlink", err)
	}
}

// A special file is refused in the pack walk and in a repo-relative source walk, under both settings
// of FollowSymlinks, so it can never reach the jail as an opaque entry.
func TestStageRefusesASpecialFileInAPackAndARepoSource(t *testing.T) {
	pack := evalTempDir(t)
	writePack(t, pack, map[string]os.FileMode{"AGENTS.md": 0o644})
	mkfifo(t, filepath.Join(pack, "skills", "pipe"))
	if _, err := Stage(Spec{Root: pack, Dest: evalTempDir(t)}); err == nil || !strings.Contains(err.Error(), "special file") {
		t.Errorf("pack FIFO: Stage err = %v, want a special-file refusal", err)
	}

	for _, follow := range []bool{false, true} {
		pack, repo := evalTempDir(t), evalTempDir(t)
		writePack(t, pack, map[string]os.FileMode{"AGENTS.md": 0o644})
		writePack(t, repo, map[string]os.FileMode{"tools/demo/main.go": 0o644})
		mkfifo(t, filepath.Join(repo, "tools", "demo", "pipe"))
		_, err := Stage(Spec{Root: pack, Dest: evalTempDir(t), RepoRoot: repo, RepoSources: []string{"tools/demo"}, FollowSymlinks: follow})
		if err == nil || !strings.Contains(err.Error(), "special file") {
			t.Errorf("repo FIFO (FollowSymlinks=%v): err = %v, want a special-file refusal", follow, err)
		}
	}
}

// A symlink in the pack that names a FIFO is refused too: the link resolves to a special file.
func TestStageRefusesASymlinkThatNamesAFIFO(t *testing.T) {
	root := evalTempDir(t)
	writePack(t, root, map[string]os.FileMode{"AGENTS.md": 0o644})
	mkfifo(t, filepath.Join(root, "skills", "pipe"))
	if err := os.Symlink(filepath.Join(root, "skills", "pipe"), filepath.Join(root, "skills", "alias")); err != nil {
		t.Fatal(err)
	}
	if _, err := Stage(Spec{Root: root, Dest: evalTempDir(t)}); err == nil || !strings.Contains(err.Error(), "special file") {
		t.Fatalf("err = %v, want a special-file refusal of the link to the FIFO", err)
	}
}

// A .git SYMLINK is skipped like a .git directory: it is never content and is never followed, so an
// escaping .git link does not refuse the pack.
func TestStageSkipsAGitSymlink(t *testing.T) {
	root, outside := evalTempDir(t), evalTempDir(t)
	writePack(t, root, map[string]os.FileMode{"AGENTS.md": 0o644})
	writePack(t, outside, map[string]os.FileMode{"config": 0o644})
	if err := os.Symlink(outside, filepath.Join(root, ".git")); err != nil {
		t.Fatal(err)
	}
	res, err := Stage(Spec{Root: root, Dest: evalTempDir(t)})
	if err != nil {
		t.Fatalf("err = %v, want a .git symlink skipped", err)
	}
	if strings.Join(res.Staged, ",") != "AGENTS.md" {
		t.Errorf("staged = %v, want only AGENTS.md", res.Staged)
	}
}

// A declared repo-relative directory with no files is still staged as a directory (c4).
func TestStageKeepsAnEmptyDeclaredRepoSourceDirectory(t *testing.T) {
	pack, repo, dest := evalTempDir(t), evalTempDir(t), evalTempDir(t)
	writePack(t, pack, map[string]os.FileMode{"AGENTS.md": 0o644})
	if err := os.MkdirAll(filepath.Join(repo, "tools", "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	spec := Spec{Root: pack, Dest: dest, RepoRoot: repo, RepoSources: []string{"tools/empty"}}
	if _, err := Stage(spec); err != nil {
		t.Fatalf("Stage err = %v", err)
	}
	if fi, err := os.Stat(filepath.Join(dest, ".yolo-repo-sources", "tools", "empty")); err != nil || !fi.IsDir() {
		t.Fatalf("empty source directory = %v, %v; want a staged directory", fi, err)
	}
	if _, err := Check(Spec{Root: pack, RepoRoot: repo, RepoSources: []string{"tools/empty"}}); err != nil {
		t.Errorf("Check err = %v, want success for an empty declared directory", err)
	}
}

// An empty declared directory that an exclude filter drops is not created.
func TestStageDropsAnExcludedEmptyRepoSourceDirectory(t *testing.T) {
	pack, repo, dest := evalTempDir(t), evalTempDir(t), evalTempDir(t)
	writePack(t, pack, map[string]os.FileMode{"AGENTS.md": 0o644})
	if err := os.MkdirAll(filepath.Join(repo, "tools", "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	spec := Spec{Root: pack, Dest: dest, RepoRoot: repo, RepoSources: []string{"tools/empty"}, Exclude: []string{"tools/empty"}}
	if _, err := Stage(spec); err != nil {
		t.Fatalf("Stage err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(dest, ".yolo-repo-sources", "tools", "empty")); !os.IsNotExist(err) {
		t.Errorf("excluded empty directory exists (%v); want it absent", err)
	}
}

// RSM-D2 manifest survival: when the filters drop every manifest in the pack root, no repo-relative
// source stages. Keeping the manifest through the same filters stages the source (the control).
func TestStageSkipsRepoSourcesWhenFiltersDropTheManifest(t *testing.T) {
	pack, repo := evalTempDir(t), evalTempDir(t)
	writePack(t, pack, map[string]os.FileMode{"pack.toml": 0o644, "skills/a/SKILL.md": 0o644})
	writePack(t, repo, map[string]os.FileMode{"tools/demo/main.go": 0o644})

	dropped := Spec{Root: pack, Dest: evalTempDir(t), RepoRoot: repo, RepoSources: []string{"tools/demo"}, Only: []string{"skills", "tools"}}
	res, err := Stage(dropped)
	if err != nil {
		t.Fatalf("Stage err = %v", err)
	}
	for _, s := range res.Staged {
		if strings.HasPrefix(s, ".yolo-repo-sources") {
			t.Errorf("staged %s though the filters dropped the manifest", s)
		}
	}

	kept := Spec{Root: pack, Dest: evalTempDir(t), RepoRoot: repo, RepoSources: []string{"tools/demo"}, Only: []string{"pack.toml", "skills", "tools"}}
	res, err = Stage(kept)
	if err != nil {
		t.Fatalf("control Stage err = %v", err)
	}
	if !contains(res.Staged, ".yolo-repo-sources/tools/demo/main.go") {
		t.Errorf("control staged = %v; want the repo source when the manifest survives", res.Staged)
	}
}

// FollowSymlinks == true (OQ-NC9 / NC-D60) dereferences a file and a directory symlink inside a
// repo-relative source into plain files under .yolo-repo-sources/<p>.
func TestStageFollowSymlinksDereferencesALinkedRepoSource(t *testing.T) {
	pack, repo, dest := evalTempDir(t), evalTempDir(t), evalTempDir(t)
	writePack(t, pack, map[string]os.FileMode{"AGENTS.md": 0o644})
	writePack(t, repo, map[string]os.FileMode{"tools/demo/main.go": 0o644, "tools/other/x.go": 0o644})
	if err := os.Symlink(filepath.Join(repo, "tools", "other"), filepath.Join(repo, "tools", "demo", "linked")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(repo, "tools", "demo", "main.go"), filepath.Join(repo, "tools", "demo", "alias.go")); err != nil {
		t.Fatal(err)
	}
	res, err := Stage(Spec{Root: pack, Dest: dest, RepoRoot: repo, RepoSources: []string{"tools/demo"}, FollowSymlinks: true})
	if err != nil {
		t.Fatalf("Stage err = %v", err)
	}
	for _, want := range []string{".yolo-repo-sources/tools/demo/linked/x.go", ".yolo-repo-sources/tools/demo/alias.go"} {
		if !contains(res.Staged, want) {
			t.Errorf("staged = %v, want %s", res.Staged, want)
		}
	}
	if fi, err := os.Lstat(filepath.Join(dest, ".yolo-repo-sources", "tools", "demo", "alias.go")); err != nil || !fi.Mode().IsRegular() {
		t.Errorf("alias.go = %v, %v; want a plain regular file", fi, err)
	}
}

// FollowSymlinks == true still fails closed on a dangling link, a symlink loop, and a special file in
// a repo-relative source: following never turns a broken tree into a silently short one.
func TestStageFollowSymlinksRefusesBrokenRepoSourceEntries(t *testing.T) {
	cases := []struct {
		name  string
		setup func(t *testing.T, repo string)
		want  string
	}{
		{"dangling", func(t *testing.T, repo string) {
			if err := os.Symlink(filepath.Join(repo, "tools", "demo", "gone"), filepath.Join(repo, "tools", "demo", "ghost.go")); err != nil {
				t.Fatal(err)
			}
		}, "resolves to nothing"},
		{"loop", func(t *testing.T, repo string) {
			if err := os.Symlink(filepath.Join(repo, "tools", "demo"), filepath.Join(repo, "tools", "demo", "loop")); err != nil {
				t.Fatal(err)
			}
		}, "loop"},
		{"special", func(t *testing.T, repo string) {
			mkfifo(t, filepath.Join(repo, "tools", "demo", "pipe"))
		}, "special file"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pack, repo := evalTempDir(t), evalTempDir(t)
			writePack(t, pack, map[string]os.FileMode{"AGENTS.md": 0o644})
			writePack(t, repo, map[string]os.FileMode{"tools/demo/ok.go": 0o644})
			tc.setup(t, repo)
			_, err := Stage(Spec{Root: pack, Dest: evalTempDir(t), RepoRoot: repo, RepoSources: []string{"tools/demo"}, FollowSymlinks: true})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want a refusal containing %q", err, tc.want)
			}
		})
	}
}
