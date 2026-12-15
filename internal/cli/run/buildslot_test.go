package run

// buildslot_test.go pins the fork-build slot as one act (buildslot.go;
// docs/reference/pi-extension-store-builds.md XB-D10, XB-D57): a fresh launch hands every key of both
// halves to BuildSlot in one call, never to the two halves' acts, with the pool's bounds; the image's
// own build starts beside it; Apple Container builds one key at a time; the image identity is
// evaluated once; and the delivery record loses no hand that the pool's advances make at once.

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/image"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/macosuser"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

// slotLaunchHome selects a patched fork of an agent's program and a patched extension the agent's
// settings list names, so a launch's slot has a key in each half.
func slotLaunchHome(t *testing.T) {
	t.Helper()
	home := packHome(t)
	t.Setenv("YOLO_VERSION", "")
	t.Setenv("YOLO_PACK_ROOT", "")
	packs := t.TempDir()
	write := func(rel, body string) {
		p := filepath.Join(packs, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	patch := "From " + strings.Repeat("a", 40) + " Mon Sep 17 00:00:00 2001\nFrom: t <t@e>\nSubject: [PATCH] x\n\n---\n" +
		"diff --git a/f.txt b/f.txt\n--- a/f.txt\n+++ b/f.txt\n@@ -1 +1 @@\n-1\n+x\n-- \nbase-commit: " + patchedBase + "\n"
	write("agentpack/pack.json", `{"contributes":[{"kind":"program","bin":"tool","via":"npm","package":"tool"},
		{"kind":"config","config":[{"agent":"tool","name":"settings","codec":"json","path":"~/.tool/settings.json"}]}]}`)
	write("forkpack/pack.json", `{"contributes":[{"kind":"program","bin":"tool","via":"source","fork_of":"agentpack",`+
		`"source":"`+patchedSource+`","patches":"patches","build":"make install","produces":[".local/bin/tool"]}]}`)
	write("forkpack/patches/0001-x.patch", patch)
	write("treepack/pack.json", `{"contributes":[{"kind":"files","into":"`+treeInto+`",
		"source":"git+https://example.invalid/tree-ext?ref=main","patches":"patches"},
		{"kind":"config-list","surface":"tool/settings","path":"/packages","add":["~/`+treeInto+`"]}]}`)
	write("treepack/patches/0001-x.patch", patch)
	writeUserPacks(t, home, `[{"source":"file://`+filepath.Join(packs, "agentpack")+`","name":"agentpack"},`+
		`{"source":"file://`+filepath.Join(packs, "forkpack")+`","name":"forkpack"},`+
		`{"source":"file://`+filepath.Join(packs, "treepack")+`","name":"treepack"}]`)
}

// THE SLOT IS ONE ACT: a fresh launch hands its patched fork and its patched extension to BuildSlot
// in one call, with the pool's bounds, and calls neither half's own act; and the image's own build
// starts while the slot runs, with the image step's own request. Red with Run's runForkBuildSlot
// call back to the two halves, or startImagePrewarm's call deleted.
func TestTheSlotIsOneActAndTheImageBuildStartsBesideIt(t *testing.T) {
	slotLaunchHome(t)
	var req BuildSlotRequest
	calls := 0
	prewarmed := make(chan image.AutoLoadOptions, 1)
	_, printed := fakePodmanLaunch(t, func(o *Options) {
		o.BuildForks = func(ForkBuildRequest) map[string]entrypoint.ForkDelivery {
			t.Error("the launch called the fork builds' own act, not the slot's")
			return nil
		}
		o.BuildTrees = func(TreeBuildRequest) map[string]TreeDelivery {
			t.Error("the launch called the tree arm's own act, not the slot's")
			return nil
		}
		o.prewarmImage = func(opts image.AutoLoadOptions) { prewarmed <- opts }
		o.Timing = true
		o.BuildSlot = func(r BuildSlotRequest) (map[string]entrypoint.ForkDelivery, map[string]TreeDelivery) {
			req, calls = r, calls+1
			select {
			case opts := <-prewarmed:
				if opts.RepoRoot == "" || opts.Runtime != "podman" {
					t.Errorf("the image build beside the slot asked for %+v", opts)
				}
			case <-time.After(10 * time.Second):
				t.Error("the image's own build did not start while the slot ran")
			}
			return map[string]entrypoint.ForkDelivery{"tool": {Reason: "test"}},
				map[string]TreeDelivery{treeKey: {Reason: "test"}}
		}
	})
	if calls != 1 || req.Forks == nil || len(req.Forks.Pins) != 1 || req.Forks.Pins[0].Fork.Key() != "forkpack/tool" ||
		req.Trees == nil || len(req.Trees.Trees) != 1 || req.Trees.Trees[0].Key() != treeKey {
		t.Fatalf("the slot was called %d times with %+v\n%s", calls, req, printed)
	}
	if req.MaxChecks != SlotChecks || req.MaxBuilds != SlotBuildJails("podman") {
		t.Errorf("the slot's bounds are %d checks and %d builds, want %d and %d", req.MaxChecks, req.MaxBuilds,
			SlotChecks, SlotBuildJails("podman"))
	}
	if req.Perf == nil {
		t.Fatal("launch did not forward its timing collector into the slot")
	}
	if req.Forks.Interrupt == nil || req.Trees.Interrupt != req.Forks.Interrupt {
		t.Error("the slot's two halves do not share the launch's act interrupt")
	}
}

// THE POOL'S BUILD BOUND (XB-D10): min(4, max(1, CPUs/2)), and one on Apple Container, where a
// second build jail cannot start beside the first.
func TestTheSlotBuildsAtMostFourAtOnceAndOneOnAppleContainer(t *testing.T) {
	if got := SlotBuildJails("container"); got != 1 {
		t.Errorf("Apple Container's slot builds %d at once, want 1", got)
	}
	if got, want := SlotBuildJails("podman"), min(4, max(1, goruntime.NumCPU()/2)); got != want {
		t.Errorf("podman's slot builds %d at once, want %d", got, want)
	}
	// The rule on machines of every size the runners have: a 3-CPU macOS runner builds one at a time,
	// while an 8-CPU Apple Silicon host builds 4 at a time on both podman and macos-user.
	for _, c := range []struct {
		rt         string
		cpus, want int
	}{{"podman", 1, 1}, {"podman", 2, 1}, {"podman", 3, 1}, {"podman", 4, 2}, {"podman", 7, 3}, {"podman", 8, 4},
		{"podman", 32, 4}, {"container", 32, 1},
		{"macos-user", 1, 1}, {"macos-user", 3, 1}, {"macos-user", 4, 2}, {"macos-user", 8, 4}, {"macos-user", 32, 4}} {
		if got := SlotBuildJailsOn(c.rt, c.cpus); got != c.want {
			t.Errorf("%s on %d CPUs builds %d at once, want %d", c.rt, c.cpus, got, c.want)
		}
	}
}

// THE IDENTITY IS EVALUATED ONCE (imageprewarm.go): the image step asks the eval the prewarm runs,
// waiting for it, and an eval that failed is asked again.
func TestTheImageIdentityIsEvaluatedOnce(t *testing.T) {
	var mu sync.Mutex
	evals := 0
	release := make(chan struct{})
	fail := false
	prev := identityEval
	identityEval = func(context.Context, string) (string, bool) {
		mu.Lock()
		evals++
		f := fail
		mu.Unlock()
		<-release
		if f {
			return "", false
		}
		return "sha256:x", true
	}
	t.Cleanup(func() { identityEval = prev })
	m := &identityMemo{}
	var wg sync.WaitGroup
	got := make([]string, 3)
	for i := range got {
		wg.Add(1)
		go func() { defer wg.Done(); got[i], _ = m.eval("/repo") }()
	}
	time.Sleep(50 * time.Millisecond)
	close(release)
	wg.Wait()
	if evals != 1 || got[0] != "sha256:x" || got[1] != got[0] || got[2] != got[0] {
		t.Errorf("three asks made %d evals and got %q, want one eval's answer", evals, got)
	}
	failed := &identityMemo{}
	fail = true
	if _, ok := failed.eval("/repo"); ok {
		t.Fatal("a failed eval answered")
	}
	fail = false
	if id, ok := failed.eval("/repo"); !ok || id != "sha256:x" || evals != 3 {
		t.Errorf("after a failed eval the next ask got %q (ok %v) after %d evals, want a fresh eval", id, ok, evals)
	}
}

// THE LAUNCH'S PREWARM AND ITS IMAGE STEP SHARE ONE IDENTITY EVAL (XB-D57): a fresh launch with a
// slot asks the identity from both, and the eval runs once. The memo's own behavior is pinned above;
// this pins its call sites. Red with imageLoadOptions' EvalIdentity no longer the launch's memo, or
// startImagePrewarm no longer making one.
func TestALaunchsPrewarmAndImageStepShareOneIdentityEval(t *testing.T) {
	slotLaunchHome(t)
	var mu sync.Mutex
	evals := 0
	prev := identityEval
	identityEval = func(context.Context, string) (string, bool) {
		mu.Lock()
		defer mu.Unlock()
		evals++
		return "sha256:x", true
	}
	t.Cleanup(func() { identityEval = prev })
	ask := func(who string, opts image.AutoLoadOptions) {
		if opts.EvalIdentity == nil {
			t.Errorf("the %s's request carries no identity eval of the launch's", who)
			return
		}
		if id, ok := opts.EvalIdentity(opts.RepoRoot); !ok || id != "sha256:x" {
			t.Errorf("the %s's identity eval answered %q (ok %v)", who, id, ok)
		}
	}
	prewarmed := make(chan struct{})
	images := 0
	_, printed := fakePodmanLaunch(t, func(o *Options) {
		// The slot hands nothing: the refusal of a missing build (missingbuilds.go) would end the
		// launch before the image step this test counts.
		allowMissingPrograms(o)
		o.prewarmImage = func(opts image.AutoLoadOptions) {
			defer close(prewarmed)
			ask("prewarm", opts)
		}
		o.autoLoad = func(opts image.AutoLoadOptions) image.LoadResult {
			images++
			select {
			case <-prewarmed:
			case <-time.After(10 * time.Second):
				t.Error("the prewarm did not run")
			}
			ask("image step", opts)
			return image.LoadResult{OK: true, Ref: goldenImageRef}
		}
		o.BuildSlot = func(BuildSlotRequest) (map[string]entrypoint.ForkDelivery, map[string]TreeDelivery) {
			return map[string]entrypoint.ForkDelivery{"tool": {Reason: "test"}},
				map[string]TreeDelivery{treeKey: {Reason: "test"}}
		}
	})
	if images != 1 || evals != 1 {
		t.Errorf("the image step ran %d times and the identity was evaluated %d times, want once each\n%s", images,
			evals, printed)
	}
}

// NO HAND IS LOST (forkhanded.go's handedFileMu): the pool's advances record what each hands its
// jail at once, each a read-modify-write of the one record, and every one is kept. Red without the
// mutex: the hook between the read and the write lets every writer read the record before any
// writes it.
func TestTheDeliveryRecordKeepsEveryHandThePoolMakesAtOnce(t *testing.T) {
	tree := filepath.Join(t.TempDir(), "tree")
	prev := handedFileRead
	handedFileRead = func() { time.Sleep(20 * time.Millisecond) }
	t.Cleanup(func() { handedFileRead = prev })
	const n = 8
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := recordHandedFork(tree, fmt.Sprintf("bin%d", i), HandedFork{Key: fmt.Sprintf("k%d", i)}); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	got, err := readHandedForks(tree)
	if err != nil || len(got) != n {
		t.Errorf("the record holds %d of %d hands (%v): %+v", len(got), n, err, got)
	}
}

func packTreeLaunchHome(t *testing.T) {
	t.Helper()
	home := packHome(t)
	t.Setenv("YOLO_VERSION", "")
	t.Setenv("YOLO_PACK_ROOT", "")
	pack := t.TempDir()
	write := func(rel, body string) {
		t.Helper()
		p := filepath.Join(pack, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("pack.json", `{"contributes":[{"kind":"program","bin":"x","via":"pack","from":"tools/x","build":"make","run":"x"}]}`)
	write("tools/x/VERSION", "1\n")
	writeUserPacks(t, home, `[{"source":"file://`+pack+`","name":"fx"}]`)
}

func podmanLaunchCode(t *testing.T, mutate func(*Options)) (int, string) {
	t.Helper()
	ws := t.TempDir()
	bin, rec := t.TempDir(), t.TempDir()
	argvFile := filepath.Join(rec, "argv")
	script := "#!/bin/sh\nif [ \"$1\" = run ]; then printf '%s\\n' \"$@\" > " + argvFile + "\nfi\nexit 3\n"
	if err := os.WriteFile(filepath.Join(bin, "podman"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":/bin:/usr/bin")
	var stdout, stderr bytes.Buffer
	o := dispatchOptions(t, ws, "podman", &stdout, &stderr, nil)
	repo, _ := o.RepoRoot()
	o.PathExists = func(p string) bool { return p == filepath.Join(prebuiltBinDir(repo.Root), "yolo-entrypoint") }
	o.Exec = func([]string, string, []string, time.Duration) ExecResult { return ExecResult{Ran: true, RC: 0} }
	o.autoLoad = func(image.AutoLoadOptions) image.LoadResult { return image.LoadResult{OK: true, Ref: goldenImageRef} }
	store := t.TempDir()
	o.CapturesDir = func() string { return store }
	mutate(o)
	rc := Run(*o)
	return rc, stdout.String() + stderr.String()
}

func TestInterruptedPackTreeProgramCancelsContainerAndMacosUserWithExit130(t *testing.T) {
	t.Run("podman", func(t *testing.T) {
		packTreeLaunchHome(t)
		prewarmStopped := make(chan struct{})
		rc, out := podmanLaunchCode(t, func(o *Options) {
			o.prewarmImage = func(opts image.AutoLoadOptions) {
				<-opts.Context.Done()
				close(prewarmStopped)
			}
			o.autoLoad = func(image.AutoLoadOptions) image.LoadResult {
				t.Error("container image load must not run after build cancellation")
				return image.LoadResult{OK: true, Ref: goldenImageRef}
			}
			o.BuildSlot = func(r BuildSlotRequest) (map[string]entrypoint.ForkDelivery, map[string]TreeDelivery) {
				r.Forks.Interrupt.Scope(func(ctx context.Context) {
					_ = syscall.Kill(os.Getpid(), syscall.SIGINT)
					<-ctx.Done()
				})
				return map[string]entrypoint.ForkDelivery{"x": {Reason: "interrupted"}}, nil
			}
		})
		if rc != 130 {
			t.Fatalf("podman Run = %d, want 130\nout:\n%s", rc, out)
		}
		select {
		case <-prewarmStopped:
		case <-time.After(5 * time.Second):
			t.Fatal("imageprewarm was not stopped on exit-130 cancellation")
		}
		if !strings.Contains(out, "fx/x") || !strings.Contains(out, "yolo") {
			t.Errorf("cancellation message lacks interrupted build or yolo retry:\n%s", out)
		}
	})

	t.Run("macos-user", func(t *testing.T) {
		packTreeLaunchHome(t)
		ws := t.TempDir()
		var stdout, stderr bytes.Buffer
		o := dispatchOptions(t, ws, "macos-user", &stdout, &stderr, nil)
		o.MacosUserLaunchProbes = setUpMacProbes
		o.Getenv = func(name string) string {
			if name == "YOLO_SETUP" {
				return testSetupForRuntime("macos-user")
			}
			return ""
		}
		store := t.TempDir()
		o.CapturesDir = func() string { return store }
		o.MacosUserRun = func(_ *jsonx.OrderedMap, _ string, _, _ []string, _, _ string, _ macosuser.HomeOverlay, _ macosuser.HostContext, _ bool,
			_ *jsonx.OrderedMap, _ []packload.BlockedTool, _ macosuser.JailDaemons) int {
			t.Error("macos-user jail boot must not run after build cancellation")
			return 0
		}
		o.BuildSlot = func(r BuildSlotRequest) (map[string]entrypoint.ForkDelivery, map[string]TreeDelivery) {
			r.Forks.Interrupt.Scope(func(ctx context.Context) {
				_ = syscall.Kill(os.Getpid(), syscall.SIGINT)
				<-ctx.Done()
			})
			return map[string]entrypoint.ForkDelivery{"x": {Reason: "interrupted"}}, nil
		}
		if rc := Run(*o); rc != 130 {
			t.Fatalf("macos-user Run = %d, want 130\nstderr:\n%s", rc, stderr.String())
		}
		msg := stderr.String()
		if !strings.Contains(msg, "fx/x") || !strings.Contains(msg, "yolo") {
			t.Errorf("cancellation message lacks interrupted build or yolo retry:\n%s", msg)
		}
	})
}

func TestInterruptedUpdateWithServingGoodBuildCancelsWithExit130(t *testing.T) {
	slotLaunchHome(t)
	treeDir := t.TempDir()
	rc, out := podmanLaunchCode(t, func(o *Options) {
		o.Update = true
		o.prewarmImage = func(image.AutoLoadOptions) {}
		o.autoLoad = func(image.AutoLoadOptions) image.LoadResult {
			t.Error("container image load must not run when --update build is interrupted")
			return image.LoadResult{OK: true, Ref: goldenImageRef}
		}
		o.BuildSlot = func(r BuildSlotRequest) (map[string]entrypoint.ForkDelivery, map[string]TreeDelivery) {
			r.Forks.Interrupt.Scope(func(ctx context.Context) {
				_ = syscall.Kill(os.Getpid(), syscall.SIGINT)
				<-ctx.Done()
			})
			return map[string]entrypoint.ForkDelivery{"tool": {Key: "good-fork"}},
				map[string]TreeDelivery{treeKey: {Dir: treeDir, Entry: "good-tree"}}
		}
	})
	if rc != 130 {
		t.Fatalf("Run with interrupted --update = %d, want 130\nout:\n%s", rc, out)
	}
	if !strings.Contains(out, "yolo") {
		t.Errorf("cancellation message lacks yolo retry:\n%s", out)
	}
}

func TestInterruptedServedAdvancePreservesPFD25(t *testing.T) {
	slotLaunchHome(t)
	treeDir := t.TempDir()
	loaded := false
	_, printed := fakePodmanLaunch(t, func(o *Options) {
		o.prewarmImage = func(image.AutoLoadOptions) {}
		prevLoad := o.autoLoad
		o.autoLoad = func(opts image.AutoLoadOptions) image.LoadResult {
			loaded = true
			return prevLoad(opts)
		}
		o.BuildSlot = func(r BuildSlotRequest) (map[string]entrypoint.ForkDelivery, map[string]TreeDelivery) {
			r.Forks.Interrupt.Scope(func(ctx context.Context) {
				_ = syscall.Kill(os.Getpid(), syscall.SIGINT)
				<-ctx.Done()
			})
			return map[string]entrypoint.ForkDelivery{"tool": {Key: "good-fork"}},
				map[string]TreeDelivery{treeKey: {Dir: treeDir, Entry: "good-tree"}}
		}
	})
	if !loaded {
		t.Fatalf("served advance after SIGINT did not preserve PF-D25 and proceed to launch:\n%s", printed)
	}
}
