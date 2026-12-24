package cli

// patchedpatchbranchupdate_test.go pins `yolo pack update`'s lines for a PATCH BRANCH, which has no
// patch files to count (docs/reference/patched-forks.md §3.5).

import (
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
)

func TestPackUpdateNamesThePatchBranchThatMerges(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx := newPatchBranchAdvanceFixture(t)
	v11 := fx.commit(t, "v1.1.0", map[int]string{14: "fourteen"})
	tip := upstreamGit(t, fx.patchBranch, "rev-parse", "mine")
	rc, out, errw := packVerb(t, "update")
	if rc != 0 {
		t.Fatalf("update rc=%d\n%s\n%s", rc, out, errw)
	}
	want := "upstream v1.1.0 (" + shortSHA(v11) + ") merges the patch branch mine@" + shortSHA(tip)
	if !strings.Contains(out, want) || !strings.Contains(out, "cleanly — "+patchedNotBuilt) {
		t.Errorf("update does not say the patch branch merges (want %q):\n%s", want, out)
	}
	if strings.Contains(out, "0 patches") {
		t.Errorf("update counts patches for a patch branch:\n%s", out)
	}
}

// The walk's report names a good build's patch branch as what still runs, and names the merge base of a
// patch branch, not a series, on the first advance's fallback.
func TestTheWalkReportNamesAPatchBranchNotAPatchCount(t *testing.T) {
	f := packload.Fork{Pack: "forkpack", Bin: "tool"}
	series := &packsrc.Series{Base: strings.Repeat("a", 40),
		PatchBranch: &packsrc.SeriesPatchBranch{Ref: "mine", Commit: strings.Repeat("b", 40)}}
	rec := &packsrc.CheckRecord{Good: &packsrc.GoodBuild{Commit: strings.Repeat("c", 40), Tag: "v1.1.0",
		PatchBranch: "mine@bbbbbbbb"}}
	entry := packsrc.ListEntry{Commit: series.Base}
	for name, tc := range map[string]struct {
		walk   packsrc.WalkResult
		atBase bool
		want   string
	}{
		"conflict": {walk: packsrc.WalkResult{Fit: -1, Results: []packsrc.ReplayResult{
			{Entry: entry, Conflict: &packsrc.ReplayConflict{Member: "mine"}}}},
			want: "still running " + goodLabel(rec.Good) + " + patch branch mine@bbbbbbbb"},
		"at base": {walk: packsrc.WalkResult{Fit: 0, Results: []packsrc.ReplayResult{{Entry: entry, Clean: true}}},
			atBase: true, want: "the patch branch's merge base " + entry.Label()},
	} {
		out := strings.Join(walkReport(f, series, rec, tc.walk, tc.atBase), "\n")
		if !strings.Contains(out, tc.want) || strings.Contains(out, "0 patches") {
			t.Errorf("%s: want %q and no patch count:\n%s", name, tc.want, out)
		}
	}
}
