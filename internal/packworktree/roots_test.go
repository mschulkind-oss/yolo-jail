package packworktree

import (
	"reflect"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
)

func TestCollectRootsDeduplicatesAcrossPacks(t *testing.T) {
	claude := packdecl.WorktreeRoot{Path: ".claude/worktrees", Pattern: "agent-*", Label: "Claude agent worktrees"}
	packs := []PackRoots{
		{Pack: "matt", Roots: []packdecl.WorktreeRoot{claude}},
		{Pack: "claude", Roots: []packdecl.WorktreeRoot{claude, {Path: "tools/wt", Pattern: "w-*"}}},
	}
	got := CollectRoots(packs)
	want := []ResolvedRoot{
		{Path: ".claude/worktrees", Pattern: "agent-*", Label: "Claude agent worktrees", Packs: []string{"claude", "matt"}},
		{Path: "tools/wt", Pattern: "w-*", Label: "claude worktrees", Packs: []string{"claude"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("CollectRoots = %+v, want %+v", got, want)
	}
}

func TestCollectRootsIsOrderIndependent(t *testing.T) {
	a := PackRoots{Pack: "a", Roots: []packdecl.WorktreeRoot{{Path: "z", Pattern: "x-*"}, {Path: "b", Pattern: "y-*"}}}
	b := PackRoots{Pack: "b", Roots: []packdecl.WorktreeRoot{{Path: "b", Pattern: "y-*", Label: "B"}}}
	first := CollectRoots([]PackRoots{a, b})
	second := CollectRoots([]PackRoots{b, a})
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("order changed the result:\n%+v\n%+v", first, second)
	}
	if first[0].Path != "b" || first[1].Path != "z" {
		t.Fatalf("not sorted by path: %+v", first)
	}
}

func TestCollectRootsEmpty(t *testing.T) {
	if got := CollectRoots(nil); len(got) != 0 {
		t.Fatalf("CollectRoots(nil) = %+v, want none", got)
	}
}
