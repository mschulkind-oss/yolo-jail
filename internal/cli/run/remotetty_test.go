package run

import (
	"slices"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// TestAssembleForwardsRemoteTTYSignal: a launch from an ssh or tmux session puts the boolean
// YOLO_REMOTE_TTY=1 in the container, and none of the host values that name the session
// (the ssh addresses, the tty device, the tmux socket) ever reaches argv. A launch from a
// plain local terminal gets no such pair.
func TestAssembleForwardsRemoteTTYSignal(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	emptyLoopholeDirs(t)

	const (
		sshConnection = "10.0.0.2 51000 10.0.0.1 22"
		sshTTY        = "/dev/pts/7"
		sshClient     = "10.0.0.2 51000 22"
		tmuxSocket    = "/tmp/tmux-1000/default,4242,0"
	)
	pair := paths.RemoteTTYEnv + "=1"
	for _, tc := range []struct {
		name string
		host map[string]string
		want bool
	}{
		{"ssh connection", map[string]string{"SSH_CONNECTION": sshConnection}, true},
		{"ssh tty", map[string]string{"SSH_TTY": sshTTY}, true},
		{"ssh client", map[string]string{"SSH_CLIENT": sshClient}, true},
		{"tmux", map[string]string{"TMUX": tmuxSocket}, true},
		{"ssh and tmux", map[string]string{"SSH_CONNECTION": sshConnection, "SSH_TTY": sshTTY, "TMUX": tmuxSocket}, true},
		{"local terminal", map[string]string{"TERM_PROGRAM": "ghostty"}, false},
		{"nothing set", map[string]string{}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := goldenOptions("/ws", home)
			o.Getenv = func(k string) string { return tc.host[k] }
			sec := jsonx.NewOrderedMap()
			sec.Set("blocked_tools", []any{})
			got := o.assembleRunCmd(&assembleInput{
				cfg:          newConfig("agents", []any{"claude"}, "security", sec),
				rt:           "podman",
				cname:        "yolo-ws-abcd1234",
				packs:        claudePackFixture(t),
				agentsPath:   "/agents/yolo-ws-abcd1234",
				wsState:      "/ws/.yolo/home",
				miseStore:    "/mise-store",
				yoloVersion:  "9.9.9-test",
				mountTargets: map[string]struct{}{},
			})
			if has := slices.Contains(got, pair); has != tc.want {
				t.Errorf("-e %s present = %v, want %v; argv: %q", pair, has, tc.want, got)
			}
			for _, leaked := range []string{sshConnection, sshTTY, sshClient, tmuxSocket} {
				if slices.ContainsFunc(got, func(a string) bool { return strings.Contains(a, leaked) }) {
					t.Errorf("host session value %q reached the container argv: %q", leaked, got)
				}
			}
		})
	}
}

// A launch writes YOLO_REMOTE_TTY into the container, so a launch nested in that jail
// inherits it and must recognize it rather than warn the user to unset it.
func TestTheRemoteTTYSignalIsARecognizedLaunchSetting(t *testing.T) {
	if !slices.Contains(knownLaunchYOLOEnvNames(nil, nil), paths.RemoteTTYEnv) {
		t.Fatalf("%s is written by the launch but not recognized", paths.RemoteTTYEnv)
	}
}
