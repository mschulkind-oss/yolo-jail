package packworktree

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

var (
	oldTime = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	newTime = time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
)

// fixtureWorkspace builds a git-shaped workspace directory: .git/worktrees exists, so the
// registrations are readable, and .claude/worktrees holds the given child directories.
func fixtureWorkspace(t *testing.T, children ...string) string {
	t.Helper()
	ws := t.TempDir()
	if err := os.MkdirAll(filepath.Join(ws, ".git", "worktrees"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, c := range children {
		writeFile(t, filepath.Join(ws, ".claude", "worktrees", c, "f.txt"), 100)
	}
	return ws
}

func writeFile(t *testing.T, path string, size int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, make([]byte, size), 0o644); err != nil {
		t.Fatal(err)
	}
}

func claudeRoot() []ResolvedRoot {
	return []ResolvedRoot{{Path: ".claude/worktrees", Pattern: "agent-*", Label: "Claude agent worktrees", Packs: []string{"claude"}}}
}

// frozenNow is a clock that never advances, so no budget can expire during a test.
func frozenNow() time.Time { return newTime }

func TestScanWorkspaceMeasuresMatchedChildrenOnly(t *testing.T) {
	ws := fixtureWorkspace(t, "agent-a", "agent-b")
	writeFile(t, filepath.Join(ws, ".claude", "worktrees", "keepme", "big.bin"), 5000)
	writeFile(t, filepath.Join(ws, ".claude", "worktrees", "agent-b", "more.txt"), 50)

	got := ScanWorkspace(ws, claudeRoot(), 0, frozenNow)
	if len(got) != 1 {
		t.Fatalf("got %d scans, want 1", len(got))
	}
	s := got[0]
	if s.Bytes != 250 {
		t.Fatalf("Bytes = %d, want 250 (matched children only, not the 5000-byte sibling)", s.Bytes)
	}
	if len(s.Children) != 2 {
		t.Fatalf("Children = %+v, want the two agent-* directories", s.Children)
	}
	for _, c := range s.Children {
		if c.Name == "keepme" {
			t.Fatal("non-matching sibling listed as a child")
		}
	}
}

func TestScanWorkspaceAbsentRootIsAbsent(t *testing.T) {
	ws := t.TempDir()
	got := ScanWorkspace(ws, claudeRoot(), 0, frozenNow)
	if !got[0].Absent || got[0].Refusal != "" || got[0].Err != "" {
		t.Fatalf("absent root scan = %+v, want Absent only", got[0])
	}
}

func TestScanWorkspaceRefusesSymlinkedRoot(t *testing.T) {
	ws := t.TempDir()
	outside := t.TempDir()
	writeFile(t, filepath.Join(outside, "worktrees", "agent-x", "f.txt"), 999)
	if err := os.MkdirAll(filepath.Join(ws, ".git", "worktrees"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(ws, ".claude")); err != nil {
		t.Fatal(err)
	}
	s := ScanWorkspace(ws, claudeRoot(), 0, frozenNow)[0]
	if s.Refusal == "" {
		t.Fatalf("symlinked .claude was not refused: %+v", s)
	}
	if s.Bytes != 0 || len(s.Children) != 0 {
		t.Fatalf("a refused root must not measure anything: %+v", s)
	}
}

func TestScanWorkspaceRefusesSymlinkedChild(t *testing.T) {
	ws := fixtureWorkspace(t, "agent-real")
	outside := t.TempDir()
	writeFile(t, filepath.Join(outside, "huge.bin"), 70000)
	if err := os.Symlink(outside, filepath.Join(ws, ".claude", "worktrees", "agent-link")); err != nil {
		t.Fatal(err)
	}
	s := ScanWorkspace(ws, claudeRoot(), 0, frozenNow)[0]
	if s.Refused != 1 {
		t.Fatalf("Refused = %d, want 1 for the agent-link symlink", s.Refused)
	}
	if s.Bytes != 100 {
		t.Fatalf("Bytes = %d, want 100: the symlink's target must never be followed", s.Bytes)
	}
	for _, c := range s.Children {
		if c.Name == "agent-link" {
			t.Fatal("symlinked child listed as a measured worktree")
		}
	}
}

func TestScanWorkspaceNonGitWorkspace(t *testing.T) {
	ws := t.TempDir()
	writeFile(t, filepath.Join(ws, ".claude", "worktrees", "agent-a", "f.txt"), 42)
	s := ScanWorkspace(ws, claudeRoot(), 0, frozenNow)[0]
	if !s.NotGit {
		t.Fatal("a workspace with no .git was not marked NotGit")
	}
	if s.Bytes != 42 || len(s.Children) != 1 || s.Children[0].Registered {
		t.Fatalf("non-git scan = %+v, want one unregistered child measured", s)
	}
}

func TestScanWorkspaceReadsRegistrationsWithoutGit(t *testing.T) {
	ws := fixtureWorkspace(t, "agent-a", "agent-b")
	admin := filepath.Join(ws, ".git", "worktrees", "agent-a")
	writeFile(t, filepath.Join(admin, "HEAD"), 0)
	if err := os.WriteFile(filepath.Join(admin, "gitdir"), []byte(filepath.Join(ws, ".claude", "worktrees", "agent-a", ".git")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(filepath.Join(admin, "HEAD"), oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	s := ScanWorkspace(ws, claudeRoot(), 0, frozenNow)[0]
	if s.NotGit {
		t.Fatal("a workspace with .git/worktrees was marked NotGit")
	}
	if len(s.Children) != 2 {
		t.Fatalf("Children = %+v", s.Children)
	}
	oldest := s.Children[0]
	if oldest.Name != "agent-a" || !oldest.Registered || !oldest.LastActive.Equal(oldTime) {
		t.Fatalf("oldest child = %+v, want registered agent-a at the HEAD mtime", oldest)
	}
	if s.Children[1].Registered {
		t.Fatal("agent-b has no registration but was marked Registered")
	}
}

func TestScanWorkspaceMapsContainerPathsToHost(t *testing.T) {
	ws := fixtureWorkspace(t, "agent-a")
	admin := filepath.Join(ws, ".git", "worktrees", "agent-a")
	writeFile(t, filepath.Join(admin, "HEAD"), 0)
	if err := os.Chtimes(filepath.Join(admin, "HEAD"), oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	// The jail spells the worktree /workspace/...; the host scan must still match it.
	if err := os.WriteFile(filepath.Join(admin, "gitdir"), []byte("/workspace/.claude/worktrees/agent-a/.git\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := ScanWorkspace(ws, claudeRoot(), 0, frozenNow)[0]
	if len(s.Children) != 1 || !s.Children[0].Registered {
		t.Fatalf("container-spelled registration did not match its host directory: %+v", s.Children)
	}
}

func TestScanWorkspaceBudgetMarksPartial(t *testing.T) {
	ws := fixtureWorkspace(t, "agent-a")
	// A clock that advances a second per reading makes any budget expire on the first entry.
	tick := newTime
	clock := func() time.Time { tick = tick.Add(time.Second); return tick }
	s := ScanWorkspace(ws, claudeRoot(), time.Millisecond, clock)[0]
	if !s.Partial {
		t.Fatalf("an exhausted budget did not mark the scan Partial: %+v", s)
	}
}

// A registration whose admin entry has neither HEAD nor index has no activity time. The child
// must keep its directory mtime rather than the zero time, which would age it 106751 days.
func TestScanWorkspaceRegistrationWithoutAdminTimeKeepsDirMtime(t *testing.T) {
	ws, err := filepath.EvalSymlinks(fixtureWorkspace(t, "agent-a"))
	if err != nil {
		t.Fatal(err)
	}
	admin := filepath.Join(ws, ".git", "worktrees", "w1")
	if err := os.MkdirAll(admin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(admin, "gitdir"),
		[]byte(filepath.Join(ws, ".claude", "worktrees", "agent-a", ".git")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	child := filepath.Join(ws, ".claude", "worktrees", "agent-a")
	if err := os.Chtimes(child, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	scans := ScanWorkspace(ws, claudeRoot(), 0, frozenNow)
	if len(scans) != 1 || len(scans[0].Children) != 1 {
		t.Fatalf("scans = %+v, want one matched child", scans)
	}
	c := scans[0].Children[0]
	if !c.Registered {
		t.Fatalf("child %+v, want registered", c)
	}
	if c.LastActive.IsZero() || !c.LastActive.Equal(oldTime) {
		t.Fatalf("LastActive = %v, want the directory mtime %v (never the zero time)", c.LastActive, oldTime)
	}
}
