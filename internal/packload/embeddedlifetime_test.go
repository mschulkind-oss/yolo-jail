// embeddedlifetime_test.go pins the LIFETIME of the embedded pack tree with the REAL
// embedded packs: one shared, content-addressed tree per build, adopted by every process
// and never deleted by a release; a per-process fallback that is.
//
// It is here because the leak these assertions exist for was invisible to every other
// test: Embedded() worked perfectly, and the only symptom was that /tmp grew by one
// ~250 KB directory per `yolo` invocation, forever (measured in a live jail 2026-09-03:
// 625 directories, 109 MB; and again 2026-09-23: 281, after the exit-path releases — the
// paths that skip a defer kept leaking).
//
// EXTERNAL package so it can import internal/packreg, which registers the embedded packs.
// Without it Embedded() is empty and every assertion below passes vacuously — see
// agentsurfaces_test.go's header for why an in-package test cannot.
package packload_test

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	_ "github.com/mschulkind-oss/yolo-jail/internal/packreg" // registers the embedded packs
	"github.com/mschulkind-oss/yolo-jail/internal/packstage"
)

// isolated points the cache base and TMPDIR at fresh dirs nothing else in this binary
// writes to; the override releases whatever tree an earlier test held, so the NEXT
// Embedded() lands here. Returns (base, tmp).
func isolated(t *testing.T) (string, string) {
	t.Helper()
	// Resolved where minted: the loader resolves the base through symlinks, and darwin's
	// t.TempDir() is under the /var -> /private/var symlink.
	resolve := func() string {
		d, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	base, tmp := resolve(), resolve()
	t.Setenv("TMPDIR", tmp)
	t.Cleanup(packload.OverrideEmbeddedCacheDir(base))
	return base, tmp
}

func entries(t *testing.T, dir string) []string {
	t.Helper()
	es, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("reading %s: %v", dir, err)
	}
	var out []string
	for _, e := range es {
		out = append(out, e.Name())
	}
	return out
}

func mustEmbedded(t *testing.T) []*packload.Pack {
	t.Helper()
	packs := packload.Embedded()
	if len(packs) == 0 {
		t.Fatalf("Embedded() is empty: %v", packload.EmbeddedProblems())
	}
	return packs
}

// TestEmbeddedUsesOneTreePerBuild: the tree is under <base>/<hash>, two calls share it, and
// nothing is written per process anywhere — not in TMPDIR, not beside it in the base.
func TestEmbeddedUsesOneTreePerBuild(t *testing.T) {
	base, tmp := isolated(t)
	sum, ok := packload.EmbeddedHash()
	if !ok {
		t.Fatal("EmbeddedHash() unknown with the packs registered")
	}

	first := mustEmbedded(t)
	second := mustEmbedded(t)
	if first[0].Root != second[0].Root {
		t.Errorf("two Embedded() calls returned different trees: %s vs %s", first[0].Root, second[0].Root)
	}
	if want := filepath.Join(base, sum, first[0].Name); first[0].Root != want {
		t.Errorf("Pack.Root = %s, want %s", first[0].Root, want)
	}
	if got := entries(t, base); len(got) != 1 || got[0] != sum {
		t.Errorf("base holds %v, want exactly [%s]", got, sum)
	}
	if got := entries(t, tmp); len(got) != 0 {
		t.Errorf("TMPDIR holds %v, want nothing: a usable cache leaves nothing per process", got)
	}
}

// TestEmbeddedRootsAreReadableForTheProcess guards the part a lifetime change is most likely
// to break: Pack.Root is a HANDLE, and callers read files out of it long after Embedded()
// returned (skills trees, briefing sources, a contribution's `from` path).
func TestEmbeddedRootsAreReadableForTheProcess(t *testing.T) {
	isolated(t)
	for _, p := range mustEmbedded(t) {
		if _, err := os.Stat(shippedManifestPath(p.Root)); err != nil {
			t.Errorf("pack %s: %v — Pack.Root must stay readable for the whole process", p.Name, err)
		}
	}
}

// TestReleaseEmbeddedForExitStopsReacquisition runs the terminal-fence race controls in a fresh
// process so the terminal state cannot contaminate ordinary release/reload tests.
func TestReleaseEmbeddedForExitStopsReacquisition(t *testing.T) {
	const childEnv = "YOLO_PACKLOAD_TERMINAL_CHILD"
	if os.Getenv(childEnv) == "1" {
		tmp, err := filepath.EvalSymlinks(os.TempDir())
		if err != nil {
			t.Fatalf("resolve fixture TMPDIR: %v", err)
		}
		blocker := filepath.Join(tmp, "embedded-cache-is-a-file")
		if err := os.WriteFile(blocker, []byte("not a directory"), 0o600); err != nil {
			t.Fatal(err)
		}
		packload.OverrideEmbeddedCacheDir(filepath.Join(blocker, "embedded-packs"))
		if len(packload.Embedded()) == 0 {
			t.Fatalf("fixture packs did not materialize: %v", packload.EmbeddedProblems())
		}
		fallbackRoot, fallback := packload.EmbeddedLocation()
		if !fallback || fallbackRoot == "" {
			t.Fatalf("expected fallback tree before terminal release, got %q fallback=%v", fallbackRoot, fallback)
		}
		source := filepath.Join(tmp, "source")
		if err := os.Mkdir(source, 0755); err != nil {
			t.Fatal(err)
		}
		staged, _, err := packload.ProcessPackDir(packstage.Spec{Root: source}, "before-exit", "", "")
		if err != nil {
			t.Fatal(err)
		}
		processRoot := filepath.Dir(staged)
		if processRoot == "" || processRoot == fallbackRoot {
			t.Fatalf("expected distinct process tree before terminal release, got %q", processRoot)
		}
		roots := []string{fallbackRoot, processRoot}
		ownedRoots := make([]string, 0, len(roots))
		seenRoots := make(map[string]bool, len(roots))
		for _, root := range roots {
			physicalRoot, err := filepath.EvalSymlinks(root)
			if err != nil {
				t.Fatalf("resolve owned root %q: %v", root, err)
			}
			if seenRoots[physicalRoot] {
				t.Fatalf("embedded fallback and process roots are not distinct: %q", physicalRoot)
			}
			seenRoots[physicalRoot] = true

			rel, err := filepath.Rel(tmp, physicalRoot)
			withinTMP := err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
			if root == fallbackRoot && !withinTMP {
				t.Fatalf("fallback root %q is outside canonical fixture TMPDIR %q", physicalRoot, tmp)
			}
			if withinTMP && root == fallbackRoot {
				ownedRoots = append(ownedRoots, physicalRoot)
			}
			lease, unlock, leaseErr := packload.ProbeLease(root)
			unlock()
			t.Logf("before-release root=%q physical=%q within-fixture-TMPDIR=%t lease=%s lease-error=%v", root, physicalRoot, withinTMP, lease, leaseErr)
			if leaseErr != nil || lease != packload.LeaseHeld {
				t.Fatalf("before-release root %q lease = %s (%v), want a held lease", root, lease, leaseErr)
			}
		}
		if len(ownedRoots) < 1 || len(ownedRoots) > 2 {
			t.Fatalf("before-release owned roots within fixture TMPDIR = %q, want the fallback and any in-TMP process root", ownedRoots)
		}
		sort.Strings(ownedRoots)
		before, err := filepath.Glob(filepath.Join(tmp, packload.EmbeddedFallbackPrefix+"*"))
		t.Logf("before-release fixture-TMPDIR=%q exact-owned-inventory=%q actual-inventory=%q error=%v", tmp, ownedRoots, before, err)
		if err != nil || len(before) != len(ownedRoots) {
			t.Fatalf("before-release inventory = %q (%v), want exactly owned roots %q within fixture TMPDIR", before, err, ownedRoots)
		}
		for i := range before {
			if before[i] != ownedRoots[i] {
				t.Fatalf("before-release inventory = %q, want exactly owned roots %q within fixture TMPDIR", before, ownedRoots)
			}
		}
		start := make(chan struct{})
		var workers sync.WaitGroup
		failures := make(chan error, 16)
		for i := 0; i < 8; i++ {
			workers.Add(1)
			go func(i int) {
				defer workers.Done()
				<-start
				for n := 0; n < 20; n++ {
					_ = packload.Embedded()
					if _, _, err := packload.ProcessPackDir(packstage.Spec{Root: source}, "concurrent", "", ""); err != nil && !errors.Is(err, packload.ErrEmbeddedExiting) {
						failures <- err
						return
					}
				}
			}(i)
		}
		close(start)
		packload.ReleaseEmbeddedForExit()
		workers.Wait()
		close(failures)
		for err := range failures {
			t.Errorf("concurrent process-tree allocation: %v", err)
		}
		for _, tree := range roots {
			_, err := os.Lstat(tree)
			absent := os.IsNotExist(err)
			t.Logf("after-release root=%q lstat-error=%v absent=%t", tree, err, absent)
			if tree == processRoot {
				state, unlock, err := packload.ProbeLease(tree)
				unlock()
				if state != packload.LeaseFree {
					t.Fatalf("terminal release retained staged hold: %s, %v", state, err)
				}
			} else if !absent {
				t.Fatalf("terminal release left pre-existing fallback %q (%v)", tree, err)
			}
		}
		if packs := packload.Embedded(); len(packs) != 0 {
			t.Fatalf("terminal release allowed embedded-pack reacquisition: %d pack(s)", len(packs))
		}
		if _, _, err := packload.ProcessPackDir(packstage.Spec{Root: source}, "after-exit", "", ""); !errors.Is(err, packload.ErrEmbeddedExiting) {
			t.Fatalf("terminal process-pack allocation error = %v, want ErrEmbeddedExiting", err)
		}
		if root, _ := packload.EmbeddedLocation(); root != "" {
			t.Fatalf("terminal release recreated embedded tree %q", root)
		}
		if root := packload.ProcessTreeLocation(); root != "" {
			t.Fatalf("terminal release recreated process tree %q", root)
		}
		if got, err := filepath.Glob(filepath.Join(tmp, packload.EmbeddedFallbackPrefix+"*")); err != nil || len(got) != 0 {
			t.Fatalf("terminal release left or recreated per-process trees %q (%v)", got, err)
		} else {
			t.Logf("after-release fixture-TMPDIR=%q inventory=%q (empty)", tmp, got)
		}
		return
	}

	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("resolve fixture TMPDIR: %v", err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestReleaseEmbeddedForExitStopsReacquisition$", "-test.count=1", "-test.v")
	var env []string
	for _, item := range os.Environ() {
		key, _, _ := strings.Cut(item, "=")
		if key != childEnv && key != "TMPDIR" {
			env = append(env, item)
		}
	}
	cmd.Env = append(env, childEnv+"=1", "TMPDIR="+tmp)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("terminal pack-tree child failed: %v\n%s", err, output)
	}
	t.Logf("terminal pack-tree child trace:\n%s", output)
}

// TestReleaseEmbeddedForExitStopsReacquisitionFromExternalBinary copies this actual test
// executable outside the checkout and runs the public lifecycle target there. cmd/go's $WORK
// makes the process tree a sibling of its test binary; ordinary CI therefore cannot exercise
// the independent-TMPDIR root inventory unless a normal test launches an external copy.
func TestReleaseEmbeddedForExitStopsReacquisitionFromExternalBinary(t *testing.T) {
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	moduleRoot := cwd
	for {
		if _, err := os.Stat(filepath.Join(moduleRoot, "go.mod")); err == nil {
			break
		}
		parent := filepath.Dir(moduleRoot)
		if parent == moduleRoot {
			t.Fatalf("could not find go.mod above package cwd %q", cwd)
		}
		moduleRoot = parent
	}
	moduleRoot, err = filepath.EvalSymlinks(moduleRoot)
	if err != nil {
		t.Fatalf("resolve module root: %v", err)
	}

	fixture, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("resolve external-binary fixture: %v", err)
	}
	rel, err := filepath.Rel(moduleRoot, fixture)
	if err != nil || rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))) {
		t.Fatalf("external-binary fixture %q is not outside checkout %q (relative path %q, error %v)", fixture, moduleRoot, rel, err)
	}

	source, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	source, err = filepath.EvalSymlinks(source)
	if err != nil {
		t.Fatalf("resolve compiled test executable: %v", err)
	}
	sourceInfo, err := os.Stat(source)
	if err != nil {
		t.Fatal(err)
	}
	if sourceInfo.Mode().Perm()&0o111 == 0 {
		t.Fatalf("compiled test executable %q has no execute permission: %v", source, sourceInfo.Mode())
	}

	externalBinary := filepath.Join(fixture, "packload-lifecycle.test")
	in, err := os.Open(source)
	if err != nil {
		t.Fatal(err)
	}
	out, err := os.OpenFile(externalBinary, os.O_CREATE|os.O_EXCL|os.O_WRONLY, sourceInfo.Mode().Perm())
	if err != nil {
		in.Close()
		t.Fatal(err)
	}
	_, copyErr := io.Copy(out, in)
	inErr, outErr := in.Close(), out.Close()
	if copyErr != nil {
		t.Fatalf("copy compiled test executable: %v", copyErr)
	}
	if inErr != nil {
		t.Fatalf("close compiled test executable source: %v", inErr)
	}
	if outErr != nil {
		t.Fatalf("close external test executable: %v", outErr)
	}
	if err := os.Chmod(externalBinary, sourceInfo.Mode().Perm()); err != nil {
		t.Fatalf("preserve compiled test executable mode: %v", err)
	}
	externalInfo, err := os.Stat(externalBinary)
	if err != nil {
		t.Fatal(err)
	}
	if externalInfo.Mode().Perm() != sourceInfo.Mode().Perm() {
		t.Fatalf("external executable mode %v differs from compiled source mode %v", externalInfo.Mode().Perm(), sourceInfo.Mode().Perm())
	}

	lifecycleTMP := filepath.Join(fixture, "lifecycle-tmp")
	if err := os.Mkdir(lifecycleTMP, 0o700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, externalBinary, "-test.run=^TestReleaseEmbeddedForExitStopsReacquisition$", "-test.count=1", "-test.v", "-test.timeout=20s")
	cmd.Dir = cwd
	var env []string
	for _, item := range os.Environ() {
		key, _, _ := strings.Cut(item, "=")
		if key != "TMPDIR" && key != "TMP" && key != "TEMP" && key != "YOLO_PACKLOAD_TERMINAL_CHILD" {
			env = append(env, item)
		}
	}
	cmd.Env = append(env, "TMPDIR="+lifecycleTMP, "TMP="+lifecycleTMP, "TEMP="+lifecycleTMP)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("external-binary terminal lifecycle failed (binary=%q cwd=%q): %v\n%s", externalBinary, cmd.Dir, err, output)
	}
	trace := string(output)
	if strings.Count(trace, "lease=held") != 2 || strings.Count(trace, "within-fixture-TMPDIR=true") != 2 {
		t.Fatalf("external-binary lifecycle did not observe both held roots inside its physical TMPDIR (binary=%q):\n%s", externalBinary, trace)
	}
	if strings.Count(trace, "absent=true") != 1 || strings.Count(trace, "absent=false") != 1 || !strings.Contains(trace, "inventory=[] (empty)") {
		t.Fatalf("external-binary lifecycle did not remove the fallback and preserve the shared snapshot (binary=%q):\n%s", externalBinary, trace)
	}
	t.Logf("external-binary=%q mode=%v cwd=%q lifecycle-TMPDIR=%q; public lifecycle child trace:\n%s", externalBinary, externalInfo.Mode().Perm(), cwd, lifecycleTMP, trace)
}

// TestReleaseEmbeddedKeepsTheSharedTreeAndReadopts: a release gives back this process's lease,
// never the tree other processes of the build are using, and a later call re-adopts it.
// The lifecycle remains ordinary and repeatable unless the exit-only API is used.
func TestReleaseEmbeddedKeepsTheSharedTreeAndReadopts(t *testing.T) {
	base, _ := isolated(t)
	first := mustEmbedded(t)
	root, _ := packload.EmbeddedLocation()
	if st, _, _ := packload.ProbeLease(root); st != packload.LeaseHeld {
		t.Errorf("an adopted tree's lease probed %v, want held", st)
	}

	packload.ReleaseEmbedded()
	if r, _ := packload.EmbeddedLocation(); r != "" || packload.EmbeddedLoaded() {
		t.Errorf("after release: location %q loaded=%v, want forgotten", r, packload.EmbeddedLoaded())
	}
	if _, err := os.Stat(shippedManifestPath(first[0].Root)); err != nil {
		t.Fatalf("ReleaseEmbedded deleted the shared tree: %v", err)
	}
	if st, unlock, _ := packload.ProbeLease(root); st != packload.LeaseFree {
		t.Errorf("after release the lease probed %v, want free", st)
	} else {
		unlock()
	}

	again := mustEmbedded(t)
	if again[0].Root != first[0].Root || len(again) != len(first) {
		t.Errorf("re-adopt: %d packs at %s, want %d at %s", len(again), again[0].Root, len(first), first[0].Root)
	}
	if got := entries(t, base); len(got) != 1 {
		t.Errorf("re-adopt changed the base: %v", got)
	}
	packload.ReleaseEmbedded()
	packload.ReleaseEmbedded()
}

// TestReleaseEmbeddedRemovesTheFallbackTree: with no usable cache location the tree is the
// process's own, in TMPDIR, and ReleaseEmbedded removes it — the leak the exit-path releases
// exist for.
func TestReleaseEmbeddedRemovesTheFallbackTree(t *testing.T) {
	_, tmp := isolated(t)
	t.Cleanup(packload.OverrideEmbeddedCacheDir(""))

	first := mustEmbedded(t)
	root, fallback := packload.EmbeddedLocation()
	if !fallback || filepath.Dir(root) != tmp {
		t.Fatalf("tree at %s (fallback=%v), want a fallback in %s", root, fallback, tmp)
	}
	packload.ReleaseEmbedded()
	if got := entries(t, tmp); len(got) != 0 {
		t.Errorf("ReleaseEmbedded left %v behind in %s", got, tmp)
	}
	again := mustEmbedded(t)
	if len(again) != len(first) {
		t.Fatalf("Embedded() after release returned %d packs, want %d", len(again), len(first))
	}
	if _, err := os.Stat(shippedManifestPath(again[0].Root)); err != nil {
		t.Errorf("re-materialized pack %s: %v", again[0].Name, err)
	}
	packload.ReleaseEmbedded()
	packload.ReleaseEmbedded()
}

// TestConcurrentFirstPopulatesLeaveOneTree races several PROCESSES at an empty base. Each
// must end up reading the same tree, and the base must hold that one tree and no stray
// .tmp- dir from a loser.
func TestConcurrentFirstPopulatesLeaveOneTree(t *testing.T) {
	if os.Getenv(helperEnv) != "" {
		t.Skip("helper process")
	}
	base, tmp := isolated(t)
	sum, _ := packload.EmbeddedHash()

	const n = 6
	roots := make([]string, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			cmd := exec.Command(os.Args[0], "-test.run=^TestEmbeddedHelperProcess$", "-test.count=1")
			cmd.Env = append(os.Environ(), helperEnv+"="+base)
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Errorf("helper %d: %v\n%s", i, err, out)
				return
			}
			sc := bufio.NewScanner(bytes.NewReader(out))
			for sc.Scan() {
				if r, ok := strings.CutPrefix(sc.Text(), "ROOT="); ok {
					roots[i] = r
				}
			}
		}(i)
	}
	wg.Wait()

	for i, r := range roots {
		if r != filepath.Join(base, sum) {
			t.Errorf("helper %d read %q, want the one tree %s", i, r, filepath.Join(base, sum))
		}
	}
	if got := entries(t, base); len(got) != 1 || got[0] != sum {
		t.Errorf("after %d racing first-populates base holds %v, want exactly [%s]", n, got, sum)
	}
	if got := entries(t, tmp); len(got) != 0 {
		t.Errorf("TMPDIR holds %v after the race", got)
	}
}

const helperEnv = "YOLO_TEST_EMBEDDED_HELPER_BASE"

// TestEmbeddedHelperProcess is the child of TestConcurrentFirstPopulatesLeaveOneTree.
func TestEmbeddedHelperProcess(t *testing.T) {
	base := os.Getenv(helperEnv)
	if base == "" {
		t.Skip("only runs as a helper process")
	}
	t.Cleanup(packload.OverrideEmbeddedCacheDir(base))
	mustEmbedded(t)
	root, fallback := packload.EmbeddedLocation()
	if fallback {
		t.Fatalf("helper fell back: %v", packload.EmbeddedProblems())
	}
	os.Stdout.WriteString("ROOT=" + root + "\n")
}
