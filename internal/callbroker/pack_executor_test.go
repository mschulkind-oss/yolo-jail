package callbroker

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/brokeraudit"
	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
	"github.com/mschulkind-oss/yolo-jail/internal/callbrokeridentity"
	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
	"github.com/mschulkind-oss/yolo-jail/internal/testtmp"
)

func stagedPackExecutorFixture(t *testing.T, withLookup bool) (h *CLIHandler, inputPath string, execLog string, classifierLog string, auditPath string) {
	t.Helper()
	root := shortCallBrokerTempDir(t)
	t.Setenv("HOME", root)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("SYNTHETIC_HOST_TOKEN", "synthetic-pack-executor-secret")

	packRoot := filepath.Join(root, "staged-pack")
	moduleDir := filepath.Join(packRoot, "loopholes", "tasks")
	toolsDir := filepath.Join(packRoot, "tools")
	if err := os.MkdirAll(moduleDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(toolsDir, 0700); err != nil {
		t.Fatal(err)
	}

	execLog = filepath.Join(root, "executor-calls.jsonl")
	classifierLog = filepath.Join(root, "classifier-env.jsonl")

	// Stage the classifier binary in the pack tree, recording its env/stdin to prove credentials never reach it.
	classifierPath := filepath.Join(toolsDir, "classifier")
	classifierScript := fmt.Sprintf(`#!/bin/sh
env_has_secret=false
if [ -n "$SYNTHETIC_HOST_TOKEN" ]; then env_has_secret=true; fi
req="$(cat)"
printf '%%s\tsecret=%%s\n' "$req" "$env_has_secret" >> %q
case "$req" in
  *'"argv":["read","a1"]'*)
    printf '{"version":"yolo.call-broker-classifier/1","classification":{"argv":["read","a1"],"stdin_sha256":"%x","reads":[[{"type":"project","id":"team:alpha"}]]}}'
    ;;
  *'"argv":["lookup","a1"]'*)
    printf '{"version":"yolo.call-broker-classifier/1","classification":{"argv":["lookup","a1"],"stdin_sha256":"%x","reads":[[{"type":"project","id":"team:alpha"}]]}}'
    ;;
  *'"argv":["update","a1"]'*)
    printf '{"version":"yolo.call-broker-classifier/1","classification":{"argv":["update","a1"],"stdin_sha256":"e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855","writes":[{"cell":"change","chain":[{"type":"task","id":"a1"},{"type":"project","id":"team:alpha"}],"description":"update a1"}]}}'
    ;;
  *'"argv":["update-stdin","a1"]'*)
    printf '{"version":"yolo.call-broker-classifier/1","classification":{"argv":["update-stdin","a1"],"stdin_sha256":"%x","writes":[{"cell":"change","chain":[{"type":"task","id":"a1"},{"type":"project","id":"team:alpha"}],"description":"update a1 with stdin"}]}}'
    ;;
  *'"argv":["blocked","a1"]'*)
    printf '{"version":"yolo.call-broker-classifier/1","classification":{"argv":["blocked","a1"],"stdin_sha256":"%x","writes":[{"cell":"blocked","chain":[{"type":"task","id":"a1"},{"type":"project","id":"team:alpha"}],"description":"blocked a1"}]}}'
    ;;
  *'"argv":["exitcode","a1"]'*)
    printf '{"version":"yolo.call-broker-classifier/1","classification":{"argv":["exitcode","a1"],"stdin_sha256":"%x","reads":[[{"type":"project","id":"team:alpha"}]]}}'
    ;;
  *)
    printf '{"version":"yolo.call-broker-classifier/1","refused":{"class":"unknown","reason":"unsupported","next_step":"use valid command"}}'
    ;;
esac
`, classifierLog, sha256.Sum256(nil), sha256.Sum256(nil), sha256.Sum256([]byte("payload-bytes")), sha256.Sum256(nil), sha256.Sum256(nil))
	if err := os.WriteFile(classifierPath, []byte(classifierScript), 0700); err != nil {
		t.Fatal(err)
	}

	// Stage the pack executor binary in the pack tree.
	execPath := filepath.Join(toolsDir, "pack-exec")
	execScript := fmt.Sprintf(`#!/bin/sh
canonical="$(cat)"
printf '%%s\n' "$canonical" >> %q
case "$canonical" in
  *'"argv":["exitcode","a1"]'*)
    printf 'stdout-relay token=%%s\n' "$SYNTHETIC_HOST_TOKEN"
    printf 'stderr-relay token=%%s\n' "$SYNTHETIC_HOST_TOKEN" >&2
    exit 17
    ;;
  *)
    printf 'executed:%%s token=%%s\n' "$canonical" "$SYNTHETIC_HOST_TOKEN"
    printf 'exec-err\n' >&2
    exit 0
    ;;
esac
`, execLog)
	if err := os.WriteFile(execPath, []byte(execScript), 0700); err != nil {
		t.Fatal(err)
	}

	if withLookup {
		binDir := filepath.Join(root, "host-bin")
		if err := os.MkdirAll(binDir, 0700); err != nil {
			t.Fatal(err)
		}
		coreProg := filepath.Join(binDir, "tasks")
		if err := os.WriteFile(coreProg, []byte("#!/bin/sh\nprintf '{\"project\":\"team:alpha\"}'\n"), 0700); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", binDir+":"+os.Getenv("PATH"))
	}

	packToml := `name = "test-pack"
[[loophole]]
from = "loopholes/tasks"
[[program]]
bin = "classifier"
via = "pack"
from = "tools"
run = "classifier"
[[program]]
bin = "pack-exec"
via = "pack"
from = "tools"
run = "pack-exec"
`
	if err := os.WriteFile(filepath.Join(packRoot, "pack.toml"), []byte(packToml), 0600); err != nil {
		t.Fatal(err)
	}
	loopholeToml := `name = "tasks"
access = "read fixture tasks"
transport = "loopback-tls"

[[grants]]
kind = "read"
text = "read tasks"

[call_broker]
source = "local-tasks"
front = "cli"
program = "tasks"
classifier = ["{program:classifier}"]
executor = "{program:pack-exec}"
env_from_host = ["SYNTHETIC_HOST_TOKEN"]

[call_broker.scope]
roots = "declared"

[[call_broker.resource]]
type = "project"

[[call_broker.resource]]
type = "task"
parent = "project"

[[call_broker.cell]]
name = "change"
tables = ["working_set", "all"]

[[call_broker.cell]]
name = "blocked"
tables = ["all"]
`
	if withLookup {
		loopholeToml += "\n[[call_broker.lookup]]\nname = \"task-project\"\ncli = [\"lookup\", \"{id}\"]\n"
	}
	if err := os.WriteFile(filepath.Join(moduleDir, "loophole.toml"), []byte(loopholeToml), 0600); err != nil {
		t.Fatal(err)
	}

	decl, err := loopholedecl.LoadDir(moduleDir)
	if err != nil {
		t.Fatal(err)
	}
	identities, err := callbrokeridentity.Resolve(packRoot, "test-pack", moduleDir, decl.CallBroker)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := identities["pack-exec"]; !ok {
		t.Fatalf("expected pack-exec identity from staged pack tree, got %+v", identities)
	}

	input := run.CallBrokerLaunchInput{
		Version:           "yolo.call-broker-launch/2",
		Loophole:          "tasks",
		Pack:              "test-pack",
		Source:            "local-tasks",
		Front:             "cli",
		Program:           "tasks",
		Classifier:        decl.CallBroker.Classifier,
		Executor:          decl.CallBroker.Executor,
		HostEnvNames:      decl.CallBroker.EnvFromHost,
		ProgramIdentities: identities,
		Roots:             []string{"team:alpha"},
		Resources:         decl.CallBroker.Resources,
		Cells:             decl.CallBroker.Cells,
		EffectiveCells: map[string]config.CallBrokerCellPolicy{
			"change":  {Tables: map[string]config.CallBrokerTablePolicy{"all": {Request: "ask", Ceiling: "ask", Decision: "ask"}, "working_set": {Request: "ask", Ceiling: "ask", Decision: "ask"}}},
			"blocked": {Tables: map[string]config.CallBrokerTablePolicy{"all": {Request: "false", Ceiling: "off", Decision: "refuse"}}},
		},
		Lookups:           decl.CallBroker.Lookups,
		ReadStanding:      true,
		ReadGrantStanding: "granted",
	}
	data, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	inputPath = filepath.Join(root, "selected.json")
	if err := os.WriteFile(inputPath, data, 0600); err != nil {
		t.Fatal(err)
	}
	storeDir := filepath.Join(root, "store")
	if err := os.MkdirAll(storeDir, 0700); err != nil {
		t.Fatal(err)
	}
	store := &brokerstore.Store{Dir: storeDir, Source: input.Source}
	if _, err := store.Working(); err != nil {
		t.Fatal(err)
	}
	auditPath = filepath.Join(root, "audit.jsonl")
	audit := brokeraudit.Open(auditPath, nil)
	h, err = newCLIHandler(inputPath, root, store, audit)
	if err != nil {
		t.Fatalf("newCLIHandler: %v", err)
	}
	return h, inputPath, execLog, classifierLog, auditPath
}

func TestPackExecutorResolvesFromStagedTreeAndDetectsTampering(t *testing.T) {
	h, inputPath, _, _, _ := stagedPackExecutorFixture(t, false)
	if !h.program.packExecutor || h.program.bin != "pack-exec" {
		t.Fatalf("expected pinned pack executor, got %+v", h.program)
	}
	// Missing identity in launch input must refuse.
	var badInput run.CallBrokerLaunchInput
	raw, err := os.ReadFile(inputPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &badInput); err != nil {
		t.Fatal(err)
	}
	delete(badInput.ProgramIdentities, "pack-exec")
	badRaw, _ := json.Marshal(badInput)
	badPath := inputPath + ".missing"
	if err := os.WriteFile(badPath, badRaw, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := newCLIHandler(badPath, h.workspace, h.store, h.audit); err == nil {
		t.Fatal("expected missing pack executor identity to fail")
	}

	// Tampering with the staged pack executor on disk must be detected before execution.
	if err := os.WriteFile(h.program.path, []byte("#!/bin/sh\necho tampered\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, _, err := h.serveCLI(context.Background(), "act", "jail-1", []string{"read", "a1"}, nil); err == nil {
		t.Fatal("expected tampered pack executor to fail")
	}
}

func TestPackExecutorReceivesCanonicalFormRelaysAndAudits(t *testing.T) {
	h, _, execLog, classifierLog, auditPath := stagedPackExecutorFixture(t, false)
	ctx := context.Background()

	// 1. Standing read via real fronted Handle: relays stdout/stderr/exit code, redacts secrets, and writes audit log.
	t.Setenv("TMPDIR", testtmp.ShortDir())
	_, call := selectedCLIFront(t, h.Handle)
	frontRes := call(map[string]any{
		"op":   "act",
		"argv": []string{"exitcode", "a1"},
	})
	if frontRes.rc != 17 {
		t.Fatalf("expected exit code 17 relayed, got %d (out=%q)", frontRes.rc, frontRes.out)
	}
	if !strings.Contains(frontRes.out, "stdout-relay token=[redacted]") {
		t.Fatalf("expected redacted stdout relay, got %q", frontRes.out)
	}
	if !strings.Contains(frontRes.out, "stderr-relay token=[redacted]") {
		t.Fatalf("expected redacted stderr relay, got %q", frontRes.out)
	}
	if strings.Contains(frontRes.out, "synthetic-pack-executor-secret") {
		t.Fatal("secret leaked in relayed output")
	}

	// Verify canonical form received on stdin by the pack executor.
	execData, err := os.ReadFile(execLog)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(execData)), "\n")
	if len(lines) != 1 {
		t.Fatalf("expected 1 executor call, got %d: %q", len(lines), string(execData))
	}
	var gotInput packExecutorInput
	if err := json.Unmarshal([]byte(lines[0]), &gotInput); err != nil {
		t.Fatalf("executor stdin is not valid JSON: %v (%q)", err, lines[0])
	}
	if len(gotInput.Argv) != 2 || gotInput.Argv[0] != "exitcode" || gotInput.Argv[1] != "a1" || len(gotInput.Reads) != 1 {
		t.Fatalf("unexpected canonical form on executor stdin: %+v", gotInput)
	}

	// 2. Non-empty original stdin is forwarded as base64 in canonical input with matching sha256.
	verdict, result, err := h.serveCLI(ctx, "act", "jail-1", []string{"update-stdin", "a1"}, []byte("payload-bytes"))
	// Unbound fixture has no start so write cannot run; verify it did NOT invoke executor.
	if err != nil || verdict.Verdict != "asks" || len(result.Stdout) != 0 {
		t.Fatalf("expected unbound write ask without execution, got verdict=%+v result=%+v err=%v", verdict, result, err)
	}

	// Verify pinnedCLI.run directly passes non-empty stdin as base64 in canonical form.
	sum := sha256.Sum256([]byte("payload-bytes"))
	res, err := h.program.run(ctx, Classification{
		Argv:        []string{"update-stdin", "a1"},
		StdinSHA256: hex.EncodeToString(sum[:]),
		Writes:      []Write{{Cell: "change", Chain: []Resource{{Type: "task", ID: "a1"}, {Type: "project", ID: "team:alpha"}}, Description: "update a1 with stdin"}},
	}, []byte("payload-bytes"))
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("pack executor run with stdin failed: res=%+v err=%v", res, err)
	}
	execData, err = os.ReadFile(execLog)
	if err != nil {
		t.Fatal(err)
	}
	lines = strings.Split(strings.TrimSpace(string(execData)), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 executor calls, got %d", len(lines))
	}
	var gotWithStdin packExecutorInput
	if err := json.Unmarshal([]byte(lines[1]), &gotWithStdin); err != nil {
		t.Fatal(err)
	}
	decoded, err := base64.StdEncoding.DecodeString(gotWithStdin.Stdin)
	if err != nil || !bytes.Equal(decoded, []byte("payload-bytes")) {
		t.Fatalf("expected base64 original stdin in canonical input, got %q (err=%v)", gotWithStdin.Stdin, err)
	}

	// 3. Audit log recorded the call.
	auditBytes, err := os.ReadFile(auditPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(auditBytes), `"outcome":"ran"`) {
		t.Fatalf("expected audit log to record ran outcome, got %s", string(auditBytes))
	}

	// 4. Classifier never received SYNTHETIC_HOST_TOKEN.
	clsBytes, err := os.ReadFile(classifierLog)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(clsBytes), "secret=true") || strings.Contains(string(clsBytes), "synthetic-pack-executor-secret") {
		t.Fatalf("classifier received host credential: %s", string(clsBytes))
	}
}

func TestPackExecutorNeverInvokedOnRefusedAskOrEvaluate(t *testing.T) {
	h, _, execLog, classifierLog, _ := stagedPackExecutorFixture(t, false)
	ctx := context.Background()

	// Evaluate on a read call must not invoke the pack executor.
	verdict, _, err := h.serveCLI(ctx, "evaluate", "jail-1", []string{"read", "a1"}, nil)
	if err != nil || verdict.Verdict != "runs" {
		t.Fatalf("evaluate read failed: verdict=%+v err=%v", verdict, err)
	}
	// Refused call (classifier refusal) must not invoke the pack executor.
	verdict, _, err = h.serveCLI(ctx, "act", "jail-1", []string{"unknown", "a1"}, nil)
	if err != nil || verdict.Verdict != "refused" {
		t.Fatalf("refused call unexpected: verdict=%+v err=%v", verdict, err)
	}
	// Refused call (policy refusal) must not invoke the pack executor.
	verdict, _, err = h.serveCLI(ctx, "act", "jail-1", []string{"blocked", "a1"}, nil)
	if err != nil || verdict.Verdict != "refused" {
		t.Fatalf("policy-refused call unexpected: verdict=%+v err=%v", verdict, err)
	}
	// Ask call must not invoke the pack executor.
	verdict, _, err = h.serveCLI(ctx, "ask", "jail-1", []string{"update", "a1"}, nil)
	if err != nil || verdict.Verdict != "asks" {
		t.Fatalf("ask call unexpected: verdict=%+v err=%v", verdict, err)
	}

	if _, err := os.Stat(execLog); !os.IsNotExist(err) {
		data, _ := os.ReadFile(execLog)
		t.Fatalf("pack executor should never have been invoked on evaluate/refused/ask, but ran: %s", string(data))
	}
	clsBytes, err := os.ReadFile(classifierLog)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(clsBytes), "secret=true") || strings.Contains(string(clsBytes), "synthetic-pack-executor-secret") {
		t.Fatalf("classifier received host credential: %s", string(clsBytes))
	}
}

func TestPackExecutorLookupsStillUseCoreCLI(t *testing.T) {
	h, _, execLog, _, _ := stagedPackExecutorFixture(t, true)
	lookup := h.lookupWithClassifier("jail-1", h.classifier)
	data, err := lookup(context.Background(), loopholedecl.CallBrokerLookup{Name: "task-project", CLI: []string{"lookup", "{id}"}}, []string{"a1"})
	if err != nil {
		t.Fatalf("lookup failed: %v", err)
	}
	if string(data) != `{"project":"team:alpha"}` {
		t.Fatalf("unexpected lookup data: %s", string(data))
	}
	if _, err := os.Stat(execLog); !os.IsNotExist(err) {
		t.Fatal("lookup must use core CLI executor, not pack executor")
	}
}
