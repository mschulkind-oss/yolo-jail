package run

// sharednetwork_test.go pins OQ-NC3's ruling (docs/plans/notch-convergence.md, 2026-09-28, A):
// a jail on a shared network namespace keeps the autonomous posture AND SAYS SO, at launch and
// in its briefing, from the network primitive in render.Profile. Every row drives a production
// call site — Run for the launch line, refreshJailBriefings for the written briefing — so
// deleting either reader fails here, and the bridge rows fail if the fact leaks onto a jail
// whose loopback is its own.

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/macosuser"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/setupcensus"
)

// sharedNetworkMark is a fragment of the one sentence both readers print
// (render.SharedNetworkFact), so the two rows below cannot pass on different wordings.
const sharedNetworkMark = "shares the host's network, so the host's loopback services are reachable"

func TestTheBriefingStatesASharedNetwork(t *testing.T) {
	for _, tc := range []struct {
		name       string
		rt, mode   string
		nested     bool
		wantShared bool
	}{
		{"podman network.mode host", "podman", "host", false, true},
		{"nested podman, forced onto the launcher's namespace", "podman", "bridge", true, true},
		{"podman bridge", "podman", "bridge", false, false},
		{"Apple Container never shares, however the key is set", "container", "host", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			emptyLoopholeDirs(t)
			o := appliedOptions(t, t.TempDir(), home, tc.nested)
			netSec := jsonx.NewOrderedMap()
			netSec.Set("mode", tc.mode)
			got := appliedBriefing(t, o, tc.rt, appliedTestConfig("network", netSec))
			if has := strings.Contains(got, sharedNetworkMark); has != tc.wantShared {
				t.Errorf("shared-network fact present = %v, want %v:\n%s", has, tc.wantShared, got)
			}
			if tc.wantShared && !strings.Contains(got, "autonomy stays on") {
				t.Errorf("a shared-namespace briefing must say autonomy stays on:\n%s", got)
			}
		})
	}
	t.Run("every macos-user jail", func(t *testing.T) {
		got := macosUserBriefing(t, appliedTestConfig())
		if !strings.Contains(got, sharedNetworkMark) {
			t.Errorf("a macos-user briefing must state the shared network:\n%s", got)
		}
	})
}

// sharedNetworkLaunch runs one launch through Run and returns everything it printed. The
// container arm is expected to stop later (no image, no runtime): the line is printed above the
// backend dispatch, so what matters is that it was printed, not how the launch ended.
func sharedNetworkLaunch(t *testing.T, rt, network string, nested bool) string {
	return sharedNetworkLaunchSealed(t, rt, network, nested, false)
}

// sharedNetworkLaunchSealed is sharedNetworkLaunch, sealed as a build jail's launch when sealed.
func sharedNetworkLaunchSealed(t *testing.T, rt, network string, nested, sealed bool) string {
	t.Helper()
	home := packHome(t)
	writeUserPacks(t, home, `[]`)
	var stdout, stderr bytes.Buffer
	o := dispatchOptions(t, t.TempDir(), rt, &stdout, &stderr, nil)
	o.Network = network
	o.Sealed = sealed
	if nested {
		o.PathExists = func(p string) bool { return p == "/run/.containerenv" }
	}
	if rt == "macos-user" {
		o.IsMacOS, o.IsLinux = true, false
		o.MacosUserRun = func(*jsonx.OrderedMap, string, []string, []string, string, string,
			macosuser.HomeOverlay, macosuser.HostContext, bool, *jsonx.OrderedMap,
			[]packload.BlockedTool, macosuser.JailDaemons) int {
			return 0
		}
	}
	_ = Run(*o)
	return stdout.String() + stderr.String()
}

func TestTheLaunchLineStatesASharedNetwork(t *testing.T) {
	for _, tc := range []struct {
		name       string
		rt, net    string
		nested     bool
		wantShared bool
	}{
		{"podman --network host", "podman", "host", false, true},
		{"nested podman", "podman", "bridge", true, true},
		{"macos-user", "macos-user", "", false, true}, // a typed bridge is refused there (networkrefusal.go)
		{"podman bridge", "podman", "bridge", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := sharedNetworkLaunch(t, tc.rt, tc.net, tc.nested)
			if has := strings.Contains(got, sharedNetworkMark); has != tc.wantShared {
				t.Errorf("launch line present = %v, want %v:\n%s", has, tc.wantShared, got)
			}
		})
	}
}

// A SEALED BUILD JAIL'S LAUNCH DOES NOT SAY IT (PPX-D48): it runs no agent, and its build's own start
// line already discloses the network the build reaches. The maintainer's Mac printed it in every
// build jail's output. The user's own launch on the same backend still says it.
func TestASealedBuildJailsLaunchDoesNotStateASharedNetwork(t *testing.T) {
	for _, tc := range []struct {
		name   string
		rt     string
		net    string // the typed --network; none on macos-user, which refuses a typed bridge
		nested bool
	}{
		{"macos-user", "macos-user", "", false},
		{"nested podman", "podman", "bridge", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := sharedNetworkLaunchSealed(t, tc.rt, tc.net, tc.nested, true); strings.Contains(got, sharedNetworkMark) {
				t.Errorf("a sealed build jail's launch states the shared network:\n%s", got)
			}
			if got := sharedNetworkLaunch(t, tc.rt, tc.net, tc.nested); !strings.Contains(got, sharedNetworkMark) {
				t.Errorf("the user's own launch no longer states the shared network:\n%s", got)
			}
		})
	}
}

// TestPodmanMacHostModeDoesNotShareMacNetns pins BP-D38: on podman on macOS, `network.mode: "host"`
// (or `--network host`) emits `--net=host` to Podman Machine's Linux VM (withholding port keys),
// warns via setupcensus, does NOT treat the container as sharing the Mac's network namespace
// (sharesLauncherNetns is false, daemons advertise the host gateway, YOLO_HOST_LOOPBACK stays
// unknown, SharedNetworkFact is omitted), and renders the VM-loopback briefing.
func TestPodmanMacHostModeDoesNotShareMacNetns(t *testing.T) {
	if sharesLauncherNetns("podman", "host", false, true) {
		t.Fatal("sharesLauncherNetns(podman, host, false, isMacOS=true) = true, want false")
	}
	if !sharesLauncherNetns("podman", "host", false, false) {
		t.Fatal("sharesLauncherNetns(podman, host, false, isMacOS=false) = false, want true")
	}
	if got := appliedNetMode("podman", "host", false); got != "host" {
		t.Fatalf("appliedNetMode(podman, host, false) = %q, want host", got)
	}

	t.Run("argv keeps --net=host, withholds ports, sets YOLO_HOST_LOOPBACK=unknown", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		emptyLoopholeDirs(t)
		o := goldenOptions("/ws", home)
		o.IsMacOS, o.IsLinux = true, false
		netSec := jsonx.NewOrderedMap()
		netSec.Set("mode", "host")
		netSec.Set("ports", []any{"8080:8080"})
		cfg := appliedTestConfig("network", netSec)
		in := &assembleInput{
			cfg:          cfg,
			rt:           "podman",
			cname:        "yolo-ws-abcd1234",
			imageRef:     goldenImageRef,
			jailPrefix:   goldenJailPrefix,
			agentsPath:   "/agents/yolo-ws-abcd1234",
			homeSkeleton: goldenHomeSkeleton,
			wsState:      t.TempDir(),
			miseStore:    "/mise-store",
			yoloVersion:  "9.9.9-test",
			mountTargets: map[string]struct{}{},
		}
		argv := o.assembleRunCmd(in)
		if !slices.Contains(argv, "--net=host") {
			t.Errorf("argv missing --net=host: %v", argv)
		}
		if slices.Contains(argv, "-p") {
			t.Errorf("argv emitted -p under --net=host: %v", argv)
		}
		wantEnv := paths.HostLoopbackEnvVar + "=" + paths.HostLoopbackUnknown
		if !slices.Contains(argv, wantEnv) {
			t.Errorf("argv missing %s: %v", wantEnv, argv)
		}
		badEnv := paths.HostLoopbackEnvVar + "=" + paths.HostLoopbackShared
		if slices.Contains(argv, badEnv) {
			t.Errorf("argv emitted %s on podman/macOS: %v", badEnv, argv)
		}
		if got := o.advertiseHostFor("podman", cfg); got == "127.0.0.1" {
			t.Errorf("advertiseHostFor(podman, host on macOS) = %q, must not be 127.0.0.1", got)
		}
	})

	t.Run("launch warns via setupcensus and omits SharedNetworkFact", func(t *testing.T) {
		home := packHome(t)
		writeUserPacks(t, home, `[]`)
		var stdout, stderr bytes.Buffer
		o := dispatchOptions(t, t.TempDir(), "podman", &stdout, &stderr, nil)
		o.IsMacOS, o.IsLinux = true, false
		o.Network = "host"
		_ = Run(*o)
		got := flat(stdout.String() + stderr.String())
		n := setupcensus.Warning(setupcensus.PodmanMac, "network.mode_host")
		if !strings.Contains(got, flat("Warning: "+n.Says)) {
			t.Errorf("launch missing census warning headline %q:\n%s", n.Says, got)
		}
		if !strings.Contains(got, flat(n.Then)) {
			t.Errorf("launch missing census warning body %q:\n%s", n.Then, got)
		}
		if strings.Contains(got, sharedNetworkMark) {
			t.Errorf("launch emitted SharedNetworkFact on podman/macOS:\n%s", got)
		}
	})

	t.Run("sealed launch omits warning and SharedNetworkFact", func(t *testing.T) {
		home := packHome(t)
		writeUserPacks(t, home, `[]`)
		var stdout, stderr bytes.Buffer
		o := dispatchOptions(t, t.TempDir(), "podman", &stdout, &stderr, nil)
		o.IsMacOS, o.IsLinux = true, false
		o.Network = "host"
		o.Sealed = true
		_ = Run(*o)
		got := flat(stdout.String() + stderr.String())
		n := setupcensus.Warning(setupcensus.PodmanMac, "network.mode_host")
		if strings.Contains(got, flat(n.Says)) {
			t.Errorf("sealed launch emitted podman/macOS host-mode warning:\n%s", got)
		}
		if strings.Contains(got, sharedNetworkMark) {
			t.Errorf("sealed launch emitted SharedNetworkFact:\n%s", got)
		}
	})

	t.Run("briefing states VM loopback and omits Mac-loopback and SharedNetworkFact", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		emptyLoopholeDirs(t)
		o := appliedOptions(t, t.TempDir(), home, false)
		o.IsMacOS, o.IsLinux = true, false
		netSec := jsonx.NewOrderedMap()
		netSec.Set("mode", "host")
		got := appliedBriefing(t, o, "podman", appliedTestConfig("network", netSec))
		if !strings.Contains(got, "Podman Machine") || !strings.Contains(got, "VM's loopback") {
			t.Errorf("briefing did not state Podman Machine VM loopback:\n%s", got)
		}
		if strings.Contains(got, "resolves directly to the host") {
			t.Errorf("briefing falsely claimed localhost resolves directly to the host:\n%s", got)
		}
		if strings.Contains(got, sharedNetworkMark) {
			t.Errorf("briefing emitted SharedNetworkFact on podman/macOS:\n%s", got)
		}
	})
}
