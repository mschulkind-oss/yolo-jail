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

// A selected pack whose local source is gone or whose present manifest is unreadable declares
// nothing for broker approvals, so the approval hook still sees git as selected with its live
// authority (ID-14 / OQ-BSR1). A pack shadowing a shipped pack name with an unreadable manifest
// still makes every source unknown. The skipped pack is named on stderr.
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
	if err != nil || len(diagnostics) != 0 {
		t.Fatalf("an unreadable unrelated pack made the selection incomplete: %v %q", err, diagnostics)
	}
	if git := storeForSource(stores, "git"); git == nil || git.ApprovalStatus != "selected" || git.Revalidate == nil {
		t.Fatalf("an unreadable unrelated pack made git unselected or deny-only: %+v", git)
	}

	// An unreadable pack shadowing a shipped pack name still fails closed and names the cause.
	writeApprovePackFile(t, filepath.Join(home, ".config", "yolo-jail", "config.toml"),
		"packs = ['git', 'src/github']\n[pack_sources]\nsrc = '"+root+"'\n")
	if err := os.MkdirAll(filepath.Join(root, "github"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeApprovePackFile(t, filepath.Join(root, "github", "pack.toml"), "this is [not toml")
	stores, diagnostics, err = approvalStores()
	if err != nil || len(diagnostics) == 0 || !strings.HasPrefix(diagnostics[0], "INCOMPLETE:") {
		t.Fatalf("an unreadable shadowing pack did not make the selection incomplete: %v %q", err, diagnostics)
	}
	// Failing closed still says what failed: the pack by name, and its own error.
	if !strings.Contains(diagnostics[0], "pack src/github:") || !strings.Contains(diagnostics[0], "pack.toml") {
		t.Fatalf("the incomplete-selection diagnostic does not name the failing pack and its error: %q", diagnostics[0])
	}
	if git := storeForSource(stores, "git"); git == nil || git.ApprovalStatus != "unknown" || git.Revalidate != nil {
		t.Fatalf("an unreadable shadowing pack left git with live authority: %+v", git)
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

// A non-official pack with a valid pack.toml whose loophole declarations cannot be read (a
// missing loophole directory producing a refusal, or a broken loophole.toml producing a warning)
// is skipped with a NOTE on stderr rather than making git selection unknown (BSR-D4).
func TestApprovalStoresKeepGitSelectedWhenUnrelatedPackHasUnreadableLoopholes(t *testing.T) {
	for _, tc := range []struct {
		name         string
		loopholeFrom string
		loopholeTOML string
		wantDetail   string
	}{
		{
			name:         "missing loophole directory",
			loopholeFrom: "loopholes/missing",
			wantDetail:   "is not a directory",
		},
		{
			name:         "unparseable loophole.toml",
			loopholeFrom: "loopholes/bad",
			loopholeTOML: "this is [not toml",
			wantDetail:   "loophole.toml",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("XDG_CONFIG_HOME", "")
			t.Setenv("YOLO_USER_LAYER", "")
			t.Cleanup(packload.ReleaseEmbedded)
			t.Cleanup(func() { config.EnableMissingPackFetch(nil) })

			root := filepath.Join(home, "src")
			packDir := filepath.Join(root, "broken-loop")
			writeApprovePackFile(t, filepath.Join(packDir, "pack.toml"),
				"name = \"broken-loop\"\n\n[[loophole]]\nfrom = \""+tc.loopholeFrom+"\"\n")
			if tc.loopholeTOML != "" {
				writeApprovePackFile(t, filepath.Join(packDir, tc.loopholeFrom, "loophole.toml"), tc.loopholeTOML)
			}
			writeApprovePackFile(t, filepath.Join(home, ".config", "yolo-jail", "config.toml"),
				"packs = ['git', 'src/broken-loop']\n[pack_sources]\nsrc = '"+root+"'\n")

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
				t.Fatalf("unreadable loophole declarations made git unselected or deny-only: %+v", git)
			}
			out := stderrBuf.String()
			if !strings.Contains(out, "NOTE:") || !strings.Contains(out, "src/broken-loop") || !strings.Contains(out, tc.wantDetail) {
				t.Fatalf("expected stderr NOTE naming src/broken-loop and %q, got:\n%s", tc.wantDetail, out)
			}
		})
	}
}
