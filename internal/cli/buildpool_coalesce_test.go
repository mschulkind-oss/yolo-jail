package cli

// buildpool_coalesce_test.go pins the production wiring of the launch-scoped CheckCoalescer
// (docs/design/fork-check-concurrency-plan.md, task t3): runBuildSlot's pool hands one coalescer
// through patchedAdvance into CheckPatched, so the patch-branch repository several patched
// extensions share is fetched once per launch, and not again within the same launch (LPC-D6).

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/capture"
	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/perf"
)

// sharedPatchTrees is two patched extensions whose patch branches are two branches, a and b, of ONE
// patch-branch repository: the case the coalescer exists for.
type sharedPatchTrees struct {
	*patchedFixture
	repo, trace string
	trees       []packload.Fork
	tips        map[string]string // branch name -> tip commit
}

func newSharedPatchTrees(t *testing.T) *sharedPatchTrees {
	t.Helper()
	fx := &sharedPatchTrees{patchedFixture: newPatchedFixture(t, ""), tips: map[string]string{}}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	fx.repo = filepath.Join(root, "branch")
	upstreamGit(t, root, "clone", "-q", fx.patchedFixture.repo, fx.repo)
	for name, edits := range map[string]map[int]string{"a": {10: "ten", 12: "twelve", 14: "fourteen"}, "b": {10: "ten", 12: "twelve", 20: "twenty"}} {
		upstreamGit(t, fx.repo, "checkout", "-q", "-B", name, fx.base)
		writeFile(t, filepath.Join(fx.repo, "f.txt"), lines30(edits))
		upstreamGit(t, fx.repo, "commit", "-qam", name)
		fx.tips[name] = upstreamGit(t, fx.repo, "rev-parse", "HEAD")
	}
	dir := filepath.Join(fx.packs, "treespack")
	var contribs []string
	for _, name := range []string{"a", "b"} {
		contribs = append(contribs, `{"kind":"files","into":".tool/ext/ext-`+name+`","source":"git+file://`+fx.patchedFixture.repo+`?ref=main",`+
			`"patch_branch":"git+file://`+fx.repo+`?ref=`+name+`","build":"true","produces":["f.txt"]}`)
	}
	writeFile(t, filepath.Join(dir, "pack.json"), `{"name":"treespack","contributes":[`+strings.Join(contribs, ",")+`]}`)
	writeFile(t, filepath.Join(fx.home, ".config", "yolo-jail", "config.jsonc"),
		`{"packs":[{"source":"file://`+dir+`","name":"treespack"}]}`)
	asLinuxTreeHost(t)
	var mu sync.Mutex
	withFakeCaptureJail(t, func(o run.Options) int {
		mu.Lock()
		defer mu.Unlock()
		data, err := os.ReadFile(filepath.Join(o.Workspace, forkSourceLeaf, "f.txt"))
		if err != nil {
			t.Errorf("the patched source is not in the build's src/: %v", err)
			return 1
		}
		writeFile(t, filepath.Join(o.Workspace, forkToolchainLeaf), "image-identity\n")
		out := filepath.Join(o.Workspace, captureOutLeaf)
		reserved := packdecl.TreeReservedDir(o.SealedTree)
		writeFile(t, filepath.Join(capture.TreeDir(out), filepath.FromSlash(reserved), "f.txt"), string(data))
		m := &capture.Manifest{Schema: capture.ManifestSchema, Home: "/home/agent", Platform: patchedTestPlatform,
			Surfaces: []string{".local"}, Excluded: capture.DefaultExcludes(), RefScan: capture.RefScanFull, Relocatable: true,
			Entries: []capture.ManifestEntry{
				{Path: ".local", Kind: capture.KindDir, Mode: "0755"},
				{Path: ".local/share", Kind: capture.KindDir, Mode: "0755"},
				{Path: packdecl.TreeReservedRoot, Kind: capture.KindDir, Mode: "0755"},
				{Path: reserved, Kind: capture.KindDir, Mode: "0755"},
				{Path: reserved + "/f.txt", Kind: capture.KindFile, Mode: "0644", Size: int64(len(data))},
			}}
		if err := capture.WriteManifest(out, m); err != nil {
			t.Error(err)
		}
		return 0
	})
	fx.trees = packload.PatchedTrees(selectConfiguredHostPacks().packs)
	if len(fx.trees) != 2 {
		t.Fatalf("the selection carries %d trees, want 2", len(fx.trees))
	}
	fx.trace = filepath.Join(t.TempDir(), "git-trace")
	t.Setenv("GIT_TRACE", fx.trace)
	return fx
}

// sharedFetches counts the fetches git ran against the shared patch-branch repository so far: each
// upload-pack the trace shows for it is one served transfer, and the one that CLONES its mirror (the
// first launch only) is not a fetch.
func (fx *sharedPatchTrees) sharedFetches(t *testing.T) int {
	t.Helper()
	data, err := os.ReadFile(fx.trace)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	n := 0
	for _, line := range strings.Split(string(data), "\n") {
		switch {
		case strings.Contains(line, "built-in: git upload-pack "+fx.repo):
			n++
		case strings.Contains(line, "built-in: git clone") && strings.Contains(line, fx.repo):
			n--
		}
	}
	return n
}

// launch runs one launch's slot for both trees, returning the deliveries and the perf events.
func (fx *sharedPatchTrees) launch(t *testing.T) (map[string]run.TreeDelivery, []perf.Event) {
	t.Helper()
	var mu sync.Mutex
	var events []perf.Event
	log := perf.New(nil, func(e perf.Event) { mu.Lock(); events = append(events, e); mu.Unlock() })
	req := run.TreeBuildRequest{Trees: fx.trees, Platform: patchedTestPlatform, Runtime: "podman", Workspace: t.TempDir(),
		Build: true, CopyRoot: filepath.Join(t.TempDir(), "trees.patched"), Interrupt: &run.ActInterrupt{}}
	_, got := runBuildSlot(run.BuildSlotRequest{Trees: &req, Perf: log}, io.Discard, false)
	return got, events
}

func TestRunBuildSlotFetchesASharedPatchBranchRepositoryOncePerLaunch(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx := newSharedPatchTrees(t)
	for launch := 1; launch <= 2; launch++ {
		got, events := fx.launch(t)
		if n := fx.sharedFetches(t); n != launch {
			t.Fatalf("launch %d: the shared patch-branch repository was fetched %d times, want %d (one per launch)", launch, n, launch)
		}
		for _, f := range fx.trees {
			if d := got[f.Key()]; d.Dir == "" {
				t.Fatalf("launch %d: %s was not delivered: %+v", launch, f.Key(), d)
			}
		}
		if starts, ends := phaseCount(events, "preparation.check", perf.KindStart), phaseCount(events, "preparation.check", perf.KindEnd); starts != 2 || ends != 2 {
			t.Fatalf("launch %d: preparation.check spans = %d starts, %d ends, want one pair per key (2): %+v", launch, starts, ends, events)
		}
	}
}
