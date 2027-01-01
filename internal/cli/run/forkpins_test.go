package run

// forkpins_test.go pins the launch's disclosure of the fork PIN (docs/reference/forked-programs-as-packs.md
// OQ-FP6): a launch names the revision each fork is pinned to, or why it has none, and leaves a
// standing pin's lock entry alone. The pin a launch MAKES is forklaunchpin_test.go's (FP-D18).

import (
	"bytes"
	"go/ast"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/macosuser"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// forkPinSource is a fork source no launch can fetch, and a LOCAL one, so a launch that tries (to pin
// it, or to fetch a standing pin's commit) fails at once instead of reaching the network.
const forkPinSource = "git+file:///nonexistent/yolo-test/tool-fork?ref=main"

// forkLaunchHome selects a base pack and a fork of it, and returns the home. The launch is a HOST
// one (no YOLO_VERSION, no staged tree), which is where a fork is pinned: inside a jail there is no
// pack store and no fork lock to pin into.
func forkLaunchHome(t *testing.T, source string) string {
	t.Helper()
	home := packHome(t)
	t.Setenv("YOLO_VERSION", "")
	t.Setenv("YOLO_PACK_ROOT", "")
	packs := t.TempDir()
	write := func(name, manifest string) {
		if err := os.MkdirAll(filepath.Join(packs, name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(packs, name, "pack.json"), []byte(manifest), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("basepack", `{"contributes":[{"kind":"program","bin":"tool","via":"npm","package":"tool"}]}`)
	write("forkpack", `{"contributes":[{"kind":"program","bin":"tool","via":"source","fork_of":"basepack",`+
		`"source":"`+source+`","build":"make install","produces":[".local/bin/tool"]}]}`)
	settleTree(t, packs)
	writeUserPacks(t, home, `[{"source":"file://`+filepath.Join(packs, "basepack")+`","name":"basepack"},`+
		`{"source":"file://`+filepath.Join(packs, "forkpack")+`","name":"forkpack"}]`)
	return home
}

// launchToDispatch runs one macos-user launch to its dispatch and returns what it printed.
func launchToDispatch(t *testing.T) string {
	t.Helper()
	var stdout, stderr bytes.Buffer
	o := dispatchOptions(t, t.TempDir(), "macos-user", &stdout, &stderr, nil)
	// A Mac set up for this backend, so the arm's preflight admits the fork slot (macosUserPreflight).
	o.MacosUserLaunchProbes = setUpMacProbes
	o.MacosUserRun = func(*jsonx.OrderedMap, string, []string, []string, string, string, macosuser.HomeOverlay,
		macosuser.HostContext, bool, *jsonx.OrderedMap, []packload.BlockedTool, macosuser.JailDaemons) int {
		return 0
	}
	if rc := Run(*o); rc != 0 {
		t.Fatalf("Run() = %d\nstdout:\n%s\nstderr:\n%s", rc, stdout.String(), stderr.String())
	}
	return stdout.String() + stderr.String()
}

func TestRunContainerCallsFreshJailForkPreflight(t *testing.T) {
	fn := funcDecl(t, "run.go", "runContainer")
	called := callsIn(fn)
	if !called["freshJailForkPinRefusal"] || called["RepinLaunchForks"] || !called["runForkBuildSlotAndRefusals"] {
		t.Fatalf("runContainer must preflight in-jail mutable pins and delegate fresh source authority to the actual build slot; calls=%v", called)
	}
	var repin, lockAcquire, lastAttach token.Pos
	ast.Inspect(fn, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		switch f := call.Fun.(type) {
		case *ast.Ident:
			if f.Name == "RepinLaunchForks" {
				repin = call.Pos()
			}
			if f.Name == "acquireWorkspaceLock" {
				lockAcquire = call.Pos()
			}
		case *ast.SelectorExpr:
			if f.Sel.Name == "runForkBuildSlotAndRefusals" {
				repin = call.Pos()
			}
			if f.Sel.Name == "attachExisting" && call.Pos() > lastAttach {
				lastAttach = call.Pos()
			}
		}
		return true
	})
	if repin == token.NoPos || lockAcquire == token.NoPos || lastAttach == token.NoPos || repin < lockAcquire || repin < lastAttach {
		t.Fatalf("guarded fresh build slot must follow lock acquisition and the raced attach decision: lock=%v attach=%v repin=%v",
			lockAcquire, lastAttach, repin)
	}
}

func TestInJailFreshUpdateRefusesMutableForkBeforeProgramPreparation(t *testing.T) {
	forkLaunchHome(t, forkPinSource)
	t.Setenv("YOLO_VERSION", "test-jail")
	workspace := t.TempDir()
	var stdout, stderr bytes.Buffer
	o := dispatchOptions(t, workspace, "podman", &stdout, &stderr, nil)
	o.Update = true
	o.Exec = func([]string, string, []string, time.Duration) ExecResult {
		return ExecResult{Ran: true, RC: 0} // runtime answers that no jail is running
	}
	buildSlotCalled := false
	o.BuildSlot = func(BuildSlotRequest) (map[string]entrypoint.ForkDelivery, map[string]TreeDelivery) {
		buildSlotCalled = true
		return nil, nil
	}

	rc := Run(*o)
	if rc == 0 {
		t.Fatalf("in-jail --update accepted a selected mutable source fork\nstdout:\n%s\nstderr:\n%s", stdout.String(), stderr.String())
	}
	refusal := stdout.String() + stderr.String()
	if !strings.Contains(refusal, "mutable source fork forkpack/tool") ||
		!strings.Contains(refusal, "from the host workspace") {
		t.Fatalf("the production launch path did not name its narrow in-jail refusal (rc=%d):\nstdout:\n%s\nstderr:\n%s", rc, stdout.String(), stderr.String())
	}
	if buildSlotCalled {
		t.Fatalf("in-jail refusal came after launch/program preparation effects: build-slot=%t", buildSlotCalled)
	}
	if _, err := os.Stat(packsrc.ForkLockPath(paths.UserConfigPath())); !os.IsNotExist(err) {
		t.Fatalf("in-jail refusal wrote or changed the host fork lock: %v", err)
	}
	for _, name := range []string{"assembled-config.json", "assembled-config.jsonc", "launch-config.json"} {
		if _, err := os.Stat(filepath.Join(workspace, ".yolo", name)); err == nil {
			t.Fatalf("in-jail refusal wrote %s before returning", name)
		}
	}
}

func TestFreshJailForkPinRefusalIsSelectedMutableAndReadOnly(t *testing.T) {
	branch := packload.Fork{Pack: "selected", Base: "base", Bin: "tool",
		Source: "git+https://example.invalid/selected?ref=main"}
	if err := freshJailForkPinRefusal([]packload.Fork{branch}); err == nil ||
		!strings.Contains(err.Error(), "mutable source fork selected/tool") ||
		!strings.Contains(err.Error(), "from the host workspace") {
		t.Fatalf("mutable selected fork refusal = %v", err)
	}

	t.Setenv("HOME", t.TempDir())
	lockPath := packsrc.ForkLockPath(paths.UserConfigPath())
	lock := &packsrc.ForkLock{}
	lock.Set(packsrc.ForkLockEntry{Key: "selected/tool", Source: branch.Source, Ref: "main", Commit: strings.Repeat("a", 40)})
	if err := lock.Save(lockPath); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(lockPath)
	if err != nil {
		t.Fatal(err)
	}
	if afterErr := freshJailForkPinRefusal([]packload.Fork{branch}); afterErr == nil {
		t.Fatal("a mutable source unexpectedly passed in-jail freshness")
	}
	if after, err := os.ReadFile(lockPath); err != nil || !bytes.Equal(after, before) {
		t.Fatalf("in-jail refusal changed the read-only host fork lock: err=%v bytes=%q", err, after)
	}

	fixed := []packload.Fork{
		{Pack: "tagged", Bin: "tool", Source: "git+https://example.invalid/tagged?ref=v1.2.3"},
		{Pack: "committed", Bin: "tool", Source: "git+https://example.invalid/committed?ref=" + strings.Repeat("b", 40)},
	}
	if err := freshJailForkPinRefusal(fixed); err != nil {
		t.Fatalf("fixed tag/commit inputs were refused: %v", err)
	}
	// A moving fork not in the selected declaration vector is not a reason to refuse this launch.
	if err := freshJailForkPinRefusal(fixed); err != nil {
		t.Fatalf("unselected mutable fork affected the request: %v", err)
	}
	unpublished := branch
	unpublished.Platforms = []string{"darwin/arm64"}
	if err := freshJailForkPinRefusal([]packload.Fork{unpublished}); err != nil {
		t.Fatalf("a fork not required on this platform blocked freshness: %v", err)
	}
}

func TestALaunchNamesTheForksPinnedRevisionAndLeavesItsPinAlone(t *testing.T) {
	forkLaunchHome(t, forkPinSource)
	lockPath := packsrc.ForkLockPath(paths.UserConfigPath())
	commit := strings.Repeat("c0ffee", 6) + "abcd"
	l := &packsrc.ForkLock{}
	l.Set(packsrc.ForkLockEntry{Key: "forkpack/tool", Source: forkPinSource, Ref: "main", Commit: commit})
	if err := l.Save(lockPath); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(lockPath)
	if err != nil {
		t.Fatal(err)
	}
	stat, _ := os.Stat(lockPath)

	out := launchToDispatch(t)
	want := "fork forkpack: tool (in place of pack basepack's) is built from " + forkPinSource + " at commit " + commit
	if !strings.Contains(out, want) {
		t.Errorf("the launch does not name the pinned revision:\nwant %q\n%s", want, out)
	}
	after, err := os.ReadFile(lockPath)
	if err != nil || !bytes.Equal(before, after) {
		t.Errorf("the launch rewrote the fork lock (err %v)", err)
	}
	if s, _ := os.Stat(lockPath); !s.ModTime().Equal(stat.ModTime()) {
		t.Error("the launch touched the fork lock")
	}
	// A STANDING PIN IS NEVER RE-RESOLVED: the source is one no git could fetch, and a launch that
	// asked git anything about it would have made the store's mirrors directory doing so.
	if _, err := os.Stat(filepath.Join(paths.PacksDir(), "mirrors")); !os.IsNotExist(err) {
		t.Errorf("the launch fetched a mirror for a standing pin (err %v)", err)
	}
}

// A FORK LOCK THAT CANNOT BE READ is said as that by the launch, in the words every other reader of
// the lock uses (packload.LoadForkPins: a dry run, the host floor, `yolo capture`), never as a pin the
// launch tried and failed to make: the lock may hold the fork's pin, and `yolo pack install` reads the
// same file and fails on it the same way, so naming it as the next step would send the user to a
// command that cannot help.
func TestALaunchOverAnUnreadableForkLockSaysWhatEveryReaderSays(t *testing.T) {
	forkLaunchHome(t, forkPinSource)
	lockPath := packsrc.ForkLockPath(paths.UserConfigPath())
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lockPath, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	fork := packload.Fork{Pack: "forkpack", Base: "basepack", Bin: "tool", Source: forkPinSource}
	want := packload.LoadForkPins([]packload.Fork{fork}, lockPath)[0].Line()
	out := launchToDispatch(t)
	if !strings.Contains(out, want) {
		t.Errorf("the launch does not say what every reader of an unreadable fork lock says:\nwant %q\n%s", want, out)
	}
	for _, bad := range []string{"pinning it failed", "yolo pack install"} {
		if strings.Contains(out, bad) {
			t.Errorf("the launch over an unreadable fork lock says %q:\n%s", bad, out)
		}
	}
	if data, _ := os.ReadFile(lockPath); string(data) != "{not json" {
		t.Errorf("the launch rewrote an unreadable fork lock: %q", data)
	}
}

// INSIDE A JAIL no launch pins (it has no pack store, and the fork lock is the host's), so an
// unpinned fork's reason says where its pin is made — never "the next launch pins it" or `yolo pack
// install`, which inside a jail pins nothing (pinForks' in-jail line).
func TestAnInJailLaunchSaysAForksPinIsTheHosts(t *testing.T) {
	forkLaunchHome(t, forkPinSource)
	t.Setenv("YOLO_VERSION", "9.9.9-test")
	fork := packload.Fork{Pack: "forkpack", Base: "basepack", Bin: "tool", Source: forkPinSource}
	pack := &packload.Pack{Name: "forkpack", Decl: &packdecl.Manifest{Contributes: []packdecl.Contribution{{
		Kind: packdecl.KindProgram, Bin: fork.Bin, Via: packdecl.ViaSource, ForkOf: fork.Base,
		Source: fork.Source, Build: "make install", Produces: []string{".local/bin/tool"}}}}}
	var stderr bytes.Buffer
	o := &Options{Stderr: &stderr}
	pins := o.forkPins([]*packload.Pack{pack})
	if len(pins) != 1 || pins[0].Commit != "" {
		t.Fatalf("pins = %+v, want one unpinned fork", pins)
	}
	reason := pins[0].Reason
	if !strings.Contains(reason, "recorded on the host") {
		t.Errorf("in a jail the fork's reason does not say its pin is the host's: %q", reason)
	}
	for _, bad := range []string{"the next launch pins it", "yolo pack install"} {
		if strings.Contains(reason, bad) {
			t.Errorf("in a jail the fork's reason says %q: %q", bad, reason)
		}
	}
	if _, err := os.Stat(filepath.Join(paths.PacksDir(), "mirrors")); !os.IsNotExist(err) {
		t.Errorf("an in-jail launch fetched a fork's source (err %v)", err)
	}
}

// A fork the launch could not pin is named on the fork line with why, and the step after it.
func TestALaunchNamesAForkItCouldNotPin(t *testing.T) {
	forkLaunchHome(t, forkPinSource)
	out := launchToDispatch(t)
	if !strings.Contains(out, "tool (in place of pack basepack's) — it has no pin, and pinning it failed") ||
		!strings.Contains(out, "fix what that names and launch again") {
		t.Errorf("a fork the launch could not pin is not named with its next step:\n%s", out)
	}
}
