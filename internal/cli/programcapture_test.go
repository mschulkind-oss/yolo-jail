package cli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/capture"
	"github.com/mschulkind-oss/yolo-jail/internal/capturerecords"
	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/storegc"
)

func TestProgramCaptureMaterializeExactCompatibilityAcrossWorkspaces(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("artifact ownership requires Linux")
	}
	store := &capture.Store{Dir: t.TempDir()}
	firstHome := t.TempDir()
	makeEntry := func(id, body string) *capture.Entry {
		t.Helper()
		staged, err := store.Stage(id)
		if err != nil {
			t.Fatal(err)
		}
		_, err = capture.Run(capture.Options{Home: t.TempDir(), Out: staged, Artifacts: []string{".local/bin/probe"}, ScanContentRefs: true, Command: []string{"/bin/sh", "-c", `mkdir -p "$HOME/.local/bin"; printf %s ` + body + ` > "$HOME/.local/bin/probe"`}})
		if err != nil {
			t.Fatal(err)
		}
		e, err := store.AdmitEntry(staged)
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	old := makeEntry("old", "old")
	const identity = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const changed = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	record := func(e *capture.Entry, compatibility string, when time.Time) {
		t.Helper()
		r := entrypoint.CaptureReceipt{Bin: "probe", Platform: capture.Platform(), Key: e.Key, Compatibility: compatibility, Time: when}
		if err := entrypoint.AppendReceiptLine(capture.ReceiptsPath(e.Root), r.Line()); err != nil {
			t.Fatal(err)
		}
	}
	record(old, identity, time.Unix(2, 0))
	newer := makeEntry("new", "new")
	record(newer, "", time.Unix(3, 0))
	record(newer, changed, time.Unix(4, 0))
	for _, home := range []string{firstHome, t.TempDir()} {
		if rc := runInternal([]string{"capture-materialize", "--store=" + store.Dir, "--home=" + home, "--bin=probe", "--compatibility=" + identity}); rc != 0 {
			t.Fatalf("exit %d", rc)
		}
		got, err := os.ReadFile(filepath.Join(home, ".local/bin/probe"))
		if err != nil || string(got) != "old" {
			t.Fatalf("%q %v", got, err)
		}
	}
	// A newer incompatible admission does not touch a running copy; legacy lookup stays separate.
	legacy, _, err := resolveCaptureFor(store, "probe", capture.Platform())
	if err != nil || legacy.Key != newer.Key {
		t.Fatalf("legacy lookup changed: %v %v", legacy, err)
	}
	missing := t.TempDir()
	if rc := runInternal([]string{"capture-materialize", "--store=" + store.Dir, "--home=" + missing, "--bin=probe", "--compatibility=cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"}); rc == 0 {
		t.Fatal("incompatible receipt satisfied request")
	}
	if _, err := os.Stat(filepath.Join(missing, ".local")); !os.IsNotExist(err) {
		t.Fatal("miss wrote output")
	}
	if _, err := capture.PruneSupersededCaptures(store.Dir, capturerecords.Read, true); err != nil {
		t.Fatal(err)
	}
	if !old.Complete() || !newer.Complete() {
		t.Fatal("prune removed a compatible identity's winner")
	}
}

func TestProgramCaptureDriverRequiresSealAndCapturesOnlyArtifactArgv(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("artifact ownership requires Linux")
	}
	home := t.TempDir()
	out := filepath.Join(t.TempDir(), "out")
	marker := filepath.Join(home, "installer-started")
	argv := []string{"capture-run", "--home=" + home, "--out=" + out, "--scan-content-refs", "--artifact=.local/bin/probe", "--", "/bin/sh", "-c", `touch "$HOME/installer-started"; mkdir -p "$HOME/.local/bin" "$HOME/.local/share/login"; printf program > "$HOME/.local/bin/probe"; printf secret > "$HOME/.local/share/login/token"`}
	t.Setenv(entrypoint.SealedBuildEnv, "")
	if rc := runInternal(argv); rc == 0 {
		t.Fatal("unsealed artifact mode succeeded")
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("unsealed route ran installer")
	}
	// The marker asserts the caller's contract, not runtime sealing. No test below
	// claims a temporary directory is a sealed jail.
	t.Setenv(entrypoint.SealedBuildEnv, "1")
	if rc := runInternal(argv); rc != 0 {
		t.Fatalf("driver exited %d", rc)
	}
	m, err := capture.ReadManifest(out)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range m.Entries {
		if strings.Contains(e.Path, "login") {
			t.Fatalf("login output captured: %+v", e)
		}
	}
}

func TestProgramCaptureMaterializeEmptyIdentityCannotSelectLegacy(t *testing.T) {
	for _, identity := range []string{"", "not-a-resolved-identity"} {
		if rc := runInternal([]string{"capture-materialize", "--store=" + t.TempDir(), "--home=" + t.TempDir(), "--bin=probe", "--compatibility=" + identity}); rc != 2 {
			t.Fatalf("identity %q: exit %d", identity, rc)
		}
	}
}

// admissionSnapshot swaps captureAdmissionSnapshot for a fixed store state.
func admissionSnapshot(t *testing.T, snap storegc.Snapshot, err error) {
	t.Helper()
	old := captureAdmissionSnapshot
	captureAdmissionSnapshot = func(*capture.Store) (storegc.Snapshot, error) { return snap, err }
	t.Cleanup(func() { captureAdmissionSnapshot = old })
}

func protectedOverageStore() storegc.Snapshot {
	var snap storegc.Snapshot
	for i := 0; i < 5; i++ {
		snap.Entries = append(snap.Entries, storegc.Entry{Key: string(rune('a' + i)), Kind: storegc.KindComplete,
			Size: storegc.KnownSize(5 * storegc.GiB), Protected: true, Reconstructible: true})
	}
	snap.Free = storegc.FreeSpace{Known: true, Capacity: 500 * storegc.GiB, Available: 300 * storegc.GiB}
	return snap
}

func TestAdmitCaptureFailsARequiredBuildSafelyWithAStorageReasonAndNextStep(t *testing.T) {
	snap := protectedOverageStore()
	snap.Free.Available = 64 * storegc.MiB
	admissionSnapshot(t, snap, nil)
	err := admitCapture(&capture.Store{Dir: t.TempDir()}, storegc.Required, storegc.UnknownSize())
	var refusal *storegc.Refusal
	if !errors.As(err, &refusal) || refusal.Reason != storegc.RefusalNoCapacity || refusal.NextStep == "" {
		t.Fatalf("got %v", err)
	}
	// Protected overage alone does not fail a required build: viable launches continue.
	admissionSnapshot(t, protectedOverageStore(), nil)
	if err := admitCapture(&capture.Store{Dir: t.TempDir()}, storegc.Required, storegc.UnknownSize()); err != nil {
		t.Fatalf("required build refused in overage with capacity: %v", err)
	}
}

func TestPrepareProgramCaptureAdmitsBeforeStagingAnything(t *testing.T) {
	snap := protectedOverageStore()
	snap.Free.Available = 64 * storegc.MiB
	admissionSnapshot(t, snap, nil)
	store := &capture.Store{Dir: t.TempDir()}
	produced := false
	inputs := capture.ProgramInputs{Owner: "fixture", Bin: "probe", Declared: "fixture@1", Resolver: "npm", Release: "1", Recipe: "r", Platform: capture.Platform(), Runtime: "node", NodeABI: "127"}
	identity, ierr := inputs.Identity()
	if ierr != nil {
		t.Fatal(ierr)
	}
	_, err := prepareProgramCapture(context.Background(), store, inputs, nil,
		func(context.Context, string) error { produced = true; return nil },
		func(f func() error) error { return f() })
	var refusal *storegc.Refusal
	if !errors.As(err, &refusal) {
		t.Fatalf("admission did not gate the build: %v", err)
	}
	if produced {
		t.Fatal("the producer ran after a refused admission")
	}
	if _, serr := os.Stat(store.StagingDir("program-" + identity)); !os.IsNotExist(serr) {
		t.Fatal("a refused admission left staging behind")
	}
}

func TestAutoCapturePrewarmStopsUnderProtectedOverage(t *testing.T) {
	captureFixtureHome(t, captureFixtureInstaller)
	captures := 0
	withFakeCaptureJail(t, func(run.Options) int { captures++; return 0 })
	admissionSnapshot(t, protectedOverageStore(), nil)
	var out, errw bytes.Buffer
	autoCapture([]string{"probetool"}, capturedPlatform, &out, &errw, false)
	if captures != 0 {
		t.Fatalf("discretionary prewarm ran %d capture jails in protected overage", captures)
	}
	if !strings.Contains(errw.String(), "probetool") || !strings.Contains(errw.String(), "yolo stores") {
		t.Fatalf("the refusal must name the program and a next step:\n%s", errw.String())
	}
}

func TestAdmitCaptureRefusesDiscretionaryWorkWhenTheStoreCannotBeMeasured(t *testing.T) {
	admissionSnapshot(t, storegc.Snapshot{}, errors.New("boom"))
	store := &capture.Store{Dir: t.TempDir()}
	if err := admitCapture(store, storegc.Prewarm, storegc.UnknownSize()); err == nil {
		t.Fatal("an unmeasurable store admitted discretionary work as bounded")
	}
	if err := admitCapture(store, storegc.Required, storegc.UnknownSize()); err != nil {
		t.Fatalf("an unmeasurable store must not fail a required build: %v", err)
	}
}

func TestMeasureCaptureStoreFeedsRealUsageIntoThePlanner(t *testing.T) {
	store := &capture.Store{Dir: t.TempDir()}
	snap, err := measureCaptureStore(store)
	if err != nil || len(snap.Entries) != 0 || !snap.Free.Known || snap.Free.Capacity <= 0 {
		t.Fatalf("%+v %v", snap, err)
	}
	if plan := storegc.PlanPass(snap, storegc.DefaultPolicy(), time.Now()); !plan.Quiet {
		t.Fatalf("an empty real store must plan quietly: %+v", plan)
	}
}
