package cli

// patchedbuiltfromtip_test.go pins `yolo pack status`'s "built from X vs branch tip Y" line
// (builtFromTipLine): said when the good build's series digest differs from the series read now.

import (
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
)

func TestBuiltFromTipLineNamesAGoodBuildThatPredatesTheTip(t *testing.T) {
	f := packload.Fork{Bin: "tool"}
	old := strings.Repeat("a", 40)
	tip := &packsrc.Series{Digest: strings.Repeat("b", 40)}

	// Patch series: both digests are named.
	line := builtFromTipLine(f, &packsrc.GoodBuild{Series: old}, tip)
	for _, w := range []string{"built from series " + shortSHA(old), "vs branch tip series " + tip.ShortDigest()} {
		if !strings.Contains(line, w) {
			t.Errorf("line lacks %q: %q", w, line)
		}
	}

	// Patch branch: both branch labels are named.
	pb := &packsrc.Series{Digest: tip.Digest, PatchBranch: &packsrc.SeriesPatchBranch{Repo: "r", Ref: "patch/x", Commit: strings.Repeat("b", 40)}}
	line = builtFromTipLine(f, &packsrc.GoodBuild{Series: old, PatchBranch: "patch/x@aaaaaaa"}, pb)
	for _, w := range []string{"built from patch branch patch/x@aaaaaaa", "vs branch tip patch branch " + pb.PatchBranch.Label()} {
		if !strings.Contains(line, w) {
			t.Errorf("line lacks %q: %q", w, line)
		}
	}
}

func TestBuiltFromTipLineIsSilentWhenTheyAgreeOrThereIsNothingToCompare(t *testing.T) {
	f := packload.Fork{Bin: "tool"}
	tip := &packsrc.Series{Digest: strings.Repeat("b", 40)}
	if l := builtFromTipLine(f, &packsrc.GoodBuild{Series: tip.Digest}, tip); l != "" {
		t.Errorf("agreeing digests said %q", l)
	}
	if l := builtFromTipLine(f, nil, tip); l != "" {
		t.Errorf("no good build said %q", l)
	}
	if l := builtFromTipLine(f, &packsrc.GoodBuild{Series: "x"}, &packsrc.Series{}); l != "" {
		t.Errorf("no series digest said %q", l)
	}
}
