package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/mcpauth"
	"github.com/mschulkind-oss/yolo-jail/internal/mcpauthdaemon"
)

// deadOnceState seeds a canonical state dir holding one dead record for slack, with a
// last observation of refused-by-server for that record's generation, dated 2026-03-04.
func deadOnceState(t *testing.T, share mcpauth.Share, stateDir string) {
	t.Helper()
	server := share.Once[0]
	store, err := mcpauth.NewOnceStore(filepath.Join(stateDir, "once"))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.WithLock(func(file *mcpauth.CanonicalFile) error {
		file.Records = []mcpauth.Record{{Server: server.Name, Identity: server.Identity, URL: server.URL, Generation: 3, State: "dead", Entry: json.RawMessage(`{"serverName":"plugin:slack:slack"}`)}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutOutcome(mcpauth.Outcome{Version: 1, Server: server.Name, Identity: server.Identity, Code: mcpauth.OutcomeRefused,
		At: time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC), Generation: 3}); err != nil {
		t.Fatal(err)
	}
}

// withHostHeader points the host verb at a share and state dir the test controls, and restores it.
func withHostHeader(t *testing.T, share mcpauth.Share, stateDir string) {
	t.Helper()
	prev := mcpAuthHostHeader
	mcpAuthHostHeader = func(ctx context.Context, server string, warn func(string)) (string, error) {
		return mcpauthdaemon.HostHeader(ctx, stateDir, share, server, warn)
	}
	t.Cleanup(func() { mcpAuthHostHeader = prev })
}

func deadShare() mcpauth.Share {
	return mcpauth.Share{Version: 1, Jail: "jail-dead", Workspace: "/tmp/unused", WrittenAt: time.Now(),
		Once: []mcpauth.OnceServer{{Name: "slack", Identity: strings.Repeat("c", 64), URL: "https://slack.example/mcp"}}}
}

// The dead-token refusal from `yolo mcp-auth header` is one stderr line that names the server,
// the token state, the recorded cause and its date, and the next command, per_agent included.
func TestMCPAuthHeaderDeadTokenStderrWording(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	share, stateDir := deadShare(), t.TempDir()
	deadOnceState(t, share, stateDir)
	withHostHeader(t, share, stateDir)

	var stdout, stderr bytes.Buffer
	rc := mcpAuthMain([]string{"header", "slack"}, func(string) string { return "" }, &stdout, &stderr)
	if rc != 1 || stdout.Len() != 0 {
		t.Fatalf("rc=%d stdout=%q stderr=%q", rc, stdout.String(), stderr.String())
	}
	got := strings.TrimSuffix(stderr.String(), "\n")
	if strings.Count(stderr.String(), "\n") != 1 {
		t.Fatalf("the refusal is not one line: %q", stderr.String())
	}
	for _, want := range []string{"mcp-auth: slack: token dead (refused-by-server, 2026-03-04); sign in again: ",
		"or let each agent sign in itself: yolo config set mcp_servers.slack.sign_in per_agent --user"} {
		if !strings.Contains(got, want) {
			t.Fatalf("stderr lacks %q:\n%s", want, got)
		}
	}
}

// `yolo mcp-auth status` and the header refusal print one remediation for the same dead token.
func TestMCPAuthHeaderAndStatusShareOneRemediation(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	share, stateDir := deadShare(), t.TempDir()
	deadOnceState(t, share, stateDir)
	withHostHeader(t, share, stateDir)

	var stdout, stderr bytes.Buffer
	if rc := mcpAuthMain([]string{"header", "slack"}, func(string) string { return "" }, &stdout, &stderr); rc != 1 {
		t.Fatalf("header rc=%d stderr=%q", rc, stderr.String())
	}
	rows := mcpauthdaemon.ReadHostStatus(stateDir, share, "slack")
	if len(rows) != 1 {
		t.Fatalf("status rows: %+v", rows)
	}
	next, _ := rows[0]["next_step"].(string)
	if next == "" || strings.TrimSuffix(stderr.String(), "\n") != "mcp-auth: "+next {
		t.Fatalf("header and status diverge:\nheader: %q\nstatus: %q", stderr.String(), next)
	}
}
