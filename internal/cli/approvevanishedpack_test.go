package cli

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/testsupport"
)

// A selected pack whose local source is gone declares nothing, so the approval hook still sees
// git as selected with its live authority (2026-11-24: "selection unknown" cost `yolo approve`
// the git broker's revalidator over a removed `tillr`). An unreadable manifest, which could
// declare anything, still makes every source unknown. The skipped pack is named on stderr.
func TestApprovalStoresKeepGitSelectedWhenAnUnrelatedPackVanished(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("YOLO_USER_LAYER", "")
	t.Cleanup(packload.ReleaseEmbedded)
	root := filepath.Join(home, "src")
	writeApprovePackFile(t, filepath.Join(home, ".config", "yolo-jail", "config.toml"),
		"packs = ['git', 'src/gone']\n[pack_sources]\nsrc = '"+root+"'\n")

	stores, diagnostics, err := approvalStores()
	if err != nil || len(diagnostics) != 0 {
		t.Fatalf("approvalStores: %v %q", err, diagnostics)
	}
	git := storeForSource(stores, "git")
	if git == nil || git.ApprovalStatus != "selected" || git.Revalidate == nil {
		t.Fatalf("a vanished unrelated pack made git unselected or deny-only: %+v", git)
	}

	if err := os.MkdirAll(filepath.Join(root, "gone"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeApprovePackFile(t, filepath.Join(root, "gone", "pack.toml"), "this is [not toml")
	stores, diagnostics, err = approvalStores()
	if err != nil || len(diagnostics) == 0 || !strings.HasPrefix(diagnostics[0], "INCOMPLETE:") {
		t.Fatalf("an unreadable pack did not make the selection incomplete: %v %q", err, diagnostics)
	}
	// Failing closed still says what failed: the pack by name, and its own error.
	if !strings.Contains(diagnostics[0], "pack src/gone:") || !strings.Contains(diagnostics[0], "pack.toml") {
		t.Fatalf("the incomplete-selection diagnostic does not name the failing pack and its error: %q", diagnostics[0])
	}
	if git := storeForSource(stores, "git"); git == nil || git.ApprovalStatus != "unknown" || git.Revalidate != nil {
		t.Fatalf("an unreadable pack left git with live authority: %+v", git)
	}
}

// `yolo approve` fetches a selected pack the pack store lacks (the fetch a launch makes), then
// sees git selected with its live authority; here the fetch is a real one against a real remote.
func TestApprovalStoresFetchAMissingPackAndKeepGitSelected(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("YOLO_USER_LAYER", "")
	t.Setenv("YOLO_VERSION", "")
	t.Cleanup(packload.ReleaseEmbedded)
	t.Cleanup(func() { config.EnableMissingPackFetch(nil) })
	remote := filepath.Join(home, "remote.git-src")
	writeApprovePackFile(t, filepath.Join(remote, "pack", "pack.json"), `{"name":"pack"}`)
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"add", "-A"},
		{"-c", "user.name=t", "-c", "user.email=t@e", "commit", "-qm", "init"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = remote
		cmd.Env = testsupport.HermeticGitEnv(packsrc.CleanGitEnv(os.Environ()))
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Skipf("git %v: %v\n%s", args, err, out)
		}
	}
	writeApprovePackFile(t, filepath.Join(home, ".config", "yolo-jail", "config.toml"),
		"packs = ['git', 'rem/pack']\n[pack_sources.rem]\ngit = 'file://"+remote+"'\nref = 'main'\n")

	stores, diagnostics, err := approvalStores()
	if err != nil || len(diagnostics) != 0 {
		t.Fatalf("approvalStores: %v %q", err, diagnostics)
	}
	if git := storeForSource(stores, "git"); git == nil || git.ApprovalStatus != "selected" || git.Revalidate == nil {
		t.Fatalf("a missing pack, fetched, left git without live authority: %+v", git)
	}
	if !config.MissingPackFetchEnabled() {
		t.Fatal("yolo approve did not enable the fetch of a missing pack")
	}
}

// An unrelated fetched pack whose pinned commit is in the mirror but not checked out in the
// pack store (packsrc.ErrNotCheckedOut) must not turn git into `selection unknown` (exit 6)
// when the inline fetch cannot check it out; it is skipped with `yolo pack install` named.
func TestApprovalStoresKeepGitSelectedWhenFetchedPackCommitNotCheckedOut(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("YOLO_USER_LAYER", "")
	t.Setenv("YOLO_VERSION", "")
	t.Cleanup(packload.ReleaseEmbedded)
	t.Cleanup(func() { config.EnableMissingPackFetch(nil) })

	remote := filepath.Join(home, "tillr-remote")
	writeApprovePackFile(t, filepath.Join(remote, "tillr", "pack.json"), `{"name":"tillr"}`)
	runGit := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = remote
		cmd.Env = testsupport.HermeticGitEnv(packsrc.CleanGitEnv(os.Environ()))
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	runGit("init", "-q", "-b", "main")
	runGit("add", "-A")
	runGit("-c", "user.name=t", "-c", "user.email=t@e", "commit", "-qm", "init")
	commit := runGit("rev-parse", "HEAD")

	addr, err := packsrc.Parse("git+file://" + remote + "//tillr?ref=" + commit)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(addr.Repo))
	mirrorDir := filepath.Join(paths.PacksDir(), "mirrors", "tillr-remote-"+hex.EncodeToString(sum[:6]))
	if err := os.MkdirAll(filepath.Dir(mirrorDir), 0o700); err != nil {
		t.Fatal(err)
	}
	runGit("clone", "--mirror", "--quiet", remote, mirrorDir)
	// Block trees/ creation so inline fetch fails to check out, exercising the skip path.
	if err := os.WriteFile(filepath.Join(paths.PacksDir(), "trees"), []byte("block"), 0o600); err != nil {
		t.Fatal(err)
	}

	writeApprovePackFile(t, filepath.Join(home, ".config", "yolo-jail", "config.toml"),
		"packs = ['git', 'rem/tillr']\n[pack_sources.rem]\ngit = 'file://"+remote+"'\nref = '"+commit+"'\n")

	oldStderr := os.Stderr
	rPipe, wPipe, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stderr = wPipe
	defer func() { os.Stderr = oldStderr }()

	stores, diagnostics, err := approvalStores()
	_ = wPipe.Close()
	var stderrBuf bytes.Buffer
	_, _ = stderrBuf.ReadFrom(rPipe)
	_ = rPipe.Close()

	if err != nil || len(diagnostics) != 0 {
		t.Fatalf("approvalStores: err=%v diagnostics=%q", err, diagnostics)
	}
	git := storeForSource(stores, "git")
	if git == nil || git.ApprovalStatus != "selected" || git.Revalidate == nil {
		t.Fatalf("unchecked-out fetched pack made git unselected or deny-only: %+v", git)
	}
	if !strings.Contains(stderrBuf.String(), "yolo pack install") || !strings.Contains(stderrBuf.String(), "not checked out in the pack store") {
		t.Fatalf("expected stderr note naming ErrNotCheckedOut and yolo pack install, got:\n%s", stderrBuf.String())
	}
}
