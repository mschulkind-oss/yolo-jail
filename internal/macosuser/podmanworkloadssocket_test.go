package macosuser

import (
	"strings"
	"testing"
)

const pmwSocket = "/private/var/folders/xy/T/podman/yolo-workloads-api.sock"

// pmwProfileParams is a minimal production-ruled profile for the podman-workloads socket tests.
func pmwProfileParams(socket string) ProfileParams {
	return ProfileParams{
		Workspace:             "/Users/you/ws",
		Home:                  "/Users/you/ws/.yolo/home",
		HostHome:              "/Users/you",
		SandboxTmp:            "/private/var/folders/xy/T/yolo",
		DarwinUserTempDir:     "/private/var/folders/xy/T",
		StagingRoot:           "/Users/you/.local/state/yolo/staging",
		PodmanWorkloadsSocket: socket,
	}.WithProductionRulings()
}

// TestSeatbeltProfileAllowsOnlyVerifiedPodmanWorkloadsSocket pins PMW-D2: the verified socket is
// opened by its exact path, after nixDaemonBlocks and before closingDenies, and every other
// container socket stays denied.
func TestSeatbeltProfileAllowsOnlyVerifiedPodmanWorkloadsSocket(t *testing.T) {
	const allowID = "#seatbelt-test-id:podman-workloads-socket-allow#"
	const closingID = "#seatbelt-test-id:host-secrets-deny#"
	const allowRule = `(allow network-outbound (remote unix-socket (path-literal "` + pmwSocket + `")))`

	t.Run("granted and verified emits the exact rule in order", func(t *testing.T) {
		prof := DenyDefaultProfile(pmwProfileParams(pmwSocket))
		if n := strings.Count(prof, allowID); n != 1 {
			t.Fatalf("allow id appears %d times, want 1", n)
		}
		if !strings.Contains(prof, allowRule) {
			t.Fatalf("exact socket allow missing; want %s", allowRule)
		}
		allowAt := strings.Index(prof, allowID)
		nixAt := strings.Index(prof, "The host nix daemon")
		closeAt := strings.Index(prof, closingID)
		if !(nixAt >= 0 && nixAt < allowAt && allowAt < closeAt) {
			t.Fatalf("order wrong: nix=%d allow=%d closing=%d", nixAt, allowAt, closeAt)
		}
	})

	t.Run("the connect deny excludes only the exact verified socket", func(t *testing.T) {
		prof := DenyDefaultProfile(pmwProfileParams(pmwSocket))
		want := `(require-not (remote unix-socket (path-literal "` + pmwSocket + `")))`
		if !strings.Contains(prof, want) {
			t.Fatalf("connect-deny carve-out missing; want %s", want)
		}
	})

	t.Run("nothing granted emits no allow", func(t *testing.T) {
		prof := DenyDefaultProfile(pmwProfileParams(""))
		if strings.Contains(prof, allowID) || strings.Contains(prof, "require-not (remote unix-socket") {
			t.Fatal("an unverified (empty) socket must emit no podman-workloads rule")
		}
	})

	for _, bad := range []string{
		"/var/run/docker.sock", "/private/var/run/docker.sock",
		"/var/run/podman/podman.sock", "/private/var/run/podman/podman.sock",
		"relative/yolo.sock", "/",
	} {
		t.Run("refused socket "+bad, func(t *testing.T) {
			prof := DenyDefaultProfile(pmwProfileParams(bad))
			if strings.Contains(prof, allowID) {
				t.Fatalf("%s must never be opened by the podman-workloads rule", bad)
			}
		})
	}

	t.Run("the container denies and the home config stay denied", func(t *testing.T) {
		prof := DenyDefaultProfile(pmwProfileParams(pmwSocket))
		if !strings.Contains(prof, "(literal \"/var/run/docker.sock\")") ||
			!strings.Contains(prof, "container-socket-connect-deny") {
			t.Fatal("container socket denies must remain in the profile")
		}
		if strings.Contains(prof, "/Users/you/.config/containers") && strings.Contains(prof, "(allow file-read* file-write* (subpath \"/Users/you/.config") {
			t.Fatal("host ~/.config/containers must stay denied")
		}
	})
}

// TestDenyDefaultProfileParamsCarriesVerifiedSocket pins the plumbing: the session's verified
// socket reaches the profile's ProfileParams, and nothing else does.
func TestDenyDefaultProfileParamsCarriesVerifiedSocket(t *testing.T) {
	session := PlanSession{Mode: ModeSelf, HostHome: "/Users/you", HostUser: "you",
		PodmanWorkloadsSocket: pmwSocket}
	p := denyDefaultProfileParams("/Users/you/ws", Homes{Home: "/Users/you/ws/.yolo/home",
		Machine: "/Users/you/ws/.yolo/machine", Real: "/Users/you"}, "", session,
		nil, nil, HomeReadonly{}, nil, nil, nil, nil, "/private/var/folders/xy/T/yolo", nil)
	if p.PodmanWorkloadsSocket != pmwSocket {
		t.Fatalf("socket = %q, want the session's verified socket", p.PodmanWorkloadsSocket)
	}
	if got := denyDefaultProfileParams("/Users/you/ws", Homes{Home: "/h", Machine: "/m", Real: "/Users/you"},
		"", PlanSession{Mode: ModeSelf}, nil, nil, HomeReadonly{}, nil, nil, nil, nil, "/t", nil); got.PodmanWorkloadsSocket != "" {
		t.Fatalf("no session socket must grant none, got %q", got.PodmanWorkloadsSocket)
	}
}
