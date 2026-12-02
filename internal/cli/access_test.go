package cli

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/ghbroker"
	"github.com/mschulkind-oss/yolo-jail/internal/gitremote"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholegrant"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

func accessFiles(t *testing.T) (*os.File, *os.File) {
	t.Helper()
	out, err := os.CreateTemp(t.TempDir(), "stdout")
	if err != nil {
		t.Fatal(err)
	}
	errOut, err := os.CreateTemp(t.TempDir(), "stderr")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { out.Close(); errOut.Close() })
	return out, errOut
}
func accessEndpoint(key string) string {
	if key == ghbroker.EndpointEnv {
		return "/endpoint"
	}
	return ""
}

func TestAccessAskFilesWithoutMerging(t *testing.T) {
	out, stderr := accessFiles(t)
	var called int
	call := func(op string, argv []string, _ io.Reader) ([]byte, int) {
		called++
		if op != "ask" || strings.Join(argv, " ") != "gh pr merge 40 --squash" {
			t.Fatalf("call %q %q", op, argv)
		}
		return []byte(`{"schema":"yolo.access.prediction/1","verdict":"asks","request_id":"r-test","next":[]}`), 0
	}
	code := runAccessWith([]string{"--json", "--ask", "--", "gh", "pr", "merge", "40", "--squash"}, call, accessEndpoint, strings.NewReader(""), out, stderr)
	if code != 0 || called != 1 {
		t.Fatalf("exit=%d calls=%d", code, called)
	}
	if _, err := out.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	var result struct {
		Schema    string `json:"schema"`
		Verdict   string `json:"verdict"`
		RequestID string `json:"request_id"`
	}
	if err := json.NewDecoder(out).Decode(&result); err != nil || result.Schema != "yolo.access.prediction/1" || result.Verdict != "asks" || result.RequestID != "r-test" {
		t.Fatalf("response=%+v err=%v", result, err)
	}
}

func TestAccessStdinBinding(t *testing.T) {
	for i, body := range []string{"first bytes\x00\xff", "different exact bytes"} {
		out, stderr := accessFiles(t)
		calls := 0
		code := runAccessWith([]string{"--", "gh", "api", "--input", "-"}, func(op string, argv []string, stdin io.Reader) ([]byte, int) {
			calls++
			data, err := io.ReadAll(stdin)
			if err != nil || string(data) != body {
				t.Fatalf("body %q err=%v want %q", data, err, body)
			}
			if op != "evaluate" || strings.Join(argv, " ") != "gh api --input -" {
				t.Fatalf("unexpected call %q %q", op, argv)
			}
			return []byte(`{"schema":"yolo.access.prediction/1","verdict":"asks","next":[]}`), 0
		}, accessEndpoint, strings.NewReader(body), out, stderr)
		if code != 0 || calls != 1 {
			t.Fatalf("case %d exit=%d calls=%d", i, code, calls)
		}
	}
}

func TestAccessGitCommandDoesNotFallThroughToGitHub(t *testing.T) {
	for _, args := range [][]string{{"--", "git", "push", "origin", "HEAD"}, {"--ask", "--", "git", "push", "origin", "HEAD"}, {"git"}} {
		out, stderr := accessFiles(t)
		calledGH := false
		code := runAccessWith(args, func(string, []string, io.Reader) ([]byte, int) {
			calledGH = true
			return nil, 0
		}, func(key string) string {
			if key == "YOLO_HOST_DIR" {
				return "/synthetic-workspace"
			}
			if key == ghbroker.EndpointEnv {
				return "/github-broker"
			}
			if key == gitremote.EndpointEnv {
				return ""
			}
			return ""
		}, strings.NewReader(""), out, stderr)
		if code != ghbroker.ExitUnavailable || calledGH {
			t.Fatalf("git args %v forwarded to GitHub: exit=%d called=%v", args, code, calledGH)
		}
		if _, err := stderr.Seek(0, 0); err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(stderr)
		want := "git-broker"
		if err != nil || !strings.Contains(string(body), want) {
			t.Fatalf("git args %v: missing next step: %q %v", args, body, err)
		}
	}
}

func TestAccessNoJailNamesHostReadout(t *testing.T) {
	out, errOut := accessFiles(t)
	called := false
	code := runAccessWith(nil, func(string, []string, io.Reader) ([]byte, int) { called = true; return nil, 0 }, func(string) string { return "" }, strings.NewReader(""), out, errOut)
	if code != ghbroker.ExitUnavailable || called {
		t.Fatalf("exit=%d called=%v", code, called)
	}
	if _, err := errOut.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 256)
	n, _ := errOut.Read(buf)
	if !strings.Contains(string(buf[:n]), "yolo approve --json") {
		t.Fatalf("host advice %q", buf[:n])
	}
}

// GW-D80: a scope grant the gate approved as a pattern is live, and one an older build recorded on
// the same spelling is inert. The readout spells the marked one as the gate does (`pattern:`), so
// the two never read alike.
func TestAccessStatusSpellsAPatternGrantApartFromALegacyOne(t *testing.T) {
	out, _ := accessFiles(t)
	renderAccessStatus(out, []byte(`{"schema":"yolo.access/1","source":"github","state":"running","read":"granted","next":"",`+
		`"repositories":["o/*"],"scope_grants":[`+
		`{"kind":"runs","repo":"github.com/o/*","name":"legacy.yml"},`+
		`{"kind":"runs","repo":"github.com/o/*","name":"live.yml","repo_pattern":true}],`+
		`"requests":[],"grants":[],"working_set":[],"limits":{"pending":0,"pending_cap":3}}`))
	if _, err := out.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(out)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, want := range []string{
		"approved runs grant for github.com/o/* legacy.yml",
		"approved runs grant for pattern:github.com/o/* live.yml",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the readout lacks %q:\n%s", want, text)
		}
	}
}

func TestAccessReadoutUsesLiveBrokerAndApprovedSnapshot(t *testing.T) {
	ws, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const launchID = "launch-readout-1"
	if err := loopholegrant.WriteSnapshot(ws, loopholegrant.Snapshot{
		Schema:    loopholegrant.SnapshotSchema,
		LaunchID:  launchID,
		Workspace: ws,
		Container: "yolo-test",
		Loopholes: []loopholegrant.SnapshotLoophole{{
			Loophole: "host-processes",
			Pack:     "host-processes",
			Access:   "see host processes",
			Kinds: map[string]loopholegrant.Kind{
				"view": {Standing: loopholegrant.Granted, Values: []string{"postgres"}, Text: "see these host processes", ValueNoun: "process names"},
			},
		}},
	}); err != nil {
		t.Fatal(err)
	}

	ghStatus := []byte(`{"schema":"yolo.access/1","source":"github","state":"running","read":"granted","next":"","repositories":["o/r"],"scope_grants":[],"requests":[{"id":"r-gh","state":"pending","filed":"2026-01-01T00:00:00Z","expires":"2026-01-01T01:00:00Z"}],"grants":[{"id":"g-gh","kind":"allow-once","set":"write","repo":"o/r","expires":"2026-01-01T01:00:00Z","uses":1}],"working_set":[{"id":"w-gh","repo":"o/r","kind":"pr","resource":"#1","by":"create-pr"}],"limits":{"pending":1,"pending_cap":3}}`)
	gitStatus := []byte(`{"schema":"yolo.access/1","source":"git","state":"running","read":"granted","next":"","repositories":["github.com/o/r"],"scope_grants":[],"requests":[],"grants":[],"working_set":[],"limits":{"pending":0,"pending_cap":3}}`)
	mcpStatus := []byte(`{"schema":"yolo.mcp-auth.status/1","agents":[],"once":[{"name":"linear","state":"shared","next_step":""}]}`)

	env := func(key string) string {
		switch key {
		case "YOLO_HOST_DIR", "YOLO_WORKSPACE":
			return ws
		case paths.LaunchIDEnv:
			return launchID
		case ghbroker.EndpointEnv:
			return "/gh-endpoint"
		case gitremote.EndpointEnv:
			return "/git-endpoint"
		case mcpAuthEndpointEnv:
			return "/mcp-endpoint"
		}
		return ""
	}

	deps := accessDeps{
		sourceTimeout: 50 * time.Millisecond,
		ghCall: func(_ context.Context, op string, _ []string, _ io.Reader) ([]byte, int) {
			if op != "status" {
				t.Fatalf("unexpected gh op %q", op)
			}
			return ghStatus, 0
		},
		gitCall: func(_ context.Context, op string, _ []string, _ func(string) string) ([]byte, int) {
			if op != "status" {
				t.Fatalf("unexpected git op %q", op)
			}
			return gitStatus, 0
		},
		mcpCall: func(_ context.Context, endpoint string) ([]byte, error) {
			if endpoint != "/mcp-endpoint" {
				t.Fatalf("unexpected mcp endpoint %q", endpoint)
			}
			return mcpStatus, nil
		},
	}

	// 1. Aggregate JSON readout with all live sources + snapshot.
	out, errOut := accessFiles(t)
	code := runAccessWithDeps([]string{"--json"}, deps, env, strings.NewReader(""), out, errOut)
	if code != 0 {
		t.Fatalf("aggregate json exit=%d", code)
	}
	if _, err := out.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	var agg struct {
		Schema    string                     `json:"schema"`
		Sources   map[string]json.RawMessage `json:"sources"`
		Loopholes struct {
			State string `json:"state"`
			Items []struct {
				Loophole string                        `json:"loophole"`
				Kinds    map[string]loopholegrant.Kind `json:"kinds"`
			} `json:"items"`
		} `json:"loopholes"`
	}
	if err := json.NewDecoder(out).Decode(&agg); err != nil {
		t.Fatalf("decode aggregate json: %v", err)
	}
	if agg.Schema != "yolo.access/1" {
		t.Fatalf("schema=%q, want yolo.access/1", agg.Schema)
	}
	if !strings.Contains(string(agg.Sources["github"]), `"r-gh"`) || !strings.Contains(string(agg.Sources["git"]), `"github.com/o/r"`) {
		t.Fatalf("missing broker source data: %+v", agg.Sources)
	}
	if !strings.Contains(string(agg.Sources["mcp-auth"]), `"yolo.mcp-auth.status/1"`) || !strings.Contains(string(agg.Sources["mcp-auth"]), `"linear"`) {
		t.Fatalf("missing mcp-auth status: %s", agg.Sources["mcp-auth"])
	}
	if agg.Loopholes.State != "present" || len(agg.Loopholes.Items) != 1 || agg.Loopholes.Items[0].Loophole != "host-processes" {
		t.Fatalf("unexpected loopholes snapshot: %+v", agg.Loopholes)
	}

	// 1b. Aggregate text readout renders all sources.
	outText, errOutText := accessFiles(t)
	code = runAccessWithDeps(nil, deps, env, strings.NewReader(""), outText, errOutText)
	if code != 0 {
		t.Fatalf("aggregate text exit=%d", code)
	}
	if _, err := outText.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	textBytes, err := io.ReadAll(outText)
	if err != nil {
		t.Fatal(err)
	}
	textStr := string(textBytes)
	for _, want := range []string{
		"github broker: running",
		"git broker: running",
		"mcp-auth broker: running",
		"linear: shared",
		"host-processes:",
		"view: granted (postgres)",
	} {
		if !strings.Contains(textStr, want) {
			t.Errorf("aggregate text lacks %q:\n%s", want, textStr)
		}
	}

	// 1c. Strict workspace scoping: a snapshot naming another workspace is rejected as absent.
	if err := loopholegrant.WriteSnapshot(ws, loopholegrant.Snapshot{
		Schema:    loopholegrant.SnapshotSchema,
		LaunchID:  launchID,
		Workspace: "/other/workspace",
		Loopholes: []loopholegrant.SnapshotLoophole{{
			Loophole: "host-processes",
			Pack:     "host-processes",
			Kinds:    map[string]loopholegrant.Kind{"view": {Standing: loopholegrant.Granted}},
		}},
	}); err != nil {
		t.Fatal(err)
	}
	outScoped, errOutScoped := accessFiles(t)
	code = runAccessWithDeps([]string{"--json"}, deps, env, strings.NewReader(""), outScoped, errOutScoped)
	if code != 0 {
		t.Fatalf("scoped json exit=%d", code)
	}
	if _, err := outScoped.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	var scopedAgg struct {
		Loopholes struct {
			State string `json:"state"`
			Items []any  `json:"items"`
		} `json:"loopholes"`
	}
	if err := json.NewDecoder(outScoped).Decode(&scopedAgg); err != nil {
		t.Fatal(err)
	}
	if scopedAgg.Loopholes.State != "absent" || len(scopedAgg.Loopholes.Items) != 0 {
		t.Fatalf("expected foreign-workspace snapshot to be rejected as absent, got %+v", scopedAgg.Loopholes)
	}

	// 2. Degraded sources: absent snapshot, missing mcp-auth endpoint, old github broker, timed-out git broker.
	degradedEnv := func(key string) string {
		switch key {
		case "YOLO_HOST_DIR", "YOLO_WORKSPACE":
			return ws
		case paths.LaunchIDEnv:
			return "missing-launch-id"
		case ghbroker.EndpointEnv:
			return "/gh-endpoint"
		case gitremote.EndpointEnv:
			return "/git-endpoint"
		}
		return ""
	}
	degradedDeps := accessDeps{
		sourceTimeout: 20 * time.Millisecond,
		ghCall: func(_ context.Context, _ string, _ []string, _ io.Reader) ([]byte, int) {
			return nil, ghbroker.ExitUnavailable
		},
		gitCall: func(ctx context.Context, _ string, _ []string, _ func(string) string) ([]byte, int) {
			<-ctx.Done()
			return nil, ghbroker.ExitUnavailable
		},
	}
	out2, errOut2 := accessFiles(t)
	code = runAccessWithDeps([]string{"--json"}, degradedDeps, degradedEnv, strings.NewReader(""), out2, errOut2)
	if code != 0 {
		t.Fatalf("degraded aggregate exit=%d", code)
	}
	if _, err := out2.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	raw2, err := io.ReadAll(out2)
	if err != nil {
		t.Fatal(err)
	}
	s2 := string(raw2)
	for _, want := range []string{
		`"schema":"yolo.access/1"`,
		`"state":"unreachable"`,
		`"state":"absent"`,
		`relaunch`,
		`yolo mcp-auth status`,
	} {
		if !strings.Contains(s2, want) {
			t.Errorf("degraded readout lacks %q:\n%s", want, s2)
		}
	}
}
