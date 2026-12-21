package cli

import (
	"bytes"
	"context"
	"errors"
	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/pidlock"
)

func TestPreparationRegistrationGenerationAndSnapshotGuard(t *testing.T) {
	root := filepath.Join(t.TempDir(), "scheduler")
	s := preparationSubscription{Key: "owner/tree", Runtime: "podman", Platform: "linux-amd64", InputIdentity: "input-one"}
	first, err := registerPreparationSubscriptions(root, []preparationSubscription{s, s})
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != 1 || first[0].Generation != 1 {
		t.Fatalf("%+v", first)
	}
	again, err := registerPreparationSubscriptions(root, []preparationSubscription{s})
	if err != nil || again[0] != first[0] {
		t.Fatalf("%+v %v", again, err)
	}
	snap := preparationSnapshot{Key: s.Key, Runtime: s.Runtime, Platform: s.Platform, InputIdentity: s.InputIdentity, Generation: first[0].Generation, Phase: "checking", WorkerIdentity: "lease-one"}
	if err := publishPreparationSnapshot(root, snap); err != nil {
		t.Fatal(err)
	}
	s.InputIdentity = "input-two"
	second, err := registerPreparationSubscriptions(root, []preparationSubscription{s})
	if err != nil || second[0].Generation != 2 {
		t.Fatalf("%+v %v", second, err)
	}
	if err := publishPreparationSnapshot(root, snap); !errors.Is(err, errPreparationGeneration) {
		t.Fatalf("stale snapshot admitted: %v", err)
	}
	if retained, err := readPreparationSnapshotFor(root, second[0]); !errors.Is(err, errPreparationGeneration) || retained.Generation != 1 {
		t.Fatalf("stale snapshot misrepresented or erased: %+v %v", retained, err)
	}
	committed := false
	if err := withPreparationGeneration(root, first[0], func() error { committed = true; return nil }); !errors.Is(err, errPreparationGeneration) || committed {
		t.Fatalf("stale admission: %v %v", committed, err)
	}
	if err := withPreparationGeneration(root, second[0], func() error { committed = true; return nil }); err != nil || !committed {
		t.Fatalf("current admission: %v %v", committed, err)
	}
}
func TestPreparationGenerationGuardNeverWaits(t *testing.T) {
	root := filepath.Join(t.TempDir(), "scheduler")
	s := preparationSubscription{Key: "a", Runtime: "podman", Platform: "linux-amd64", InputIdentity: "one"}
	got, err := registerPreparationSubscriptions(root, []preparationSubscription{s})
	if err != nil {
		t.Fatal(err)
	}
	lock, err := pidlock.Acquire(filepath.Join(root, "scheduler-state.lock"), pidlock.NoWait, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	if err := withPreparationGeneration(root, got[0], func() error { t.Fatal("busy guard committed"); return nil }); !errors.Is(err, pidlock.ErrHeld) {
		t.Fatalf("%v", err)
	}
}
func TestPreparationCorruptSubscriptionNeverResets(t *testing.T) {
	root := filepath.Join(t.TempDir(), "scheduler")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "scheduler.json")
	if err := os.WriteFile(path, []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	_, err := registerPreparationSubscriptions(root, []preparationSubscription{{Key: "a", Runtime: "podman", Platform: "linux", InputIdentity: "one"}})
	if err == nil {
		t.Fatal("corrupt metadata reset")
	}
	data, _ := os.ReadFile(path)
	if string(data) != "broken" {
		t.Fatal("corrupt state overwritten")
	}
}

func TestPreparationStateConcurrentRegistrationCoalesces(t *testing.T) {
	root := filepath.Join(t.TempDir(), "scheduler")
	s := preparationSubscription{Key: "a", Runtime: "podman", Platform: "linux-amd64", InputIdentity: "one"}
	done := make(chan error, 8)
	for range 8 {
		go func() {
			got, err := registerPreparationSubscriptions(root, []preparationSubscription{s})
			if err == nil && (len(got) != 1 || got[0].Generation != 1) {
				err = errors.New("duplicate registration advanced generation")
			}
			done <- err
		}()
	}
	for range 8 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
}

func TestPreparationPublicRegistrationRetainsOldGenerationWithoutAdmission(t *testing.T) {
	if patchedTestInChild(t) {
		return
	}
	fx := newPatchedAdvanceFixture(t, "")
	fx.launch(t, "podman")
	fx.writeUserConfig(t, `,"agent_updates":{"forkpack":"next-launch"}`)
	stubPreparationWorkerStart(t)
	f := fx.fork(t)
	req := run.ForkBuildRequest{Runtime: "podman", Platform: patchedTestPlatform}
	if err := registerProgramPreparation([]packload.ForkPin{{Fork: f}}, req, io.Discard); err != nil {
		t.Fatal(err)
	}
	if err := preparationUpdateRecord(f.Key(), req.Runtime, req.Platform, func(r *preparationRecord) {
		r.Phase, r.Reason, r.Log = "failed", "original failure", "original.log"
	}); err != nil {
		t.Fatal(err)
	}
	before, err := readPreparationSnapshot(f.Key())
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(fx.manifest)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, fx.manifest, strings.Replace(string(data), "sh build.sh", "sh changed-build.sh", 1))
	f = fx.fork(t)
	if err := registerProgramPreparation([]packload.ForkPin{{Fork: f}}, req, io.Discard); err != nil {
		t.Fatal(err)
	}
	state, err := loadPreparationState()
	if err != nil {
		t.Fatal(err)
	}
	i := preparationRecordIndex(state, f.Key(), req.Runtime, req.Platform)
	if i < 0 {
		t.Fatal("registration lost selected declaration")
	}
	r := state.Subscriptions[i]
	if r.Generation != before.Generation+1 || r.Phase != "pending" || r.Reason != "" || r.Log != "" || r.Retained == nil || *r.Retained != before {
		t.Fatalf("registration relabelled or erased diagnostic evidence: before=%+v current=%+v", before, r)
	}
	committed := false
	if err := preparationAdmissionGuardUnder(context.Background(), f.Key(), req.Runtime, req.Platform, before.Generation)(func() error { committed = true; return nil }); !errors.Is(err, errPreparationAdmissionStale) || committed {
		t.Fatalf("old declaration admitted: %v committed=%v", err, committed)
	}
	var out bytes.Buffer
	statusLine := f.Key() + " [" + req.Runtime + "/" + req.Platform + "]"
	compactLine := f.Key() + "  [" + req.Runtime + "/" + req.Platform + "]"
	if rc := printPreparationStatus(&out, io.Discard, false, "", false, true); rc != 0 || !strings.Contains(out.String(), statusLine) || !strings.Contains(out.String(), "previous build 1") || !strings.Contains(out.String(), "your earlier config") || !strings.Contains(out.String(), "original failure") {
		t.Fatalf("public all-record status misrepresented fixture diagnostics %s: rc=%d %s", statusLine, rc, out.String())
	}
	out.Reset()
	if rc := printPreparationStatus(&out, io.Discard, false, "", false, false); rc != 0 || !strings.Contains(out.String(), compactLine) || strings.Contains(out.String(), "previous build") || strings.Contains(out.String(), "input:") {
		t.Fatalf("compact status leaked verbose diagnostics %s: rc=%d %s", statusLine, rc, out.String())
	}
}

// The design's explicit-stop row: after `yolo pack prepare stop` the worker stays stopped until
// a launch or `yolo pack prepare start`, and status names the stop rather than reading as a
// crash or an idle exit (seen missing in the 2026-11-13 runtime acceptance).
func TestPreparationStatusNamesAnExplicitStop(t *testing.T) {
	withHomeAndCwd(t)
	stoppedAt := time.Date(2026, 11, 13, 11, 12, 24, 0, time.UTC)
	if err := withPreparationState(func(s *preparationState) error {
		s.Subscriptions = []preparationRecord{
			{Key: "owner/tree", Runtime: "podman", Platform: "linux/amd64", Generation: 1, Active: true, Phase: "admitted"},
			{Key: "owner/off", Runtime: "podman", Platform: "linux/amd64", Generation: 1, Phase: "inactive"},
		}
		s.Worker = preparationWorker{Identity: "stopped-incarnation", StopRequested: true, StoppedAt: stoppedAt}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if rc := printPreparationStatus(&out, io.Discard, false, "", true, false); rc != 0 {
		t.Fatalf("status rc=%d: %s", rc, out.String())
	}
	want := "stopped by yolo pack prepare stop at " + stoppedAt.Local().Format(time.RFC3339)
	if !strings.Contains(out.String(), want) {
		t.Fatalf("status did not name the explicit stop; want %q in:\n%s", want, out.String())
	}
	// Inactive entries are grouped once, and the verbose form says the phase once.
	if !strings.Contains(out.String(), "Inactive (removed from config):\n  owner/off ") || !strings.Contains(out.String(), "[podman/linux/amd64]  build 1  inactive") {
		t.Fatalf("inactive record not grouped:\n%s", out.String())
	}

	// A worker that exited on its own (no stop asked) keeps the plain line.
	if err := withPreparationState(func(s *preparationState) error {
		s.Worker = preparationWorker{Identity: "idle-incarnation", StoppedAt: stoppedAt}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	_ = printPreparationStatus(&out, io.Discard, false, "", false, false)
	if !strings.Contains(out.String(), "Background builder: not running. Run `yolo pack prepare start`") || strings.Contains(out.String(), "stopped by") {
		t.Fatalf("an idle exit read as an explicit stop:\n%s", out.String())
	}
}

func TestPreparationStatusEmptyUsesGeneralizedHeading(t *testing.T) {
	withHomeAndCwd(t)
	var out bytes.Buffer
	if rc := printPreparationStatus(&out, io.Discard, false, "", false, false); rc != 0 {
		t.Fatalf("status rc=%d: %s", rc, out.String())
	}
	if got := strings.TrimSpace(out.String()); got != "No launch preparations are registered." {
		t.Fatalf("empty status = %q, want %q", got, "No launch preparations are registered.")
	}
}

func TestPreparationStatusHidesInactiveByDefaultAndShowsWithAll(t *testing.T) {
	withHomeAndCwd(t)
	if err := withPreparationState(func(s *preparationState) error {
		s.Subscriptions = []preparationRecord{
			{Key: "yolo-packs/pi-fork/pi", Runtime: "macos-user", Platform: "darwin/arm64", Generation: 2, Active: true, Phase: "pending"},
			{Key: "yolo-packs/pi-fork/pi", Runtime: "container", Platform: "linux/arm64", Generation: 1, Active: true, Phase: "inactive"},
			{Key: "owner/old-container", Runtime: "container", Platform: "linux/arm64", Generation: 1, Active: false, Phase: "unresolved"},
			{Key: "owner/off", Runtime: "podman", Platform: "linux/amd64", Generation: 1, Active: false, Phase: "inactive"},
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	var out, errOut bytes.Buffer
	if rc := packPrepare([]string{"status"}, &out, &errOut, false); rc != 0 {
		t.Fatalf("status rc=%d: %s%s", rc, out.String(), errOut.String())
	}
	got := out.String()
	if !strings.Contains(got, "yolo-packs/pi-fork/pi  [macos-user/darwin/arm64]  build 2  pending") {
		t.Fatalf("active entry missing from default status:\n%s", got)
	}
	if strings.Contains(got, "owner/old-container") || strings.Contains(got, "owner/off") || strings.Contains(got, "[container/linux/arm64]") {
		t.Fatalf("inactive entries leaked into default status:\n%s", got)
	}
	if !strings.Contains(got, "3 inactive entries hidden; run `yolo pack prepare status --all` to show them.") {
		t.Fatalf("missing hidden-inactive summary in default status:\n%s", got)
	}

	out.Reset()
	errOut.Reset()
	if rc := packPrepare([]string{"status", "--all"}, &out, &errOut, false); rc != 0 {
		t.Fatalf("status --all rc=%d: %s%s", rc, out.String(), errOut.String())
	}
	gotAll := out.String()
	if !strings.Contains(gotAll, "Inactive (removed from config):\n") ||
		!strings.Contains(gotAll, "owner/old-container") || !strings.Contains(gotAll, "[container/linux/arm64]") || !strings.Contains(gotAll, "build 1  unresolved") ||
		!strings.Contains(gotAll, "owner/off") || !strings.Contains(gotAll, "build 1  inactive") {
		t.Fatalf("--all did not show inactive entries:\n%s", gotAll)
	}
	if strings.Contains(gotAll, "inactive entries hidden") {
		t.Fatalf("--all still printed hidden summary:\n%s", gotAll)
	}

	out.Reset()
	errOut.Reset()
	if rc := packPrepare([]string{"status", "--bogus"}, &out, &errOut, false); rc != 2 {
		t.Fatalf("status --bogus rc=%d, want 2", rc)
	}
}

// Compact status names the log once, prints one line per entry without identity hashes, and
// groups removed-from-config tombstones instead of repeating their reason for each key.
func TestPreparationStatusCompactRendersOneLinePerEntry(t *testing.T) {
	withHomeAndCwd(t)
	const removedReason = "the user-configured pack selection no longer authorizes this key for background preparation; select its owner pack"
	input := strings.Repeat("ab", 32)
	if err := withPreparationState(func(s *preparationState) error {
		s.Subscriptions = []preparationRecord{
			{Key: "owner/ok", Runtime: "podman", Platform: "linux/amd64", Generation: 4, Active: true, Phase: "admitted", InputIdentity: input, ServingEntry: input, Log: "per-entry.log"},
			{Key: "owner/broken", Runtime: "podman", Platform: "linux/amd64", Generation: 2, Active: true, Phase: "failed", Reason: "build exited 2", RetryAt: time.Date(2026, 11, 14, 9, 0, 0, 0, time.UTC), InputIdentity: input, Log: "per-entry.log"},
			{Key: "owner/gone-1", Runtime: "podman", Platform: "linux/amd64", Generation: 1, Phase: "unresolved", Reason: removedReason, InputIdentity: input},
			{Key: "owner/gone-2", Runtime: "podman", Platform: "linux/amd64", Generation: 1, Phase: "unresolved", Reason: removedReason, InputIdentity: input},
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	var out, errOut bytes.Buffer
	if rc := packPrepare([]string{"status", "--all"}, &out, &errOut, false); rc != 0 {
		t.Fatalf("status --all rc=%d: %s%s", rc, out.String(), errOut.String())
	}
	got := out.String()
	if n := strings.Count(got, "Log: "); n != 1 {
		t.Errorf("log path printed %d times, want once in the header:\n%s", n, got)
	}
	if strings.Contains(got, "log: ") || strings.Contains(got, "per-entry.log") {
		t.Errorf("compact status repeated per-entry log lines:\n%s", got)
	}
	if strings.Contains(got, input) || strings.Contains(got, "input:") || strings.Contains(got, "ready to use:") {
		t.Errorf("compact status printed identity hashes:\n%s", got)
	}
	if strings.Contains(got, removedReason) || strings.Count(got, "Inactive (removed from config):") != 1 {
		t.Errorf("compact status repeated the removed-pack paragraph or missed the grouped section:\n%s", got)
	}
	if !strings.Contains(got, "  owner/broken  [podman/linux/amd64]  build 2  failed") ||
		!strings.Contains(got, "      reason: build exited 2") ||
		!strings.Contains(got, "      retry after: 2026-11-14T09:00:00Z") {
		t.Errorf("failed entry lacks its reason or retry time:\n%s", got)
	}
	if strings.Contains(got, "reason: "+removedReason) {
		t.Errorf("tombstone reason printed in compact status:\n%s", got)
	}

	out.Reset()
	if rc := packPrepare([]string{"status", "--all", "-v"}, &out, &errOut, false); rc != 0 {
		t.Fatalf("status --all -v rc=%d: %s", rc, errOut.String())
	}
	verbose := out.String()
	if n := strings.Count(verbose, "Log: "); n != 1 {
		t.Errorf("verbose header printed the log %d times, want once:\n%s", n, verbose)
	}
	if !strings.Contains(verbose, "owner/ok [podman/linux/amd64] build 4: admitted\n  input: "+input) ||
		!strings.Contains(verbose, "  ready to use: "+input) ||
		!strings.Contains(verbose, "  log: per-entry.log") ||
		strings.Count(verbose, "reason: "+removedReason) != 2 {
		t.Errorf("--verbose lost per-entry identities, logs or reasons:\n%s", verbose)
	}
	out.Reset()
	if rc := packPrepare([]string{"status", "--verbose"}, &out, &errOut, false); rc != 0 || strings.Contains(out.String(), "gone-1") {
		t.Errorf("--verbose without --all showed hidden inactive entries rc=%d:\n%s", rc, out.String())
	}
	// Front-door pin: applyVerboseFlag strips --verbose into YOLO_VERBOSE=1 before packPrepare runs.
	out.Reset()
	t.Setenv(paths.VerboseEnv, "")
	savedTyped := verboseFlagTyped
	t.Cleanup(func() { verboseFlagTyped = savedTyped })
	rest := applyVerboseFlag([]string{"status", "--verbose"})
	if rc := packPrepare(rest, &out, &errOut, false); rc != 0 || !strings.Contains(out.String(), "  ready to use: "+input) {
		t.Errorf("front-door stripped --verbose lost verbose output rc=%d:\n%s", rc, out.String())
	}
}

// The next-launch notice names a command the CLI accepts: `status` takes no key argument.
func TestNextLaunchNoticeNamesAValidStatusCommand(t *testing.T) {
	src, err := os.ReadFile("preparationforks.go")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(src), "prepare status %s") {
		t.Error("preparationforks.go prints `yolo pack prepare status` with a key, which the command rejects")
	}
	var out, errw strings.Builder
	if rc := packPrepare([]string{"status", "--all"}, &out, &errw, false); strings.Contains(errw.String(), "unknown flag") {
		t.Errorf("status --all rejected: rc=%d %s", rc, errw.String())
	}
}
