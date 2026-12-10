package cli

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/brokeraudit"
)

func auditFixture(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "broker", "audit.jsonl")
	l := brokeraudit.Open(path, nil)
	zero, seventy := 0, 77
	for _, e := range []brokeraudit.Event{
		{Time: "2026-09-29T10:00:00Z", Event: "call", Service: "github", Jail: "aaa", Workspace: "/w/one",
			Argv: []string{"pr", "view", "--repo=o/r", "32"}, Set: "read-only", Outcome: "ran", Exit: &zero},
		{Time: "2026-09-29T12:00:00Z", Event: "call", Service: "github", Jail: "bbb", Workspace: "/w/two",
			Argv: []string{"auth", "token"}, Set: "refused", Outcome: "refused", Exit: &seventy},
		{Time: "2026-09-29T13:30:00Z", Event: "call", Service: "github", Jail: "aaa", Workspace: "/w/one",
			Argv: []string{"pr", "comment", "--repo=o/r", "1"}, Set: "read-write", Outcome: "denied", Exit: &seventy},
	} {
		l.Append(e)
	}
	return path
}

func runAuditCase(t *testing.T, path string, args ...string) (int, string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	now := time.Date(2026, 9, 29, 14, 0, 0, 0, time.UTC)
	rc := auditMain(args, false, path, now, &out, &errOut)
	return rc, out.String(), errOut.String()
}

func TestAuditListsEveryCallOldestFirst(t *testing.T) {
	path := auditFixture(t)
	rc, out, _ := runAuditCase(t, path)
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if rc != 0 || len(lines) != 3 {
		t.Fatalf("rc %d out %q", rc, out)
	}
	if !strings.Contains(lines[0], "read-only") || !strings.Contains(lines[0], "github: pr view --repo=o/r 32") ||
		!strings.Contains(lines[0], "[/w/one]") {
		t.Fatalf("first line %q", lines[0])
	}
}

func TestAuditRendersMCPAuthEventWithoutArgv(t *testing.T) {
	path := filepath.Join(t.TempDir(), "broker", "audit.jsonl")
	brokeraudit.Open(path, nil).Append(brokeraudit.Event{
		Time: "2026-09-29T10:00:00Z", Service: "mcp-auth", Event: "refresh", Server: "linear",
		Generation: 4, Outcome: "ok", Jail: "aaa", Argv: nil,
	})

	rc, out, errOut := runAuditCase(t, path, "--service", "mcp-auth")
	line := strings.TrimSpace(out)
	if rc != 0 || errOut != "" || strings.Contains(line, "\n") {
		t.Fatalf("rc %d out %q err %q", rc, out, errOut)
	}
	if !strings.Contains(line, "mcp-auth refresh linear (generation 4) ok") {
		t.Fatalf("audit event was not rendered by yolo audit: %q", line)
	}
	for _, forbidden := range []string{"[]", "access_token", "refresh_token", "Authorization", "Bearer ", "header-secret"} {
		if strings.Contains(line, forbidden) {
			t.Errorf("audit line contains argv placeholder or credential material %q: %q", forbidden, line)
		}
	}
}

func TestAuditFilters(t *testing.T) {
	path := auditFixture(t)
	for _, c := range []struct {
		args []string
		want int
	}{
		{[]string{"--jail", "aaa"}, 2},
		{[]string{"--workspace=/w/two"}, 1},
		{[]string{"--set", "refused"}, 1},
		{[]string{"--since", "1h"}, 1},
		{[]string{"--since", "3h"}, 2},
		{[]string{"--since", "1d"}, 3},
		{[]string{"--since", "2026-09-29T11:00:00Z"}, 2},
		{[]string{"--grant", "g-1"}, 0},
		{[]string{"--service", "github"}, 3},
		{[]string{"--service=git"}, 0},
	} {
		_, out, _ := runAuditCase(t, path, append(c.args, "--json")...)
		got := 0
		if s := strings.TrimSpace(out); s != "" {
			got = len(strings.Split(s, "\n"))
		}
		if got != c.want {
			t.Errorf("yolo audit %v: %d lines, want %d:\n%s", c.args, got, c.want, out)
		}
	}
}

func TestAuditRefusesInAJail(t *testing.T) {
	var out, errOut bytes.Buffer
	rc := auditMain(nil, true, auditFixture(t), time.Now(), &out, &errOut)
	if rc != 2 || !strings.Contains(errOut.String(), "host-only") || out.Len() != 0 {
		t.Fatalf("rc %d out %q err %q", rc, out.String(), errOut.String())
	}
}

func TestAuditRefusesAnUnknownArgument(t *testing.T) {
	rc, _, errOut := runAuditCase(t, auditFixture(t), "--frob")
	if rc != 2 || !strings.Contains(errOut, "--frob") {
		t.Fatalf("rc %d err %q", rc, errOut)
	}
	if rc, _, errOut := runAuditCase(t, auditFixture(t), "--since", "yesterday"); rc != 2 || !strings.Contains(errOut, "duration") {
		t.Fatalf("rc %d err %q", rc, errOut)
	}
}

// Through the registry, the way `yolo audit` is dispatched: the handler is handed the verb
// first. Measured as a real defect by the integration suite before this test existed.
func TestAuditThroughTheRegistry(t *testing.T) {
	t.Setenv("YOLO_VERSION", "")
	home := t.TempDir()
	t.Setenv("HOME", home)
	l := brokeraudit.Open(filepath.Join(home, ".local", "share", "yolo-jail", "broker", "audit.jsonl"), nil)
	zero := 0
	l.Append(brokeraudit.Event{Event: "call", Service: "github", Jail: "j", Argv: []string{"pr", "list"},
		Set: "read-only", Outcome: "ran", Exit: &zero})
	rc, out, errOut := runMainCaptured(t, "audit", "--json", "--set", "read-only")
	if rc != 0 || !strings.Contains(out, `"argv":["pr","list"]`) {
		t.Fatalf("rc %d out %q err %q", rc, out, errOut)
	}
	l.Append(brokeraudit.Event{Event: "refresh", Service: "mcp-auth", Server: "linear", Generation: 4, Outcome: "ok"})
	rc, out, errOut = runMainCaptured(t, "audit", "--service", "mcp-auth")
	if rc != 0 || !strings.Contains(out, "mcp-auth refresh linear (generation 4) ok") || strings.Contains(out, "[]") {
		t.Fatalf("rc %d out %q err %q", rc, out, errOut)
	}
}

func TestAuditThroughTheRegistryWithMCPOnlyLogAndNoMatches(t *testing.T) {
	t.Setenv("YOLO_VERSION", "")
	t.Setenv("YOLO_NO_BANNER", "1")
	home := t.TempDir()
	t.Setenv("HOME", home)
	l := brokeraudit.Open(filepath.Join(home, ".local", "share", "yolo-jail", "broker", "audit.jsonl"), nil)
	l.Append(brokeraudit.Event{Event: "refresh", Service: "mcp-auth", Server: "linear", Generation: 4, Outcome: "ok"})

	rc, out, errOut := runMainCaptured(t, "audit", "--service", "github")
	if rc != 0 || errOut != "" || !strings.Contains(out, "No broker audit events match (1 recorded)") {
		t.Fatalf("rc %d out %q err %q", rc, out, errOut)
	}
}

func TestAuditWithNoLog(t *testing.T) {
	rc, out, _ := runAuditCase(t, filepath.Join(t.TempDir(), "none.jsonl"))
	if rc != 0 || !strings.Contains(out, "No broker audit events recorded") {
		t.Fatalf("rc %d out %q", rc, out)
	}
}

func TestAuditEventFilter(t *testing.T) {
	t.Setenv("YOLO_VERSION", "")
	t.Setenv("YOLO_NO_BANNER", "1")
	home := t.TempDir()
	t.Setenv("HOME", home)
	l := brokeraudit.Open(filepath.Join(home, ".local", "share", "yolo-jail", "broker", "audit.jsonl"), nil)
	zero := 0
	l.Append(brokeraudit.Event{Event: "call", Service: "github", Jail: "j", Argv: []string{"pr", "list"},
		Set: "read-only", Outcome: "ran", Exit: &zero})
	l.Append(brokeraudit.Event{Event: "evaluate", Service: "github", Jail: "j", Argv: []string{"pr", "merge", "1"},
		Set: "evaluate", Outcome: "asks"})
	l.Append(brokeraudit.Event{Event: "prediction-diverged", Service: "github", Jail: "j", Argv: []string{"pr", "merge", "1"},
		Set: "prediction-diverged", Outcome: "runs", Reason: "predicted asks, act runs"})

	rc, out, errOut := runMainCaptured(t, "audit", "--event", "evaluate", "--json")
	if rc != 0 || errOut != "" {
		t.Fatalf("rc %d err %q out %q", rc, errOut, out)
	}
	if !strings.Contains(out, `"event":"evaluate"`) || strings.Contains(out, `"event":"call"`) || strings.Contains(out, `"event":"prediction-diverged"`) {
		t.Fatalf("unexpected evaluate filter output: %q", out)
	}

	rc, out, errOut = runMainCaptured(t, "audit", "--event", "prediction-diverged", "--json")
	if rc != 0 || errOut != "" {
		t.Fatalf("rc %d err %q out %q", rc, errOut, out)
	}
	if !strings.Contains(out, `"event":"prediction-diverged"`) || strings.Contains(out, `"event":"evaluate"`) || strings.Contains(out, `"event":"call"`) {
		t.Fatalf("unexpected prediction-diverged filter output: %q", out)
	}
}

func TestAuditRendersAndFiltersLifecycleEvents(t *testing.T) {
	path := filepath.Join(t.TempDir(), "broker", "audit.jsonl")
	l := brokeraudit.Open(path, nil)
	for _, ev := range []brokeraudit.Event{
		{
			Time: "2026-12-08T10:00:00Z", Event: "grant-ended", Service: "github",
			Workspace: "/w/one", Grant: "g-111", Reason: "revoked", Outcome: "ended",
		},
		{
			Time: "2026-12-08T10:01:00Z", Event: "working-set-joined", Service: "git",
			Workspace: "/w/one", Grant: "w-222", Kind: "branch", Resource: "refs/heads/agent/x",
			Repo: "github.com/o/r", Outcome: "joined",
		},
		{
			Time: "2026-12-08T10:02:00Z", Event: "working-set-ended", Service: "github",
			Workspace: "/w/two", Grant: "w-333", Kind: "pr", Resource: "#12",
			Repo: "o/r", Reason: "merged", Outcome: "ended",
		},
	} {
		l.Append(ev)
	}

	rc, out, errOut := runAuditCase(t, path)
	if rc != 0 || errOut != "" {
		t.Fatalf("rc %d out %q err %q", rc, out, errOut)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 3 {
		t.Fatalf("expected 3 lines, got %d:\n%s", len(lines), out)
	}
	if !strings.Contains(lines[0], "github grant-ended g-111 (revoked)") || !strings.Contains(lines[0], "[/w/one]") {
		t.Errorf("grant-ended line = %q", lines[0])
	}
	if !strings.Contains(lines[1], "git working-set-joined w-222 branch refs/heads/agent/x in github.com/o/r joined") || !strings.Contains(lines[1], "[/w/one]") {
		t.Errorf("working-set-joined line = %q", lines[1])
	}
	if !strings.Contains(lines[2], "github working-set-ended w-333 pr #12 in o/r (merged)") || !strings.Contains(lines[2], "[/w/two]") {
		t.Errorf("working-set-ended line = %q", lines[2])
	}

	for _, tc := range []struct {
		args []string
		want int
	}{
		{[]string{"--event", "grant-ended"}, 1},
		{[]string{"--event", "working-set-joined"}, 1},
		{[]string{"--event", "working-set-ended"}, 1},
		{[]string{"--service", "github"}, 2},
		{[]string{"--service", "git"}, 1},
		{[]string{"--workspace", "/w/one"}, 2},
		{[]string{"--workspace", "/w/two"}, 1},
		{[]string{"--grant", "g-111"}, 1},
		{[]string{"--grant", "w-222"}, 1},
		{[]string{"--grant", "w-333"}, 1},
	} {
		rc, out, errOut := runAuditCase(t, path, append(tc.args, "--json")...)
		if rc != 0 || errOut != "" {
			t.Fatalf("args=%v rc=%d err=%q", tc.args, rc, errOut)
		}
		got := 0
		if s := strings.TrimSpace(out); s != "" {
			got = len(strings.Split(s, "\n"))
		}
		if got != tc.want {
			t.Errorf("yolo audit %v: %d lines, want %d:\n%s", tc.args, got, tc.want, out)
		}
	}
}

func TestAuditSurfacesRefusalReasonRemoteAndRefs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "broker", "audit.jsonl")
	l := brokeraudit.Open(path, nil)
	seventySeven := 77
	l.Append(brokeraudit.Event{
		Time:      "2026-12-09T10:00:00Z",
		Event:     "call",
		Service:   "git",
		Jail:      "yolo-j1",
		Workspace: "/w/one",
		Argv:      []string{"git-receive-pack"},
		Remote:    "https://github.com/acme/app.git",
		Refs:      []brokeraudit.RefUpdate{{Ref: "refs/heads/main"}},
		Set:       "refused",
		Outcome:   "refused",
		Reason:    "not on any branch this workspace owns",
		Exit:      &seventySeven,
	})
	l.Append(brokeraudit.Event{
		Time:      "2026-12-09T10:01:00Z",
		Event:     "call",
		Service:   "github",
		Jail:      "yolo-j1",
		Workspace: "/w/one",
		Argv:      []string{"pr", "merge", "12"},
		Repo:      "acme/app",
		Set:       "refused",
		Outcome:   "refused",
		Reason:    "all.merge_prs is not allowed",
		Exit:      &seventySeven,
	})

	rc, out, errOut := runAuditCase(t, path, "--service", "git")
	if rc != 0 || errOut != "" {
		t.Fatalf("rc %d err %q", rc, errOut)
	}
	for _, want := range []string{
		"git: git-receive-pack",
		"remote=https://github.com/acme/app.git",
		"refs=refs/heads/main",
		"(not on any branch this workspace owns)",
		"[/w/one]",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("git audit output missing %q:\n%s", want, out)
		}
	}

	rc, out, errOut = runAuditCase(t, path, "--service", "github")
	if rc != 0 || errOut != "" {
		t.Fatalf("rc %d err %q", rc, errOut)
	}
	for _, want := range []string{
		"github: pr merge 12",
		"in acme/app",
		"(all.merge_prs is not allowed)",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("github audit output missing %q:\n%s", want, out)
		}
	}
}
