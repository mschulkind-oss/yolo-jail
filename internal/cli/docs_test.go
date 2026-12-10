package cli

import (
	"bytes"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/goldfish/pkg/clitest"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
)

func TestDocsIndexCoversAllCommands(t *testing.T) {
	sandbox(t)
	var stdout, stderr bytes.Buffer
	rc := runDocsW([]string{"docs"}, &stdout, &stderr, func(string) string { return "" })
	if rc != 0 {
		t.Fatalf("runDocsW(docs) = %d, stderr = %q", rc, stderr.String())
	}
	if stderr.Len() != 0 {
		t.Errorf("unexpected stderr: %q", stderr.String())
	}
	out := stdout.String()
	if strings.Contains(out, "\x1b[") {
		t.Errorf("docs output emitted ANSI on non-TTY writer")
	}
	for _, c := range commandHelp {
		if !strings.Contains(out, c.name) {
			t.Errorf("yolo docs missing command %q", c.name)
		}
	}
	for _, sec := range commandSections {
		if !strings.Contains(out, sec.title) {
			t.Errorf("yolo docs missing section %q", sec.title)
		}
	}
}

func TestDocsTopicAndUnknownTopic(t *testing.T) {
	for _, topic := range []string{"launch", "setup", "config", "approvals", "ps"} {
		var stdout, stderr bytes.Buffer
		rc := runDocsW([]string{"docs", topic}, &stdout, &stderr, func(string) string { return "" })
		if rc != 0 {
			t.Fatalf("runDocsW(docs %s) = %d, stderr = %q", topic, rc, stderr.String())
		}
		if stdout.Len() == 0 || stderr.Len() != 0 {
			t.Errorf("topic %q: stdout=%d stderr=%d", topic, stdout.Len(), stderr.Len())
		}
	}

	var stdout, stderr bytes.Buffer
	rc := runDocsW([]string{"docs", "no-such-topic"}, &stdout, &stderr, func(string) string { return "" })
	if rc != 2 {
		t.Errorf("unknown topic exit = %d, want 2", rc)
	}
	if stdout.Len() != 0 {
		t.Errorf("unknown topic must leave stdout empty, got %q", stdout.String())
	}
	if !strings.Contains(stderr.String(), "unknown topic") {
		t.Errorf("unknown topic stderr = %q, want diagnostic", stderr.String())
	}
}

func TestDocsOutputJSONAndSchemaParity(t *testing.T) {
	var out1, out2, out3, schemaOut, errBuf bytes.Buffer
	getenv := func(string) string { return "" }

	if rc := runDocsW([]string{"docs", "--output", "json"}, &out1, &errBuf, getenv); rc != 0 {
		t.Fatalf("docs --output json rc=%d err=%q", rc, errBuf.String())
	}
	if rc := runDocsW([]string{"docs", "--format", "json"}, &out2, &errBuf, getenv); rc != 0 {
		t.Fatalf("docs --format json rc=%d err=%q", rc, errBuf.String())
	}
	if rc := runDocsW([]string{"docs", "--json"}, &out3, &errBuf, getenv); rc != 0 {
		t.Fatalf("docs --json rc=%d err=%q", rc, errBuf.String())
	}
	if rc := emitCLISchemaJSON(&schemaOut, getenv); rc != 0 {
		t.Fatalf("emitCLISchemaJSON rc=%d", rc)
	}

	if out1.String() != out2.String() || out1.String() != out3.String() || out1.String() != schemaOut.String() {
		t.Errorf("JSON discovery outputs differ across --output json / --format json / --json / __schema")
	}
	if strings.Contains(out1.String(), "\x1b[") {
		t.Errorf("docs JSON emitted ANSI")
	}

	var parsed docsSchemaPayload
	if err := json.Unmarshal(out1.Bytes(), &parsed); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if parsed.SchemaVersion != 1 || parsed.Name != "yolo" {
		t.Errorf("unexpected schema root: %+v", parsed)
	}
	if len(parsed.Commands) != len(commandHelp) {
		t.Errorf("docs JSON commands count = %d, want %d", len(parsed.Commands), len(commandHelp))
	}
}

func TestDocsReferenceCoversLiveCommandTree(t *testing.T) {
	var stdout, stderr bytes.Buffer
	rc := runDocsW([]string{"docs", "--reference"}, &stdout, &stderr, func(string) string { return "" })
	if rc != 0 {
		t.Fatalf("docs --reference rc=%d stderr=%q", rc, stderr.String())
	}
	if stderr.Len() != 0 {
		t.Errorf("unexpected stderr: %q", stderr.String())
	}
	ref := richtext.Strip(stdout.String())
	for _, c := range commandHelp {
		if !strings.Contains(ref, "yolo "+c.name) {
			t.Errorf("docs --reference missing command %q", c.name)
		}
	}
	if !strings.Contains(ref, "yolo config-ref") {
		t.Errorf("docs --reference missing cross-link to yolo config-ref")
	}
}

func TestDocsUsageErrorsExitTwo(t *testing.T) {
	cases := [][]string{
		{"docs", "--bogus-flag"},
		{"docs", "--output", "yaml"},
		{"docs", "--output"},
		{"docs", "--reference", "--output", "json"},
		{"docs", "launch", "extra"},
	}
	for _, args := range cases {
		var stdout, stderr bytes.Buffer
		rc := runDocsW(args, &stdout, &stderr, func(string) string { return "" })
		if rc != 2 {
			t.Errorf("%v: exit = %d, want 2", args, rc)
		}
		if stdout.Len() != 0 {
			t.Errorf("%v: expected empty stdout, got %q", args, stdout.String())
		}
		if stderr.Len() == 0 {
			t.Errorf("%v: expected diagnostic on stderr", args)
		}
	}
}

func TestYoloGoldfishLevel2Conformance(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "yolo")
	build := exec.Command("go", "build", "-o", bin, "../../cmd/yolo")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build cmd/yolo: %v\n%s", err, out)
	}

	clitest.AssertConformance(t, clitest.ConformanceOptions{
		Binary: bin,
		Level:  2,
		Probes: &clitest.ProbeConfig{
			DiscoveryArgs: []string{"docs", "--output", "json"},
		},
	})

	// Also verify default __schema, --version, docs, docs --reference, and config check
	// produce zero side effects and zero ANSI under non-TTY + NO_COLOR=1.
	for _, args := range [][]string{
		{"--help"},
		{"--version"},
		{"docs"},
		{"docs", "--reference"},
		{"__schema"},
		{"config", "check"},
	} {
		stdout, stderr, code := clitest.AssertZeroSideEffects(t, bin, args...)
		if code != 0 {
			t.Errorf("yolo %v exited %d (stderr=%q)", args, code, stderr)
		}
		clitest.AssertNoANSI(t, stdout)
		clitest.AssertNoANSI(t, stderr)
	}

	// Unknown command must exit 2 with zero side effects.
	_, _, unkCode := clitest.AssertZeroSideEffects(t, bin, "__nonexistent_cmd_xyz")
	if unkCode != 2 {
		t.Errorf("unknown command exited %d, want 2", unkCode)
	}
}
