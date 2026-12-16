package cli

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/capture"
	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/perf"
)

func phaseCount(events []perf.Event, name string, kind perf.Kind) int {
	n := 0
	for _, e := range events {
		if e.Name == name && e.Kind == kind {
			n++
		}
	}
	return n
}

func TestTreeDeliveryTimingAtActualSlotCalls(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx := newTreesFixture(t, 1)
	fx.slot(t, "podman", 1, nil) // establish an admitted tree, without recording
	stubSpawn(t)
	for _, mode := range []string{"copied", "copy failed", "no copy root", "disabled"} {
		t.Run(mode, func(t *testing.T) {
			var events []perf.Event
			log := perf.New(nil, func(e perf.Event) { events = append(events, e) })
			if mode == "disabled" {
				log = perf.Disabled()
			}
			root := filepath.Join(t.TempDir(), "copies")
			if mode == "no copy root" {
				root = ""
			}
			if mode == "copy failed" {
				writeFile(t, root, "not a directory")
			}
			req := run.TreeBuildRequest{Trees: fx.trees, Platform: patchedTestPlatform, Runtime: "podman", Build: false, CopyRoot: root}
			_, got := runBuildSlot(run.BuildSlotRequest{Trees: &req, Perf: log}, io.Discard, false)
			d := got[fx.trees[0].Key()]
			wantCopy := mode != "no copy root"
			if mode == "copied" && d.Dir == "" {
				t.Fatalf("actual copy missing: %+v", d)
			}
			if mode == "copy failed" && !strings.Contains(d.Reason, "could not be copied") {
				t.Fatalf("copy did not fail: %+v", d)
			}
			for name, want := range map[string]bool{"preparation.admitted_read": true, "preparation.copy_install": wantCopy, "preparation.registration": false} {
				n := 0
				if want && mode != "disabled" {
					n = 1
				}
				if phaseCount(events, name, perf.KindStart) != n || phaseCount(events, name, perf.KindEnd) != n {
					t.Fatalf("%s expected %d actual span pairs: %+v", name, n, events)
				}
			}
			if mode == "copy failed" {
				found := false
				for _, e := range events {
					if e.Kind == perf.KindNote && e.Name == "preparation.copy_install" && strings.Contains(e.Detail, "failed:") {
						found = true
					}
				}
				if !found {
					t.Fatal("failed copy must have a factual failure note")
				}
			}
		})
	}
}

func TestEmptySlotTimingDoesNotClaimPreparation(t *testing.T) {
	var events []perf.Event
	runBuildSlot(run.BuildSlotRequest{Perf: perf.New(nil, func(e perf.Event) { events = append(events, e) })}, io.Discard, false)
	if len(events) != 0 {
		t.Fatalf("empty slot claimed work: %+v", events)
	}
}

func TestRegistrationTimingSkipsUnsupportedAndInJailCalls(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx := newTreesFixture(t, 1)
	for _, mode := range []string{"unsupported", "in jail"} {
		t.Run(mode, func(t *testing.T) {
			// Apple Container registers check-only preparation and macos-user registers Darwin
			// preparation (XB-D21 lifted for macos-user in YOLO-JAIL-50), so use an unknown
			// runtime for the unsupported mode.
			rt := "unknown"
			if mode == "in jail" {
				rt = "podman"
				t.Setenv("YOLO_VERSION", "test")
			}
			var events []perf.Event
			req := run.TreeBuildRequest{Trees: fx.trees, Platform: patchedTestPlatform, Runtime: rt, Build: false}
			runBuildSlot(run.BuildSlotRequest{Trees: &req, Perf: perf.New(nil, func(e perf.Event) { events = append(events, e) })}, io.Discard, false)
			if phaseCount(events, "preparation.registration", perf.KindStart) != 0 || phaseCount(events, "preparation.registration", perf.KindEnd) != 0 {
				t.Fatalf("skipped registration claimed timing: %+v", events)
			}
			if phaseCount(events, "preparation.copy_install", perf.KindStart) != 0 {
				t.Fatal("missing delivery claimed a copy")
			}
		})
	}
}

func TestRegistrationTimingSurroundsActualSubscriptionWrite(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx := newTreesFixture(t, 1)
	stubSpawn(t)
	previous := treeUpdateTiming
	treeUpdateTiming = func(packload.Fork) updateTiming { return timingNextLaunch }
	t.Cleanup(func() { treeUpdateTiming = previous })
	var events []perf.Event
	req := run.TreeBuildRequest{Trees: fx.trees, Platform: patchedTestPlatform, Runtime: "podman", Build: true}
	var out bytes.Buffer
	runBuildSlot(run.BuildSlotRequest{Trees: &req, Perf: perf.New(nil, func(e perf.Event) { events = append(events, e) })}, &out, false)
	subs, err := readPreparationSubscriptions(preparationRoot())
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, sub := range subs {
		if sub.Key == fx.trees[0].Key() {
			found = true
		}
	}
	if !found {
		t.Fatalf("timed registration never registered its actual selection: %s events=%+v", out.String(), events)
	}
	if phaseCount(events, "preparation.registration", perf.KindStart) != 1 || phaseCount(events, "preparation.registration", perf.KindEnd) != 1 {
		t.Fatalf("actual subscription write not timed: %+v", events)
	}
}

func TestRegistrationTimingReportsStartFailure(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx := newTreesFixture(t, 1)
	previousTiming, previousSpawn := treeUpdateTiming, preparationSpawn
	treeUpdateTiming = func(packload.Fork) updateTiming { return timingNextLaunch }
	preparationSpawn = func() error { return errors.New("synthetic start failure") }
	t.Cleanup(func() { treeUpdateTiming, preparationSpawn = previousTiming, previousSpawn })
	var events []perf.Event
	var out bytes.Buffer
	req := run.TreeBuildRequest{Trees: fx.trees, Platform: patchedTestPlatform, Runtime: "podman", Build: true}
	runBuildSlot(run.BuildSlotRequest{Trees: &req, Perf: perf.New(nil, func(e perf.Event) { events = append(events, e) })}, &out, false)
	if !strings.Contains(out.String(), "could not start the background builder") {
		t.Fatalf("missing repair notice: %s", out.String())
	}
	if phaseCount(events, "preparation.registration", perf.KindStart) != 1 || phaseCount(events, "preparation.registration", perf.KindEnd) != 1 {
		t.Fatalf("failed attempt not timed: %+v", events)
	}
	found := false
	for _, e := range events {
		if e.Kind == perf.KindNote && e.Name == "preparation.registration" && strings.Contains(e.Detail, "failed: synthetic start failure") {
			found = true
		}
	}
	if !found {
		t.Fatal("failed registration claimed no failure outcome")
	}
}

// THE POOL'S PHASES ARE SPANNED, each noting its key: a first build of each of two extensions
// records one preparation.build pair per key, and a check, where one runs, one preparation.check
// pair per check, so launch.fork_builds' time can be told apart by key and phase. Red if the pool's
// build or check slot stops spanning what it runs.
func TestThePoolSpansEachKeysBuildAndCheck(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx := newTreesFixture(t, 2)
	var mu sync.Mutex
	var events []perf.Event
	log := perf.New(nil, func(e perf.Event) { mu.Lock(); events = append(events, e); mu.Unlock() })
	req := run.TreeBuildRequest{Trees: fx.trees, Platform: patchedTestPlatform, Runtime: "podman", Workspace: t.TempDir(),
		Build: true, CopyRoot: filepath.Join(t.TempDir(), "trees.patched"), Interrupt: &run.ActInterrupt{}}
	_, got := runBuildSlot(run.BuildSlotRequest{Trees: &req, Perf: log}, io.Discard, false)
	for _, f := range fx.trees {
		if got[f.Key()].Dir == "" {
			t.Fatalf("%s was not delivered: %+v", f.Key(), got[f.Key()])
		}
	}
	for _, name := range []string{"preparation.build", "preparation.check"} {
		starts, ends := phaseCount(events, name, perf.KindStart), phaseCount(events, name, perf.KindEnd)
		if starts != ends {
			t.Errorf("%s: %d starts, %d ends", name, starts, ends)
		}
		if name == "preparation.build" && starts != len(fx.trees) {
			t.Errorf("%s: %d spans, want one per key (%d)", name, starts, len(fx.trees))
		}
		noted := map[string]bool{}
		for _, e := range events {
			if e.Kind == perf.KindNote && e.Name == name {
				noted[e.Detail] = true
			}
		}
		if starts > 0 && len(noted) == 0 {
			t.Errorf("%s spans note no key: %+v", name, events)
		}
	}
}

func TestCopyInstallSpanRecordsStructuredAttrs(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	store := &capture.Store{Dir: paths.CapturesDir()}
	staged, err := store.Stage("ext-attrs")
	if err != nil {
		t.Fatal(err)
	}
	prefix := packdecl.TreeReservedDir("tool-ext")
	tree := capture.TreeDir(staged)
	targetDir := filepath.Join(tree, filepath.FromSlash(prefix))
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		t.Fatal(err)
	}
	f1, f2 := []byte("hello\n"), []byte("world!!\n")
	if err := os.WriteFile(filepath.Join(targetDir, "a.js"), f1, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(targetDir, "b.js"), f2, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := capture.WriteManifest(staged, &capture.Manifest{
		Schema:       capture.ManifestSchema,
		Home:         "/home/agent",
		Platform:     patchedTestPlatform,
		Surfaces:     []string{".pi"},
		Excluded:     []string{},
		AbsoluteRefs: []capture.AbsoluteRef{},
		RefScan:      capture.RefScanFull,
		Relocatable:  true,
		Entries: []capture.ManifestEntry{
			{Path: ".pi", Kind: capture.KindDir, Mode: "0755"},
			{Path: ".pi/agent", Kind: capture.KindDir, Mode: "0755"},
			{Path: ".pi/agent/extensions", Kind: capture.KindDir, Mode: "0755"},
			{Path: prefix, Kind: capture.KindDir, Mode: "0755"},
			{Path: prefix + "/a.js", Kind: capture.KindFile, Mode: "0644", Size: int64(len(f1))},
			{Path: prefix + "/b.js", Kind: capture.KindFile, Mode: "0755", Size: int64(len(f2))},
		},
	}); err != nil {
		t.Fatal(err)
	}
	entry, err := store.AdmitEntry(staged)
	if err != nil {
		t.Fatal(err)
	}

	prevAdvance := treeAdvance
	treeAdvance = func(packload.Fork, advanceOptions) advanceResult {
		return advanceResult{delivery: entrypoint.ForkDelivery{Key: entry.Key}}
	}
	t.Cleanup(func() { treeAdvance = prevAdvance })

	f := packload.Fork{Pack: "treepack", Bin: "tool-ext"}

	runOnce := func(copyRoot string, reuse bool) (startAttrs, endAttrs map[string]string, dir string) {
		t.Helper()
		var events []perf.Event
		log := perf.NewTraced(nil, perf.MintTrace(), func(e perf.Event) { events = append(events, e) })
		req := run.TreeBuildRequest{
			Trees:       []packload.Fork{f},
			Platform:    patchedTestPlatform,
			Runtime:     "podman",
			Build:       true,
			CopyRoot:    copyRoot,
			ReuseCopies: reuse,
		}
		_, got := runBuildSlot(run.BuildSlotRequest{Trees: &req, Perf: log}, io.Discard, false)
		startAttrs, endAttrs = map[string]string{}, map[string]string{}
		for _, e := range events {
			if e.Name != "preparation.copy_install" {
				continue
			}
			for _, a := range e.Attrs {
				if e.Kind == perf.KindStart {
					startAttrs[a.Key] = a.Value
				} else if e.Kind == perf.KindEnd {
					endAttrs[a.Key] = a.Value
				}
			}
		}
		return startAttrs, endAttrs, got[f.Key()].Dir
	}

	// 1. Fresh per-launch copy (reuse=false)
	s1, e1, d1 := runOnce(filepath.Join(t.TempDir(), "copies"), false)
	if d1 == "" {
		t.Fatalf("per-launch copy returned empty dir (start=%+v end=%+v)", s1, e1)
	}
	if s1["key"] != f.Key() || s1["target"] != prefix || s1["reuse"] != "false" {
		t.Fatalf("per-launch start attrs = %+v", s1)
	}
	if (e1["mode"] != "reflink" && e1["mode"] != "copy") || e1["files"] != "2" || e1["bytes"] != "14" {
		t.Fatalf("per-launch end attrs = %+v", e1)
	}

	// 2. Reusable copy: first call copies, second call reuses.
	reuseRoot := filepath.Join(t.TempDir(), "reuse")
	s2, e2, d2 := runOnce(reuseRoot, true)
	if d2 == "" {
		t.Fatal("first reusable copy returned empty dir")
	}
	if s2["key"] != f.Key() || s2["target"] != prefix || s2["reuse"] != "true" {
		t.Fatalf("first reuse start attrs = %+v", s2)
	}
	if (e2["mode"] != "reflink" && e2["mode"] != "copy") || e2["files"] != "2" || e2["bytes"] != "14" {
		t.Fatalf("first reuse end attrs = %+v", e2)
	}

	s3, e3, d3 := runOnce(reuseRoot, true)
	if d3 != d2 {
		t.Fatalf("reused dir = %q, want %q", d3, d2)
	}
	if s3["key"] != f.Key() || s3["target"] != prefix || s3["reuse"] != "true" {
		t.Fatalf("second reuse start attrs = %+v", s3)
	}
	if e3["mode"] != "reused" || e3["files"] != "0" || e3["bytes"] != "0" {
		t.Fatalf("second reuse end attrs = %+v", e3)
	}
}
