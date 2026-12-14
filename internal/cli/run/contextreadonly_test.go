package run

import (
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

func TestAttachRefusesUnverifiedReadOnlyContextEntrypoint(t *testing.T) {
	const readonly = `[{"Type":"bind","Destination":"/ctx/code","RW":false}]`
	const workspace = `[{"Type":"bind","Destination":"/workspace","RW":true}]`
	for _, tc := range []struct {
		name, marker, mounts string
		refuse               bool
	}{
		{"old context jail", "", readonly, true},
		{"old custom destination", "", `[{"Type":"bind","Destination":"/other","RW":false}]`, true},
		{"unknown mounts", "", "", true},
		{"invalid mounts", "", "null", true},
		{"unknown readonly flag", "", `[{"Type":"bind","Destination":"/other"}]`, true},
		{"unknown mount type", "", `[{"Type":"unknown","Destination":"/other","RW":true}]`, true},
		{"writable context still needs contract", "", `[{"Type":"bind","Destination":"/ctx/code","RW":true}]`, true},
		{"invalid marker", "null", readonly, true},
		{"invalid root", `["/ctx/../other"]`, readonly, true},
		{"current context jail", `["/ctx/code"]`, readonly, false},
		{"current live mounts", `[]`, readonly, false},
		{"proven context free legacy", "", workspace, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(AllowAttachSkewEnv, "1") // must never acknowledge a missing security check
			o, cfg, channel, stderr := attachFixture(t, currentJailEnv, nil, emptyEnv(), nil)
			inspect := o.Exec
			o.Exec = func(argv []string, cwd string, env []string, timeout time.Duration) ExecResult {
				res := inspect(argv, cwd, env, timeout)
				if len(argv) > 1 && argv[1] == "inspect" {
					var lines []string
					for _, line := range strings.Split(res.Stdout, "\n") {
						if !strings.HasPrefix(line, paths.ReadOnlyContextMountsEnv+"=") {
							lines = append(lines, line)
						}
					}
					if tc.marker != "" {
						lines = append(lines, paths.ReadOnlyContextMountsEnv+"="+tc.marker)
					}
					if tc.mounts != "" {
						lines = append(lines, attachInspectMountsMarker+tc.mounts)
					}
					res.Stdout = strings.Join(lines, "\n")
				}
				return res
			}
			released := false
			rc, restarted := o.attachExisting("yolo-ws-abcd1234", "podman", "true", cfg,
				stagedPacks{}, channel, false, func() { released = true })
			refused := strings.Contains(stderr.String(), "no valid read-only context safety contract")
			if refused != tc.refuse {
				t.Fatalf("safety refusal = %t, want %t (rc=%d):\n%s", refused, tc.refuse, rc, stderr.String())
			}
			if tc.refuse && (rc != 1 || restarted || !released || !strings.Contains(stderr.String(), "yolo stop")) {
				t.Fatalf("unsafe attach must refuse, release lock and name recreation: rc=%d restarted=%t released=%t\n%s", rc, restarted, released, stderr.String())
			}
		})
	}
}

func FuzzContextFreeLegacyMounts(f *testing.F) {
	f.Add(`[{"Type":"bind","Destination":"/ctx/code","RW":false}]`)
	f.Add(`[{"Type":"bind","Destination":"/workspace","RW":true}]`)
	f.Fuzz(func(t *testing.T, raw string) {
		// Malformed runtime evidence must never panic or become an empty proof.
		if contextFreeLegacyMounts(raw) && strings.TrimSpace(raw) == "null" {
			t.Fatal("missing mount evidence was accepted")
		}
	})
}
