package run

import (
	"bytes"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/macosuser"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/setup"
)

const pmwTestSocket = "/private/var/folders/xy/T/podman/yolo-workloads-api.sock"
const pmwTestBin = "/opt/homebrew/bin/podman"

// pmwGranted is the grant standing the gate reads: podman-workloads' one `use` kind, granted.
func pmwGranted() grantStandings {
	return grantStandings{podmanWorkloadsLoophole: {"use": {Standing: config.LoopholeGrantGranted}}}
}

// pmwLaunch is one Run() of a macos-user-arm launch with the podman-workloads grant, recording
// what the verifier and the backend saw.
type pmwLaunch struct {
	rc, verifierCalls   int
	releaseCalls        int
	releaseAfterBackend bool
	reached             bool
	hostCtx             macosuser.HostContext
	env                 *jsonx.OrderedMap
	out                 string
}

// runPodmanWorkloadsLaunch drives Run() directly for the named setup, with the verifier replaced
// by verify (nil = a verified machine), so no podman binary and no `podman machine` is involved.
func runPodmanWorkloadsLaunch(t *testing.T, setupName string, mode macosuser.Mode, granted bool,
	verify func() (macosuser.PodmanWorkloadsReady, error)) pmwLaunch {
	t.Helper()
	var stdout, stderr bytes.Buffer
	ws := t.TempDir()
	o := dispatchOptions(t, ws, "macos-user", &stdout, &stderr, nil)
	selectMacosUserMode(o, mode)
	o.SetupName = setupName
	o.MacosUserLaunchProbes = pmwSelfProbes
	if granted {
		o.approvedLoopholeGrants = pmwGranted()
	}
	var got pmwLaunch
	o.EnsurePodmanWorkloads = func() (macosuser.PodmanWorkloadsReady, error) {
		got.verifierCalls++
		if verify == nil {
			return macosuser.PodmanWorkloadsReady{Socket: pmwTestSocket, PodmanBin: pmwTestBin, Release: func() error { got.releaseCalls++; got.releaseAfterBackend = got.reached; return nil }}, nil
		}
		return verify()
	}
	o.MacosUserRun = func(_ *jsonx.OrderedMap, _ string, _, _ []string, _, _ string, _ macosuser.HomeOverlay,
		hostCtx macosuser.HostContext, _ bool, env *jsonx.OrderedMap, _ []packload.BlockedTool, _ macosuser.JailDaemons) int {
		got.reached, got.hostCtx, got.env = true, hostCtx, env
		return 0
	}
	got.rc = Run(*o)
	got.out = stdout.String() + stderr.String()
	return got
}

// pmwSelfProbes is a verified seatbelt-self host, as the autocapture tests stage one.
func pmwSelfProbes() macosuser.LaunchProbes {
	p := setUpMacProbes()
	p.SandboxUserExists = func() bool { return false }
	p.RunAsGrant = func() bool { return false }
	p.RunBash = func(string) int { return 1 }
	p.StagingRoot = func(string) macosuser.StagingRootFacts { return macosuser.StagingRootFacts{} }
	return p
}

// TestGrantedSeatbeltSelfVerifiesAndReachesTheBackend pins the call site: a granted seatbelt-self
// launch runs the verifier, hands the verified socket and client through HostContext, sets
// CONTAINER_HOST in the launch env, and prints the trust disclosure before MacosUserRun.
func TestGrantedSeatbeltSelfVerifiesAndReachesTheBackend(t *testing.T) {
	got := runPodmanWorkloadsLaunch(t, "seatbelt-self", macosuser.ModeSelf, true, nil)
	if got.releaseCalls != 1 || !got.releaseAfterBackend {
		t.Fatalf("lease release: calls=%d afterBackend=%v", got.releaseCalls, got.releaseAfterBackend)
	}
	if got.verifierCalls != 1 {
		t.Fatalf("verifier called %d times, want 1: Run() must verify a granted seatbelt-self launch", got.verifierCalls)
	}
	if !got.reached {
		t.Fatalf("Run() never reached MacosUserRun\n%s", got.out)
	}
	if got.hostCtx.PodmanWorkloads.Socket != pmwTestSocket || got.hostCtx.PodmanWorkloads.PodmanBin != pmwTestBin {
		t.Fatalf("HostContext.PodmanWorkloads = %+v, want the verified socket and client", got.hostCtx.PodmanWorkloads)
	}
	if v, _ := got.env.Get("CONTAINER_HOST"); v != "unix://"+pmwTestSocket {
		t.Fatalf("CONTAINER_HOST = %v, want unix://%s", v, pmwTestSocket)
	}
	for _, want := range []string{"shares the yolo-workloads Podman machine", "host.containers.internal"} {
		if !strings.Contains(got.out, want) {
			t.Fatalf("trust disclosure missing %q\n%s", want, got.out)
		}
	}
}

// TestUngrantedSeatbeltSelfLeavesTheMachineAlone pins the off case: no grant, no verifier, no
// socket and no CONTAINER_HOST, so a user's own CONTAINER_HOST is never altered.
func TestUngrantedSeatbeltSelfLeavesTheMachineAlone(t *testing.T) {
	got := runPodmanWorkloadsLaunch(t, "seatbelt-self", macosuser.ModeSelf, false, nil)
	if got.verifierCalls != 0 {
		t.Fatalf("verifier called %d times without a grant, want 0", got.verifierCalls)
	}
	if got.hostCtx.PodmanWorkloads.Socket != "" {
		t.Fatalf("ungranted launch carried a socket: %+v", got.hostCtx.PodmanWorkloads)
	}
	if v, ok := got.env.Get("CONTAINER_HOST"); ok && v != "" {
		t.Fatalf("CONTAINER_HOST set (%v) without a grant", v)
	}
}

// TestFailedVerificationRefusesBeforeTheBackend pins fail-closed: a refused verifier stops Run(),
// prints the refusal, and MacosUserRun never starts.
func TestFailedVerificationRefusesBeforeTheBackend(t *testing.T) {
	got := runPodmanWorkloadsLaunch(t, "seatbelt-self", macosuser.ModeSelf, true,
		func() (macosuser.PodmanWorkloadsReady, error) {
			return macosuser.PodmanWorkloadsReady{}, errors.New("yolo-workloads has host mounts")
		})
	if got.rc == 0 {
		t.Fatalf("Run() = 0 after a failed verification, want non-zero\n%s", got.out)
	}
	if got.reached {
		t.Fatal("MacosUserRun ran after a failed verification")
	}
	if !strings.Contains(got.out, "yolo-workloads has host mounts") {
		t.Fatalf("refusal not printed\n%s", got.out)
	}
}

// TestSeatbeltYoloAccountRefusesNamingSeatbeltSelf pins the account boundary: the grant is refused
// by name, before any verifier or backend call.
func TestSeatbeltYoloAccountRefusesNamingSeatbeltSelf(t *testing.T) {
	got := runPodmanWorkloadsLaunch(t, "seatbelt-yolo-account", macosuser.ModeAccount, true, nil)
	if got.verifierCalls != 0 || got.reached {
		t.Fatalf("account launch reached verifier (%d) or backend (%v)", got.verifierCalls, got.reached)
	}
	if got.rc == 0 || !strings.Contains(got.out, "seatbelt-self") {
		t.Fatalf("want a refusal naming seatbelt-self, rc=%d\n%s", got.rc, got.out)
	}
}

// TestInertSetupsDiscloseWithoutTouchingPodmanMachine pins the Linux and host boundary: the grant
// is disclosed as inert and the verifier never runs.
func TestInertSetupsDiscloseWithoutTouchingPodmanMachine(t *testing.T) {
	for _, name := range []string{"podman-self", "apple-container-self", "host-self"} {
		t.Run(name, func(t *testing.T) {
			var stderr bytes.Buffer
			called := false
			o := &Options{Setup: setup.MustBuiltIn(name), Stderr: &stderr,
				approvedLoopholeGrants: pmwGranted(),
				EnsurePodmanWorkloads: func() (macosuser.PodmanWorkloadsReady, error) {
					called = true
					return macosuser.PodmanWorkloadsReady{}, nil
				}}
			fillDefaults(o)
			o.Stderr = &stderr
			_, active, refused := o.podmanWorkloadsForLaunch("podman", nil)
			if called || active || refused {
				t.Fatalf("inert setup %s: verifier=%v active=%v refused=%v", name, called, active, refused)
			}
			if !strings.Contains(stderr.String(), "inert on setup "+name) {
				t.Fatalf("no inert disclosure for %s:\n%s", name, stderr.String())
			}
		})
	}
}

// TestProductionOptionsDispatchToTheRealVerifier pins the default wiring: a production Options
// verifies through macosuser.EnsurePodmanWorkloads, not a stub.
func TestProductionOptionsDispatchToTheRealVerifier(t *testing.T) {
	var stdout, stderr bytes.Buffer
	o := dispatchOptions(t, t.TempDir(), "macos-user", &stdout, &stderr, nil)
	o.EnsurePodmanWorkloads = nil
	fillDefaults(o)
	if o.EnsurePodmanWorkloads == nil ||
		reflect.ValueOf(o.EnsurePodmanWorkloads).Pointer() != reflect.ValueOf(macosuser.EnsurePodmanWorkloads).Pointer() {
		t.Fatal("fillDefaults does not install macosuser.EnsurePodmanWorkloads as the verifier")
	}
}

// TestPodmanWorkloadsRefusalPrintsOneRecoveryStep pins the refused-verify wording: a conflict
// refusal already names the stop command and the retry, so the launch adds no second period and
// no generic `yolo check` line; a refusal without a recovery keeps the generic line.
func TestPodmanWorkloadsRefusalPrintsOneRecoveryStep(t *testing.T) {
	running := 2
	conflict := macosuser.PodmanWorkloadsConflict{Name: "podman-machine-default", State: "running", RunningContainers: &running}
	cases := []struct {
		name   string
		err    error
		want   []string
		absent []string
	}{
		{
			name: "conflict",
			err: &macosuser.PodmanWorkloadsRefusal{Cause: errors.New("exit status 125: only one VM can be active at a time"),
				Recovery: conflict.Recovery()},
			want:   []string{"podman machine stop podman-machine-default\nThen retry the launch.\nNothing was launched."},
			absent: []string{"..", "Fix it with: yolo check"},
		},
		{
			name:   "generic",
			err:    errors.New("could not inspect yolo-workloads"),
			want:   []string{"Fix it with: yolo check (then retry the launch)"},
			absent: []string{".."},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var stderr bytes.Buffer
			o := &Options{Setup: setup.MustBuiltIn("seatbelt-self"), Stderr: &stderr,
				approvedLoopholeGrants: pmwGranted(),
				EnsurePodmanWorkloads: func() (macosuser.PodmanWorkloadsReady, error) {
					return macosuser.PodmanWorkloadsReady{}, tc.err
				}}
			fillDefaults(o)
			o.Stderr = &stderr
			_, active, refused := o.podmanWorkloadsForLaunch("podman", nil)
			if active || !refused {
				t.Fatalf("want a refusal, active=%v refused=%v", active, refused)
			}
			out := stderr.String()
			for _, want := range tc.want {
				if !strings.Contains(out, want) {
					t.Errorf("missing %q:\n%s", want, out)
				}
			}
			for _, bad := range tc.absent {
				if strings.Contains(out, bad) {
					t.Errorf("unexpected %q:\n%s", bad, out)
				}
			}
		})
	}
}
