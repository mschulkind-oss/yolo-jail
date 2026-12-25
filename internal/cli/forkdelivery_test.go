package cli

// forkdelivery_test.go pins the launch's half of the fork route in this package
// (docs/reference/forked-programs-as-packs.md OQ-FP4, FP-D8): `yolo run` wires the build trigger, the
// trigger builds on a miss and not on a hit, and `capture-materialize --key` puts only a build of
// the asking bin and platform in place.

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/capture"
	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/shquote"
	"github.com/mschulkind-oss/yolo-jail/internal/testtmp"
)

// TestALaunchWiresTheForkBuildTrigger pins the one line in runRun that hands the pipeline its
// BuildForks closure, by INVOKING the closure it wired (TestALaunchWiresTheAutoCaptureTrigger's
// reason: a refusal closure is non-nil too). Red with `opts.BuildForks = …` deleted.
func TestALaunchWiresTheForkBuildTrigger(t *testing.T) {
	f := forkBuildHome(t)
	var seen run.Options
	prev := launchRunPipeline
	launchRunPipeline = func(o run.Options) int { seen = o; return 0 }
	t.Cleanup(func() { launchRunPipeline = prev })
	if rc := runRun([]string{"run", "--", "true"}); rc != 0 {
		t.Fatalf("runRun = %d with the pipeline stubbed", rc)
	}
	if seen.BuildForks == nil {
		t.Fatal("`yolo run` did not wire Options.BuildForks: the fork build trigger is dead")
	}
	builds := 0
	var jailSeen run.Options
	fake := fakeBuildJail(t, &jailSeen, probetoolBuilt)
	withFakeCaptureJail(t, func(o run.Options) int { builds++; return fake(o) })
	pin := packload.ForkPin{Fork: f, Commit: forkTestCommit, Ref: "main"}
	quiet(t, func() {
		got := seen.BuildForks(run.ForkBuildRequest{Pins: []packload.ForkPin{pin}, Platform: "linux/arm64"})
		if d := got["probetool"]; d.Key == "" || builds != 1 {
			t.Errorf("the wired trigger answered %+v after %d builds, want a key from one build", got, builds)
		}
		// A HIT BUILDS NOTHING (§9: never rebuild on every launch).
		again := seen.BuildForks(run.ForkBuildRequest{Pins: []packload.ForkPin{pin}, Platform: "linux/arm64"})
		if again["probetool"].Key != got["probetool"].Key || builds != 1 {
			t.Errorf("the second launch built again (builds %d) or answered another key %+v", builds, again)
		}
	})
}

// A failed build is the fork's reason, and the launch continues (§9).
func TestAFailedLaunchBuildIsTheForksReason(t *testing.T) {
	f := forkBuildHome(t)
	withFakeCaptureJail(t, func(run.Options) int { return 5 })
	var got map[string]entrypoint.ForkDelivery
	quiet(t, func() {
		got = buildForksForLaunch(run.ForkBuildRequest{Pins: []packload.ForkPin{{Fork: f, Commit: forkTestCommit}},
			Platform: "linux/arm64"},
			&bytes.Buffer{}, &bytes.Buffer{}, false)
	})
	// The fake jail writes no toolchain record, so its build line never ran: its jail stopped first.
	if d := got["probetool"]; d.Key != "" || !strings.Contains(d.Reason, "its build jail exited 5 before its build line ran") {
		t.Errorf("a failed build answered %+v", d)
	}
}

// quiet runs fn with the process's stdout and stderr sent to /dev/null, for a closure that
// writes to them directly.
func quiet(t *testing.T, fn func()) {
	t.Helper()
	devnull, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer devnull.Close()
	stdout, stderr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = devnull, devnull
	defer func() { os.Stdout, os.Stderr = stdout, stderr }()
	fn()
}

// `capture-materialize --key` puts a fork's build in place only when the entry records a build of
// the asking bin for this platform, and records the materialize in the workspace's log.
func TestCaptureMaterializeKeyChecksTheEntrysBuildRecord(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	store := &capture.Store{Dir: paths.CapturesDir()}
	staged, err := store.Stage("fork-x")
	if err != nil {
		t.Fatal(err)
	}
	treeBin := filepath.Join(capture.TreeDir(staged), ".local", "bin", "pi")
	writeFile(t, treeBin, "#!/bin/sh\n")
	if err := os.Chmod(treeBin, 0o755); err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(t.TempDir(), "home")
	// Captured under the home it is materialized into, as a jail build is under /home/agent.
	m := &capture.Manifest{Schema: capture.ManifestSchema, Home: home, Platform: capture.Platform(),
		Entries: []capture.ManifestEntry{
			{Path: ".local", Kind: capture.KindDir, Mode: "0755"},
			{Path: ".local/bin", Kind: capture.KindDir, Mode: "0755"},
			{Path: ".local/bin/pi", Kind: capture.KindFile, Mode: "0755", Size: 10},
		}}
	if err := capture.WriteManifest(staged, m); err != nil {
		t.Fatal(err)
	}
	entry, err := store.AdmitEntry(staged)
	if err != nil {
		t.Fatal(err)
	}
	line := entrypoint.BuildReceipt{Bin: "pi", Source: forkTestSource, Key: entry.Key, Path: entry.Root,
		Platform: capture.Platform(), Revision: forkTestCommit, Recipe: "r", Series: "series-digest-1",
		PatchBranch: "0123456789abcdef0123456789abcdef01234567", Act: entrypoint.ReceiptActRecord,
		Time: time.Now()}.Line()
	if err := entrypoint.AppendReceiptLine(capture.ReceiptsPath(entry.Root), line); err != nil {
		t.Fatal(err)
	}
	receipts := filepath.Join(t.TempDir(), "receipts.jsonl")

	ompStamp := filepath.Join(entrypoint.ForkKeyDir(home), "omp")
	writeFile(t, ompStamp, "prior-omp-key\n")
	var errw bytes.Buffer
	if rc := materializeCapture(materializeArgs{store: store.Dir, bin: "omp", home: home, key: entry.Key}, &errw); rc == 0 {
		t.Error("a key whose record names another bin was materialized")
	}
	if _, err := os.Stat(filepath.Join(home, ".local", "bin", "pi")); err == nil {
		t.Error("a refused key still put files in the home")
	}
	if gotStamp, err := os.ReadFile(ompStamp); err != nil || string(gotStamp) != "prior-omp-key\n" {
		t.Errorf("failed capture-materialize overwrote fork key stamp: %q, err=%v", gotStamp, err)
	}
	errw.Reset()
	if rc := materializeCapture(materializeArgs{store: store.Dir, bin: "pi", home: home, key: entry.Key,
		declared: forkTestSource, receipts: receipts}, &errw); rc != 0 {
		t.Fatalf("rc=%d\n%s", rc, errw.String())
	}
	if _, err := os.Stat(filepath.Join(home, ".local", "bin", "pi")); err != nil {
		t.Errorf("the build is not in the home: %v", err)
	}
	piStamp := filepath.Join(entrypoint.ForkKeyDir(home), "pi")
	if gotStamp, err := os.ReadFile(piStamp); err != nil || string(gotStamp) != entry.Key+"\n" {
		t.Errorf("successful capture-materialize fork key stamp = %q (err=%v), want %q", gotStamp, err, entry.Key+"\n")
	}
	if got := readForkKeyStamp(home, "pi"); got != entry.Key {
		t.Errorf("readForkKeyStamp(pi) = %q, want %q", got, entry.Key)
	}
	if got := readForkKeyStamp(home, "missing"); got != "" {
		t.Errorf("readForkKeyStamp(missing) = %q, want empty", got)
	}
	errw.Reset()
	verifyArgs := []string{"capture-materialize", "--verify-installed", "--store=" + store.Dir,
		"--home=" + home, "--bin=pi", "--program=.local/bin/pi", "--key=" + entry.Key, "--produces=.local/bin/pi"}
	if rc := runInternal(verifyArgs); rc != 0 {
		t.Fatalf("the generated launcher's verification command rejected a valid materialization: rc=%d", rc)
	}
	installed := filepath.Join(home, ".local", "bin", "pi")
	if err := os.Remove(installed); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(installed, []byte("stale bytes"), 0o755); err != nil {
		t.Fatal(err)
	}
	if rc := runInternal(verifyArgs); rc == 0 {
		t.Error("the verification command accepted stale bytes under the matching key")
	}
	got, _ := entrypoint.ReadBuildReceipts(receipts)
	if len(got) != 1 || got[0].Act != entrypoint.ReceiptActMaterialize || got[0].Revision != forkTestCommit {
		t.Errorf("materialize receipts = %+v", got)
	}
	// A patched capture's series digest and patch-branch OID ride into the jail's receipt.
	if len(got) == 1 && (got[0].Series != "series-digest-1" ||
		got[0].PatchBranch != "0123456789abcdef0123456789abcdef01234567") {
		t.Errorf("the materialize receipt dropped the series or patch-branch OID: %+v", got[0])
	}
}

func TestForkLauncherRematerializesKeyAOverTreeFromKeyBWhenStampNamesA(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	store := &capture.Store{Dir: paths.CapturesDir()}
	home := filepath.Join(t.TempDir(), "home")
	workspace := filepath.Join(home, "ws")
	if err := os.MkdirAll(workspace, 0o755); err != nil {
		t.Fatal(err)
	}

	admitForkEntry := func(stageName, revision, marker string) *capture.Entry {
		t.Helper()
		staged, err := store.Stage(stageName)
		if err != nil {
			t.Fatal(err)
		}
		body := "#!/bin/sh\necho " + marker + "\n"
		treeBin := filepath.Join(capture.TreeDir(staged), ".local", "bin", "pi")
		writeFile(t, treeBin, body)
		if err := os.Chmod(treeBin, 0o755); err != nil {
			t.Fatal(err)
		}
		m := &capture.Manifest{Schema: capture.ManifestSchema, Home: home, Platform: capture.Platform(),
			Entries: []capture.ManifestEntry{
				{Path: ".local", Kind: capture.KindDir, Mode: "0755"},
				{Path: ".local/bin", Kind: capture.KindDir, Mode: "0755"},
				{Path: ".local/bin/pi", Kind: capture.KindFile, Mode: "0755", Size: int64(len(body))},
			}}
		if err := capture.WriteManifest(staged, m); err != nil {
			t.Fatal(err)
		}
		entry, err := store.AdmitEntry(staged)
		if err != nil {
			t.Fatal(err)
		}
		line := entrypoint.BuildReceipt{Bin: "pi", Source: forkTestSource, Key: entry.Key, Path: entry.Root,
			Platform: capture.Platform(), Revision: revision, Recipe: "r", Act: entrypoint.ReceiptActRecord,
			Time: time.Now()}.Line()
		if err := entrypoint.AppendReceiptLine(capture.ReceiptsPath(entry.Root), line); err != nil {
			t.Fatal(err)
		}
		return entry
	}

	entryA := admitForkEntry("fork-a", "rev-a", "FORK_A_RAN")
	entryB := admitForkEntry("fork-b", "rev-b", "FORK_B_RAN")

	// Materialize key B into home, then overwrite fork-keys/pi with key A over B's tree.
	receipts := filepath.Join(workspace, ".yolo", "receipts.jsonl")
	var errw bytes.Buffer
	if rc := materializeCapture(materializeArgs{store: store.Dir, bin: "pi", home: home, key: entryB.Key,
		declared: forkTestSource, receipts: receipts}, &errw); rc != 0 {
		t.Fatalf("materialize B failed: rc=%d\n%s", rc, errw.String())
	}
	stamp := filepath.Join(entrypoint.ForkKeyDir(home), "pi")
	writeFile(t, stamp, entryA.Key+"\n")

	packs := filepath.Join(t.TempDir(), "packs")
	writeFile(t, filepath.Join(packs, "base", "pack.json"),
		`{"name":"base","contributes":[{"kind":"program","bin":"pi","via":"installer","url":"https://example.invalid/install.sh"}]}`)
	writeFile(t, filepath.Join(packs, "fork", "pack.json"),
		`{"name":"fork","contributes":[{"kind":"program","bin":"pi","via":"source","fork_of":"base","source":"`+forkTestSource+`","build":"make","produces":[".local/bin/pi"]}]}`)
	e := entrypoint.NewEnv(map[string]string{
		"JAIL_HOME": home, "YOLO_WORKSPACE": workspace, "YOLO_PACK_ROOT": packs,
		entrypoint.CapturesDirEnv: store.Dir,
		entrypoint.ForkBuildsEnv:  entrypoint.ForkBuildsWire(map[string]entrypoint.ForkDelivery{"pi": {Key: entryA.Key}}),
	})
	e.Stderr = &bytes.Buffer{}
	t.Cleanup(packload.OverrideSkewTolerance(false))
	if err := entrypoint.GenerateAgentLaunchers(e); err != nil {
		t.Fatal(err)
	}

	testBinary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	helperBin := t.TempDir()
	writeFile(t, filepath.Join(helperBin, "yolo"), "#!/bin/sh\nexport YOLO_CACHED_GOOD_MATERIALIZER_HELPER=1\nexec "+shquote.Quote(testBinary)+" -test.run=^TestCachedGoodMaterializerHelperProcess$ -- \"$@\"\n")
	if err := os.Chmod(filepath.Join(helperBin, "yolo"), 0o755); err != nil {
		t.Fatal(err)
	}

	launch := func() (string, string) {
		t.Helper()
		cmd := exec.Command(filepath.Join(e.LaunchDir(), "pi"))
		cmd.Dir = workspace
		cmd.Env = testtmp.ChildEnv([]string{"HOME=" + home, "PATH=" + helperBin + ":" + os.Getenv("PATH")})
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if err := cmd.Run(); err != nil {
			t.Fatalf("generated launcher failed: %v\nstdout=%q\nstderr=%q", err, stdout.String(), stderr.String())
		}
		return stdout.String(), stderr.String()
	}

	stdout, _ := launch()
	if strings.TrimSpace(stdout) != "FORK_A_RAN" {
		t.Errorf("stdout = %q, want FORK_A_RAN", stdout)
	}
	if gotStamp, err := os.ReadFile(stamp); err != nil || string(gotStamp) != entryA.Key+"\n" {
		t.Errorf("fork key stamp = %q (err=%v), want %q", gotStamp, err, entryA.Key+"\n")
	}
	recs, err := entrypoint.ReadBuildReceipts(receipts)
	if err != nil {
		t.Fatal(err)
	}
	var gotA int
	for _, r := range recs {
		if r.Act == entrypoint.ReceiptActMaterialize && r.Key == entryA.Key && r.Revision == "rev-a" {
			gotA++
		}
	}
	if gotA != 1 {
		t.Errorf("expected 1 materialize receipt for A (%s), got %d in %+v", entryA.Key, gotA, recs)
	}

	// Subsequent launch is a warm hit and does not re-materialize.
	stdout2, stderr2 := launch()
	if strings.TrimSpace(stdout2) != "FORK_A_RAN" {
		t.Errorf("second launch stdout = %q, want FORK_A_RAN", stdout2)
	}
	recs2, err := entrypoint.ReadBuildReceipts(receipts)
	if err != nil {
		t.Fatal(err)
	}
	var gotA2 int
	for _, r := range recs2 {
		if r.Act == entrypoint.ReceiptActMaterialize && r.Key == entryA.Key && r.Revision == "rev-a" {
			gotA2++
		}
	}
	if gotA2 != gotA {
		t.Errorf("second launch unexpectedly re-materialized A: %d materialize receipts, want %d; stderr=%q", gotA2, gotA, stderr2)
	}
}
