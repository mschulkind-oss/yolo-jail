package run

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

func fpMust(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func fpWrite(t *testing.T, p, body string) {
	t.Helper()
	fpMust(t, os.MkdirAll(filepath.Dir(p), 0o755))
	fpMust(t, os.WriteFile(p, []byte(body), 0o644))
}

func fpGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Env = append(packsrc.CleanGitEnv(os.Environ()), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t",
		"GIT_COMMITTER_EMAIL=t@t", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// TestLocalCloneConfigKeyHitsUnchangedAndMissesOnRealChange pins the call site: a pack with a `local`
// clone keys the config fastpath, so an unchanged relaunch hits (also after LocalCopyDecision.At is
// rewritten by refreshPacks), while a new commit on the clone's branch, a dirty clone, or a config
// change forces a miss.
func TestLocalCloneConfigKeyHitsUnchangedAndMissesOnRealChange(t *testing.T) {
	if _, ok := packload.EmbeddedHash(); !ok {
		t.Skip("no embedded packs registered")
	}
	_, ws := setupRunImportedEnv(t)
	clone := filepath.Join(t.TempDir(), "clone")
	fpMust(t, os.MkdirAll(clone, 0o755))
	fpGit(t, clone, "init", "-q", "-b", "main")
	fpWrite(t, filepath.Join(clone, "pack.toml"), "name = \"mypack\"\n")
	fpGit(t, clone, "add", "-A")
	fpGit(t, clone, "commit", "-q", "-m", "init")
	head := fpGit(t, clone, "rev-parse", "HEAD")

	src := "git+file://" + clone + "?ref=main"
	lock := &packsrc.Lock{Schema: 1}
	lock.Set(packsrc.LockEntry{Name: "mypack", Source: src, Commit: head})
	lockPath := packsrc.LockPath(paths.UserConfigPath())
	fpMust(t, os.MkdirAll(filepath.Dir(lockPath), 0o755))
	fpMust(t, lock.Save(lockPath))

	store := &packsrc.Store{Dir: paths.PacksDir()}
	record := func(at int64) {
		fpMust(t, store.SaveLocalCopyRecord(packsrc.LocalCopyDecision{Name: "mypack", Ref: "main", Clone: clone,
			Copy: packsrc.CopyWorkingTree, OriginCommit: head, At: at}))
	}
	record(1)

	entry := config.PackEntry{Name: "mypack", Source: src, Local: clone}
	cfg := jsonx.NewOrderedMap()
	cfg.Set("packs", []string{"mypack"})
	key := func(entry config.PackEntry, cfg *jsonx.OrderedMap) (string, bool) {
		var stderr bytes.Buffer
		o := hostRunOptions(ws, &stderr)
		o.shared = &sharedPacks{entries: []config.PackEntry{entry}}
		return o.configCacheKey(cfg, "validate")
	}

	k1, ok := key(entry, cfg)
	if !ok {
		t.Fatal("a local clone with a launch record is not cacheable; the fastpath can never hit")
	}
	if k2, _ := key(entry, cfg); k2 != k1 {
		t.Fatal("an unchanged relaunch changed the key")
	}
	record(2) // refreshPacks rewrites the decision every launch
	if k, _ := key(entry, cfg); k != k1 {
		t.Fatal("a refreshed LocalCopyDecision.At changed the key; an unchanged relaunch would miss")
	}

	fpWrite(t, filepath.Join(clone, "pack.toml"), "name = \"mypack\"\n# edited\n")
	fpGit(t, clone, "commit", "-q", "-am", "change")
	if k, _ := key(entry, cfg); k == k1 {
		t.Fatal("a new commit on the clone's branch did not force a miss")
	}

	k3, _ := key(entry, cfg)
	dirty := entry
	dirty.LocalDirty = true
	if _, ok := key(dirty, cfg); ok {
		t.Fatal("a dirty clone reads its live working tree and must not be cacheable")
	}
	cfg2 := jsonx.NewOrderedMap()
	cfg2.Set("packs", []string{"other"})
	if k, _ := key(entry, cfg2); k == k3 {
		t.Fatal("a changed config did not force a miss")
	}
}

// TestLocalTreeFingerprintFollowsStagingRules pins the call site for a file:// pack with a subdir:
// writes packstage never stages (.git, node_modules, files outside the subdir) keep the key, while
// an edit inside the subdir, through a followed symlink, or a link that cannot be followed forces a miss.
func TestLocalTreeFingerprintFollowsStagingRules(t *testing.T) {
	if _, ok := packload.EmbeddedHash(); !ok {
		t.Skip("no embedded packs registered")
	}
	root := filepath.Join(t.TempDir(), "dotfiles")
	fpWrite(t, filepath.Join(root, "subdir", "pack.toml"), "name = \"p\"\n")
	fpWrite(t, filepath.Join(root, "subdir", "a.txt"), "a\n")
	fpWrite(t, filepath.Join(root, "external", "target.txt"), "t\n")
	fpMust(t, os.Symlink(filepath.Join("..", "external", "target.txt"), filepath.Join(root, "subdir", "link.txt")))
	fpWrite(t, filepath.Join(root, "outside.txt"), "o\n")
	fpWrite(t, filepath.Join(root, ".git", "index"), "i\n")
	fpWrite(t, filepath.Join(root, "subdir", "node_modules", "dep", "x.js"), "x\n")

	src := "file://" + root
	fp := func() (string, bool) { return localTreeFingerprint(root, src, "subdir") }
	base, ok := fp()
	if !ok {
		t.Fatal("a plain local pack must fingerprint")
	}
	fpWrite(t, filepath.Join(root, ".git", "index"), "i2\n")
	fpWrite(t, filepath.Join(root, "outside.txt"), "o2\n")
	fpWrite(t, filepath.Join(root, "subdir", "node_modules", "dep", "x.js"), "x2\n")
	if got, _ := fp(); got != base {
		t.Fatal("a write outside the subdir, in .git, or in node_modules invalidated the pack's key")
	}
	fpWrite(t, filepath.Join(root, "subdir", "a.txt"), "a2\n")
	got, _ := fp()
	if got == base {
		t.Fatal("an edit inside the subdir did not force a miss")
	}
	fpWrite(t, filepath.Join(root, "external", "target.txt"), "t2 longer\n")
	if after, _ := fp(); after == got {
		t.Fatal("an edit through a followed symlink did not force a miss")
	}
	if err := os.Remove(filepath.Join(root, "external", "target.txt")); err != nil {
		t.Fatal(err)
	}
	if _, ok := fp(); ok {
		t.Fatal("a dangling link must fail closed, not fingerprint as unchanged")
	}
	fpWrite(t, filepath.Join(root, "external", "target.txt"), "t\n")
	fpMust(t, os.Symlink("..", filepath.Join(root, "subdir", "loop")))
	if _, ok := fp(); ok {
		t.Fatal("a link cycle must fail closed")
	}
}

// TestLocalCloneLaunchHitsConfigFastPathAcrossRelaunches runs the launch's own config gate
// (loadAndValidateConfig, the call site of configCacheKey) twice on an unchanged local clone: the
// second launch must hit launch.probe.config. A new commit on the clone's branch, and a changed
// workspace config, must each force a miss.
func TestLocalCloneLaunchHitsConfigFastPathAcrossRelaunches(t *testing.T) {
	if _, ok := packload.EmbeddedHash(); !ok {
		t.Skip("no embedded packs registered")
	}
	_, ws := setupRunImportedEnv(t)
	clone := filepath.Join(t.TempDir(), "clone")
	fpMust(t, os.MkdirAll(clone, 0o755))
	fpGit(t, clone, "init", "-q", "-b", "main")
	fpWrite(t, filepath.Join(clone, "pack.toml"), "name = \"mypack\"\n")
	fpGit(t, clone, "add", "-A")
	fpGit(t, clone, "commit", "-q", "-m", "init")
	head := fpGit(t, clone, "rev-parse", "HEAD")

	src := "git+file://" + clone + "?ref=main"
	lock := &packsrc.Lock{Schema: 1}
	lock.Set(packsrc.LockEntry{Name: "mypack", Source: src, Commit: head})
	lockPath := packsrc.LockPath(paths.UserConfigPath())
	fpMust(t, os.MkdirAll(filepath.Dir(lockPath), 0o755))
	fpMust(t, lock.Save(lockPath))
	fpMust(t, (&packsrc.Store{Dir: paths.PacksDir()}).SaveLocalCopyRecord(packsrc.LocalCopyDecision{
		Name: "mypack", Ref: "main", Clone: clone, Copy: packsrc.CopyWorkingTree, OriginCommit: head, At: 1}))

	cacheDir := filepath.Join(t.TempDir(), "launch-cache")
	entry := config.PackEntry{Name: "mypack", Source: src, Local: clone}
	run := func(packs ...string) Options {
		var stderr bytes.Buffer
		o := hostRunOptions(ws, &stderr)
		o.launchCacheDir = cacheDir
		o.shared = &sharedPacks{entries: []config.PackEntry{entry}}
		fpMust(t, os.WriteFile(config.ImportedFilePath(ws), []byte("workspace = \""+ws+"\"\npacks = [\""+strings.Join(packs, "\",\"")+"\"]\n\n[imported]\ntool = \"safehouse\"\n"), 0o600))
		if _, ok := o.loadAndValidateConfig(); !ok {
			t.Fatalf("launch config did not validate: %s", o.Stderr)
		}
		return o
	}
	if o := run("codex"); o.configFastPathOutcome() != "miss" {
		t.Fatalf("first launch outcome=%s, want a clean miss", o.configFastPathOutcome())
	}
	if o := run("codex"); o.configFastPathOutcome() != "hit" {
		t.Fatalf("unchanged relaunch of a local clone outcome=%s, want hit", o.configFastPathOutcome())
	}
	fpWrite(t, filepath.Join(clone, "pack.toml"), "name = \"mypack\"\n# edited\n")
	fpGit(t, clone, "commit", "-q", "-am", "change")
	if o := run("codex"); o.configFastPathOutcome() != "miss" {
		t.Fatalf("a new commit on the clone's branch outcome=%s, want miss", o.configFastPathOutcome())
	}
	if o := run("claude"); o.configFastPathOutcome() != "miss" {
		t.Fatalf("a changed config outcome=%s, want miss", o.configFastPathOutcome())
	}
}
