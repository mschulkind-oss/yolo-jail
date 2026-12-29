package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/capture"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
	"github.com/mschulkind-oss/yolo-jail/internal/pidlock"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
)

func resolvedBatchTemp(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestAcquireBatchLocksOrdersAndRollsBack(t *testing.T) {
	dir := resolvedBatchTemp(t)
	first, second := filepath.Join(dir, "a.lock"), filepath.Join(dir, "z.lock")
	blocker, err := pidlock.Acquire(second, pidlock.NoWait, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer blocker.Release()

	_, err = acquireBatchLocks(context.Background(), []string{second, first}, pidlock.NoWait, nil)
	if !errors.Is(err, pidlock.ErrHeld) {
		t.Fatalf("acquireBatchLocks error = %v, want ErrHeld", err)
	}
	if pidlock.Held(first) {
		t.Fatal("the lower lock remained held after a later lock failed")
	}
}

func TestWriteBinaryNoFollowConfinesOutput(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, root string) string
	}{
		{"symlinked parent", func(t *testing.T, root string) string {
			outside := resolvedBatchTemp(t)
			if err := os.Symlink(outside, filepath.Join(root, "bin")); err != nil {
				t.Fatal(err)
			}
			return outside
		}},
		{"symlinked destination", func(t *testing.T, root string) string {
			if err := os.MkdirAll(filepath.Join(root, "bin"), 0o755); err != nil {
				t.Fatal(err)
			}
			outside := filepath.Join(resolvedBatchTemp(t), "sentinel")
			if err := os.WriteFile(outside, []byte("sentinel"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(outside, filepath.Join(root, "bin", "tool")); err != nil {
				t.Fatal(err)
			}
			return outside
		}},
		{"directory destination", func(t *testing.T, root string) string {
			if err := os.MkdirAll(filepath.Join(root, "bin", "tool"), 0o755); err != nil {
				t.Fatal(err)
			}
			return ""
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, sourceDir := resolvedBatchTemp(t), resolvedBatchTemp(t)
			source := filepath.Join(sourceDir, "tool")
			if err := os.WriteFile(source, []byte("replacement"), 0o755); err != nil {
				t.Fatal(err)
			}
			outside := tc.setup(t, root)
			fd, err := os.Open(source)
			if err != nil {
				t.Fatal(err)
			}
			defer fd.Close()
			if err := writeBinaryNoFollow(root, "bin/tool", fd, 0o755); err == nil {
				t.Fatal("writeBinaryNoFollow succeeded through a confined output refusal")
			}
			if outside != "" {
				entries, err := os.ReadDir(outside)
				if err == nil && len(entries) != 0 {
					t.Fatalf("outside directory was modified: %v", entries)
				}
				if data, err := os.ReadFile(outside); err == nil && string(data) != "sentinel" {
					t.Fatalf("outside file changed to %q", data)
				}
			}
		})
	}
}

func TestWriteBinaryNoFollowReplacesRegularFile(t *testing.T) {
	root, sourceDir := resolvedBatchTemp(t), resolvedBatchTemp(t)
	if err := os.MkdirAll(filepath.Join(root, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "bin", "tool"), []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(sourceDir, "new")
	if err := os.WriteFile(source, []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	in, err := os.Open(source)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	if err := writeBinaryNoFollow(root, "bin/tool", in, 0o755); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(root, "bin", "tool"))
	if err != nil || string(data) != "new" {
		t.Fatalf("written binary = %q, %v", data, err)
	}
	info, err := os.Stat(filepath.Join(root, "bin", "tool"))
	if err != nil || info.Mode().Perm() != 0o755 {
		t.Fatalf("written binary mode = %v, %v", info, err)
	}
}

type batchPackFixture struct {
	t        *testing.T
	home     string
	root     string
	store    *capture.Store
	members  []goBatchMember
	platform string
}

func newBatchPackFixture(t *testing.T) *batchPackFixture {
	t.Helper()
	home := resolvedBatchTemp(t)
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	root := filepath.Join(home, "pack")
	src := filepath.Join(root, "src")
	writeBatchFile(t, filepath.Join(src, "go.mod"), "module example.test/batch\n\ngo 1.24\n")
	writeBatchFile(t, filepath.Join(src, "cmd", "alpha", "main.go"), "package main\nfunc main() {}\n")
	writeBatchFile(t, filepath.Join(src, "cmd", "tool", "v2", "main.go"), "package main\nfunc main() {}\n")
	digest, err := packload.PackTreeDigest(src)
	if err != nil {
		t.Fatal(err)
	}
	platform := "darwin/arm64"
	member := func(bin, run, pkg, outBase string) goBatchMember {
		f := packload.Fork{Pack: "demo", Bin: bin, Build: "go build -o " + run + " " + pkg,
			Root: root, From: "src", Run: run}
		build := forkBuild{Fork: f, Commit: digest, Platform: platform}
		return goBatchMember{Build: build, Spec: goBuildSpec{ModuleRoot: ".", Pkg: pkg,
			OutPath: run, OutBase: outBase}, ResolvedOut: run}
	}
	return &batchPackFixture{t: t, home: home, root: root,
		store: &capture.Store{Dir: filepath.Join(home, "captures")}, platform: platform,
		members: []goBatchMember{
			member("alpha", "bin/alpha", "./cmd/alpha", "alpha"),
			member("tool", "bin/tool", "./cmd/tool/v2", "tool"),
		}}
}

func writeBatchFile(t *testing.T, name, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
}

func (f *batchPackFixture) mode(runJail func(string, forkBuild, captureStreams) int) buildMode {
	return buildMode{runtime: "macos-user", lock: pidlock.Mode{Wait: true, Bound: time.Minute},
		admitCtx: context.Background(), runJail: runJail}
}

func (f *batchPackFixture) successfulJail(outputs map[string]string, calls *atomic.Int32) func(string, forkBuild, captureStreams) int {
	f.t.Helper()
	return func(staging string, b forkBuild, streams captureStreams) int {
		calls.Add(1)
		if b.Fork.IsPackTree() || b.Fork.IsTree() {
			f.t.Errorf("synthetic batch remained a pack/tree build")
		}
		if !strings.Contains(b.Fork.Build, "-o \"$_yolo_bo/\"") {
			f.t.Errorf("batch script did not use directory output: %s", b.Fork.Build)
		}
		out := filepath.Join(staging, captureOutLeaf)
		tree := capture.TreeDir(out)
		for name, body := range outputs {
			writeBatchFile(f.t, filepath.Join(tree, ".local", "lib", "yolo-go-batch", name), body)
		}
		manifest, err := capture.ManifestForTree(tree, jailHomeDir, f.platform)
		if err != nil {
			f.t.Fatal(err)
		}
		if err := capture.WriteManifest(out, manifest); err != nil {
			f.t.Fatal(err)
		}
		writeBatchFile(f.t, filepath.Join(staging, forkToolchainLeaf), "batch-toolchain\n")
		if err := writeForkBuildRuntime(staging, "macos-user", ""); err != nil {
			f.t.Fatal(err)
		}
		if err := writeForkBuildRunReturned(staging); err != nil {
			f.t.Fatal(err)
		}
		return 0
	}
}

func TestBuildGoBatchAdmitsIndependentProgramsAndReuses(t *testing.T) {
	fx := newBatchPackFixture(t)
	var calls atomic.Int32
	mode := fx.mode(fx.successfulJail(map[string]string{"alpha": "alpha-binary", "tool": "tool-binary"}, &calls))
	var out bytes.Buffer
	results := buildGoBatch(fx.members, mode, fx.store, richtext.Printer{W: &out}, &out, &out, false)
	if calls.Load() != 1 {
		t.Fatalf("jail calls = %d, want 1", calls.Load())
	}
	for i, result := range results {
		if result.Err != nil || result.Entry == nil {
			t.Fatalf("result %d = entry %v, err %v", i, result.Entry, result.Err)
		}
		member := fx.members[i]
		entry, _, err := resolveForkBuild(fx.store, member.Build.Fork.Bin, member.Build.Platform,
			member.Build.selectSource(), member.Build.Commit, member.Build.recipe())
		if err != nil || entry.Key != result.Entry.Key {
			t.Fatalf("resolve result %d = %v, %v; result key %s", i, entry, err, result.Entry.Key)
		}
		if _, err := os.Lstat(filepath.Join(entry.Tree, ".local", "lib", "yolo-go-batch")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("batch output leaked into entry %d: %v", i, err)
		}
	}
	again := buildGoBatch(fx.members, mode, fx.store, richtext.Printer{W: io.Discard}, io.Discard, io.Discard, false)
	if calls.Load() != 1 {
		t.Fatalf("reuse reran jail: calls = %d", calls.Load())
	}
	for i := range again {
		if !again[i].Reused || again[i].Entry == nil || again[i].Err != nil {
			t.Fatalf("reuse result %d = %+v", i, again[i])
		}
	}
}

func TestBuildGoBatchMissingBinaryIsolated(t *testing.T) {
	fx := newBatchPackFixture(t)
	var calls atomic.Int32
	results := buildGoBatch(fx.members, fx.mode(fx.successfulJail(map[string]string{"tool": "tool-binary"}, &calls)),
		fx.store, richtext.Printer{W: io.Discard}, io.Discard, io.Discard, false)
	if calls.Load() != 1 {
		t.Fatalf("jail calls = %d", calls.Load())
	}
	if results[0].Err == nil || results[0].Entry != nil {
		t.Fatalf("missing member result = %+v", results[0])
	}
	if results[1].Err != nil || results[1].Entry == nil {
		t.Fatalf("valid sibling result = %+v", results[1])
	}
}

func TestBuildGoBatchAssemblySymlinkFailsOnlyItsMember(t *testing.T) {
	fx := newBatchPackFixture(t)
	outside := filepath.Join(resolvedBatchTemp(t), "outside")
	writeBatchFile(t, outside, "sentinel")
	var calls atomic.Int32
	base := fx.successfulJail(map[string]string{"alpha": "alpha-binary", "tool": "tool-binary"}, &calls)
	runJail := func(staging string, b forkBuild, streams captureStreams) int {
		bin := filepath.Join(staging, forkSourceLeaf, "bin")
		if err := os.MkdirAll(bin, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(bin, "alpha")); err != nil {
			t.Fatal(err)
		}
		return base(staging, b, streams)
	}
	results := buildGoBatch(fx.members, fx.mode(runJail), fx.store,
		richtext.Printer{W: io.Discard}, io.Discard, io.Discard, false)
	if results[0].Err == nil || results[0].Entry != nil {
		t.Fatalf("symlink member result = %+v", results[0])
	}
	if results[1].Err != nil || results[1].Entry == nil {
		t.Fatalf("valid sibling result = %+v", results[1])
	}
	data, err := os.ReadFile(outside)
	if err != nil || string(data) != "sentinel" {
		t.Fatalf("outside sentinel = %q, %v", data, err)
	}
}

func TestBuildGoBatchCompileFailureAttributesAndAdmitsNothing(t *testing.T) {
	fx := newBatchPackFixture(t)
	var calls atomic.Int32
	runJail := func(staging string, _ forkBuild, streams captureStreams) int {
		calls.Add(1)
		io.WriteString(streams.errw, "# example.test/batch/cmd/alpha\n./cmd/alpha/main.go:1: broken\n")
		writeBatchFile(t, filepath.Join(staging, forkToolchainLeaf), "batch-toolchain\n")
		if err := writeForkBuildRuntime(staging, "macos-user", ""); err != nil {
			t.Fatal(err)
		}
		if err := writeForkBuildRunReturned(staging); err != nil {
			t.Fatal(err)
		}
		return 2
	}
	results := buildGoBatch(fx.members, fx.mode(runJail), fx.store,
		richtext.Printer{W: io.Discard}, io.Discard, io.Discard, false)
	if calls.Load() != 1 {
		t.Fatalf("jail calls = %d", calls.Load())
	}
	for i := range results {
		if results[i].Entry != nil || results[i].Err == nil {
			t.Fatalf("failure result %d = %+v", i, results[i])
		}
	}
	if got := results[0].Err.Error(); !strings.Contains(got, "alpha") || !strings.Contains(got, "failed to compile") {
		t.Errorf("own failure attribution = %q", got)
	}
	if got := results[1].Err.Error(); !strings.Contains(got, "./cmd/alpha") || !strings.Contains(got, "sibling") {
		t.Errorf("sibling failure attribution = %q", got)
	}
	keys, err := fx.store.EntryKeys()
	if err != nil || len(keys) != 0 {
		t.Fatalf("entries after failed batch = %v, %v", keys, err)
	}
}

func TestBuildGoBatchPlainPostCheckoutGuardFallsBack(t *testing.T) {
	home := resolvedBatchTemp(t)
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	source := resolvedBatchTemp(t)
	writeBatchFile(t, filepath.Join(source, "cmd", "alpha", "main.go"), "package main\nfunc main() {}\n")
	writeBatchFile(t, filepath.Join(source, "cmd", "beta", "main.go"), "package main\nfunc main() {}\n")
	previousCheckout := forkCheckout
	forkCheckout = func(_ *packsrc.Store, _ packsrc.Addr, _ string) (string, error) { return source, nil }
	t.Cleanup(func() { forkCheckout = previousCheckout })
	members := make([]goBatchMember, 0, 2)
	for _, bin := range []string{"alpha", "beta"} {
		pkg := "./cmd/" + bin
		build := forkBuild{Fork: packload.Fork{Pack: "plain", Base: "base", Bin: bin,
			Source: forkTestSource, Build: "go build -o $HOME/.local/bin/" + bin + " " + pkg,
			Produces: []string{".local/bin/" + bin}}, Commit: forkTestCommit, Platform: "darwin/arm64"}
		members = append(members, goBatchMember{Build: build,
			Spec:        goBuildSpec{ModuleRoot: ".", Pkg: pkg, OutPath: "$HOME/.local/bin/" + bin, OutBase: bin},
			ResolvedOut: ".local/bin/" + bin})
	}
	store := &capture.Store{Dir: filepath.Join(home, "captures")}
	var batchCalls, singleCalls atomic.Int32
	mode := buildMode{runtime: "macos-user", lock: pidlock.Mode{Wait: true, Bound: time.Minute},
		admitCtx: context.Background(), runJail: func(staging string, b forkBuild, _ captureStreams) int {
			if b.batchID != "" {
				batchCalls.Add(1)
				t.Errorf("batched jail ran without a checkout go.mod")
				return 1
			}
			singleCalls.Add(1)
			out := filepath.Join(staging, captureOutLeaf)
			tree := capture.TreeDir(out)
			writeBatchFile(t, filepath.Join(tree, ".local", "bin", b.Fork.Bin), b.Fork.Bin+"-binary")
			manifest, err := capture.ManifestForTree(tree, jailHomeDir, b.Platform)
			if err != nil {
				t.Fatal(err)
			}
			if err := capture.WriteManifest(out, manifest); err != nil {
				t.Fatal(err)
			}
			writeBatchFile(t, filepath.Join(staging, forkToolchainLeaf), "single-toolchain\n")
			if err := writeForkBuildRuntime(staging, "macos-user", ""); err != nil {
				t.Fatal(err)
			}
			if err := writeForkBuildRunReturned(staging); err != nil {
				t.Fatal(err)
			}
			return 0
		}}
	results := buildGoBatch(members, mode, store, richtext.Printer{W: io.Discard}, io.Discard, io.Discard, false)
	if batchCalls.Load() != 0 || singleCalls.Load() != 2 {
		t.Fatalf("jail calls batch=%d single=%d, want 0/2", batchCalls.Load(), singleCalls.Load())
	}
	for i := range results {
		if results[i].Err != nil || results[i].Entry == nil {
			t.Fatalf("fallback result %d = %+v", i, results[i])
		}
	}
}

func TestBuildGoBatchConcurrentOverlapCoalesces(t *testing.T) {
	fx := newBatchPackFixture(t)
	started, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	jail := fx.successfulJail(map[string]string{"alpha": "alpha-binary", "tool": "tool-binary"}, &calls)
	blocking := func(staging string, b forkBuild, streams captureStreams) int {
		if calls.Load() == 0 {
			close(started)
			<-release
		}
		return jail(staging, b, streams)
	}
	mode := fx.mode(blocking)
	first := make(chan []goBatchResult, 1)
	go func() {
		first <- buildGoBatch(fx.members, mode, fx.store, richtext.Printer{W: io.Discard}, io.Discard, io.Discard, false)
	}()
	<-started
	second := make(chan []goBatchResult, 1)
	go func() {
		second <- buildGoBatch(fx.members, mode, fx.store, richtext.Printer{W: io.Discard}, io.Discard, io.Discard, false)
	}()
	close(release)
	for _, result := range <-first {
		if result.Err != nil || result.Entry == nil {
			t.Fatalf("winner result = %+v", result)
		}
	}
	for _, result := range <-second {
		if result.Err != nil || result.Entry == nil || !result.Reused {
			t.Fatalf("waiter result = %+v", result)
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("overlap ran %d jails, want 1", calls.Load())
	}
}

func TestBuildGoBatchPreparesContainerHomeBeforeRunJail(t *testing.T) {
	for _, rt := range []string{"podman", "macos-user"} {
		t.Run(rt, func(t *testing.T) {
			fx := newBatchPackFixture(t)
			var calls atomic.Int32
			base := fx.successfulJail(map[string]string{"alpha": "alpha-binary", "tool": "tool-binary"}, &calls)
			var sawHome bool
			mode := fx.mode(func(staging string, b forkBuild, streams captureStreams) int {
				info, err := os.Stat(filepath.Join(staging, "home-"+b.id()))
				sawHome = err == nil && info.IsDir()
				return base(staging, b, streams)
			})
			mode.runtime = rt
			results := buildGoBatch(fx.members, mode, fx.store, richtext.Printer{W: io.Discard}, io.Discard, io.Discard, false)
			for i, r := range results {
				if r.Err != nil || r.Entry == nil {
					t.Fatalf("result %d = %+v", i, r)
				}
			}
			wantHome := rt != "macos-user"
			if sawHome != wantHome {
				t.Fatalf("runtime %q: home-<id> prepared before runJail = %v, want %v", rt, sawHome, wantHome)
			}
		})
	}
}
