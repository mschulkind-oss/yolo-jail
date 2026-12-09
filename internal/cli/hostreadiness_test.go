package cli

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/capture"
	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/hostfloor"
	"github.com/mschulkind-oss/yolo-jail/internal/hostfloor/floortest"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// declaredNoCopyRefusal is the clause HNR-D2's refusal adds after the floor's reason: a program a
// selected pack declares is never run from the caller's PATH.
const declaredNoCopyRefusal = "only from the copy yolo installs, " +
	"never a copy on your PATH"

// twoProgramFixture is a host whose user config selects one pack declaring two npm programs,
// floorcli and othercli, both published, plus a stub `sometool` on PATH that no pack declares. extra
// is appended to the config object.
func twoProgramFixture(t *testing.T, extra string) (dist *floortest.Dist, sometool string) {
	t.Helper()
	d, _ := floorHostFixtureWith(t, `{"kind":"program","bin":"floorcli","via":"npm","package":"floorcli-pkg"},`+
		`{"kind":"program","bin":"othercli","via":"npm","package":"othercli-pkg"}`, extra)
	d.Publish("othercli-pkg", "1.0.0", "bin=othercli")
	return d, filepath.Join(stubBins(t, "sometool"), "sometool")
}

func floorHolds(bin string) bool {
	_, err := os.Stat(filepath.Join(paths.HostFloorDir(), "bin", bin))
	return err == nil
}

func TestHostFreshProgramSetIsOwnerScopedAndIncludesProjectedMCPProgram(t *testing.T) {
	_, pack := floorHostFixtureWith(t, `{"kind":"program","bin":"floorcli","via":"npm","package":"floorcli-pkg"},`+
		`{"kind":"program","bin":"siblingcli","via":"npm","package":"siblingcli-pkg"},`+
		`{"kind":"mcp","name":"fixture-server","bin":"mcpcli","config":{"command":"mcpcli"}},`+
		`{"kind":"program","bin":"mcpcli","via":"npm","package":"mcpcli-pkg"},`+
		`{"kind":"program","bin":"unrelated-mcp","via":"npm","package":"unrelated-mcp-pkg"}`, "")
	selected, problems := packload.LoadDir(pack, "floorpack")
	if len(problems) != 0 {
		t.Fatalf("load owner pack: %v", problems)
	}
	selected.Local = true
	got := hostFreshProgramSet([]*packload.Pack{selected}, "floorcli")
	var bins []string
	for _, p := range got {
		bins = append(bins, p.Bin())
	}
	if strings.Join(bins, ",") != "floorcli,mcpcli" {
		t.Fatalf("fresh host vector = %v; want target owner plus its projected MCP program, not sibling programs", bins)
	}
	got = hostFreshProgramSet([]*packload.Pack{selected}, "/tmp/floorcli")
	bins = bins[:0]
	for _, p := range got {
		bins = append(bins, p.Bin())
	}
	if strings.Join(bins, ",") != "mcpcli" {
		t.Fatalf("path target refreshed a declared PATH owner: %v; want only its actually projected MCP program", bins)
	}
}

// HNR-D1 at the call site: a launch whose command no pack declares still installs every program the
// selected packs declare, before it runs the command, and the command runs from the PATH as before.
// Delete the act's call in hostLaunch and neither program is installed.
func TestEveryHostLaunchInstallsEveryDeclaredProgramBeforeTheCommand(t *testing.T) {
	_, sometool := twoProgramFixture(t, "")
	got := captureHostExec(t)
	var errw bytes.Buffer
	if rc := hostExec(nil, []string{"sometool"}, io.Discard, &errw, nil); rc != 0 || got.target != sometool {
		t.Fatalf("rc=%d target=%s, want the PATH's %s\n%s", rc, got.target, sometool, errw.String())
	}
	for _, bin := range []string{"floorcli", "othercli"} {
		if !floorHolds(bin) {
			t.Errorf("the launch did not install %s, which a selected pack declares:\n%s", bin, errw.String())
		}
		if !strings.Contains(errw.String(), "installing "+bin+" for yolo host") {
			t.Errorf("the install of %s was not said:\n%s", bin, errw.String())
		}
	}
	// The act comes before the hand-over: the starting line is the last thing said.
	if i, j := strings.Index(errw.String(), "installed othercli"), strings.Index(errw.String(), "yolo host: starting sometool"); i < 0 || j < i {
		t.Errorf("the command was handed over before the act finished:\n%s", errw.String())
	}
}

// The agent's own launch installs the OTHER declared programs too, and its own once, by target
// resolution: the act does not install it a second time.
func TestAnAgentLaunchInstallsTheOtherDeclaredProgramsAndItselfOnce(t *testing.T) {
	dist, _ := twoProgramFixture(t, "")
	got := captureHostExec(t)
	var errw bytes.Buffer
	if rc := hostExec(nil, []string{"floorcli"}, io.Discard, &errw, nil); rc != 0 || !got.execed {
		t.Fatalf("rc=%d execed=%v\n%s", rc, got.execed, errw.String())
	}
	if got.target != filepath.Join(paths.HostFloorDir(), "bin", "floorcli") {
		t.Errorf("exec'd %s, want the floor's floorcli", got.target)
	}
	if !floorHolds("othercli") {
		t.Errorf("othercli, which a selected pack declares, was not installed:\n%s", errw.String())
	}
	n := 0
	for _, call := range dist.NpmCalls("install") {
		if strings.Contains(call, "floorcli-pkg") {
			n++
		}
	}
	if n != 1 {
		t.Errorf("floorcli's package was installed %d times on one launch, want once", n)
	}
}

// A declared program that cannot be installed REFUSES the launch, before the command, naming the
// program, its pack, the error, the ways to fix it and the hatch.
func TestAHostLaunchRefusesWhenADeclaredProgramCannotBeInstalled(t *testing.T) {
	dist, _ := twoProgramFixture(t, "")
	dist.Publish("othercli-pkg", "1.0.0", "bin=othercli", "fail")
	got := captureHostExec(t)
	var errw bytes.Buffer
	rc := hostExec(nil, []string{"sometool", "--x"}, io.Discard, &errw, nil)
	if rc == 0 || got.execed {
		t.Fatalf("rc=%d execed=%v: the launch ran without a program its config selects\n%s", rc, got.execed, errw.String())
	}
	for _, want := range []string{
		"yolo host: refusing to launch: yolo could not install a program that one of your packs needs.\n",
		"yolo pack remove floorpack",
		"      program othercli (pack floorpack): ",
		"npm ERR! 404",
		"yolo config set host_floor.floorpack false --user",
		"          YOLO_ALLOW_MISSING_PROGRAMS=1 yolo host -- sometool --x\n",
	} {
		if !strings.Contains(errw.String(), want) {
			t.Errorf("the refusal lacks %q:\n%s", want, errw.String())
		}
	}
	if strings.Contains(errw.String(), "program floorcli (pack") {
		t.Errorf("the refusal listed a program that installed:\n%s", errw.String())
	}
}

// A declared program whose floor record a NEWER yolo wrote is not an install failure: the refusal
// says the act will not install over that copy and names `yolo update`, and the newer record stays
// as it was.
func TestAHostLaunchSaysItWillNotInstallOverANewerYolosCopy(t *testing.T) {
	dist, _ := twoProgramFixture(t, "")
	recDir := filepath.Join(paths.HostFloorDir(), "records")
	if err := os.MkdirAll(recDir, 0o700); err != nil {
		t.Fatal(err)
	}
	rec := filepath.Join(recDir, "othercli.json")
	newer := []byte(`{"schema": 99, "bin": "othercli"}`)
	if err := os.WriteFile(rec, newer, 0o600); err != nil {
		t.Fatal(err)
	}
	dist.Publish("othercli-pkg", "1.0.0", "bin=othercli")
	got := captureHostExec(t)
	var errw bytes.Buffer
	rc := hostExec(nil, []string{"sometool"}, io.Discard, &errw, nil)
	if rc != 1 || got.execed {
		t.Fatalf("rc=%d execed=%v, want the refusal (1) and no exec\n%s", rc, got.execed, errw.String())
	}
	for _, want := range []string{"will not install over a newer yolo's copy", "yolo update"} {
		if !strings.Contains(errw.String(), want) {
			t.Errorf("the refusal lacks %q:\n%s", want, errw.String())
		}
	}
	if after, err := os.ReadFile(rec); err != nil || !bytes.Equal(after, newer) {
		t.Errorf("the newer record changed: err=%v\n%s", err, after)
	}
}

// HNR-D3: with YOLO_ALLOW_MISSING_PROGRAMS set the launch goes on and lists what it could not install.
func TestTheBypassStartsTheLaunchAndListsWhatIsMissing(t *testing.T) {
	dist, sometool := twoProgramFixture(t, "")
	dist.Publish("othercli-pkg", "1.0.0", "bin=othercli", "fail")
	t.Setenv(paths.AllowMissingProgramsEnv, "yes")
	got := captureHostExec(t)
	var errw bytes.Buffer
	if rc := hostExec(nil, []string{"sometool"}, io.Discard, &errw, nil); rc != 0 || got.target != sometool {
		t.Fatalf("rc=%d target=%s, want %s\n%s", rc, got.target, sometool, errw.String())
	}
	for _, want := range []string{
		"yolo host: ⚠ YOLO_ALLOW_MISSING_PROGRAMS is set, so this launch starts WITHOUT what a selected pack declares:\n",
		"      program othercli (pack floorpack): ",
		"The next `yolo host` launch tries each install again.",
	} {
		if !strings.Contains(errw.String(), want) {
			t.Errorf("the bypass line lacks %q:\n%s", want, errw.String())
		}
	}
	if !floorHolds("floorcli") {
		t.Errorf("the bypass skipped a program that installs:\n%s", errw.String())
	}
}

// HNR-D3's other half: the bypass never covers the program the launch runs. Its failed install is
// still exit 127, with nothing exec'd.
func TestTheBypassNeverRunsTheLaunchsOwnMissingProgram(t *testing.T) {
	dist, _ := twoProgramFixture(t, "")
	dist.Publish("floorcli-pkg", "1.0.0", "bin=floorcli", "fail")
	t.Setenv(paths.AllowMissingProgramsEnv, "1")
	stubBins(t, "floorcli")
	got := captureHostExec(t)
	var errw bytes.Buffer
	if rc := hostExec(nil, []string{"floorcli"}, io.Discard, &errw, nil); rc != 127 || got.execed {
		t.Fatalf("rc=%d target=%s, want 127 and no exec\n%s", rc, got.target, errw.String())
	}
	if !strings.Contains(errw.String(), "could not install floorcli") {
		t.Errorf("the refusal does not name the program:\n%s", errw.String())
	}
}

// HNR-D4: a pack the user-scope `host_floor` leaves out is the user's choice, not a failure: the act
// installs nothing of it and says nothing, and the rest of the floor still installs.
func TestTheActSkipsWhatTheUserLeavesOutOfTheFloor(t *testing.T) {
	_, sometool := twoProgramFixture(t, `,"host_floor":{"floorpack":false}`)
	got := captureHostExec(t)
	var errw bytes.Buffer
	if rc := hostExec(nil, []string{"sometool"}, io.Discard, &errw, nil); rc != 0 || got.target != sometool {
		t.Fatalf("rc=%d target=%s\n%s", rc, got.target, errw.String())
	}
	if floorHolds("floorcli") || floorHolds("othercli") || strings.Contains(errw.String(), "REFUSING") ||
		strings.Contains(errw.String(), "floorcli") {
		t.Errorf("the act acted on a pack `host_floor` leaves out:\n%s", errw.String())
	}
}

// A target given as a path is the user's own copy of its base name's program: the act does not
// install the floor's (HNR-D5), and still installs the others.
func TestAPathTargetsOwnProgramIsNotInstalledByTheAct(t *testing.T) {
	dist, _ := twoProgramFixture(t, "")
	mine := filepath.Join(stubBins(t, "floorcli"), "floorcli")
	got := captureHostExec(t)
	var errw bytes.Buffer
	if rc := hostExec(nil, []string{mine}, io.Discard, &errw, nil); rc != 0 || got.target != mine {
		t.Fatalf("rc=%d target=%s\n%s", rc, got.target, errw.String())
	}
	for _, call := range dist.NpmCalls("install") {
		if strings.Contains(call, "floorcli-pkg") {
			t.Errorf("the act installed the floor's copy of a program given as a path: %q", call)
		}
	}
	if !floorHolds("othercli") {
		t.Errorf("othercli was not installed:\n%s", errw.String())
	}
}

// Zero declared programs: no act, nothing said, no floor directory made — the jail's
// TestAJailWithNoProgramsHasNoReadinessAct case.
func TestAHostLaunchWithNoDeclaredProgramsHasNoAct(t *testing.T) {
	floorHostFixtureWith(t, `{"kind":"env","vars":{"A":"b"}}`, "")
	sometool := filepath.Join(stubBins(t, "sometool"), "sometool")
	got := captureHostExec(t)
	var errw bytes.Buffer
	if rc := hostExec(nil, []string{"sometool"}, io.Discard, &errw, nil); rc != 0 || got.target != sometool {
		t.Fatalf("rc=%d target=%s\n%s", rc, got.target, errw.String())
	}
	if _, err := os.Stat(paths.HostFloorDir()); err == nil {
		t.Errorf("a launch with no declared program made %s:\n%s", paths.HostFloorDir(), errw.String())
	}
	if strings.Contains(errw.String(), "installing ") {
		t.Errorf("a launch with no declared program spoke of the floor:\n%s", errw.String())
	}
}

// HNR-D4's third class: a program whose vendor publishes no build for this platform is not the
// floor's to hold, as the jail writes no launcher for it. The act skips it, and a launch of it runs
// the copy on the PATH (one the user built themselves) with the no-copy line, rather than refusing.
func TestAnUnpublishedProgramRunsThePATHCopyAndIsNotAReadinessFailure(t *testing.T) {
	floorHostFixtureWith(t, `{"kind":"program","bin":"floorcli","via":"npm","package":"floorcli-pkg",`+
		`"platforms":["plan9/amd64"]}`, "")
	mine := filepath.Join(stubBins(t, "floorcli"), "floorcli")
	sometool := filepath.Join(stubBins(t, "sometool"), "sometool")
	got := captureHostExec(t)
	var errw bytes.Buffer
	if rc := hostExec(nil, []string{"sometool"}, io.Discard, &errw, nil); rc != 0 || got.target != sometool {
		t.Fatalf("the act refused over an unpublished program: rc=%d target=%s\n%s", rc, got.target, errw.String())
	}
	*got = execCapture{}
	errw.Reset()
	if rc := hostExec(nil, []string{"floorcli"}, io.Discard, &errw, nil); rc != 0 || got.target != mine {
		t.Fatalf("rc=%d target=%s, want the PATH copy %s\n%s", rc, got.target, mine, errw.String())
	}
	if !strings.Contains(errw.String(), "yolo has no copy of floorcli") ||
		!strings.Contains(errw.String(), "looking for it on your PATH") {
		t.Errorf("the launch did not say the copy is not yolo's:\n%s", errw.String())
	}
}

func TestHostUpdateUsesOnlyEffectiveMCPProgramsAndAllowsEmptyTreeVector(t *testing.T) {
	for _, tc := range []struct {
		name, extra string
		wantMCP     bool
		unsupported bool
	}{
		{"applied", "", true, false},
		{"applied without tree support", "", true, true},
		{"null removal", `, "mcp_servers":{"fixture-server":null}`, false, false},
		{"command override", `, "mcp_servers":{"fixture-server":{"command":"mine"}}`, false, false},
		{"jail-only filtered", `, "mcp_servers":{"fixture-server":{"command":"/workspace/bin/mcpcli"}}`, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dist, _ := floorHostFixtureWith(t, `{"kind":"program","bin":"floorcli","via":"npm","package":"floorcli-pkg"},`+
				`{"kind":"mcp","name":"fixture-server","bin":"mcpcli","config":{"command":"mcpcli"}},`+
				`{"kind":"program","bin":"mcpcli","via":"npm","package":"mcpcli-pkg"}`, `,"agent_updates":false`+tc.extra)
			dist.Publish("mcpcli-pkg", "1.0.0", "bin=mcpcli")
			// Seed ordinary mandatory readiness, so the count below measures fresh updates only.
			captureHostExec(t)
			var out bytes.Buffer
			if rc := hostExec(nil, []string{"floorcli"}, io.Discard, &out, nil); rc != 0 {
				t.Fatalf("seed: %d\n%s", rc, out.String())
			}
			before := len(dist.NpmCalls("install"))
			dist.Publish("mcpcli-pkg", "1.0.1", "bin=mcpcli")
			orig := hostTreesBuild
			hostTreesBuild = func() bool { return !tc.unsupported }
			t.Cleanup(func() { hostTreesBuild = orig })
			got := captureHostExec(t)
			out.Reset()
			if rc := hostMain([]string{"--update", "--", "floorcli"}, io.Discard, &out, false, nil); rc != 0 || got.target == "" {
				t.Fatalf("fresh: %d target=%q\n%s", rc, got.target, out.String())
			}
			mcpUpdates := 0
			for _, call := range dist.NpmCalls("install")[before:] {
				if strings.Contains(call, "mcpcli-pkg") {
					mcpUpdates++
				}
			}
			want := 0
			if tc.wantMCP {
				want = 1
			}
			if mcpUpdates != want {
				t.Fatalf("MCP updates=%d want=%d calls=%v\n%s", mcpUpdates, want, dist.NpmCalls("install")[before:], out.String())
			}
		})
	}
}

func TestAHostLaunchRefusesNoFloorEntryWithoutRedundantPrefixOrNetworkHint(t *testing.T) {
	floorHostFixtureWith(t, `{"kind":"program","bin":"othercli","via":"pack","from":"tools/other","run":"othercli"}`, "")
	sometool := filepath.Join(stubBins(t, "sometool"), "sometool")
	_ = sometool
	orig := hostTreesBuild
	hostTreesBuild = func() bool { return false }
	t.Cleanup(func() { hostTreesBuild = orig })

	got := captureHostExec(t)
	var errw bytes.Buffer
	rc := hostExec(nil, []string{"sometool"}, io.Discard, &errw, nil)
	if rc == 0 || got.execed {
		t.Fatalf("rc=%d execed=%v, want refusal\n%s", rc, got.execed, errw.String())
	}
	out := errw.String()
	if !strings.Contains(out, "      program othercli (pack floorpack): pack floorpack ships no tools/other") {
		t.Errorf("expected stripped no-floor-entry line, got:\n%s", out)
	}
	if strings.Contains(out, "no floor entry") {
		t.Errorf("refusal still has redundant 'no floor entry' prefix:\n%s", out)
	}
	if strings.Contains(out, "Fix what each line says (installs need the network).") {
		t.Errorf("refusal printed network fix hint when all failures are ErrNoEntry:\n%s", out)
	}

	// Verify formatHostReadinessError handles both ErrNoEntry spellings and leaves other errors intact.
	for _, tc := range []struct {
		err  error
		want string
	}{
		{fmt.Errorf("%w for foo: bar", hostfloor.ErrNoEntry), "bar"},
		{fmt.Errorf("%w: bar", hostfloor.ErrNoEntry), "bar"},
		{errors.New("plain error"), "plain error"},
	} {
		if got := formatHostReadinessError(tc.err); got != tc.want {
			t.Errorf("formatHostReadinessError(%v) = %q, want %q", tc.err, got, tc.want)
		}
	}
}

func admitTestCapture(bin, body string) error {
	store := &capture.Store{Dir: paths.CapturesDir()}
	staged, err := store.Stage(bin)
	if err != nil {
		return err
	}
	tree := capture.TreeDir(staged)
	if err := os.MkdirAll(filepath.Join(tree, ".local", "bin"), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(tree, ".local", "bin", bin), []byte(body), 0o755); err != nil {
		return err
	}
	if err := capture.WriteManifest(staged, &capture.Manifest{
		Schema: capture.ManifestSchema, Home: "/home/agent", Platform: capture.Platform(),
		Surfaces: []string{".local"}, Excluded: []string{},
		Entries: []capture.ManifestEntry{
			{Path: ".local", Kind: capture.KindDir, Mode: "0755"},
			{Path: ".local/bin", Kind: capture.KindDir, Mode: "0755"},
			{Path: ".local/bin/" + bin, Kind: capture.KindFile, Mode: "0755", Size: int64(len(body))},
		},
		AbsoluteRefs: []capture.AbsoluteRef{}, RefScan: capture.RefScanFull, Relocatable: true,
	}); err != nil {
		return err
	}
	entry, err := store.AdmitEntry(staged)
	if err != nil {
		return err
	}
	line := entrypoint.CaptureReceipt{
		Bin: bin, Declared: "https://example.invalid/" + bin + "/install.sh", Key: entry.Key,
		Digest: capture.DigestHash(entry.Digest), Bytes: int64(len(body)), Path: entry.Root,
		Platform: capture.Platform(), Act: entrypoint.ReceiptActRecord, Time: time.Now(),
	}.Line()
	return entrypoint.AppendReceiptLine(capture.ReceiptsPath(entry.Root), line)
}

func TestHostReadinessRunsIndependentCapturesConcurrentlyAndBounded(t *testing.T) {
	_, pack := floorHostFixtureWith(t,
		`{"kind":"program","bin":"prog1","via":"installer","url":"https://example.invalid/prog1/install.sh"},`+
			`{"kind":"program","bin":"prog2","via":"installer","url":"https://example.invalid/prog2/install.sh"},`+
			`{"kind":"program","bin":"prog3","via":"installer","url":"https://example.invalid/prog3/install.sh"},`+
			`{"kind":"program","bin":"prog4","via":"installer","url":"https://example.invalid/prog4/install.sh"}`, "")
	selected, problems := packload.LoadDir(pack, "floorpack")
	if len(problems) != 0 {
		t.Fatalf("load pack: %v", problems)
	}
	selected.Local = true

	origFloor := newHostFloor
	newHostFloor = func(out io.Writer, progs []hostfloor.Program) *hostfloor.Floor {
		f := productionHostFloor(out, progs)
		f.GOOS = "linux"
		f.Node.BaseURL = "http://127.0.0.1:1/test-guard-no-node-download"
		return f
	}
	t.Cleanup(func() { newHostFloor = origFloor })
	t.Setenv("YOLO_SETUP", "podman-self")
	stubBins(t, "podman")

	var inFlight, maxInFlight atomic.Int32
	barrier := make(chan struct{})
	var closeOnce sync.Once
	origAct := hostFloorCaptureAct
	hostFloorCaptureAct = func(args []string, out, errw io.Writer, color bool) int {
		cur := inFlight.Add(1)
		for {
			prev := maxInFlight.Load()
			if cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
				break
			}
		}
		if cur >= hostReadinessConcurrency {
			closeOnce.Do(func() { close(barrier) })
		}
		select {
		case <-barrier:
		case <-time.After(10 * time.Second):
			inFlight.Add(-1)
			fmt.Fprintf(errw, "timed out waiting for %d concurrent captures\n", hostReadinessConcurrency)
			return 1
		}
		defer inFlight.Add(-1)
		if err := admitTestCapture(args[0], "#!/bin/sh\necho "+args[0]+"\n"); err != nil {
			fmt.Fprintf(errw, "admit %s: %v\n", args[0], err)
			return 1
		}
		return 0
	}
	t.Cleanup(func() { hostFloorCaptureAct = origAct })

	var errw bytes.Buffer
	ready, rc := hostReadinessAct([]*packload.Pack{selected}, []string{"sometool"}, &errw, &run.ActInterrupt{})
	if rc != 0 {
		t.Fatalf("hostReadinessAct rc=%d:\n%s", rc, errw.String())
	}
	if got := maxInFlight.Load(); got != hostReadinessConcurrency {
		t.Fatalf("max concurrent captures = %d, want %d", got, hostReadinessConcurrency)
	}
	for _, bin := range []string{"prog1", "prog2", "prog3", "prog4"} {
		if !ready.done(bin) {
			t.Errorf("%s not marked settled", bin)
		}
		if !floorHolds(bin) {
			t.Errorf("%s not installed on floor", bin)
		}
	}
}

func TestHostReadinessSerializesOutputAndAggregatesFailuresDeterministically(t *testing.T) {
	_, pack := floorHostFixtureWith(t,
		`{"kind":"program","bin":"prog1","via":"installer","url":"https://example.invalid/prog1/install.sh"},`+
			`{"kind":"program","bin":"prog2","via":"installer","url":"https://example.invalid/prog2/install.sh"},`+
			`{"kind":"program","bin":"prog3","via":"installer","url":"https://example.invalid/prog3/install.sh"}`, "")
	selected, problems := packload.LoadDir(pack, "floorpack")
	if len(problems) != 0 {
		t.Fatalf("load pack: %v", problems)
	}
	selected.Local = true

	origFloor := newHostFloor
	newHostFloor = func(out io.Writer, progs []hostfloor.Program) *hostfloor.Floor {
		f := productionHostFloor(out, progs)
		f.GOOS = "linux"
		f.Node.BaseURL = "http://127.0.0.1:1/test-guard-no-node-download"
		return f
	}
	t.Cleanup(func() { newHostFloor = origFloor })
	t.Setenv("YOLO_SETUP", "podman-self")
	stubBins(t, "podman")

	var finished23 atomic.Int32
	done23 := make(chan struct{})
	var closeOnce sync.Once
	origAct := hostFloorCaptureAct
	hostFloorCaptureAct = func(args []string, out, errw io.Writer, color bool) int {
		bin := args[0]
		if bin == "prog1" {
			select {
			case <-done23:
			case <-time.After(10 * time.Second):
				fmt.Fprintf(errw, "timed out waiting for prog2/prog3\n")
				return 1
			}
			fmt.Fprintf(errw, "capture-line-%s\n", bin)
			return 1
		}
		defer func() {
			if finished23.Add(1) == 2 {
				closeOnce.Do(func() { close(done23) })
			}
		}()
		fmt.Fprintf(errw, "capture-line-%s\n", bin)
		if bin == "prog3" {
			return 1
		}
		if err := admitTestCapture(bin, "#!/bin/sh\necho "+bin+"\n"); err != nil {
			fmt.Fprintf(errw, "admit %s: %v\n", bin, err)
			return 1
		}
		return 0
	}
	t.Cleanup(func() { hostFloorCaptureAct = origAct })

	var errw bytes.Buffer
	ready, rc := hostReadinessAct([]*packload.Pack{selected}, []string{"sometool"}, &errw, &run.ActInterrupt{})
	if rc != 1 {
		t.Fatalf("hostReadinessAct rc=%d, want 1:\n%s", rc, errw.String())
	}
	for _, bin := range []string{"prog1", "prog2", "prog3"} {
		if !ready.done(bin) {
			t.Errorf("%s not marked settled", bin)
		}
	}
	out := errw.String()
	i1 := strings.Index(out, "capture-line-prog1\n")
	i2 := strings.Index(out, "capture-line-prog2\n")
	i3 := strings.Index(out, "capture-line-prog3\n")
	if i1 < 0 || i2 < 0 || i3 < 0 || !(i1 < i2 && i2 < i3) {
		t.Fatalf("capture output not serialized in declaration order (i1=%d i2=%d i3=%d):\n%s", i1, i2, i3, out)
	}
	f1 := strings.Index(out, "      program prog1 (pack floorpack): ")
	f3 := strings.Index(out, "      program prog3 (pack floorpack): ")
	if f1 < 0 || f3 < 0 || !(f1 < f3) {
		t.Fatalf("failure lines not aggregated in declaration order (f1=%d f3=%d):\n%s", f1, f3, out)
	}
	if strings.Contains(out, "      program prog2 (pack floorpack): ") {
		t.Fatalf("succeeding prog2 appeared in failure lines:\n%s", out)
	}
}
