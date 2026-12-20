package cli

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/capture"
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

// A declared program that cannot be installed REFUSES the launch, before the command, naming the
// program, its pack, the error, the ways to fix it and the hatch.
func TestAHostLaunchRefusesWhenADeclaredProgramCannotBeInstalled(t *testing.T) {
	dist, _ := twoProgramFixture(t, "")
	dist.Publish("othercli-pkg", "1.0.0", "bin=othercli", "fail")
	got := captureHostExec(t)
	var errw bytes.Buffer
	// A launch of othercli itself: its failed install is the launch's own target, not an unrelated
	// program, so it is named and the command does not run (exit 127, nothing exec'd).
	rc := hostExec(nil, []string{"othercli", "--x"}, io.Discard, &errw, nil)
	if rc != 127 || got.execed {
		t.Fatalf("rc=%d execed=%v: the launch ran without the program it runs\n%s", rc, got.execed, errw.String())
	}
	for _, want := range []string{
		"yolo host: could not install othercli: npm install othercli-pkg@latest: npm exited 1",
		"npm ERR! 404",
	} {
		if !strings.Contains(errw.String(), want) {
			t.Errorf("the failure lacks %q:\n%s", want, errw.String())
		}
	}
	if strings.Contains(errw.String(), "program floorcli (pack") {
		t.Errorf("the failure listed a program that installed:\n%s", errw.String())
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
	rc := hostExec(nil, []string{"othercli"}, io.Discard, &errw, nil)
	if rc == 0 || got.execed {
		t.Fatalf("rc=%d execed=%v, want the refusal and no exec\n%s", rc, got.execed, errw.String())
	}
	for _, want := range []string{"will not install othercli over a copy a newer yolo installed", "yolo update"} {
		if !strings.Contains(errw.String(), want) {
			t.Errorf("the refusal lacks %q:\n%s", want, errw.String())
		}
	}
	if after, err := os.ReadFile(rec); err != nil || !bytes.Equal(after, newer) {
		t.Errorf("the newer record changed: err=%v\n%s", err, after)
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
	// c1: the launch of another command does not install othercli eagerly; it is installed on first use.
	if floorHolds("othercli") {
		t.Errorf("the launch of the path target installed othercli eagerly")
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
	rc := hostExec(nil, []string{"othercli"}, io.Discard, &errw, nil)
	if rc == 0 || got.execed {
		t.Fatalf("rc=%d execed=%v, want refusal\n%s", rc, got.execed, errw.String())
	}
	out := errw.String()
	// A launch of othercli itself names its no-copy reason without the redundant "no floor entry" prefix.
	if !strings.Contains(out, "yolo has no copy of othercli on this machine (pack floorpack ships no tools/other") {
		t.Errorf("expected the no-copy line for the launched program, got:\n%s", out)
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
