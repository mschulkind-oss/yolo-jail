package macosuser

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
)

func TestWorktreeGitAllowInDenyDefaultProfile(t *testing.T) {
	base := testProfileParams()
	if strings.Contains(DenyDefaultProfile(base), WorktreeGitAllowID) {
		t.Fatal("profile without WorktreeGitDir must not contain worktree-git-allow")
	}

	p := base
	p.WorktreeGitDir = "/Users/Shared/code/repo/.git"
	sb := DenyDefaultProfile(p)
	block := profileBlock(sb, WorktreeGitAllowID)
	if block == "" {
		t.Fatalf("missing %s block in profile:\n%s", WorktreeGitAllowID, sb)
	}
	if !strings.Contains(block, "(allow file-read* file-write*\n    (subpath \"/Users/Shared/code/repo/.git\"))") {
		t.Errorf("worktree-git-allow block missing read-write subpath:\n%s", block)
	}
	for _, anc := range []string{"/Users/Shared/code/repo", "/Users/Shared/code", "/Users/Shared", "/Users"} {
		if !strings.Contains(sb, `(literal "`+anc+`")`) {
			t.Errorf("profile missing ancestor metadata literal %q", anc)
		}
	}
}

// TestBuildRunPlanGrantsLinkedWorktreeCommonGit is the call-site pin for HR-D12 on
// macos-user: a linked worktree workspace grants Seatbelt read-write access to its outside
// common .git directory, while a credential-boundary common .git directory is refused with
// Option B's warning.
func TestBuildRunPlanGrantsLinkedWorktreeCommonGit(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	fakeHome := filepath.Join(base, "home")
	commonDir := filepath.Join(fakeHome, "code", "repo", ".git")
	gitDir := filepath.Join(commonDir, "worktrees", "slug")
	ws := filepath.Join(fakeHome, "wt-ok")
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
	t.Setenv("HOME", fakeHome)

	plan := BuildRunPlan(ws, jsonx.NewOrderedMap(), nil, []string{"claude"},
		"/bin/yolo", "", HomeOverlay{}, HostContext{}, jsonx.NewOrderedMap(), nil, nil)
	if plan.WorktreeGitDir != commonDir {
		t.Errorf("plan.WorktreeGitDir = %q, want %q", plan.WorktreeGitDir, commonDir)
	}
	if plan.WorktreeGitRefusal != "" {
		t.Errorf("unexpected WorktreeGitRefusal: %s", plan.WorktreeGitRefusal)
	}
	if !strings.Contains(profileBlock(plan.Seatbelt, WorktreeGitAllowID), `(subpath `+sbplStr(commonDir)+`)`) {
		t.Errorf("Seatbelt profile missing worktree-git-allow for %q", commonDir)
	}

	// Credential-boundary breach refuses the allowance and sets WorktreeGitRefusal.
	badCommon := filepath.Join(fakeHome, ".config", "yolo-jail", "repo", ".git")
	badGitDir := filepath.Join(badCommon, "worktrees", "slug")
	badWS := filepath.Join(fakeHome, "wt-bad")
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
	badPlan := BuildRunPlan(badWS, jsonx.NewOrderedMap(), nil, []string{"claude"},
		"/bin/yolo", "", HomeOverlay{}, HostContext{}, jsonx.NewOrderedMap(), nil, nil)
	if badPlan.WorktreeGitDir != "" {
		t.Errorf("breaching worktree must not set WorktreeGitDir, got %q", badPlan.WorktreeGitDir)
	}
	if !strings.Contains(badPlan.WorktreeGitRefusal, "yolo host") || !strings.Contains(badPlan.WorktreeGitRefusal, "$YOLO_DURABLE_DIR") {
		t.Errorf("expected WorktreeGitRefusal naming yolo host and $YOLO_DURABLE_DIR, got %q", badPlan.WorktreeGitRefusal)
	}
	if strings.Contains(badPlan.Seatbelt, WorktreeGitAllowID) {
		t.Errorf("breaching worktree must not emit %s in Seatbelt", WorktreeGitAllowID)
	}
}
