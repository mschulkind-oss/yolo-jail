package run

import (
	"encoding/json"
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
			var entries []string
			for _, entry := range strings.Split(currentJailEnv, "\n") {
				if !strings.HasPrefix(entry, paths.ReadOnlyContextMountsEnv+"=") {
					entries = append(entries, entry)
				}
			}
			if tc.marker != "" {
				entries = append(entries, paths.ReadOnlyContextMountsEnv+"="+tc.marker)
			}
			payload := podmanInspectFixture(strings.Join(entries, "\n"))
			if tc.mounts != "" {
				payload = podmanInspectFixture(strings.Join(entries, "\n"), tc.mounts)
			}
			o.Exec = func(argv []string, _ string, _ []string, _ time.Duration) ExecResult {
				if len(argv) > 1 && argv[1] == "inspect" {
					return ExecResult{Ran: true, Stdout: payload}
				}
				return ExecResult{Ran: false}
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
		if !contextFreeLegacyMounts(raw) {
			return
		}
		var mounts []map[string]any
		if err := json.Unmarshal([]byte(raw), &mounts); err != nil || mounts == nil {
			t.Fatal("missing or malformed mount evidence was accepted")
		}
		// A safe proof must become unsafe when a read-only host bind is added,
		// even at a custom destination outside /ctx.
		mounts = append(mounts, map[string]any{"Type": "bind", "Destination": "/other-context", "RW": false})
		unsafe, err := json.Marshal(mounts)
		if err != nil {
			t.Fatal(err)
		}
		if contextFreeLegacyMounts(string(unsafe)) {
			t.Fatal("read-only host bind did not invalidate the proof")
		}
	})
}
