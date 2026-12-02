package paths

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseGitFileDir(t *testing.T) {
	cases := []struct {
		name    string
		content string
		ws      string
		want    string
		ok      bool
	}{
		{"absolute", "gitdir: /home/u/code/repo/.git/worktrees/slug\n", "/home/u/wt", "/home/u/code/repo/.git/worktrees/slug", true},
		{"relative", "gitdir: ../repo/.git/worktrees/slug\r\n", "/home/u/worktrees/slug", "/home/u/worktrees/repo/.git/worktrees/slug", true},
		{"extra whitespace", "gitdir:   /srv/repo/.git/worktrees/a  \nsecond line\n", "/x", "/srv/repo/.git/worktrees/a", true},
		{"missing prefix", "/home/u/code/repo/.git/worktrees/slug\n", "/home/u/wt", "", false},
		{"empty target", "gitdir:   \n", "/home/u/wt", "", false},
		{"relative without ws", "gitdir: ../repo/.git/worktrees/a\n", "", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := ParseGitFileDir([]byte(tc.content), tc.ws)
			if ok != tc.ok || got != tc.want {
				t.Errorf("ParseGitFileDir(%q, %q) = (%q, %v), want (%q, %v)", tc.content, tc.ws, got, ok, tc.want, tc.ok)
			}
		})
	}
}

func TestResolveWorktreeCommonDir(t *testing.T) {
	got, ok := ResolveWorktreeCommonDir("/home/u/code/repo/.git/worktrees/slug", []byte("../..\n"))
	if !ok || got != "/home/u/code/repo/.git" {
		t.Fatalf("ResolveWorktreeCommonDir relative = (%q, %v), want (/home/u/code/repo/.git, true)", got, ok)
	}
	got, ok = ResolveWorktreeCommonDir("/home/u/code/repo/.git/worktrees/slug", []byte("/srv/shared.git\n"))
	if !ok || got != "/srv/shared.git" {
		t.Fatalf("ResolveWorktreeCommonDir abs = (%q, %v), want (/srv/shared.git, true)", got, ok)
	}
	if _, ok := ResolveWorktreeCommonDir("/x", []byte("  \n")); ok {
		t.Error("expected empty commondir to fail")
	}
}

func TestContainerPathCollidesReserved(t *testing.T) {
	cases := []struct {
		path    string
		collide bool
	}{
		{"/home/u/.herdr/worktrees/repo/slug", false},
		{"/Users/matt/.herdr/worktrees/repo/slug", false},
		{"/srv/worktrees/slug", false},
		{"/workspace", true},
		{"/workspace/sub", true},
		{"/home/agent", true},
		{"/home/agent/proj", true},
		{"/home", true}, // contains /home/agent
		{"/opt", true},  // contains /opt/yolo-jail
		{"/opt/yolo-jail/x", true},
		{"/tmp/wt", true},
		{"/var/folders/ab/wt", true},
		{"/etc/foo", true},
		{"/usr/local/wt", true},
		{"/bin/wt", true},
		{"/lib/wt", true},
		{"/run/wt", true},
		{"/proc/1", true},
		{"/sys/fs", true},
		{"/dev/shm/wt", true},
		{"/", true},
		{"relative/path", true},
		{"", true},
	}
	for _, tc := range cases {
		if got := ContainerPathCollidesReserved(tc.path); got != tc.collide {
			t.Errorf("ContainerPathCollidesReserved(%q) = %v, want %v", tc.path, got, tc.collide)
		}
	}
}

func TestDiscoverLinkedWorktreeGit(t *testing.T) {
	// Resolve TempDir symlinks so macOS /var -> /private/var matches resolved paths.
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	fakeHome := filepath.Join(base, "home")
	if err := os.MkdirAll(fakeHome, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", fakeHome)

	// Main repo at fakeHome/code/repo/.git, linked worktree at fakeHome/.herdr/worktrees/repo/slug.
	commonDir := filepath.Join(fakeHome, "code", "repo", ".git")
	gitDir := filepath.Join(commonDir, "worktrees", "slug")
	wtDir := filepath.Join(fakeHome, ".herdr", "worktrees", "repo", "slug")
	for _, d := range []string{gitDir, wtDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(wtDir, ".git"), []byte("gitdir: "+gitDir+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gitDir, "commondir"), []byte("../..\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gitDir, "gitdir"), []byte(filepath.Join(wtDir, ".git")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	got := DiscoverLinkedWorktreeGit(wtDir)
	if got == nil {
		t.Fatal("DiscoverLinkedWorktreeGit returned nil for a valid linked worktree")
	}
	if got.CommonDir != commonDir {
		t.Errorf("CommonDir = %q, want %q", got.CommonDir, commonDir)
	}
	if got.GitDir != gitDir {
		t.Errorf("GitDir = %q, want %q", got.GitDir, gitDir)
	}
	if got.CheckoutHostPath != wtDir {
		t.Errorf("CheckoutHostPath = %q, want %q", got.CheckoutHostPath, wtDir)
	}
	if got.ScopeBreach != nil {
		t.Errorf("unexpected ScopeBreach: %v", got.ScopeBreach)
	}

	// Plain repo (where .git is a directory) returns nil.
	mainRepo := filepath.Join(fakeHome, "code", "repo")
	if got := DiscoverLinkedWorktreeGit(mainRepo); got != nil {
		t.Errorf("main repo returned %+v, want nil", got)
	}

	// Linked worktree whose common .git is inside ~/.config/yolo-jail triggers ScopeBreach.
	cfgCommon := filepath.Join(fakeHome, ".config", "yolo-jail", "secret-repo", ".git")
	cfgGitDir := filepath.Join(cfgCommon, "worktrees", "slug")
	cfgWT := filepath.Join(fakeHome, "wt-bad")
	for _, d := range []string{cfgGitDir, cfgWT} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(cfgWT, ".git"), []byte("gitdir: "+cfgGitDir+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgGitDir, "commondir"), []byte("../..\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	bad := DiscoverLinkedWorktreeGit(cfgWT)
	if bad == nil {
		t.Fatal("expected non-nil result with ScopeBreach for commonDir inside ~/.config/yolo-jail")
	}
	if bad.ScopeBreach == nil {
		t.Fatal("expected ScopeBreach != nil for commonDir inside ~/.config/yolo-jail")
	}
}
