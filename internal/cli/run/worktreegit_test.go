package run

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

func TestPlanWorktreeGitMounts(t *testing.T) {
	t.Run("non-colliding checkout gets both commonDir and second-bind guard", func(t *testing.T) {
		ws := "/home/u/.herdr/worktrees/repo/slug"
		wt := &paths.LinkedWorktreeGit{
			CommonDir:        "/home/u/code/repo/.git",
			GitDir:           "/home/u/code/repo/.git/worktrees/slug",
			CheckoutHostPath: ws,
		}
		got := planWorktreeGitMounts(ws, wt)
		if got.refusedWarning != "" {
			t.Fatalf("unexpected refusal warning: %s", got.refusedWarning)
		}
		if got.commonDir != wt.CommonDir {
			t.Errorf("commonDir = %q, want %q", got.commonDir, wt.CommonDir)
		}
		if got.checkoutBindSrc != ws || got.checkoutBindDest != ws {
			t.Errorf("checkout bind = %q:%q, want %q:%q", got.checkoutBindSrc, got.checkoutBindDest, ws, ws)
		}
	})

	t.Run("colliding checkout skips second-bind guard", func(t *testing.T) {
		ws := "/tmp/herdr/worktrees/repo/slug"
		wt := &paths.LinkedWorktreeGit{
			CommonDir:        "/home/u/code/repo/.git",
			GitDir:           "/home/u/code/repo/.git/worktrees/slug",
			CheckoutHostPath: ws,
		}
		got := planWorktreeGitMounts(ws, wt)
		if got.commonDir != wt.CommonDir {
			t.Errorf("commonDir = %q, want %q", got.commonDir, wt.CommonDir)
		}
		if got.checkoutBindDest != "" {
			t.Errorf("expected colliding /tmp checkout to skip second bind, got %q", got.checkoutBindDest)
		}
	})

	t.Run("credential boundary breach refuses mount with actionable warning", func(t *testing.T) {
		wt := &paths.LinkedWorktreeGit{
			CommonDir: "/home/u/.config/yolo-jail/repo/.git",
			ScopeBreach: &paths.ScopeBreach{
				Workspace: "/home/u/.config/yolo-jail/repo/.git",
				Root:      "/home/u/.config/yolo-jail",
				Kind:      paths.RootUserConfigDir,
				Relation:  paths.ScopeInsideRoot,
			},
		}
		got := planWorktreeGitMounts("/home/u/wt", wt)
		if got.commonDir != "" || got.checkoutBindDest != "" {
			t.Errorf("expected no mounts on scope breach, got %+v", got)
		}
		for _, want := range []string{"refusing to mount common .git directory", "yolo host", "$YOLO_DURABLE_DIR"} {
			if !strings.Contains(got.refusedWarning, want) {
				t.Errorf("refusedWarning = %q, want substring %q", got.refusedWarning, want)
			}
		}
	})
}

// TestAssembleRunCmdMountsLinkedWorktreeCommonGit is the call-site pin for HR-D12 in
// container jails: a linked worktree workspace mounts its outside common .git directory
// read-write and discloses it on stderr; a sealed build mounts nothing; a credential-
// boundary breach refuses the mount and prints Option B's actionable warning.
func TestAssembleRunCmdMountsLinkedWorktreeCommonGit(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(base, "home")
	commonDir := filepath.Join(home, "code", "repo", ".git")
	gitDir := filepath.Join(commonDir, "worktrees", "slug")
	ws := filepath.Join(home, ".herdr", "worktrees", "repo", "slug")
	for _, d := range []string{gitDir, ws} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(ws, ".git"), []byte("gitdir: "+gitDir+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gitDir, "commondir"), []byte("../..\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gitDir, "gitdir"), []byte(filepath.Join(ws, ".git")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	t.Setenv("HOME", home)
	emptyLoopholeDirs(t)

	runAssemble := func(workspace string, sealed bool) ([]string, string) {
		var stderr bytes.Buffer
		o := goldenOptions(workspace, home)
		o.Stderr = &stderr
		sec := jsonx.NewOrderedMap()
		sec.Set("blocked_tools", []any{})
		argv := o.assembleRunCmd(&assembleInput{
			cfg:          newConfig("agents", []any{"claude"}, "security", sec),
			rt:           "podman",
			cname:        "yolo-ws-abcd1234",
			imageRef:     goldenImageRef,
			jailPrefix:   goldenJailPrefix,
			packs:        claudePackFixture(t),
			agentsPath:   "/agents/yolo-ws-abcd1234",
			homeSkeleton: goldenHomeSkeleton,
			wsState:      filepath.Join(workspace, ".yolo", "home"),
			miseStore:    "/mise-store",
			yoloVersion:  "9.9.9-test",
			mountTargets: map[string]struct{}{},
			sealed:       sealed,
		})
		return argv, stderr.String()
	}

	argv, out := runAssemble(ws, false)
	wantMount := commonDir + ":" + commonDir
	if !slices.Contains(argv, wantMount) {
		t.Errorf("container argv missing common .git mount %q:\n%q", wantMount, argv)
	}
	if !strings.Contains(out, "git worktree: mounted common .git directory "+commonDir+" read-write") {
		t.Errorf("stderr missing disclosure for common .git mount:\n%s", out)
	}

	// Sealed build mounts nothing outside the workspace.
	sealedArgv, _ := runAssemble(ws, true)
	if slices.Contains(sealedArgv, wantMount) {
		t.Errorf("sealed build must not mount outside common .git directory %q", wantMount)
	}

	// Credential-boundary breach refuses the mount and prints Option B's warning.
	badCommon := filepath.Join(home, ".config", "yolo-jail", "repo", ".git")
	badGitDir := filepath.Join(badCommon, "worktrees", "slug")
	badWS := filepath.Join(home, "wt-breach")
	for _, d := range []string{badGitDir, badWS} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(badWS, ".git"), []byte("gitdir: "+badGitDir+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(badGitDir, "commondir"), []byte("../..\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	breachArgv, breachOut := runAssemble(badWS, false)
	if slices.Contains(breachArgv, badCommon+":"+badCommon) {
		t.Errorf("credential-boundary common .git must not be mounted")
	}
	if !strings.Contains(breachOut, "yolo host") || !strings.Contains(breachOut, "$YOLO_DURABLE_DIR") {
		t.Errorf("expected actionable warning naming yolo host and $YOLO_DURABLE_DIR, got:\n%s", breachOut)
	}
}
