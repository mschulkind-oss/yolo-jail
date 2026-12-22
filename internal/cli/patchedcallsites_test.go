package cli

// patchedcallsites_test.go pins the production CALL SITES that carry a patch branch's tip into the
// build receipt (buildForkUnderLock's receipt.PatchBranch), into `yolo pack status`
// (patchedForkStatusLines' builtFromTipLine) and into the good-build lookup (newAdvance's series
// digest compare). Each fails when its call site is deleted, which a test of the callee alone would
// not. None runs git: the replay is substituted (forkReplayIntoSource) and the check record is
// written by hand.

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/capture"
	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/pidlock"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
)

const (
	callsitePatchBranch = "git+file:///nonexistent/yolo-test/probetool-patches?ref=mine"
	callsiteBase        = "89abcdef0123456789abcdef0123456789abcdef"
)

var (
	callsiteTipA = strings.Repeat("a", 40)
	callsiteTipB = strings.Repeat("b", 40)
)

// callsiteSeries is the series of the patch branch at tip, as the check record resolves it.
func callsiteSeries(f packload.Fork, tip string) *packsrc.Series {
	s := packsrc.UnresolvedPatchBranchSeries(f.PatchBranch, f.PatchBranchDir)
	s.PatchBranch.Commit, s.Base, s.Digest = tip, callsiteBase, packsrc.PatchBranchDigest(tip)
	return s
}

// callsiteBuiltFork is a patch-branch fork with one good build at tipA admitted by the real build act
// (replay and jail substituted) and a check record, written by hand, resolving the branch to tipA.
func callsiteBuiltFork(t *testing.T) (packload.Fork, *capture.Entry) {
	t.Helper()
	f := forkBuildHome(t)
	f.PatchBranch = callsitePatchBranch
	prev := forkReplayIntoSource
	forkReplayIntoSource = func(_ *packsrc.Store, _ forkBuild, dst string, _ time.Duration, _ sourceReplayOptions) (string, error) {
		if err := os.MkdirAll(dst, 0o755); err != nil {
			return "", err
		}
		return "treeoid", os.WriteFile(filepath.Join(dst, "Makefile"), []byte("install:\n"), 0o644)
	}
	t.Cleanup(func() { forkReplayIntoSource = prev })
	var seen run.Options
	inner := fakeCaptureJail(t, &seen, probetoolBuilt)
	withFakeCaptureJail(t, func(o run.Options) int {
		writeFile(t, filepath.Join(o.Workspace, forkToolchainLeaf), "image-identity-abc\n")
		return inner(o)
	})
	b := forkBuild{Fork: f, Commit: forkTestCommit, Platform: captureJailPlatform(), Series: callsiteSeries(f, callsiteTipA)}
	var out, errw bytes.Buffer
	entry, err := buildForkUnderLock(b, buildMode{lock: pidlock.NoWait}, &capture.Store{Dir: paths.CapturesDir()},
		richtext.Printer{W: &out}, &out, &errw, false)
	if err != nil || entry == nil {
		t.Fatalf("the build: %v\n%s\n%s", err, out.String(), errw.String())
	}
	good := &packsrc.GoodBuild{Commit: forkTestCommit, Series: b.Series.Digest, Recipe: b.recipe(),
		PatchBranch: b.Series.PatchBranch.Label(), Entry: entry.Key}
	writeCallsiteRecord(t, f, callsiteTipA, func(r *packsrc.CheckRecord) { r.Good = good })
	return f, entry
}

// writeCallsiteRecord writes f's check record with its patch branch resolved to tip, then edit.
func writeCallsiteRecord(t *testing.T, f packload.Fork, tip string, edit func(*packsrc.CheckRecord)) {
	t.Helper()
	err := patchedForkStore().WithCheckRecord(f.Key(), nil, func(r *packsrc.CheckRecord, _ error, _ func() error) (bool, error) {
		r.PatchBranch = &packsrc.PatchBranchResolved{Source: f.PatchBranch, Upstream: packsrc.CheckRepo(f.Source),
			Ref: "refs/heads/mine", Commit: tip, Base: callsiteBase}
		edit(r)
		return true, nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// A BUILD'S RECEIPT NAMES THE PATCH BRANCH COMMIT AND THE SERIES DIGEST it was built from, in the
// admitted entry's receipts file. Red with forkbuild.go's `receipt.PatchBranch = ...` deleted.
func TestAPatchBranchBuildReceiptRecordsThePatchBranchAndSeries(t *testing.T) {
	_, entry := callsiteBuiltFork(t)
	recs, err := entrypoint.ReadBuildReceipts(capture.ReceiptsPath(entry.Root))
	if err != nil || len(recs) != 1 {
		t.Fatalf("build receipts = %+v (%v)", recs, err)
	}
	if recs[0].PatchBranch != callsiteTipA {
		t.Errorf("the receipt's PatchBranch = %q, want the patch branch's commit %s", recs[0].PatchBranch, callsiteTipA)
	}
	if recs[0].Series != packsrc.PatchBranchDigest(callsiteTipA) {
		t.Errorf("the receipt's Series = %q, want %q", recs[0].Series, packsrc.PatchBranchDigest(callsiteTipA))
	}
}

// `yolo pack status` SAYS a good build predates the branch tip, and says nothing when they agree.
// Red with patchedfork.go's builtFromTipLine call deleted.
func TestPackStatusWarnsOnlyWhenTheGoodBuildPredatesTheBranchTip(t *testing.T) {
	f, _ := callsiteBuiltFork(t)
	const warning = "vs branch tip patch branch"
	status := func() string { return strings.Join(patchedForkStatusLines(f), "\n") }
	if s := status(); strings.Contains(s, warning) {
		t.Errorf("a good build at the tip drew the warning:\n%s", s)
	}
	writeCallsiteRecord(t, f, callsiteTipB, func(*packsrc.CheckRecord) {}) // the branch moved; the good build did not
	s := status()
	for _, w := range []string{"built from patch branch " + callsiteSeries(f, callsiteTipA).PatchBranch.Label(), warning} {
		if !strings.Contains(s, w) {
			t.Errorf("status lacks %q for a good build that predates the tip:\n%s", w, s)
		}
	}
}

// A MOVED SERIES DIGEST INVALIDATES THE GOOD BUILD: one whose recorded series differs from the series
// resolved now is not served, though its store entry is still found by the recipe it recorded, and it is
// served once they agree. Red with newAdvance's `Good.Series == a.series.Digest` compare dropped.
func TestAGoodBuildOfAnotherSeriesDigestIsNotServed(t *testing.T) {
	f, _ := callsiteBuiltFork(t)
	serves := func() bool {
		var o, e syncBuffer
		_, a := servingTreeOf(f, advanceOptions{platform: "linux/arm64", runtime: "podman", // the fake jail manifest's
			workspace: "/ws", out: &o, errw: &e, launch: true}, "", false)
		return a != nil && a.serving != nil
	}
	if !serves() {
		t.Fatal("the good build at the current series is not served")
	}
	writeCallsiteRecord(t, f, callsiteTipA, func(r *packsrc.CheckRecord) { r.Good.Series = packsrc.PatchBranchDigest(callsiteTipB) })
	if serves() {
		t.Error("a good build of another series digest was served as the current build")
	}
	writeCallsiteRecord(t, f, callsiteTipA, func(r *packsrc.CheckRecord) { r.Good.Series = packsrc.PatchBranchDigest(callsiteTipA) })
	if !serves() {
		t.Error("restoring the series digest did not serve the good build again")
	}
}
