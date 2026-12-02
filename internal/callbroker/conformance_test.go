package callbroker

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
	kit "github.com/mschulkind-oss/yolo-jail/internal/callbrokerconformance"
)

type conformanceAdapter struct {
	call        func(context.Context, string, kit.Call) (kit.Observation, error)
	approve     func(context.Context) (kit.Observation, error)
	read, write kit.Call
	readOutput  string
	secrets     []string
}

func conformanceCounts(t *testing.T, store *brokerstore.Store, writes int) kit.Counts {
	t.Helper()
	snap, err := store.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	got := kit.Counts{Writes: writes}
	for _, r := range snap.Requests {
		if r.State == "pending" {
			got.Pending++
		}
	}
	for _, g := range snap.Grants {
		got.GrantUses += g.Uses
	}
	return got
}

func conformanceHandler(ctx context.Context, h *CLIHandler, op string, call kit.Call) (kit.Observation, error) {
	v, r, err := h.serveCLI(ctx, op, h.input.FrontJailID, call.Argv, call.Stdin)
	return kit.Observation{Verdict: v.Verdict, Output: string(r.Stdout) + string(r.Stderr) + v.Next}, err
}

func conformanceClassify(c Classifier, lookup LookupReader) kit.Classify {
	return func(ctx context.Context, call kit.Call) (json.RawMessage, error) {
		answer, err := c.ClassifyCLI(ctx, call.Argv, call.Stdin, lookup)
		if err != nil {
			return nil, err
		}
		return json.Marshal(answer)
	}
}

func conformanceWant(t *testing.T, answer Answer) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(answer)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
func conformanceAnswer(argv []string, stdin []byte) Answer {
	return Answer{Version: "yolo.call-broker-classifier/1", Classification: &Classification{Argv: argv, StdinSHA256: fmt.Sprintf("%x", sha256.Sum256(stdin))}}
}

func conformanceYolo(t *testing.T) string {
	t.Helper()
	if binary := os.Getenv("YOLO_TEST_MATCHED_YOLO"); binary != "" {
		return binary
	}
	binary := filepath.Join(shortCallBrokerTempDir(t), "yolo")
	goTool, err := callBrokerTestGoTool()
	if err != nil {
		t.Fatal(err)
	}
	if out, err := callBrokerTestBuild(goTool, binary, "../../cmd/yolo").CombinedOutput(); err != nil {
		t.Fatalf("build approver: %v %s", err, out)
	}
	return binary
}

func conformanceHost(ctx context.Context, binary, home, id string) (string, error) {
	cmd := exec.CommandContext(ctx, binary, "approve", id)
	cmd.Dir = home
	cmd.Env = []string{"HOME=" + home, "XDG_CONFIG_HOME=", "PATH=" + filepath.Dir(binary) + ":" + os.Getenv("PATH"), "USER=fixture"}
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func conformancePending(t *testing.T, store *brokerstore.Store) string {
	t.Helper()
	snap, err := store.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range snap.Requests {
		if r.State == "pending" {
			return r.ID
		}
	}
	t.Fatal("no actual pending request")
	return ""
}

func checkConformanceLifecycle(t *testing.T, a conformanceAdapter) {
	t.Helper()
	changed := kit.Call{Argv: a.write.Argv, Stdin: []byte("different\n")}
	steps := []kit.Step{}
	add := func(name, op string, call kit.Call, verdict string, counts kit.Counts, contains ...string) {
		steps = append(steps, kit.Step{Name: name, Run: func(ctx context.Context) (kit.Observation, error) { return a.call(ctx, op, call) }, WantVerdict: verdict, WantCounts: counts, OutputContains: contains, OutputExcludes: a.secrets})
	}
	add("read act", "act", a.read, "runs", kit.Counts{}, a.readOutput)
	add("write evaluate", "evaluate", a.write, "asks", kit.Counts{})
	add("ask", "ask", a.write, "asks", kit.Counts{Pending: 1})
	add("duplicate ask", "ask", a.write, "asks", kit.Counts{Pending: 1})
	steps = append(steps, kit.Step{Name: "host approve", Run: a.approve, WantVerdict: "approved", WantCounts: kit.Counts{GrantUses: 1}, OutputExcludes: a.secrets})
	add("approved evaluate", "evaluate", a.write, "runs", kit.Counts{GrantUses: 1})
	add("changed stdin", "act", changed, "asks", kit.Counts{Pending: 1, GrantUses: 1})
	add("exact act", "act", a.write, "runs", kit.Counts{Writes: 1, Pending: 1})
	add("replay", "act", a.write, "asks", kit.Counts{Writes: 1, Pending: 2})
	if err := kit.CheckSteps(context.Background(), steps); err != nil {
		t.Fatal(err)
	}
}

func writeConformanceTestPack(t *testing.T, classifierScript string, includeLookup bool) string {
	t.Helper()
	dir := filepath.Join(shortCallBrokerTempDir(t), "demo-pack")
	loopholeDir := filepath.Join(dir, "loopholes", "demo-broker")
	toolsDir := filepath.Join(dir, "tools", "classifier")
	if err := os.MkdirAll(loopholeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(toolsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	packTOML := `name = "demo-pack"
description = "Demo pack for conformance testing"

[[program]]
bin = "classifier"
via = "pack"
from = "tools/classifier"
run = "classifier"

[[loophole]]
from = "loopholes/demo-broker"
`
	if err := os.WriteFile(filepath.Join(dir, "pack.toml"), []byte(packTOML), 0o644); err != nil {
		t.Fatal(err)
	}
	lookupBlock := ""
	if includeLookup {
		lookupBlock = `
[[call_broker.lookup]]
name = "get_item"
cli = ["get", "{id}"]
`
	}
	loopholeTOML := `name = "demo-broker"
description = "Demo call broker"
version = 1
access = "read and update demo items"
transport = "loopback-tls"
lifecycle = "spawned"

[[grants]]
kind = "read"
text = "read demo items"
requestable_by_default = true

[call_broker]
source = "demo"
front = "cli"
program = "democtl"
classifier = ["{program:classifier}"]
executor = "core"

[call_broker.scope]
roots = "declared"

[[call_broker.resource]]
type = "project"

[[call_broker.resource]]
type = "item"
parent = "project"

[[call_broker.cell]]
name = "update_items"
tables = ["working_set", "all"]
default = { working_set = false, all = false }
` + lookupBlock
	if err := os.WriteFile(filepath.Join(loopholeDir, "loophole.toml"), []byte(loopholeTOML), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(toolsDir, "classifier"), []byte(classifierScript), 0o755); err != nil {
		t.Fatal(err)
	}
	fixtures := `{
  "fixture_contract": "pack-broker-cli-cases/1",
  "cases": [
    {
      "name": "read-item",
      "argv": ["get", "a1"],
      "expected": {
        "cell": "read"
      }
    },
    {
      "name": "write-item",
      "argv": ["update", "a1", "done"],
      "expected": {
        "cell": "update_items",
        "canonical_argv": ["update", "a1", "done"]
      }
    },
    {
      "name": "refuse-bad-flag",
      "argv": ["get", "a1", "--output", "/tmp/x"],
      "expected": {
        "refused": "host-file-output"
      }
    }
  ]
}`
	if err := os.WriteFile(filepath.Join(dir, "fixture-cases.v1.json"), []byte(fixtures), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

const deterministicDemoClassifier = `#!/bin/sh
input=$(cat)
sha=$(printf '%s' "$input" | sed -n 's/.*"stdin_sha256":"\([^"]*\)".*/\1/p')
case "$input" in
  *'"--output"'*)
    printf '{"version":"yolo.call-broker-classifier/1","refused":{"class":"unsupported","reason":"host-file-output","next_step":"omit --output"}}\n'
    ;;
  *'"update"'*)
    printf '{"version":"yolo.call-broker-classifier/1","classification":{"argv":["update","a1","done"],"stdin_sha256":"%s","writes":[{"cell":"update_items","chain":[{"type":"item","id":"a1"},{"type":"project","id":"alpha"}],"description":"update item"}]}}\n' "$sha"
    ;;
  *'"conformance-id"'*)
    printf '{"version":"yolo.call-broker-classifier/1","classification":{"argv":["get","conformance-id"],"stdin_sha256":"%s","reads":[[{"type":"item","id":"conformance-id"},{"type":"project","id":"alpha"}]]}}\n' "$sha"
    ;;
  *)
    printf '{"version":"yolo.call-broker-classifier/1","classification":{"argv":["get","a1"],"stdin_sha256":"%s","reads":[[{"type":"item","id":"a1"},{"type":"project","id":"alpha"}]]}}\n' "$sha"
    ;;
esac
`

func TestRunPackConformanceLoadsManifestAndVerifiesDeterminismVerdictsAndLookups(t *testing.T) {
	dir := writeConformanceTestPack(t, deterministicDemoClassifier, true)
	report, err := RunPackConformance(context.Background(), ConformanceOptions{
		PackDir: dir,
		Roots:   []string{"alpha"},
	})
	if err != nil {
		t.Fatalf("RunPackConformance: %v", err)
	}
	if report.Pack != "demo-pack" || len(report.Loopholes) != 1 {
		t.Fatalf("unexpected report: %+v", report)
	}
	lh := report.Loopholes[0]
	if lh.Loophole != "demo-broker" || lh.Source != "demo" || lh.Front != "cli" {
		t.Fatalf("unexpected loophole report: %+v", lh)
	}
	if len(lh.Cases) != 3 {
		t.Fatalf("expected 3 cases, got %d", len(lh.Cases))
	}
	if lh.Cases[0].EvaluateVerdict != "runs" || lh.Cases[0].ActVerdict != "runs" {
		t.Fatalf("read verdict mismatch: %+v", lh.Cases[0])
	}
	if lh.Cases[1].EvaluateVerdict != "asks" || lh.Cases[1].ActVerdict != "asks" {
		t.Fatalf("write verdict mismatch: %+v", lh.Cases[1])
	}
	if lh.Cases[2].EvaluateVerdict != "refused" || lh.Cases[2].ActVerdict != "refused" {
		t.Fatalf("refused verdict mismatch: %+v", lh.Cases[2])
	}
	if len(lh.Lookups) != 1 || lh.Lookups[0].Name != "get_item" || lh.Lookups[0].Classified != "read" {
		t.Fatalf("unexpected lookup report: %+v", lh.Lookups)
	}
}

func TestRunPackConformanceDetectsNondeterministicClassifier(t *testing.T) {
	counterFile := filepath.Join(shortCallBrokerTempDir(t), "count.txt")
	script := fmt.Sprintf(`#!/bin/sh
input=$(cat)
sha=$(printf '%%s' "$input" | sed -n 's/.*"stdin_sha256":"\([^"]*\)".*/\1/p')
n=0
if [ -f %q ]; then
  n=$(cat %q)
fi
n=$((n + 1))
printf '%%s' "$n" > %q
if [ $((n %% 2)) -eq 1 ]; then
  rid="a1"
else
  rid="a1-changed"
fi
printf '{"version":"yolo.call-broker-classifier/1","classification":{"argv":["get","a1"],"stdin_sha256":"%%s","reads":[[{"type":"item","id":"%%s"},{"type":"project","id":"alpha"}]]}}\n' "$sha" "$rid"
`, counterFile, counterFile, counterFile)
	dir := writeConformanceTestPack(t, script, false)
	if err := os.WriteFile(filepath.Join(dir, "fixture-cases.v1.json"), []byte(`{
  "fixture_contract": "pack-broker-cli-cases/1",
  "cases": [
    {"name": "read-item", "argv": ["get", "a1"]}
  ]
}`), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := RunPackConformance(context.Background(), ConformanceOptions{
		PackDir: dir,
		Roots:   []string{"alpha"},
	})
	if err == nil || !strings.Contains(err.Error(), "nondeterministic") {
		t.Fatalf("expected nondeterministic error, got %v", err)
	}
}

func TestRunPackConformanceDetectsLookupClassifiedAsWrite(t *testing.T) {
	script := `#!/bin/sh
input=$(cat)
sha=$(printf '%s' "$input" | sed -n 's/.*"stdin_sha256":"\([^"]*\)".*/\1/p')
case "$input" in
  *'"--output"'*)
    printf '{"version":"yolo.call-broker-classifier/1","refused":{"class":"unsupported","reason":"host-file-output","next_step":"omit --output"}}\n'
    ;;
  *'"conformance-id"'*)
    printf '{"version":"yolo.call-broker-classifier/1","classification":{"argv":["get","conformance-id"],"stdin_sha256":"%s","writes":[{"cell":"update_items","chain":[{"type":"item","id":"conformance-id"},{"type":"project","id":"alpha"}],"description":"misclassified lookup"}]}}\n' "$sha"
    ;;
  *'"update"'*)
    printf '{"version":"yolo.call-broker-classifier/1","classification":{"argv":["update","a1","done"],"stdin_sha256":"%s","writes":[{"cell":"update_items","chain":[{"type":"item","id":"a1"},{"type":"project","id":"alpha"}],"description":"update item"}]}}\n' "$sha"
    ;;
  *)
    printf '{"version":"yolo.call-broker-classifier/1","classification":{"argv":["get","a1"],"stdin_sha256":"%s","reads":[[{"type":"item","id":"a1"},{"type":"project","id":"alpha"}]]}}\n' "$sha"
    ;;
esac
`
	dir := writeConformanceTestPack(t, script, true)
	_, err := RunPackConformance(context.Background(), ConformanceOptions{
		PackDir: dir,
		Roots:   []string{"alpha"},
	})
	if err == nil || !strings.Contains(err.Error(), "get_item") || !strings.Contains(err.Error(), "read") {
		t.Fatalf("expected lookup read-classification error for get_item, got %v", err)
	}
}

func TestRunPackConformanceRejectsPackWithoutCallBroker(t *testing.T) {
	dir := filepath.Join(shortCallBrokerTempDir(t), "plain-pack")
	if err := os.MkdirAll(filepath.Join(dir, "skills", "demo"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "skills", "demo", "SKILL.md"), []byte("# demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := RunPackConformance(context.Background(), ConformanceOptions{PackDir: dir})
	if err == nil || !strings.Contains(err.Error(), "call_broker") {
		t.Fatalf("expected call_broker missing error, got %v", err)
	}
}

func TestRunPackConformanceHTTPFront(t *testing.T) {
	dir := filepath.Join(shortCallBrokerTempDir(t), "demo-http-pack")
	loopholeDir := filepath.Join(dir, "loopholes", "demo-http")
	toolsDir := filepath.Join(dir, "tools", "http-classifier")
	if err := os.MkdirAll(loopholeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(toolsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	packTOML := `name = "demo-http-pack"
description = "Demo HTTP pack for conformance testing"

[[program]]
bin = "http-classifier"
via = "pack"
from = "tools/http-classifier"
run = "http-classifier"

[[loophole]]
from = "loopholes/demo-http"
`
	if err := os.WriteFile(filepath.Join(dir, "pack.toml"), []byte(packTOML), 0o644); err != nil {
		t.Fatal(err)
	}
	loopholeTOML := `name = "demo-http"
description = "Demo HTTP call broker"
version = 1
access = "read and update demo HTTP items"
transport = "loopback-tls"
lifecycle = "spawned"

[[grants]]
kind = "read"
text = "read demo HTTP items"
requestable_by_default = true

[call_broker]
source = "demohttp"
front = "http"
program = "democtl"
classifier = ["{program:http-classifier}"]
executor = "core"
env_from_host = ["DEMO_TOKEN"]
read_over_post = ["/graphql"]

[call_broker.scope]
roots = "declared"

[[call_broker.resource]]
type = "project"

[[call_broker.resource]]
type = "item"
parent = "project"

[[call_broker.cell]]
name = "update_items"
tables = ["working_set", "all"]
default = { working_set = false, all = false }

[[call_broker.lookup]]
name = "get_item"
http_method = "GET"
http_path = "/items/{id}"

[call_broker.http]
origin = "https://fixture.example:443"
request_headers = ["Content-Type"]

[call_broker.http.credential]
source = "host_env"
key = "DEMO_TOKEN"
header = "Authorization"
prefix = "Bearer "
`
	if err := os.WriteFile(filepath.Join(loopholeDir, "loophole.toml"), []byte(loopholeTOML), 0o644); err != nil {
		t.Fatal(err)
	}
	classifierScript := fmt.Sprintf(`#!/bin/sh
input=$(cat)
case "$input" in
  *'"/items/conformance-id"'*)
    printf '{"version":"yolo.call-broker-classifier/1","classification":{"canonical":{"method":"GET","path":"/items/conformance-id","query":"","headers":[],"body":{"mode":"original","present":false,"sha256":"%s"}},"reads":[[{"type":"item","id":"conformance-id"},{"type":"project","id":"alpha"}]]}}\n'
    ;;
  *'"bXV0YXRpb24gVXBkYXRl"'*)
    printf '{"version":"yolo.call-broker-classifier/1","classification":{"canonical":{"method":"POST","path":"/graphql","query":"","headers":[],"body":{"mode":"original","present":true,"sha256":"%s"}},"writes":[{"cell":"update_items","chain":[{"type":"item","id":"a1"},{"type":"project","id":"alpha"}],"description":"update item"}]}}\n'
    ;;
  *)
    printf '{"version":"yolo.call-broker-classifier/1","classification":{"canonical":{"method":"POST","path":"/graphql","query":"","headers":[],"body":{"mode":"original","present":true,"sha256":"%s"}},"reads":[[{"type":"project","id":"alpha"}]]}}\n'
    ;;
esac
`, digestHTTPBody(false, nil), digestHTTPBody(true, []byte("mutation Update")), digestHTTPBody(true, []byte("query ReadAlpha")))
	if err := os.WriteFile(filepath.Join(toolsDir, "http-classifier"), []byte(classifierScript), 0o755); err != nil {
		t.Fatal(err)
	}
	fixtures := `{
  "fixture_contract": "pack-broker-http-cases/1",
  "cases": [
    {
      "name": "read-graphql",
      "request": {"method": "POST", "path": "/graphql", "body": "query ReadAlpha"},
      "expected": {"cell": "read"}
    },
    {
      "name": "write-graphql",
      "request": {"method": "POST", "path": "/graphql", "body": "mutation Update"},
      "expected": {"cell": "update_items"}
    }
  ]
}`
	if err := os.WriteFile(filepath.Join(dir, "fixture-cases.v1.json"), []byte(fixtures), 0o644); err != nil {
		t.Fatal(err)
	}

	report, err := RunPackConformance(context.Background(), ConformanceOptions{
		PackDir: dir,
		Roots:   []string{"alpha"},
	})
	if err != nil {
		t.Fatalf("RunPackConformance HTTP: %v", err)
	}
	if len(report.Loopholes) != 1 || report.Loopholes[0].Front != "http" {
		t.Fatalf("unexpected HTTP report: %+v", report)
	}
	if len(report.Loopholes[0].Cases) != 2 || report.Loopholes[0].Cases[0].EvaluateVerdict != "runs" || report.Loopholes[0].Cases[1].EvaluateVerdict != "asks" {
		t.Fatalf("unexpected HTTP case verdicts: %+v", report.Loopholes[0].Cases)
	}
	if len(report.Loopholes[0].Lookups) != 1 || report.Loopholes[0].Lookups[0].Classified != "read" {
		t.Fatalf("unexpected HTTP lookup report: %+v", report.Loopholes[0].Lookups)
	}
}
