package cli

// patchedadvance_test.go drives a PATCHED fork's advance (patchedadvance.go;
// docs/reference/patched-forks.md §6, §7, §8) against a real local upstream repository, with the build
// jail substituted: the first advance builds the newest fit and hands it; a launch inside the hour
// runs no git; a new tag moves the good build and reaps what no running jail was handed; a
// conflicting tag is said once and held with the previous build serving; a failed build backs off
// while the good build serves, and a build jail that never ran records nothing; the user's own
// failed edit is not held (PF-D23, patchedbase_test.go); a waiter takes the winner's failure
// (patchedrace_test.go); a Ctrl-C ends the advance and the jail starts on the good build (PF-D25);
// a lost record is recovered from the store; and `yolo capture` builds through the same swap.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/capture"
	"github.com/mschulkind-oss/yolo-jail/internal/capturerecords"
	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
	"github.com/mschulkind-oss/yolo-jail/internal/patchrecovery"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/pidlock"
	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
	"github.com/mschulkind-oss/yolo-jail/internal/testsupport"
)

// patchedTestPlatform is the platform the fake build jail's manifest reports: a container capture
// jail's on this machine, which `yolo capture` asks for.
var patchedTestPlatform = captureJailPlatform()

// syncBuffer is a bytes.Buffer safe to read while an advance writes it from another goroutine.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// patchedAdvanceFixture is newPatchedFixture with the advance's seams: a clock to step launches
// apart by, the build jail substituted, and the interruptible build run in this process.
type patchedAdvanceFixture struct {
	*patchedFixture
	// now is the fixture clock; writes go through setNow and other goroutines read it through clock.
	now            time.Time
	clockMu        sync.Mutex
	builds         []string // f.txt as each build saw it in its src/
	rc             int      // what the fake build jail exits with
	ran            bool     // whether the fake build jail writes the toolchain record (its build line ran)
	said           string   // a line the fake build jail's runtime prints on the jail's stderr before it exits, "" for none
	programBody    string   // optional exact executable bytes for intact-runtime fixtures
	programSymlink bool     // capture the program through a link to an admitted vendor target
	duringBuild    func()   // mutation hook for testing final guarded freshness admission
	child          int      // how many builds went through the child-process runner
	scoped         []bool   // per child build, whether an interrupt scope's context could cancel it
	// sharedLocks is set where other keys of the selection run beside the build in the slot's pool,
	// whose checks and walks hold their own record and mirror locks meanwhile (PPX-D13): the lock
	// assertion is then the single-key tests'.
	sharedLocks bool
	// beforeChild, when set (under mu), runs before each child build; false ends that build as
	// interrupted. It is the synchronized way to hold a build that a worker goroutine may already be
	// about to start, where reassigning forkBuildChild would race with it.
	beforeChild func(context.Context) bool
	// mu guards builds, child, scoped and beforeChild, which the pool's keys write at once.
	mu sync.Mutex
	// platform is what the fake build jail's manifest reports: a container capture jail's, unless a
	// host floor test makes it the floor's own (capture.Platform), which a materialize on the host
	// requires.
	platform string
	// relocatable records the fake build as the full reference scan found it free of its home, which
	// the host floor's materialize out of the jail's home requires.
	relocatable bool
	// captureHome is the capture home the fake build's manifest records, /home/agent when empty: a container
	// build jail's. A macos-user build records its staging home (macosuser.ForkBuildStagingRoot).
	captureHome string
}

// clock is patchedNow's reading of the fixture clock, safe beside setNow.
func (fx *patchedAdvanceFixture) clock() time.Time {
	fx.clockMu.Lock()
	defer fx.clockMu.Unlock()
	return fx.now
}

// setNow steps the fixture clock. Only the test goroutine calls it, so its own unlocked reads of
// now stay race-free.
func (fx *patchedAdvanceFixture) setNow(t time.Time) {
	fx.clockMu.Lock()
	defer fx.clockMu.Unlock()
	fx.now = t
}

func newPatchedAdvanceFixture(t *testing.T, follow string) *patchedAdvanceFixture {
	t.Helper()
	fx := &patchedAdvanceFixture{patchedFixture: newPatchedFixture(t, follow), now: time.Unix(1_900_000_000, 0), ran: true,
		platform: patchedTestPlatform}
	prevNow := patchedNow
	patchedNow = fx.clock
	t.Cleanup(func() { patchedNow = prevNow })
	withFakeCaptureJail(t, fx.buildJail(t))
	prevChild := forkBuildChild
	forkBuildChild = func(ctx context.Context, _ time.Duration, staging string, b forkBuild, s captureStreams,
		color bool) (int, bool) {
		fx.mu.Lock()
		hook := fx.beforeChild
		fx.mu.Unlock()
		if hook != nil && !hook(ctx) {
			return 130, false
		}
		fx.mu.Lock()
		fx.child++
		fx.scoped = append(fx.scoped, ctx.Done() != nil)
		fx.mu.Unlock()
		return forkBuildRunJail(staging, b, s, color), false
	}
	t.Cleanup(func() { forkBuildChild = prevChild })
	// Registered last so it runs first: every shared preparation worker is stopped before the
	// seams above are restored under it.
	t.Cleanup(fx.stopWorkers)
	return fx
}

// buildJail is the fake build jail: it records the patched f.txt the build saw, checks the build
// sees no .git and holds no record or mirror lock, and leaves a program whose bytes are that f.txt's.
func (fx *patchedAdvanceFixture) buildJail(t *testing.T) func(run.Options) int {
	return func(o run.Options) int {
		if o.OnRuntimeResolved != nil {
			rt := "podman"
			if selected := pipelineBackend(o); selected != "" {
				rt = selected
			}
			if err := o.OnRuntimeResolved(rt); err != nil {
				t.Fatalf("record fixture runtime: %v", err)
			}
		}
		src := filepath.Join(o.Workspace, forkSourceLeaf)
		data, err := os.ReadFile(filepath.Join(src, "f.txt"))
		if err != nil {
			t.Errorf("the patched source is not in the build's src/: %v", err)
			return 1
		}
		if _, err := os.Lstat(filepath.Join(src, ".git")); err == nil {
			t.Error("the build's src/ holds a .git, which the build could read and write")
		}
		if !fx.sharedLocks {
			assertNoPackStoreLockHeld(t)
		}
		fx.mu.Lock()
		fx.builds = append(fx.builds, string(data))
		fx.mu.Unlock()
		if fx.ran {
			writeFile(t, filepath.Join(o.Workspace, forkToolchainLeaf), "image-identity\n")
		}
		if fx.said != "" {
			// As a launch relays a runtime that refused: its own error on the jail's stderr, between
			// the keeper's lines on the launch's.
			fmt.Fprintln(o.Stderr, "keeper: started, pid 42")
			fmt.Fprintln(jailStderr(o), fx.said)
			fmt.Fprintln(o.Stderr, "keeper: done")
		}
		if fx.rc != 0 && fx.ran {
			// As the real driver ends a build line that failed: the line's own status recorded, and 1.
			writeFile(t, filepath.Join(o.Workspace, capture.InstallerStatusLeaf), strconv.Itoa(fx.rc)+"\n")
			return 1
		}
		if fx.rc != 0 {
			return fx.rc
		}
		body := fx.programBody
		if body == "" {
			sum := sha256.Sum256(data)
			body = "#!/bin/sh\n# " + hex.EncodeToString(sum[:]) + "\n"
		}
		out := filepath.Join(o.Workspace, captureOutLeaf)
		tree := capture.TreeDir(out)
		home := fx.captureHome
		if home == "" {
			home = "/home/agent"
		}
		programPath := filepath.Join(tree, ".local", "bin", "tool")
		if fx.programSymlink {
			target := filepath.Join(tree, ".local", "share", "vendor", "1.0", "vendor")
			writeFile(t, target, body)
			if err := os.MkdirAll(filepath.Dir(programPath), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(target, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("../share/vendor/1.0/vendor", programPath); err != nil {
				t.Fatal(err)
			}
		} else {
			writeFile(t, programPath, body)
			if err := os.Chmod(programPath, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		entries := []capture.ManifestEntry{
			{Path: ".local", Kind: capture.KindDir, Mode: "0755"},
			{Path: ".local/bin", Kind: capture.KindDir, Mode: "0755"},
		}
		if fx.programSymlink {
			entries = append(entries,
				capture.ManifestEntry{Path: ".local/bin/tool", Kind: capture.KindSymlink, Target: "../share/vendor/1.0/vendor"},
				capture.ManifestEntry{Path: ".local/share", Kind: capture.KindDir, Mode: "0755"},
				capture.ManifestEntry{Path: ".local/share/vendor", Kind: capture.KindDir, Mode: "0755"},
				capture.ManifestEntry{Path: ".local/share/vendor/1.0", Kind: capture.KindDir, Mode: "0755"},
				capture.ManifestEntry{Path: ".local/share/vendor/1.0/vendor", Kind: capture.KindFile, Mode: "0755", Size: int64(len(body))})
		} else {
			entries = append(entries, capture.ManifestEntry{Path: ".local/bin/tool", Kind: capture.KindFile, Mode: "0755", Size: int64(len(body))})
		}
		m := &capture.Manifest{Schema: capture.ManifestSchema, Home: home, Platform: fx.platform,
			Surfaces: []string{".local"}, Excluded: capture.DefaultExcludes(), Entries: entries}
		if fx.relocatable {
			m.RefScan, m.Relocatable = capture.RefScanFull, true
		}
		if err := capture.WriteManifest(out, m); err != nil {
			t.Fatal(err)
		}
		if fx.duringBuild != nil {
			fx.duringBuild()
		}
		return 0
	}
}

// assertNoPackStoreLockHeld fails when any pack-store lock (a check record's, a mirror's) is held
// while the build runs: the record lock is never held across a build, nor the mirror lock (§6.6).
func assertNoPackStoreLockHeld(t *testing.T) {
	t.Helper()
	locks, _ := filepath.Glob(filepath.Join(paths.PacksDir(), "locks", "*.lock"))
	for _, p := range locks {
		f, err := os.OpenFile(p, os.O_RDWR, 0)
		if err != nil {
			continue
		}
		if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
			t.Errorf("the pack store lock %s is held across the build", filepath.Base(p))
		} else {
			_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		}
		f.Close()
	}
}

// fork is the fixture's patched fork as the selection reads it.
func (fx *patchedAdvanceFixture) fork(t *testing.T) packload.Fork {
	t.Helper()
	for _, f := range packload.Forks(selectConfiguredHostPacks().packs) {
		if f.Key() == "forkpack/tool" {
			return f
		}
	}
	t.Fatal("the fixture's selection carries no fork forkpack/tool")
	return packload.Fork{}
}

// launch runs one fresh launch's advance and returns it, what it printed, and what it handed.
func (fx *patchedAdvanceFixture) launch(t *testing.T, runtime string) (advanceResult, string, []run.HandedFork) {
	t.Helper()
	return fx.launchOn(t, runtime, patchedTestPlatform)
}

// launchOn is launch for platform: the advance a launch on that platform's backend runs.
func (fx *patchedAdvanceFixture) launchOn(t *testing.T, runtime, platform string) (advanceResult, string, []run.HandedFork) {
	t.Helper()
	var out, errw syncBuffer
	var handed []run.HandedFork
	r := advancePatchedFork(fx.fork(t), advanceOptions{platform: platform, runtime: runtime,
		workspace: "/ws", out: &out, errw: &errw, launch: true,
		hand: func(_ string, h run.HandedFork) error { handed = append(handed, h); return nil }})
	return r, out.String() + errw.String(), handed
}

func (fx *patchedAdvanceFixture) record(t *testing.T) *packsrc.CheckRecord {
	t.Helper()
	return patchedRecord(t)
}

// later steps the clock past the check's interval.
func (fx *patchedAdvanceFixture) later(d time.Duration) { fx.setNow(fx.now.Add(d)) }

// firstAdvance is the state every later test starts from: v1.1.0 takes the clean series and the first advance builds it.
func firstAdvance(t *testing.T) (fx *patchedAdvanceFixture, v11, v12 string, r advanceResult, out string, handed []run.HandedFork) {
	t.Helper()
	fx = newPatchedAdvanceFixture(t, "")
	v11 = fx.commit(t, "v1.1.0", map[int]string{14: "fourteen"})
	r, out, handed = fx.launch(t, "podman")
	return
}

func storeEntryExists(key string) bool {
	_, err := (&capture.Store{Dir: paths.CapturesDir()}).Resolve(key)
	return err == nil
}

// A patch application failure stops the advance before an older fit can be built.
func TestPatchFailureStopsBeforeAnOlderFitBuilds(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	t.Setenv("YOLO_ALLOW_PATCH_FAILURES", "")
	fx := newPatchedAdvanceFixture(t, "")
	fx.commit(t, "v1.1.0", map[int]string{14: "fourteen"})
	fx.commit(t, "v1.2.0", map[int]string{14: "fourteen", 11: "eleven"})
	r, out, _ := fx.launch(t, "podman")
	if len(fx.builds) != 0 || r.built || !r.failed || r.patchFailure == nil || r.delivery.PatchFailure == nil ||
		r.patchFailure.Kind != "conflict" || r.patchFailure.Target.Tag != "v1.2.0" || r.patchFailure.Member != "0001-ten.patch" ||
		len(r.patchFailure.Paths) != 1 || r.patchFailure.Paths[0] != "f.txt" || fx.record(t).Good != nil {
		t.Fatalf("patch failure built an older fit, lost typed target detail, or wrote Good: builds=%d result=%+v record=%+v\n%s",
			len(fx.builds), r, fx.record(t).Good, out)
	}
}

// THE FIRST ADVANCE builds the clean bootstrap at v1.1.0, writes the good build after the admit,
// records the build's fork, series and tree, pins nothing, and hands the jail the build under the record lock.
func TestAFirstAdvanceBuildsTheNewestFitAndHandsIt(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx, v11, _, r, out, handed := firstAdvance(t)
	if len(fx.builds) != 1 || fx.builds[0] != lines30(map[int]string{10: "ten", 12: "twelve", 14: "fourteen"}) {
		t.Fatalf("builds = %q, want one of v1.1.0 with the series applied\n%s", fx.builds, out)
	}
	if fx.child != 0 {
		t.Error("a first advance's build ran as a child: a Ctrl-C there must end the launch, as a cold install's does")
	}
	rec := fx.record(t)
	g := rec.Good
	if g == nil || g.Commit != v11 || g.Tag != "v1.1.0" || g.Entry != r.delivery.Key || g.Tree == "" || g.Patches != 2 ||
		g.Read == nil {
		t.Fatalf("the good build = %+v, want v1.1.0's admitted build handed as %q", g, r.delivery.Key)
	}
	if len(handed) != 1 || handed[0].Key != g.Entry || handed[0].Fork != "forkpack/tool" || handed[0].Tag != "v1.1.0" ||
		handed[0].Patches != 2 || handed[0].Commit != v11 {
		t.Errorf("handed %+v, want the good build with its label", handed)
	}
	for _, w := range []string{"built fork forkpack/tool: v1.1.0 (" + shortSHA(v11) + ") + 2 patches; this jail runs it"} {
		if !strings.Contains(out, w) {
			t.Errorf("the first advance lacks %q:\n%s", w, out)
		}
	}
	entry, err := (&capture.Store{Dir: paths.CapturesDir()}).Resolve(g.Entry)
	if err != nil {
		t.Fatal(err)
	}
	recs, _ := entrypoint.ReadBuildReceipts(capture.ReceiptsPath(entry.Root))
	series, _ := fx.fork(t).ReadSeries()
	if len(recs) != 1 || recs[0].Fork != "forkpack/tool" || recs[0].Series != series.Digest || recs[0].Tree != g.Tree ||
		recs[0].Tag != "v1.1.0" || recs[0].Version != "1.1.0" || recs[0].Source != "git+file://"+fx.repo ||
		recs[0].Revision != v11 {
		t.Errorf("the build receipt = %+v", recs)
	}
	if got := pinnedCommit(t); got != "" {
		t.Errorf("the advance pinned the patched fork at %s", got)
	}
}

func TestFreshAdmissionRejectsRecipeChangeDuringBuild(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx := newPatchedAdvanceFixture(t, "")
	fx.commit(t, "v1.1.0", map[int]string{14: "fourteen"})
	first, _, _ := fx.launch(t, "podman")
	if first.failed || first.delivery.Key == "" {
		t.Fatalf("initial admitted build = %+v", first)
	}
	fx.commit(t, "v1.2.0", map[int]string{14: "fourteen", 20: "twenty"})
	fx.duringBuild = func() {
		patches, err := filepath.Glob(filepath.Join(fx.forkDir, "patches", "*.patch"))
		if err != nil || len(patches) == 0 {
			t.Fatalf("locate series recipe during build: files=%v err=%v", patches, err)
		}
		data, err := os.ReadFile(patches[0])
		if err != nil {
			t.Fatal(err)
		}
		changed := bytes.Replace(data, []byte("Subject: [PATCH 1/2]"), []byte("Subject: [PATCH 1/2] changed"), 1)
		if bytes.Equal(changed, data) {
			t.Fatal("series patch subject was not found")
		}
		if err := os.WriteFile(patches[0], changed, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	req := forkRequest(t, fx, "podman")
	req.FreshUpdate = true
	var output syncBuffer
	delivered, _ := runBuildSlot(run.BuildSlotRequest{Forks: &req, MaxBuilds: 1}, &output, false)
	got := delivered["tool"]
	if got.Key != "" || got.Reason == "" {
		t.Fatalf("stale recipe was admitted or handed after changing during build: %+v\n%s", got, output.String())
	}
	if rec := fx.record(t); rec.Good == nil || rec.Good.Entry != first.delivery.Key {
		t.Fatalf("stale fresh build replaced the previously admitted generation: %+v", rec.Good)
	}
}

func TestFreshCheckBypassesHeldRecentStampAndReusesAdmittedBuild(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx := newPatchedAdvanceFixture(t, "")
	initial, _, _ := fx.launch(t, "podman")
	if initial.delivery.Key == "" || len(fx.builds) != 1 {
		t.Fatalf("fixture did not admit one serving build: result=%+v builds=%d", initial, len(fx.builds))
	}
	fx.writeUserConfig(t, `,"agent_updates":{"forkpack":false}`)
	fork := fx.fork(t)
	identity, err := freshPreparationIdentity(fork, patchedTestPlatform)
	if err != nil {
		t.Fatal(err)
	}
	boundary, err := patchedAdvanceStore(true).CheckBoundary(fork.Key())
	if err != nil {
		t.Fatal(err)
	}
	before := fx.record(t)
	got := advancePatchedFork(fork, advanceOptions{platform: patchedTestPlatform, runtime: "podman",
		workspace: "/ws", launch: true, out: io.Discard, errw: io.Discard,
		report:     newBuildReport("/ws", "podman", io.Discard, false),
		freshCheck: true, freshBoundary: boundary, freshIdentity: identity})
	if got.failed || got.delivery.Key != initial.delivery.Key || len(fx.builds) != 1 {
		t.Fatalf("fresh verification rebuilt or lost the admitted unchanged artifact: result=%+v builds=%d", got, len(fx.builds))
	}
	after := fx.record(t)
	if after.Seq != before.Seq+1 || after.Check == nil || !after.Fresh.Qualifies(boundary, identity) {
		t.Fatalf("fresh request did not record one qualifying post-registration check: before=%+v after=%+v", before, after)
	}

	// A changed recipe after registration refuses instead of retargeting the request.
	changed := fork
	changed.Build += " echo changed"
	checkSeq := after.Seq
	refused := advancePatchedFork(changed, advanceOptions{platform: patchedTestPlatform, runtime: "podman",
		workspace: "/ws", launch: true, out: io.Discard, errw: io.Discard,
		report:     newBuildReport("/ws", "podman", io.Discard, false),
		freshCheck: true, freshBoundary: *after.Fresh, freshIdentity: identity})
	if !refused.failed || refused.delivery.Key != "" || fx.record(t).Seq != checkSeq {
		t.Fatalf("recipe edit was retargeted: result=%+v checks=%d→%d", refused, checkSeq, fx.record(t).Seq)
	}
}

// INSIDE THE OLD HOUR, NOTHING PENDING: the next launch probes the upstream (one ls-remote, LPC-D6; P4 is
// retired), fetches and replays nothing, and hands the same build, building nothing.
func TestALaunchInsideTheOldHourOnlyProbes(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	stubAtLaunchTiming(t)
	fx, _, _, r, _, _ := firstAdvance(t)
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not on PATH")
	}
	dir := t.TempDir()
	logPath := filepath.Join(dir, "log")
	writeFile(t, filepath.Join(dir, "git"), "#!/bin/sh\necho \"$@\" >> "+shquote.Quote(logPath)+"\nexec "+
		shquote.Quote(realGit)+" \"$@\"\n")
	if err := os.Chmod(filepath.Join(dir, "git"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	// The store's git named by its path, so no answer this process already has (`git version`'s,
	// asked once per binary) can stand in for a run.
	prev := patchedAdvanceStore
	patchedAdvanceStore = func(launch bool) *packsrc.Store {
		s := prev(launch)
		s.Git = filepath.Join(dir, "git")
		return s
	}
	t.Cleanup(func() { patchedAdvanceStore = prev })
	fx.later(packsrc.LaunchCheckThrottle + time.Minute)
	again, out, _ := fx.launch(t, "podman")
	if again.delivery.Key != r.delivery.Key || len(fx.builds) != 1 {
		t.Errorf("the second launch handed %+v after %d builds, want the first's build and no new one\n%s",
			again.delivery, len(fx.builds), out)
	}
	logged, _ := os.ReadFile(logPath)
	for _, sub := range []string{" fetch ", " clone ", " am ", " apply "} {
		if strings.Contains(" "+string(logged)+" ", sub) {
			t.Errorf("a launch whose upstream had not moved ran git%s:\n%s", sub, logged)
		}
	}
	if !strings.Contains(string(logged), "ls-remote") {
		t.Errorf("a launch inside the old hour did not probe the upstream:\n%s", logged)
	}
}

// A NEW TAG MOVES THE GOOD BUILD, once that build is admitted, says so, and reaps the build it
// replaced, which no running jail was handed; one a running jail was handed is kept.
func TestANewTagMovesTheGoodBuildAndReapsTheOld(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	for _, handedOld := range []bool{false, true} {
		t.Run(map[bool]string{false: "reaped", true: "kept while a jail runs it"}[handedOld], func(t *testing.T) {
			fx, v11, _, r, _, _ := firstAdvance(t)
			old := r.delivery.Key
			if handedOld {
				root := paths.PackTreeRoot("yolo-other")
				writeFile(t, filepath.Join(root, "20261004T000000Z-1.forks.json"),
					`{"schema":1,"forks":{"tool":{"key":"`+old+`","fork":"forkpack/tool"}}}`)
			}
			v13 := fx.commit(t, "v1.3.0", map[int]string{14: "fourteen", 20: "twenty"})
			fx.later(2 * time.Hour)
			moved, out, handed := fx.launch(t, "podman")
			if moved.delivery.Key == "" || moved.delivery.Key == old || len(fx.builds) != 2 {
				t.Fatalf("the launch after v1.3.0 handed %+v after %d builds\n%s", moved.delivery, len(fx.builds), out)
			}
			if fx.child != 1 {
				t.Errorf("the build of a newer upstream, with a good build serving, ran %d times as a child, want 1", fx.child)
			}
			for _, w := range []string{"upstream moved — v1.3.0 (" + shortSHA(v13) + ") is newer than the good build v1.1.0 (" + shortSHA(v11) + ")",
				"a Ctrl-C starts this jail on the good build v1.1.0",
				"updated fork forkpack/tool: v1.1.0 (" + shortSHA(v11) + ") → v1.3.0 (" + shortSHA(v13) + "), 2 patches; this jail runs the new build"} {
				if !strings.Contains(out, w) {
					t.Errorf("the moving launch lacks %q:\n%s", w, out)
				}
			}
			if g := fx.record(t).Good; g.Commit != v13 || g.Entry != moved.delivery.Key || len(handed) != 1 || handed[0].Key != g.Entry {
				t.Errorf("good build %+v, handed %+v", g, handed)
			}
			if got := storeEntryExists(old); got != handedOld {
				t.Errorf("the replaced build exists = %v, want %v (handed to a running jail: %v)", got, handedOld, handedOld)
			}
		})
	}
}

// A CONFLICTING TAG IS FATAL BY DEFAULT: the old build remains available but the delivery carries
// the failure. The exact foreground bypass may continue on that admitted build without clearing it.
func TestAConflictingTagFailsAndOnlyExplicitBypassContinues(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx, v11, _, r, _, _ := firstAdvance(t)
	v14 := fx.commit(t, "v1.4.0", map[int]string{14: "fourteen", 11: "eleven-again"})
	fx.later(2 * time.Hour)
	failed, out, _ := fx.launch(t, "podman")
	if !failed.failed || failed.delivery.Key != r.delivery.Key || failed.patchFailure == nil ||
		failed.delivery.PatchFailure == nil || len(fx.builds) != 1 {
		t.Fatalf("the conflicting tag was not rejected with the admitted build retained: %+v, builds=%d\n%s",
			failed, len(fx.builds), out)
	}
	if !strings.Contains(out, "0001-ten.patch") || !strings.Contains(out, "v1.4.0 ("+shortSHA(v14)+")") {
		t.Fatalf("the concrete conflict was not reported:\n%s", out)
	}
	// PF-D83: the build is here, so the block offers the patch failure's own hatch, naming what it
	// runs, and the delivery names that build for a jail launch's block.
	if !strings.Contains(out, "\nStart anyway:\n  run v1.1.0 ("+shortSHA(v11)+") + 2 patches:\n  YOLO_ALLOW_PATCH_FAILURES=forkpack/tool yolo\n") || !strings.Contains(failed.delivery.Runs, "v1.1.0 ("+shortSHA(v11)+")") {
		t.Errorf("the bypass does not name the build it runs (delivery %+v):\n%s", failed.delivery, out)
	}
	// IN A JAIL LAUNCH'S SLOT the act hands the same, and prints no block: the launch prints it
	// (run's patchfailures.go), before refusing.
	fx.later(2 * time.Hour)
	slotted, term := fx.launchReported(t)
	if slotted.delivery.Key != r.delivery.Key || slotted.delivery.PatchFailure == nil || slotted.delivery.Runs == "" ||
		strings.Contains(term, "ERROR: ") || strings.Contains(term, "Continuing with ") {
		t.Errorf("the slot's act handed %+v, or printed the launch's block:\n%s", slotted.delivery, term)
	}
	t.Setenv("YOLO_ALLOW_PATCH_FAILURES", "1")
	continued, out, _ := fx.launch(t, "podman")
	if continued.failed || continued.delivery.Key != r.delivery.Key || continued.patchFailure == nil || len(fx.builds) != 1 {
		t.Fatalf("the exact compatible bypass did not continue on the admitted build: %+v\n%s", continued, out)
	}
	if fx.record(t).PatchFailure == nil {
		t.Fatal("the compatible bypass cleared persistent patch-failure authority")
	}
	t.Setenv("YOLO_ALLOW_PATCH_FAILURES", "")
	fx.later(2 * time.Hour)
	again, out, _ := fx.launch(t, "podman")
	if !again.failed || again.delivery.Key != r.delivery.Key || again.patchFailure == nil || len(fx.builds) != 1 {
		t.Errorf("a repeated cached failure was not refused without rebuilding: %+v\n%s", again, out)
	}
	f := fx.fork(t)
	series, _ := f.ReadSeries()
	in, _, _, _ := f.CheckWant(series).Inputs()
	suffix := run.HeldSuffix(f, fx.record(t), in, series.Digest, forkBuild{Fork: f, Series: series}.recipe())
	if !strings.Contains(suffix, "held at v1.1.0 ("+shortSHA(v11)+"): upstream v1.4.0 ("+shortSHA(v14)+")") {
		t.Errorf("the fatal cached failure suffix is %q", suffix)
	}
}

// A BUILD JAIL THAT NEVER RAN THE BUILD LINE, WHILE A GOOD BUILD SERVES, STOPS THE LAUNCH (PD-NF1,
// superseding PF-D21's "not a failed build"): it is recorded as the candidate's failed build, with its
// cause and the back-off; the line relays what the jail said last, on a line of its own (PPX-D42),
// and names the step (Apple Container's own besides); the error block follows, naming the jail as
// what to fix, `yolo capture` and the hatches; inside the back-off the next launch stops on the record
// with no build; YOLO_USE_CACHED_GOOD's fellow YOLO_ALLOW_PATCH_FAILURES runs the good build; and
// `yolo capture` builds it. The jail runs as the child a serving advance runs (forkBuildChild), so
// this is red if that closure stops handing the child the act's teed writers, as well as if the act
// stops relaying (PPX-D39).
func TestABuildJailThatNeverRanStopsTheLaunch(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	for _, env := range patchrecovery.Scoped {
		t.Setenv(env, "")
	}
	allowAppleContainerBuild(t)
	fx, _, _, r, _, _ := firstAdvance(t)
	v13 := fx.commit(t, "v1.3.0", map[int]string{14: "fourteen", 20: "twenty"})
	fx.rc, fx.ran, fx.said = 125, false, "Error: the fixture's runtime refused the container"
	fx.later(2 * time.Hour)
	children := fx.child
	got, out, _ := fx.launch(t, "container")
	pf := got.delivery.PatchFailure
	if !got.failed || pf == nil || pf.Kind != packsrc.PatchFailureBuild || pf.Cause != packsrc.BuildCauseJail ||
		pf.Target.Commit != v13 || got.delivery.Key != r.delivery.Key {
		t.Fatalf("handed %+v, want the launch stopped on the jail beside the good build\n%s", got, out)
	}
	if fx.child == children {
		t.Fatalf("the build did not run as a child, which this test is about:\n%s", out)
	}
	for _, w := range []string{"fork forkpack/tool: its build jail exited 125 before its build line ran — the error " +
		"below names the ways on",
		"\n    Error: the fixture's runtime refused the container\n",
		"  Fix what it names, then `yolo capture tool` builds it",
		"On Apple Container a capture jail cannot start beside a running jail: if that is what stopped it, " +
			"`yolo capture tool` builds it once the other jails stop",
		"ERROR: forkpack/tool: yolo could not build upstream v1.3.0 (" + shortSHA(v13) + ")",
		"  Cause: its build jail exited 125 before its build line ran\n",
		"fix what stopped its build jail", "    yolo capture tool\n",
		"YOLO_ALLOW_PATCH_FAILURES=forkpack/tool yolo", "YOLO_USE_CACHED_GOOD=forkpack/tool yolo"} {
		if !strings.Contains(out, w) {
			t.Errorf("the lines lack %q:\n%s", w, out)
		}
	}
	for _, w := range []string{"((", "))", "once the runtime starts jails again", "still running v1.1.0",
		"the next fresh launch tries too", "YOLO_ALLOW_OLDER_UPSTREAM"} {
		if strings.Contains(out, w) {
			t.Errorf("the lines still say %q:\n%s", w, out)
		}
	}
	recorded := false
	for _, o := range fx.record(t).Outcomes {
		recorded = recorded || o.Kind == packsrc.OutcomeBuildFailed && o.Commit == v13 && o.Cause == packsrc.BuildCauseJail
	}
	if !recorded {
		t.Errorf("a build jail that never ran was not recorded as the candidate's failed build: %+v", fx.record(t).Outcomes)
	}
	fx.later(time.Minute)
	again, out, _ := fx.launch(t, "container")
	if again.delivery.PatchFailure == nil || again.delivery.PatchFailure.Cause != packsrc.BuildCauseJail || len(fx.builds) != 2 ||
		!strings.Contains(out, "fix what stopped its build jail") {
		t.Errorf("inside the back-off the next launch did not stop on the record with no build (%d builds): %+v\n%s",
			len(fx.builds), again, out)
	}
	t.Setenv(patchrecovery.AllowPatchFailuresEnv, "forkpack/tool")
	if continued, out, _ := fx.launch(t, "container"); continued.failed || continued.delivery.Key != r.delivery.Key ||
		len(fx.builds) != 2 || !strings.Contains(out, "Continuing with v1.1.0") {
		t.Errorf("the hatch did not run the good build past the jail: %+v\n%s", continued, out)
	}
	t.Setenv(patchrecovery.AllowPatchFailuresEnv, "")
	fx.rc, fx.ran, fx.said = 0, true, ""
	var capOut, capErr syncBuffer
	if rc := capturePatchedFork(fx.fork(t), &capOut, &capErr, false); rc != 0 || len(fx.builds) != 3 {
		t.Fatalf("`yolo capture` did not build it: rc=%d builds=%d\n%s%s", rc, len(fx.builds), capOut.String(), capErr.String())
	}
	if moved, out, _ := fx.launch(t, "container"); moved.failed || moved.delivery.PatchFailure != nil ||
		moved.delivery.Key == r.delivery.Key {
		t.Errorf("after the capture the launch did not run the new build: %+v\n%s", moved, out)
	}
}

func mustRead(t *testing.T, p string) string {
	t.Helper()
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// A CTRL-C DURING THE BUILD ends the advance, not the launch (PF-D25): the jail starts on the good
// build, nothing is recorded, and the next launch builds it.
func TestACtrlCDuringTheBuildStartsTheJailOnTheGoodBuild(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx, v11, _, r, _, _ := firstAdvance(t)
	v13 := fx.commit(t, "v1.3.0", map[int]string{14: "fourteen", 20: "twenty"})
	fx.later(2 * time.Hour)
	prev := forkBuildChild
	forkBuildChild = func(ctx context.Context, _ time.Duration, _ string, _ forkBuild, _ captureStreams, _ bool) (int, bool) {
		_ = syscall.Kill(os.Getpid(), syscall.SIGINT)
		select {
		case <-ctx.Done():
		case <-time.After(eventGuard):
			t.Error("the Ctrl-C did not reach the advance")
		}
		return 130, false
	}
	got, out, handed := fx.launch(t, "podman")
	forkBuildChild = prev
	if got.patchFailure != nil || got.delivery.PatchFailure != nil || got.delivery.Key != r.delivery.Key || len(handed) != 1 || handed[0].Key != r.delivery.Key {
		t.Fatalf("after the Ctrl-C the jail is handed %+v (recorded %+v), want the good build\n%s", got.delivery, handed, out)
	}
	if !strings.Contains(out, "the update was interrupted — this jail starts on the good build v1.1.0 ("+shortSHA(v11)+") + 2 patches") {
		t.Errorf("the interrupted advance does not say what the jail starts on:\n%s", out)
	}
	for _, o := range fx.record(t).Outcomes {
		if o.Commit == v13 && o.Kind == packsrc.OutcomeBuildFailed {
			t.Errorf("an interrupted build was recorded as failed: %+v", o)
		}
	}
	fx.later(time.Minute)
	if moved, out, _ := fx.launch(t, "podman"); moved.delivery.Key == r.delivery.Key {
		t.Errorf("the launch after the Ctrl-C did not build the candidate:\n%s", out)
	}
}

// A LOST CHECK RECORD COSTS A LOOKUP, NOT A REBUILD (§6.2): the store's newest build of the fork
// under the manifest's recipe is the good build again, said once.
func TestALostCheckRecordIsRecoveredFromTheStore(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx, v11, _, r, _, _ := firstAdvance(t)
	store := &packsrc.Store{Dir: paths.PacksDir()}
	if err := os.Remove(store.CheckRecordPath("forkpack/tool")); err != nil {
		t.Fatal(err)
	}
	got, out, _ := fx.launch(t, "podman")
	if got.delivery.Key != r.delivery.Key || len(fx.builds) != 1 {
		t.Errorf("after the record was lost the launch handed %+v after %d builds\n%s", got.delivery, len(fx.builds), out)
	}
	if !strings.Contains(out, "recovered its good build v1.1.0 ("+shortSHA(v11)+") from the capture store") {
		t.Errorf("the recovery is not said:\n%s", out)
	}
}

// `yolo capture <bin>` OF A PATCHED FORK builds the candidate through the swap, pins nothing, and
// with nothing pending rebuilds the good build's own inputs.
func TestCaptureOfAPatchedForkBuildsThroughTheSwap(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx := newPatchedAdvanceFixture(t, "")
	v11 := fx.commit(t, "v1.1.0", map[int]string{14: "fourteen"})
	var out, errw bytes.Buffer
	if rc := captureHost([]string{"tool"}, &out, &errw, false); rc != 0 {
		t.Fatalf("capture rc=%d\n%s\n%s", rc, out.String(), errw.String())
	}
	if g := fx.record(t).Good; g == nil || g.Commit != v11 || len(fx.builds) != 1 {
		t.Fatalf("capture's good build = %+v after %d builds", g, len(fx.builds))
	}
	if got := pinnedCommit(t); got != "" {
		t.Errorf("capture pinned the patched fork at %s", got)
	}
	out.Reset()
	if rc := captureHost([]string{"tool"}, &out, &errw, false); rc != 0 || len(fx.builds) != 2 {
		t.Fatalf("a second capture rc=%d after %d builds, want a rebuild of the good build\n%s", rc, len(fx.builds), errw.String())
	}
	if !strings.Contains(out.String(), "rebuilt fork forkpack/tool: v1.1.0") {
		t.Errorf("the rebuild is not said:\n%s", out.String())
	}
}

func TestRunUpdateFlagReachesTheLaunchPipelineWithoutConsumingTargetArgv(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	newPatchedAdvanceFixture(t, "")
	var seen run.Options
	prev := launchRunPipeline
	launchRunPipeline = func(o run.Options) int { seen = o; return 0 }
	t.Cleanup(func() { launchRunPipeline = prev })
	if rc := runRun([]string{"run", "--update", "--", "true", "--update"}); rc != 0 {
		t.Fatalf("runRun = %d with the launch pipeline stubbed", rc)
	}
	if !seen.Update || !slices.Equal(seen.Args, []string{"true", "--update"}) {
		t.Fatalf("public launch flag reached options as update=%v args=%q", seen.Update, seen.Args)
	}
	if seen.BuildSlot == nil {
		t.Fatal("the fresh-update launch did not retain the production BuildSlot caller")
	}
}

// THE LAUNCH'S WIRED TRIGGER RUNS THE ADVANCE for a patched fork (TestALaunchWiresTheForkBuildTrigger's
// shape): red if runRun stops wiring Options.BuildForks, if buildForksForLaunch stops sending a
// patched fork to its advance, or if the wiring stops writing the advance to the launch's own
// stream (the request's Stderr, teed into its launch.log), or writes any of it on the jail
// command's stdout (PF-D79).
func TestTheWiredTriggerRunsAPatchedForksAdvance(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx := newPatchedAdvanceFixture(t, "")
	fx.commit(t, "v1.1.0", map[int]string{14: "fourteen"})
	var seen run.Options
	prev := launchRunPipeline
	launchRunPipeline = func(o run.Options) int { seen = o; return 0 }
	t.Cleanup(func() { launchRunPipeline = prev })
	if rc := runRun([]string{"run", "--", "true"}); rc != 0 {
		t.Fatalf("runRun = %d with the pipeline stubbed", rc)
	}
	if seen.BuildForks == nil {
		t.Fatal("`yolo run` did not wire Options.BuildForks")
	}
	var got map[string]entrypoint.ForkDelivery
	var launchOut, launchErr syncBuffer
	quiet(t, func() {
		got = seen.BuildForks(run.ForkBuildRequest{Pins: []packload.ForkPin{{Fork: fx.fork(t),
			Reason: packload.PatchedForkPinReason}}, Platform: patchedTestPlatform, Stdout: &launchOut, Stderr: &launchErr})
	})
	if got["tool"].Key == "" || len(fx.builds) != 1 {
		t.Errorf("the wired trigger answered %+v after %d builds, want the advance's build", got, len(fx.builds))
	}
	if !strings.Contains(launchErr.String(), "built fork forkpack/tool") || launchOut.String() != "" {
		t.Errorf("the advance's lines did not reach the launch's stream alone:\nstdout: %s\nstderr: %s", launchOut.String(),
			launchErr.String())
	}
}

// THE CHILD BUILD JAIL'S PLUMBING: the argv names the workspace, the bin, the fork and its base and
// the build line, and `yolo internal fork-build-jail` reads it back into the sealed, narrowed build
// jail forkBuildRunJail would run in this process.
func TestTheChildBuildJailRunsTheSealedBuildJail(t *testing.T) {
	forkBuildHome(t)
	b := forkBuild{Fork: packload.Fork{Pack: "forkpack", Base: "basepack", Bin: "probetool", Build: "make install && echo 'x y'"}}
	argv := forkBuildChildArgv("/staging/ws", b, false, "")
	if argv[0] != "internal" || argv[1] != forkBuildJailVerb || argv[len(argv)-1] != b.Fork.Build {
		t.Fatalf("argv = %q", argv)
	}
	var seen run.Options
	withFakeCaptureJail(t, func(o run.Options) int { seen = o; return 7 })
	if rc := runInternal(argv[1:]); rc != 7 {
		t.Errorf("the child exited %d, want the build jail's 7", rc)
	}
	if seen.Workspace != "/staging/ws" || !seen.Sealed || !slices.Equal(seen.OnlyPacks, []string{"forkpack", "basepack"}) ||
		!slices.Equal(seen.Args, forkBuildJailArgv(b.Fork.Build, b.id())) || seen.CapturesDir() != "" || !seen.NeverAttach {
		t.Errorf("the child ran the build jail with %+v", seen)
	}
}

// THE CHILD IS STOPPED by the advance's Ctrl-C and by the bound, a SIGINT first, and the bound is
// told apart, since only a build past it is a failed build.
func TestTheChildBuildJailIsStoppedByTheScopeAndTheBound(t *testing.T) {
	prev := forkBuildChildCommand
	started := filepath.Join(t.TempDir(), "started")
	forkBuildChildCommand = func([]string) (*exec.Cmd, error) {
		return exec.Command("sh", "-c", testsupport.UntilInterrupted(":", started)), nil
	}
	t.Cleanup(func() { forkBuildChildCommand = prev })
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(300 * time.Millisecond); cancel() }()
	rc, bound := runForkBuildChild(ctx, time.Hour, t.TempDir(), forkBuild{}, discardStreams, false)
	if rc != 130 || bound {
		t.Errorf("a cancelled child = %d, bound %v; want the SIGINT's 130 and no bound", rc, bound)
	}
	rc, bound = runForkBuildChild(context.Background(), 300*time.Millisecond, t.TempDir(), forkBuild{}, discardStreams, false)
	if rc != 130 || !bound {
		t.Errorf("a child past its bound = %d, bound %v; want 130 and the bound", rc, bound)
	}
}

// `yolo pack status` AFTER A LAUNCH'S ADVANCE names the good build and that the store holds it, and
// when a fresh launch next checks (§8.3); with the store's entry gone, that the next launch builds
// it again.
func TestPackStatusNamesTheGoodBuildAndTheNextCheck(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx, v11, _, r, _, _ := firstAdvance(t)
	_, out, _ := packVerb(t, "status")
	for _, w := range []string{"good build: v1.1.0 (" + shortSHA(v11) + ") + 2 patches", "built (" + r.delivery.Key,
		"next check: in 1 hour, at a fresh launch then"} {
		if !strings.Contains(out, w) {
			t.Errorf("status lacks %q:\n%s", w, out)
		}
	}
	if strings.Contains(out, "does not build it yet") {
		t.Errorf("status still says this yolo builds nothing:\n%s", out)
	}
	if err := (&capture.Store{Dir: paths.CapturesDir()}).ReapEntry(r.delivery.Key); err != nil {
		t.Fatal(err)
	}
	fx.later(2 * time.Hour)
	_, out, _ = packVerb(t, "status")
	for _, w := range []string{"not in the capture store", "the next fresh launch builds it again", "next check: due"} {
		if !strings.Contains(out, w) {
			t.Errorf("status lacks %q:\n%s", w, out)
		}
	}
}

// A HAND THAT CANNOT BE RECORDED still hands the build, and says what that costs — another launch's
// move may remove it before the jail's first run — and the step that recovers it.
func TestAHandThatCannotBeRecordedSaysWhatItCosts(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx := newPatchedAdvanceFixture(t, "")
	fx.commit(t, "v1.1.0", map[int]string{14: "fourteen"})
	var out syncBuffer
	r := advancePatchedFork(fx.fork(t), advanceOptions{platform: patchedTestPlatform, runtime: "podman",
		workspace: "/ws", out: &out, errw: &out, launch: true,
		hand: func(string, run.HandedFork) error { return errors.New("disk full") }})
	if r.delivery.Key == "" {
		t.Fatalf("a hand that could not be recorded handed nothing:\n%s", out.String())
	}
	for _, w := range []string{"could not record what this launch hands its jail (disk full)",
		"another launch's move of this fork may remove the build before this jail first runs tool",
		"if tool then cannot start, a fresh launch delivers the good build"} {
		if !strings.Contains(out.String(), w) {
			t.Errorf("the warning lacks %q:\n%s", w, out.String())
		}
	}
}

func TestFreshBuildFailureRetainsServingBytesButCarriesUnconditionalRefusal(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx := newPatchedAdvanceFixture(t, "")
	fx.commit(t, "v1.1.0", map[int]string{14: "fourteen"})
	first, _, _ := fx.launch(t, "podman")
	if first.failed || first.delivery.Key == "" {
		t.Fatalf("seed: %+v", first)
	}
	fx.commit(t, "v1.2.0", map[int]string{14: "fourteen", 20: "twenty"})
	fx.failBuildsOf(t, "twenty")
	t.Setenv(paths.AllowMissingProgramsEnv, "1")
	t.Setenv(paths.AllowPatchFailuresEnv, "1")
	req := forkRequest(t, fx, "podman")
	req.FreshUpdate = true
	var output syncBuffer
	delivered, _ := runBuildSlot(run.BuildSlotRequest{Forks: &req}, &output, false)
	got := delivered["tool"]
	if got.FreshFailure == "" || got.Key != first.delivery.Key {
		t.Fatalf("failed fresh build lost refusal or serving bytes: %+v\n%s", got, output.String())
	}
	if rec := fx.record(t); rec.Good.Entry != first.delivery.Key {
		t.Fatalf("failed fresh build moved good: %+v", rec.Good)
	}
}

func TestPatchedForkAndExtensionUnchangedInputsReuseGoodBuild(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	bumpMtimes := func(t *testing.T, dir string, mtime time.Time) {
		t.Helper()
		err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			return os.Chtimes(p, mtime, mtime)
		})
		if err != nil {
			t.Fatalf("chtimes %s: %v", dir, err)
		}
	}
	rewriteToolchainReceipt := func(t *testing.T, key, toolchain string) {
		t.Helper()
		entry, err := (&capture.Store{Dir: paths.CapturesDir()}).Resolve(key)
		if err != nil {
			t.Fatal(err)
		}
		receiptPath := capture.ReceiptsPath(entry.Root)
		recs, err := entrypoint.ReadBuildReceipts(receiptPath)
		if err != nil || len(recs) == 0 {
			t.Fatalf("ReadBuildReceipts(%s): recs=%+v err=%v", receiptPath, recs, err)
		}
		recs[0].Toolchain = toolchain
		if err := os.WriteFile(receiptPath, []byte(recs[0].Line()), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("patched fork", func(t *testing.T) {
		fx, _, _, first, _, _ := firstAdvance(t)
		if first.delivery.Key == "" || len(fx.builds) != 1 {
			t.Fatalf("initial build failed: result=%+v builds=%d", first, len(fx.builds))
		}
		bumpMtimes(t, fx.forkDir, fx.now.Add(10*time.Minute))
		rewriteToolchainReceipt(t, first.delivery.Key, "image-identity-changed")
		fx.later(2 * time.Hour)
		second, out, _ := fx.launch(t, "podman")
		if second.failed || second.built || second.delivery.Key != first.delivery.Key || len(fx.builds) != 1 {
			t.Fatalf("unchanged patched fork rebuilt: result=%+v builds=%d\n%s", second, len(fx.builds), out)
		}
	})

	t.Run("patched extension", func(t *testing.T) {
		fx := newTreeFixture(t, `"f.txt"`)
		first, out1 := fx.deliver(t, true)
		if first.Entry == "" || len(fx.builds) != 1 {
			t.Fatalf("initial extension build failed: %+v\n%s", first, out1)
		}
		bumpMtimes(t, fx.treeDir, fx.now.Add(10*time.Minute))
		rewriteToolchainReceipt(t, first.Entry, "image-identity-changed")
		fx.setNow(fx.now.Add(2 * time.Hour))
		second, out2 := fx.deliver(t, true)
		if second.Entry != first.Entry || len(fx.builds) != 1 {
			t.Fatalf("unchanged patched extension rebuilt: first=%+v second=%+v builds=%d\n%s",
				first, second, len(fx.builds), out2)
		}
	})

	t.Run("patch branch", func(t *testing.T) {
		fx := newPatchBranchAdvanceFixture(t)
		first, out1, _ := fx.launch(t, "podman")
		if first.failed || first.delivery.Key == "" || len(fx.builds) != 1 {
			t.Fatalf("initial patch branch build failed: %+v\n%s", first, out1)
		}
		bumpMtimes(t, fx.forkDir, fx.now.Add(10*time.Minute))
		rewriteToolchainReceipt(t, first.delivery.Key, "image-identity-changed")
		fx.later(2 * time.Hour)
		second, out2, _ := fx.launch(t, "podman")
		if second.failed || second.built || second.delivery.Key != first.delivery.Key || len(fx.builds) != 1 {
			t.Fatalf("unchanged patch branch rebuilt: result=%+v builds=%d\n%s", second, len(fx.builds), out2)
		}
	})
}

func TestPatchedRebuildReasonNamesExactChangedField(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	editPatch := func(t *testing.T, forkDir, from, to string) {
		t.Helper()
		patches, err := filepath.Glob(filepath.Join(forkDir, "patches", "*.patch"))
		if err != nil || len(patches) == 0 {
			t.Fatalf("locate patches: files=%v err=%v", patches, err)
		}
		data, err := os.ReadFile(patches[0])
		if err != nil {
			t.Fatal(err)
		}
		updated := bytes.Replace(data, []byte(from), []byte(to), 1)
		if bytes.Equal(updated, data) {
			t.Fatalf("patch token %q not found in %s", from, patches[0])
		}
		if err := os.WriteFile(patches[0], updated, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	editBuildCmd := func(t *testing.T, manifest, from, to string) {
		t.Helper()
		data, err := os.ReadFile(manifest)
		if err != nil {
			t.Fatal(err)
		}
		updated := bytes.Replace(data, []byte(from), []byte(to), 1)
		if bytes.Equal(updated, data) {
			t.Fatalf("build token %q not found in %s", from, manifest)
		}
		if err := os.WriteFile(manifest, updated, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("series-only change", func(t *testing.T) {
		fx, _, _, _, _, _ := firstAdvance(t)
		good1 := fx.record(t).Good
		editPatch(t, fx.forkDir, "Subject: [PATCH 1/2]", "Subject: [PATCH 1/2] v2")
		newSeries1, err := fx.fork(t).ReadSeries()
		if err != nil {
			t.Fatal(err)
		}
		r1, out1, _ := fx.launch(t, "podman")
		if r1.failed || len(fx.builds) != 2 {
			t.Fatalf("series-only rebuild failed: %+v builds=%d\n%s", r1, len(fx.builds), out1)
		}
		wantLine := fmt.Sprintf("forkpack/tool: its patch series digest changed (%s -> %s) since the good build %s; replaying the edited series",
			shortSHA(good1.Series), shortSHA(newSeries1.Digest), run.GoodBuildLabel(good1))
		if !strings.Contains(out1, wantLine) || strings.Contains(out1, "series or build recipe") {
			t.Fatalf("plain launch output = %q\nwant %q without ambiguous phrasing", out1, wantLine)
		}

		good2 := fx.record(t).Good
		editPatch(t, fx.forkDir, "Subject: [PATCH 1/2] v2", "Subject: [PATCH 1/2] v3")
		newSeries2, err := fx.fork(t).ReadSeries()
		if err != nil {
			t.Fatal(err)
		}
		r2, term := fx.launchReported(t)
		if r2.failed || len(fx.builds) != 3 {
			t.Fatalf("reported series-only rebuild failed: %+v builds=%d\n%s", r2, len(fx.builds), term)
		}
		wantWhy := fmt.Sprintf(", its patch series digest changed (%s -> %s) since the good build %s",
			shortSHA(good2.Series), shortSHA(newSeries2.Digest), run.GoodBuildLabel(good2))
		if !strings.Contains(term, wantWhy) || strings.Contains(term, "series or build recipe") {
			t.Fatalf("reported launch output = %q\nwant %q without ambiguous phrasing", term, wantWhy)
		}
	})

	t.Run("recipe-only change", func(t *testing.T) {
		fx, _, _, _, _, _ := firstAdvance(t)
		good1 := fx.record(t).Good
		editBuildCmd(t, fx.manifest, `"build":"sh build.sh"`, `"build":"sh build.sh --v2"`)
		series1, err := fx.fork(t).ReadSeries()
		if err != nil {
			t.Fatal(err)
		}
		newRecipe1 := forkBuild{Fork: fx.fork(t), Series: series1}.recipe()
		r1, out1, _ := fx.launch(t, "podman")
		if r1.failed || len(fx.builds) != 2 {
			t.Fatalf("recipe-only rebuild failed: %+v builds=%d\n%s", r1, len(fx.builds), out1)
		}
		wantLine := fmt.Sprintf("forkpack/tool: its build recipe changed (%s -> %s) since the good build %s; replaying the series",
			shortSHA(good1.Recipe), shortSHA(newRecipe1), run.GoodBuildLabel(good1))
		if !strings.Contains(out1, wantLine) || strings.Contains(out1, "series or build recipe") {
			t.Fatalf("plain launch output = %q\nwant %q without ambiguous phrasing", out1, wantLine)
		}

		good2 := fx.record(t).Good
		editBuildCmd(t, fx.manifest, `"build":"sh build.sh --v2"`, `"build":"sh build.sh --v3"`)
		series2, err := fx.fork(t).ReadSeries()
		if err != nil {
			t.Fatal(err)
		}
		newRecipe2 := forkBuild{Fork: fx.fork(t), Series: series2}.recipe()
		r2, term := fx.launchReported(t)
		if r2.failed || len(fx.builds) != 3 {
			t.Fatalf("reported recipe-only rebuild failed: %+v builds=%d\n%s", r2, len(fx.builds), term)
		}
		wantWhy := fmt.Sprintf(", its build recipe changed (%s -> %s) since the good build %s",
			shortSHA(good2.Recipe), shortSHA(newRecipe2), run.GoodBuildLabel(good2))
		if !strings.Contains(term, wantWhy) || strings.Contains(term, "series or build recipe") {
			t.Fatalf("reported launch output = %q\nwant %q without ambiguous phrasing", term, wantWhy)
		}
	})

	t.Run("series and build recipe change", func(t *testing.T) {
		fx, _, _, _, _, _ := firstAdvance(t)
		good := fx.record(t).Good
		editPatch(t, fx.forkDir, "Subject: [PATCH 1/2]", "Subject: [PATCH 1/2] both")
		editBuildCmd(t, fx.manifest, `"build":"sh build.sh"`, `"build":"sh build.sh --both"`)
		newSeries, err := fx.fork(t).ReadSeries()
		if err != nil {
			t.Fatal(err)
		}
		newRecipe := forkBuild{Fork: fx.fork(t), Series: newSeries}.recipe()
		r, out, _ := fx.launch(t, "podman")
		if r.failed || len(fx.builds) != 2 {
			t.Fatalf("combined rebuild failed: %+v builds=%d\n%s", r, len(fx.builds), out)
		}
		wantLine := fmt.Sprintf("forkpack/tool: its patch series digest (%s -> %s) and build recipe (%s -> %s) changed since the good build %s; replaying the edited series",
			shortSHA(good.Series), shortSHA(newSeries.Digest), shortSHA(good.Recipe), shortSHA(newRecipe), run.GoodBuildLabel(good))
		if !strings.Contains(out, wantLine) || strings.Contains(out, "series or build recipe") {
			t.Fatalf("combined change output = %q\nwant %q", out, wantLine)
		}
	})

	t.Run("patch branch commit change", func(t *testing.T) {
		fx := newPatchBranchAdvanceFixture(t)
		first, out1, _ := fx.launch(t, "podman")
		if first.failed || len(fx.builds) != 1 {
			t.Fatalf("initial patch branch build failed: %+v\n%s", first, out1)
		}
		good := fx.record(t).Good
		fx.patchBranchCommit(t, map[int]string{10: "ten", 12: "twelve", 14: "fourteen"})
		fx.later(2 * time.Hour)
		r, out2, _ := fx.launch(t, "podman")
		if r.failed || len(fx.builds) != 2 {
			t.Fatalf("patch branch rebuild failed: %+v builds=%d\n%s", r, len(fx.builds), out2)
		}
		newGood := fx.record(t).Good
		wantLine := fmt.Sprintf("forkpack/tool: its patch branch commit changed (%s -> %s) since the good build %s; replaying the edited series",
			good.PatchBranch, newGood.PatchBranch, run.GoodBuildLabel(good))
		if !strings.Contains(out2, wantLine) || strings.Contains(out2, "series or build recipe") {
			t.Fatalf("patch branch output = %q\nwant %q", out2, wantLine)
		}
	})
}

// FBD-D1: a patched fork adopts a content-identical build made under another fork, records its own
// receipt on it so onlyThisFork protects it, and adopts nothing across a recipe or platform.
func TestResolvePatchedBuildAdoptsContentIdenticalBuildAndRecordsReceipt(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	store := &capture.Store{Dir: t.TempDir()}
	src := "git+https://example.invalid/r"
	e := fbdAdmit(t, store, "shared", "p1/tool", src, "c1", "rcp", "linux/amd64", time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC))

	got, rec, err := resolvePatchedBuild(store, "p2/tool", "tool", "linux/amd64", src, "c1", "rcp")
	if err != nil || got.Key != e.Key || rec.Fork != "p2/tool" {
		t.Fatalf("adoption: %v %+v %v", got, rec, err)
	}
	scan, err := capture.Scan(store, capturerecords.Read)
	if err != nil || len(scan) != 1 {
		t.Fatalf("scan: %v %v", scan, err)
	}
	forks := map[string]bool{}
	for _, r := range scan[0].Records {
		forks[r.Fork] = true
	}
	if !forks["p1/tool"] || !forks["p2/tool"] {
		t.Fatalf("receipts name %v, want both forks", forks)
	}
	// Retirement protection: neither fork may retire the shared entry on its own.
	for _, fk := range []packload.Fork{{Pack: "p1", Bin: "tool"}, {Pack: "p2", Bin: "tool"}} {
		a := &advance{f: fk, o: advanceOptions{platform: "linux/amd64"}, store: store}
		a.reapOthers("someotherkey")
		if _, err := store.Resolve(e.Key); err != nil {
			t.Fatalf("%s retired a shared entry: %v", fk.Key(), err)
		}
	}
	if _, _, err := resolvePatchedBuild(store, "p3/tool", "tool", "linux/amd64", src, "c1", "different"); err == nil {
		t.Error("adopted across a differing recipe")
	}
	if _, _, err := resolvePatchedBuild(store, "p3/tool", "tool", "linux/arm64", src, "c1", "rcp"); err == nil {
		t.Error("adopted across a differing platform")
	}
}

// FBD-D1: building() asks the content-keyed lock, whichever fork's receipt names the build.
func TestAdvanceBuildingChecksTheContentKeyedLock(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	rec := capture.Record{Fork: "p1/tool", Bin: "tool", Source: "git+https://example.invalid/r", Revision: "c1", Recipe: "rcp", Platform: "linux/amd64"}
	lock := forkBuildLockPath(contentBuildID(rec.Bin, rec.Source, rec.Revision, rec.Recipe, rec.Platform))
	lk, err := pidlock.Acquire(lock, pidlock.NoWait, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer lk.Release()
	a := &advance{}
	if !a.building([]capture.Record{rec}) {
		t.Error("a held content-keyed lock was not seen")
	}
	a.ownLock = lock
	if a.building([]capture.Record{rec}) {
		t.Error("the advance's own lock counted as another's")
	}
}
