package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/mschulkind-oss/yolo-jail/internal/awsclassify"
	"github.com/mschulkind-oss/yolo-jail/internal/callbroker"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/ghbroker"
	"github.com/mschulkind-oss/yolo-jail/internal/gitremote"
	"github.com/mschulkind-oss/yolo-jail/internal/jailhistory"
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

func setAccessTestUserPacks(t *testing.T, packs ...string) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	cfgDir := filepath.Join(home, ".config", "yolo-jail")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	quoted := make([]string, len(packs))
	for i, p := range packs {
		b, _ := json.Marshal(p)
		quoted[i] = string(b)
	}
	content := "packs = [" + strings.Join(quoted, ", ") + "]\n"
	if err := os.WriteFile(filepath.Join(cfgDir, "config.toml"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return home
}

func writeCustomCallBrokerPack(t *testing.T, home, loopholeName, source, program, interceptBin string) {
	t.Helper()
	packDir := filepath.Join(home, ".config", "yolo-jail", "local")
	modDir := filepath.Join(packDir, "loopholes", loopholeName)
	if err := os.MkdirAll(modDir, 0o700); err != nil {
		t.Fatal(err)
	}
	packToml := "name = \"local\"\n\n[[loophole]]\nfrom = " + strconvQuote("loopholes/"+loopholeName) + "\n"
	if interceptBin != "" {
		packToml += "\n[[intercept]]\nbin = " + strconvQuote(interceptBin) + "\nforward = [\"yolo\", \"internal\", \"call-broker-forward\", " + strconvQuote(loopholeName) + ", \"--\"]\n"
	}
	if err := os.WriteFile(filepath.Join(packDir, "pack.toml"), []byte(packToml), 0o600); err != nil {
		t.Fatal(err)
	}
	loopholeToml := "name = " + strconvQuote(loopholeName) + "\ndescription = \"test call broker\"\nversion = 1\ntransport = \"loopback-tls\"\nlifecycle = \"spawned\"\naccess = \"test call broker\"\n\n[[grants]]\nkind = \"read\"\ntext = \"read test\"\n\n[call_broker]\nsource = " + strconvQuote(source) + "\nfront = \"cli\"\nprogram = " + strconvQuote(program) + "\nclassifier = [\"{program:classifier}\"]\nexecutor = \"core\"\n\n[call_broker.scope]\nroots = \"declared\"\n\n[[call_broker.resource]]\ntype = \"project\"\n\n[[call_broker.cell]]\nname = \"update\"\ntables = [\"all\"]\n"
	if err := os.WriteFile(filepath.Join(modDir, "loophole.toml"), []byte(loopholeToml), 0o600); err != nil {
		t.Fatal(err)
	}
}

func strconvQuote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func TestAccessAskFilesWithoutMerging(t *testing.T) {
	setAccessTestUserPacks(t, "github")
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
	setAccessTestUserPacks(t, "github")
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
	setAccessTestUserPacks(t, "github", "git")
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
	setAccessTestUserPacks(t, "github")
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

func TestAccessDispatchesSelectedPackBrokersSourceNeutrally(t *testing.T) {
	home := setAccessTestUserPacks(t, "circleci")
	writeCustomCallBrokerPack(t, home, "tasks", "local-tasks", "tasks", "tasks")

	tasksEnv := paths.ServiceEnvVarPrefix + paths.ServiceEnvSlug("tasks") + paths.ServiceEnvVarSuffix
	circleEnv := paths.ServiceEnvVarPrefix + paths.ServiceEnvSlug("circleci-broker") + paths.ServiceEnvVarSuffix
	env := func(key string) string {
		switch key {
		case "YOLO_HOST_DIR":
			return "/synthetic-workspace"
		case tasksEnv:
			return "/tasks.endpoint"
		case circleEnv:
			return "/circleci.endpoint"
		default:
			return ""
		}
	}

	// 1. yolo access <source>
	out, errOut := accessFiles(t)
	var seen []string
	call := func(op string, argv []string, _ io.Reader) ([]byte, int) {
		seen = append(seen, op+":"+strings.Join(argv, " "))
		if op == "status" {
			return []byte(`{"schema":"yolo.access/1","source":"local-tasks","state":"running","read":"granted","repositories":["team:alpha"],"scope_grants":[],"requests":[],"grants":[],"working_set":[],"limits":{"pending":0,"pending_cap":3}}`), 0
		}
		return []byte(`{"verdict":"asks","rule":"needs approval","next":"Ask a human","request_id":"r-123"}`), 0
	}
	if code := runAccessWith([]string{"local-tasks"}, call, env, strings.NewReader(""), out, errOut); code != 0 {
		_, _ = errOut.Seek(0, 0)
		eb, _ := io.ReadAll(errOut)
		t.Fatalf("status exit=%d stderr=%q", code, string(eb))
	}
	if _, err := out.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	textBytes, _ := io.ReadAll(out)
	if !strings.Contains(string(textBytes), "local-tasks broker: running; read: granted") {
		t.Fatalf("unexpected status text: %q", string(textBytes))
	}

	// 2. yolo access -- <cmd>
	out2, errOut2 := accessFiles(t)
	if code := runAccessWith([]string{"--", "tasks", "update", "a1"}, call, env, strings.NewReader(""), out2, errOut2); code != 0 {
		t.Fatalf("evaluate exit=%d", code)
	}
	if _, err := out2.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	evalBytes, _ := io.ReadAll(out2)
	if !strings.Contains(string(evalBytes), "tasks update a1 → asks") || !strings.Contains(string(evalBytes), "next: Ask a human") {
		t.Fatalf("unexpected eval text: %q", string(evalBytes))
	}

	// 3. yolo access --ask -- <cmd>
	out3, errOut3 := accessFiles(t)
	if code := runAccessWith([]string{"--ask", "--", "circleci", "run", "list"}, call, env, strings.NewReader(""), out3, errOut3); code != 0 {
		t.Fatalf("ask exit=%d", code)
	}
	if len(seen) != 3 || seen[0] != "status:" || seen[1] != "evaluate:tasks update a1" || seen[2] != "ask:circleci run list" {
		t.Fatalf("seen calls = %v", seen)
	}

	// 4. yolo access --json (no source) aggregates all selected pack brokers
	out4, errOut4 := accessFiles(t)
	if code := runAccessWith([]string{"--json"}, call, env, strings.NewReader(""), out4, errOut4); code != 0 {
		t.Fatalf("aggregate json exit=%d", code)
	}
	if _, err := out4.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	var agg struct {
		Schema  string                     `json:"schema"`
		Sources map[string]json.RawMessage `json:"sources"`
	}
	if err := json.NewDecoder(out4).Decode(&agg); err != nil || agg.Schema != "yolo.access/1" || agg.Sources["local-tasks"] == nil || agg.Sources["circleci"] == nil {
		t.Fatalf("aggregate=%+v err=%v", agg, err)
	}
}

func TestAccessAppleContainerEmitsUnreachableReadout(t *testing.T) {
	setAccessTestUserPacks(t, "circleci")
	env := func(key string) string {
		switch key {
		case "YOLO_HOST_DIR":
			return "/synthetic-workspace"
		case paths.JailBackendEnv:
			return "container"
		default:
			return ""
		}
	}

	// Text status
	out, errOut := accessFiles(t)
	code := runAccessWith([]string{"circleci"}, nil, env, strings.NewReader(""), out, errOut)
	if code != 0 {
		t.Fatalf("Apple Container text status exit=%d", code)
	}
	if _, err := out.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	textBytes, _ := io.ReadAll(out)
	if !strings.Contains(string(textBytes), "circleci broker: unreachable") || !strings.Contains(string(textBytes), "Apple Container") {
		t.Fatalf("unexpected Apple Container text: %q", string(textBytes))
	}

	// JSON status
	outJSON, errOutJSON := accessFiles(t)
	code = runAccessWith([]string{"--json", "circleci"}, nil, env, strings.NewReader(""), outJSON, errOutJSON)
	if code != 0 {
		t.Fatalf("Apple Container json status exit=%d", code)
	}
	if _, err := outJSON.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	var st struct {
		Schema string `json:"schema"`
		Source string `json:"source"`
		State  string `json:"state"`
		Next   string `json:"next"`
	}
	if err := json.NewDecoder(outJSON).Decode(&st); err != nil || st.Schema != "yolo.access/1" || st.Source != "circleci" || st.State != "unreachable" || !strings.Contains(st.Next, "Apple Container") {
		t.Fatalf("unexpected Apple Container JSON: %+v err=%v", st, err)
	}

	// Command prediction on Apple Container refuses with ExitUnavailable
	outCmd, errCmd := accessFiles(t)
	code = runAccessWith([]string{"--", "circleci", "run", "list"}, nil, env, strings.NewReader(""), outCmd, errCmd)
	if code != ghbroker.ExitUnavailable {
		t.Fatalf("Apple Container command exit=%d, want %d", code, ghbroker.ExitUnavailable)
	}
	if _, err := errCmd.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	errBytes, _ := io.ReadAll(errCmd)
	if !strings.Contains(string(errBytes), "Apple Container") {
		t.Fatalf("unexpected Apple Container command stderr: %q", string(errBytes))
	}
}

// A withheld authority read is said in the text readout, with the warnings for skipped packs, so a
// standing grant printed below it is not read as still in force.
func TestAccessStatusTextSaysWhenAuthorityIsWithheld(t *testing.T) {
	out, _ := accessFiles(t)
	renderAccessStatus(out, []byte(`{"schema":"yolo.access/1","source":"git","state":"running","read":"granted","next":"fix it",`+
		`"repositories":["github.com/o/r"],"scope_grants":[{"kind":"branch","repo":"github.com/o/r","name":"main"}],`+
		`"authority_error":"bad user config","authority_warnings":["pack skipped"],`+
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
		"authority withheld: could not read allow.git in user config: bad user config\n",
		"authority warning: pack skipped\n",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("readout missing %q:\n%s", want, text)
		}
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
		"approved runs grant for github.com/o/* legacy.yml\n",
		"approved runs grant for pattern:github.com/o/* live.yml\n",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("readout missing %q:\n%s", want, text)
		}
	}
}

func TestAccessReadoutUsesLiveBrokerAndApprovedSnapshot(t *testing.T) {
	setAccessTestUserPacks(t, "github", "git")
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
		"host-processes (host-processes):",
		"view: granted [postgres]",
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

func TestAccessLoopholesReadsUnifiedLaunchIDSnapshot(t *testing.T) {
	ws, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	launchID := jailhistory.NewLaunchID(time.Date(2026, 12, 7, 4, 32, 10, 0, time.UTC), "ae3a2fd4")
	if err := loopholegrant.WriteSnapshot(ws, loopholegrant.Snapshot{
		Schema:    loopholegrant.SnapshotSchema,
		LaunchID:  launchID,
		Workspace: ws,
		Container: "yolo-test",
		Loopholes: []loopholegrant.SnapshotLoophole{{
			Loophole: "journal",
			Pack:     "journal",
			Access:   "read the host's journal",
			Kinds: map[string]loopholegrant.Kind{
				"read": {Standing: loopholegrant.Granted, Text: "read your user journal"},
			},
		}},
	}); err != nil {
		t.Fatal(err)
	}
	env := func(key string) string {
		switch key {
		case "YOLO_HOST_DIR", "YOLO_WORKSPACE":
			return ws
		case paths.LaunchIDEnv:
			return launchID
		}
		return ""
	}
	out, errOut := accessFiles(t)
	code := runAccessWithDeps([]string{"loopholes", "--json"}, accessDeps{}, env, strings.NewReader(""), out, errOut)
	if code != 0 {
		t.Fatalf("loopholes json exit=%d", code)
	}
	if _, err := out.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	var got accessLoopholeSection
	if err := json.NewDecoder(out).Decode(&got); err != nil {
		t.Fatalf("decode loopholes json: %v", err)
	}
	if got.State != "present" || got.LaunchID != launchID {
		t.Fatalf("got state=%q launch_id=%q, want present %q", got.State, got.LaunchID, launchID)
	}
	if len(got.Items) != 1 || got.Items[0].Loophole != "journal" || got.Items[0].Kinds["read"].Standing != loopholegrant.Granted {
		t.Fatalf("unexpected items: %+v", got.Items)
	}
}

func TestStripCallBrokerProgramForAccess(t *testing.T) {
	programs := []string{"aws"}
	for _, tc := range []struct {
		op   string
		in   []string
		want string
	}{
		{"evaluate", []string{"aws", "ec2", "describe-instances"}, "ec2 describe-instances"},
		{"ask", []string{"aws", "ec2", "run-instances", "--image-id", "ami-12345678"}, "ec2 run-instances --image-id ami-12345678"},
		{"evaluate", []string{"ec2", "describe-instances"}, "ec2 describe-instances"},
		{"status", nil, ""},
	} {
		got := stripCallBrokerProgram(tc.op, tc.in, programs)
		if strings.Join(got, " ") != tc.want {
			t.Fatalf("stripCallBrokerProgram(%q, %v) = %v, want %q", tc.op, tc.in, got, tc.want)
		}
	}
}

func TestAccessAWSFenceSelector(t *testing.T) {
	setAccessTestUserPacks(t, "aws")
	for _, jsonMode := range []bool{false, true} {
		for _, tc := range []struct{ selector, verdict string }{{"", "refused"}, {"bench", "runs"}, {"dev", "runs"}, {"unknown", "refused"}, {"../bench", "refused"}} {
			t.Run(fmt.Sprintf("json=%v/%s", jsonMode, tc.selector), func(t *testing.T) {
				out, errOut := accessFiles(t)
				getenv := func(key string) string {
					if key == "YOLO_AWS_FENCE" {
						return tc.selector
					}
					if key == paths.ServiceEnvVarPrefix+paths.ServiceEnvSlug("aws-broker")+paths.ServiceEnvVarSuffix {
						return "/endpoint"
					}
					return ""
				}
				called := false
				deps := defaultAccessDeps(nil, errOut)
				deps.callBroker = func(_ context.Context, loophole, op string, argv []string, _ io.Reader, env func(string) string) ([]byte, int) {
					called = true
					if loophole != "aws-broker" || op != "evaluate" || strings.Join(argv, " ") != "aws ec2 describe-instances" || env("YOLO_AWS_FENCE") != tc.selector {
						t.Fatalf("wrong forward: %s %s %v selector=%q", loophole, op, argv, env("YOLO_AWS_FENCE"))
					}
					answer := awsclassify.Classify(callbroker.CLIInput{Version: "yolo.call-broker-classifier/1", Front: "cli", Argv: argv[1:], Roots: []string{"ec2://bench", "ec2://dev"}, AWSFence: env("YOLO_AWS_FENCE")})
					v := callbroker.Verdict{Verdict: "runs"}
					if answer.Refused != nil {
						v.Verdict, v.Rule, v.Next = "refused", answer.Refused.Reason, answer.Refused.NextStep
					}
					body, err := json.Marshal(v)
					if err != nil {
						t.Fatal(err)
					}
					return body, 0
				}
				args := []string{"--", "aws", "ec2", "describe-instances"}
				if jsonMode {
					args = append([]string{"--json"}, args...)
				}
				if code := runAccessWithDeps(args, deps, getenv, strings.NewReader(""), out, errOut); code != 0 || !called {
					t.Fatalf("exit=%d called=%v", code, called)
				}
				if _, err := out.Seek(0, 0); err != nil {
					t.Fatal(err)
				}
				body, err := io.ReadAll(out)
				if err != nil {
					t.Fatal(err)
				}
				if jsonMode {
					var v callbroker.Verdict
					if err := json.Unmarshal(body, &v); err != nil || v.Verdict != tc.verdict {
						t.Fatalf("decode=%v output=%s", err, body)
					}
				} else if !strings.Contains(string(body), "→ "+tc.verdict) {
					t.Fatalf("wrong output: %s", body)
				}
				if tc.verdict == "refused" {
					for _, want := range []string{"bench", "dev", "YOLO_AWS_FENCE=bench aws ..."} {
						if !strings.Contains(string(body), want) {
							t.Fatalf("missing %q: %s", want, body)
						}
					}
				}
			})
		}
	}
}

// `yolo access --help` states the one-command diagnostic path.
func TestAccessHelpStatesTheDiagnosticPath(t *testing.T) {
	rc, out, errs := runMainCaptured(t, "access", "--help")
	if rc != 0 {
		t.Fatalf("yolo access --help rc=%d stderr=%q", rc, errs)
	}
	for _, want := range []string{"yolo access --json git", "yolo access -- <cmd>", "yolo history"} {
		if !strings.Contains(out, want) {
			t.Fatalf("yolo access --help lacks %q:\n%s", want, out)
		}
	}
}

// A command no selected broker handles names the catalog's matching loopholes read-only, points
// at `yolo host-run check`, and exits 69 without forwarding anything.
func TestAccessNoSelectedBrokerPointsAtHostRunCheck(t *testing.T) {
	out, errOut := accessFiles(t)
	called := false
	code := runAccessWith([]string{"--", "gh", "pr", "merge", "40"}, func(string, []string, io.Reader) ([]byte, int) { called = true; return nil, 0 }, func(key string) string {
		if key == "YOLO_HOST_DIR" {
			return "/synthetic-workspace"
		}
		return ""
	}, strings.NewReader(""), out, errOut)
	if code != ghbroker.ExitUnavailable || called {
		t.Fatalf("exit=%d called=%v", code, called)
	}
	if _, err := errOut.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(errOut)
	if !strings.Contains(string(body), "yolo host-run check -- gh pr merge 40") {
		t.Fatalf("missing host-run check pointer: %q", body)
	}
}

// `yolo access --json -- aws ec2 run-instances ... --client-token` reaches the broker's
// classifier: a bounded token runs, a malformed, overlong or duplicate token is refused.
func TestAccessAWSRunInstancesClientToken(t *testing.T) {
	setAccessTestUserPacks(t, "aws")
	base := []string{"--", "aws", "ec2", "run-instances", "--image-id", "ami-12345678", "--instance-type", "c7i.4xlarge", "--count", "1"}
	for _, tc := range []struct {
		name, verdict string
		extra         []string
	}{
		{"bounded", "runs", []string{"--client-token", "wharf-launch_0001"}},
		{"bounded-equals", "runs", []string{"--client-token=wharf-launch_0001"}},
		{"overlong", "refused", []string{"--client-token=" + strings.Repeat("a", 65)}},
		{"whitespace", "refused", []string{"--client-token", "has space"}},
		{"non-ascii", "refused", []string{"--client-token=naïve"}},
		{"duplicate", "refused", []string{"--client-token", "a", "--client-token", "b"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, errOut := accessFiles(t)
			getenv := func(key string) string {
				if key == "YOLO_AWS_FENCE" {
					return "bench"
				}
				if key == paths.ServiceEnvVarPrefix+paths.ServiceEnvSlug("aws-broker")+paths.ServiceEnvVarSuffix {
					return "/endpoint"
				}
				return ""
			}
			called := false
			deps := defaultAccessDeps(nil, errOut)
			deps.callBroker = func(_ context.Context, loophole, op string, argv []string, _ io.Reader, env func(string) string) ([]byte, int) {
				called = true
				answer := awsclassify.Classify(callbroker.CLIInput{Version: "yolo.call-broker-classifier/1", Front: "cli", Argv: argv[1:], Roots: []string{"ec2://bench"}, AWSFence: env("YOLO_AWS_FENCE")})
				v := callbroker.Verdict{Verdict: "runs"}
				if answer.Refused != nil {
					v.Verdict, v.Rule, v.Next = "refused", answer.Refused.Reason, answer.Refused.NextStep
				}
				body, err := json.Marshal(v)
				if err != nil {
					t.Fatal(err)
				}
				return body, 0
			}
			args := append([]string{"--json"}, base...)
			args = append(args, tc.extra...)
			runAccessWithDeps(args, deps, getenv, strings.NewReader(""), out, errOut)
			if !called {
				t.Fatalf("broker was not consulted for %v", args)
			}
			if _, err := out.Seek(0, 0); err != nil {
				t.Fatal(err)
			}
			body, err := io.ReadAll(out)
			if err != nil {
				t.Fatal(err)
			}
			var v callbroker.Verdict
			if err := json.Unmarshal(body, &v); err != nil || v.Verdict != tc.verdict {
				t.Fatalf("want verdict %q, decode=%v output=%s", tc.verdict, err, body)
			}
		})
	}
}

// TestAccessRendersDefaultReadOnlyRootOrigins pins c4: a default read-only root is tagged as
// user-default, a workspace root as workspace-approved, and an absent field renders as before.
func TestAccessRendersDefaultReadOnlyRootOrigins(t *testing.T) {
	out, _ := accessFiles(t)
	body := []byte(`{"source":"aws","state":"ready","read":"granted","repositories":["s3://demo-bucket/","s3://third-bucket/"],"default_read_only_roots":["s3://third-bucket/"]}`)
	renderAccessStatus(out, body)
	got, err := os.ReadFile(out.Name())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"repository: s3://demo-bucket/ (workspace-approved)",
		"repository: s3://third-bucket/ (user-default, read-only)",
	} {
		if !strings.Contains(string(got), want) {
			t.Errorf("access lacks %q:\n%s", want, got)
		}
	}
	plain := []byte(`{"source":"aws","state":"ready","read":"granted","repositories":["s3://demo-bucket/"]}`)
	out2, _ := accessFiles(t)
	renderAccessStatus(out2, plain)
	got2, _ := os.ReadFile(out2.Name())
	if strings.Contains(string(got2), "workspace-approved") || strings.Contains(string(got2), "user-default") || !strings.Contains(string(got2), "repository: s3://demo-bucket/\n") {
		t.Errorf("absent default_read_only_roots must render unchanged:\n%s", got2)
	}
}
