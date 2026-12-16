package mcpauthdaemon

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/mcpauth"
)

// seedDeadRecord leaves the fixture's one-sign-in server with a dead record of generation 3
// and, when code is set, a last observation for that same generation dated 2026-03-04.
func seedDeadRecord(t *testing.T, f *onceDaemonFixture, code mcpauth.OutcomeCode, generation uint64) {
	t.Helper()
	server := f.b.share.Once[0]
	store, err := mcpauth.NewOnceStore(filepath.Join(f.b.canonical.Dir, "once"))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.WithLock(func(file *mcpauth.CanonicalFile) error {
		file.Records = []mcpauth.Record{{Server: server.Name, Identity: server.Identity, URL: server.URL, Generation: 3, State: "dead", Entry: json.RawMessage(`{"serverName":"plugin:slack:slack"}`)}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// The fixture's source keeps its matching entry: the parity tests run with a populated source.
	if code == "" {
		return
	}
	if err := store.PutOutcome(mcpauth.Outcome{Version: 1, Server: server.Name, Identity: server.Identity, Code: code,
		At: time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC), Generation: generation}); err != nil {
		t.Fatal(err)
	}
}

// hostRefusal runs the host route with the fixture's share and returns its stderr-bound text.
func hostRefusal(t *testing.T, f *onceDaemonFixture) string {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	_, err := HostHeader(context.Background(), f.b.canonical.Dir, f.b.share, "slack", nil)
	if err == nil {
		t.Fatal("the host route served a token for a dead record")
	}
	return err.Error()
}

func TestDeadTokenHeaderStderrNamesStateCauseDateAndNextStep(t *testing.T) {
	f := newOnceDaemonFixture(t)
	seedDeadRecord(t, f, mcpauth.OutcomeRefused, 3)
	got := hostRefusal(t, f)
	if strings.Contains(got, "\n") {
		t.Fatalf("the refusal is not one line: %q", got)
	}
	for _, want := range []string{"mcp-auth: slack: ", "token dead (refused-by-server, 2026-03-04)", "sign in again:", "yolo config set mcp_servers.slack.sign_in per_agent --user"} {
		if !strings.Contains(got, want) {
			t.Fatalf("refusal lacks %q:\n%s", want, got)
		}
	}
}

func TestDeadTokenCauseIsOnlyAFailureOfTheDeadGeneration(t *testing.T) {
	cases := map[string]struct {
		code       mcpauth.OutcomeCode
		generation uint64
	}{
		"success is not a cause":   {mcpauth.OutcomeAdopted, 3},
		"other generation ignored": {mcpauth.OutcomeRefused, 2},
		"no observation":           {"", 0},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := newOnceDaemonFixture(t)
			seedDeadRecord(t, f, tc.code, tc.generation)
			got := hostRefusal(t, f)
			if !strings.Contains(got, "token dead (cause not recorded)") {
				t.Fatalf("want cause not recorded:\n%s", got)
			}
			if strings.Contains(got, "2026-03-04") || strings.Contains(got, string(mcpauth.OutcomeAdopted)) || strings.Contains(got, "refused-by-server") {
				t.Fatalf("a non-cause leaked into the refusal:\n%s", got)
			}
		})
	}
}

// The host route and the in-jail broker answer one dead token with the same next step, and
// `yolo mcp-auth status` shows that same step.
func TestDeadTokenHostAndInJailRemediationAreOneSource(t *testing.T) {
	f := newOnceDaemonFixture(t)
	seedDeadRecord(t, f, mcpauth.OutcomeRefused, 3)
	host := hostRefusal(t, f)
	reply := askBroker(t, f.b, map[string]any{"op": "header", "server": "slack"})
	if reply.rc != 1 || reply.stdout != "" {
		t.Fatalf("in-jail dead token: %+v", reply)
	}
	if strings.TrimSpace(reply.stderr) != host {
		t.Fatalf("host and in-jail refusals diverge:\nhost:   %q\njail:   %q", host, reply.stderr)
	}
	rows := ReadHostStatus(f.b.canonical.Dir, f.b.share, "slack")
	if len(rows) != 1 {
		t.Fatalf("status rows: %+v", rows)
	}
	next, _ := rows[0]["next_step"].(string)
	if next == "" || !strings.Contains(host, next) {
		t.Fatalf("status next_step %q is not the refusal's remediation %q", next, host)
	}
}

// A server whose token comes from an auth_service has no per_agent alternative, in status and
// in the refusal alike: the auth_service's own sign-in is the only one that serves it.
func TestDeadTokenAuthServiceOmitsPerAgentAlternative(t *testing.T) {
	f := newOnceDaemonFixture(t)
	seedDeadRecord(t, f, mcpauth.OutcomeRefused, 3)
	f.b.share.Once[0].AuthService = "svc"
	rows := ReadHostStatus(f.b.canonical.Dir, f.b.share, "slack")
	if len(rows) != 1 {
		t.Fatalf("status rows: %+v", rows)
	}
	next, _ := rows[0]["next_step"].(string)
	if !strings.Contains(next, "token dead (refused-by-server, 2026-03-04)") {
		t.Fatalf("status lacks the recorded cause and date: %q", next)
	}
	if strings.Contains(next, "per_agent") {
		t.Fatalf("an auth_service server was offered per_agent: %q", next)
	}
}
