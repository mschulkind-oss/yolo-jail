package run

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/unifiedhome"
)

// sessionSetPacks is the claude pack declaring `projects` as its session child (UHP-D33).
func sessionSetPacks(t *testing.T) []*packload.Pack {
	t.Helper()
	packs := packsFixture(t, "claude")
	for _, p := range packs {
		if p != nil && p.Decl != nil {
			p.Decl.SessionPathsDecls = append(p.Decl.SessionPathsDecls, packdecl.SessionPaths{Dir: ".claude", Paths: []string{"projects"}})
		}
	}
	return packs
}

func joinSet(t *testing.T, name string) {
	t.Helper()
	old := workspaceSetFor
	workspaceSetFor = func(string) (string, bool) { return name, true }
	t.Cleanup(func() { workspaceSetFor = old })
}

// TestAGuestMemberComposesItsSessionsToTheSetStore (UHP-D33): a guest launch in a set moves the
// workspace's unified sessions and its own into the set's store, links `projects` there, and keeps
// settings in the unified home; a second member then sees the first member's session.
func TestAGuestMemberComposesItsSessionsToTheSetStore(t *testing.T) {
	f := newUnifyFixture(t, "seatbelt-self")
	joinSet(t, "work")
	putUnify(t, f.o.homeDir(), ".claude/projects/-w/own.jsonl", "own")
	putUnify(t, paths.UnifiedHome(f.ws), ".claude/projects/-w/old.jsonl", "old")
	putUnify(t, f.o.homeDir(), ".claude/plugins/p.json", "plug")
	f.o.unifyHome(jsonx.NewOrderedMap(), f.o.homeDir(), sessionSetPacks(t), "macos-user")

	store := paths.WorkspaceSetStore("work")
	for rel, want := range map[string]string{".claude/projects/-w/own.jsonl": "own", ".claude/projects/-w/old.jsonl": "old"} {
		if got, err := os.ReadFile(filepath.Join(store, rel)); err != nil || string(got) != want {
			t.Errorf("set store %s = %q, %v; want %q", rel, got, err, want)
		}
	}
	link, err := os.Readlink(filepath.Join(f.o.homeDir(), ".claude/projects"))
	if err != nil || link != store+"/.claude/projects" {
		t.Errorf("projects links to %q (%v), want the set store", link, err)
	}
	if got, err := os.ReadFile(f.unified(".claude/plugins/p.json")); err != nil || string(got) != "plug" {
		t.Errorf("a non-session child must go to the unified home: %q, %v", got, err)
	}
	if _, err := os.Lstat(f.unified(".claude/projects")); err == nil {
		t.Error("the unified home still holds the session child")
	}
}

// TestTheSetDisclosureLinePrecedesTheMerge (UH-D12): the one-way-join line is said before the first
// move into the store, and not again once the workspace has joined.
func TestTheSetDisclosureLinePrecedesTheMerge(t *testing.T) {
	f := newUnifyFixture(t, "seatbelt-self")
	putUnify(t, f.o.homeDir(), ".claude/projects/-w/own.jsonl", "own")
	var events []string
	opts := unifiedhome.Options{Rename: func(oldDir int, old string, newDir int, new string) error {
		events = append(events, "move "+new)
		return legacyHomeRename(oldDir, old, newDir, new)
	}}
	own, err := paths.OpenWorkspaceHomeRoot(f.ws, f.o.homeDir())
	if err != nil {
		t.Fatal(err)
	}
	defer own.Close()
	f.o.openUnifiedHome()
	unified, err := f.o.openUnifiedHome()
	if err != nil {
		t.Fatal(err)
	}
	defer unified.Close()
	join := func() {
		_, err := joinWorkspaceSet(setJoin{
			Set: "work", Workspace: f.ws, Store: paths.WorkspaceSetStore("work"), Unified: unified, Own: own,
			Sessions: map[string][]string{".claude": {"projects"}}, SliceDir: func(d string) string { return d },
			FromSliceRoot: relativeHomeFromSlice(f.ws, f.o.homeDir()), Opts: opts,
			Say: func(format string, a ...any) {
				if strings.Contains(format, "%s") && len(a) == 1 {
					if s, ok := a[0].(string); ok && strings.Contains(s, "Joining is one way") {
						events = append(events, "disclosure")
					}
				}
			},
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	join()
	if len(events) < 2 || events[0] != "disclosure" || events[1] != "move projects" {
		t.Fatalf("events = %v, want the disclosure first and then the move", events)
	}
	events = nil
	putUnify(t, f.o.homeDir(), ".claude/projects2/x", "x")
	join()
	for _, e := range events {
		if e == "disclosure" {
			t.Errorf("a workspace that has joined is told again: %v", events)
		}
	}
}

// TestLaunchCallsJoinWorkspaceSet pins the call site no unit harness reaches: unifyHome calls
// joinWorkspaceSet exactly once, after composing the slice, and nothing else does.
func TestLaunchCallsJoinWorkspaceSet(t *testing.T) {
	if got := len(funcCalls(t, "unifyhome.go", "unifyHome")["joinWorkspaceSet"]); got != 1 {
		t.Fatalf("unifyHome calls joinWorkspaceSet %d times, want 1", got)
	}
	files, _ := filepath.Glob("*.go")
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") || name == "unifyhome.go" || name == "unifyset.go" {
			continue
		}
		b, _ := os.ReadFile(name)
		if strings.Contains(string(b), "joinWorkspaceSet(") {
			t.Errorf("%s calls joinWorkspaceSet; only unifyHome may", name)
		}
	}
}
