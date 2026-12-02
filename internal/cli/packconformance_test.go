package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPackConformanceHelpListsVerb(t *testing.T) {
	var out, errw bytes.Buffer
	rc := packMain([]string{"--help"}, &out, &errw, false)
	if rc != 0 {
		t.Fatalf("rc=%d stderr=%s", rc, errw.String())
	}
	if !strings.Contains(out.String(), "yolo pack conformance") {
		t.Errorf("yolo pack --help does not list conformance:\n%s", out.String())
	}
}

func TestPackConformanceCommand(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "cli-conformance-pack")
	loopholeDir := filepath.Join(dir, "loopholes", "demo-broker")
	toolsDir := filepath.Join(dir, "tools", "classifier")
	if err := os.MkdirAll(loopholeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(toolsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "pack.toml"), []byte(`name = "cli-conformance-pack"
description = "CLI conformance test pack"

[[program]]
bin = "classifier"
via = "pack"
from = "tools/classifier"
run = "classifier"

[[loophole]]
from = "loopholes/demo-broker"
`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(loopholeDir, "loophole.toml"), []byte(`name = "demo-broker"
description = "Demo broker"
version = 1
access = "read demo items"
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

[[call_broker.lookup]]
name = "get_item"
cli = ["get", "{id}"]
`), 0o644); err != nil {
		t.Fatal(err)
	}
	classifier := `#!/bin/sh
input=$(cat)
sha=$(printf '%s' "$input" | sed -n 's/.*"stdin_sha256":"\([^"]*\)".*/\1/p')
case "$input" in
  *'"conformance-id"'*)
    printf '{"version":"yolo.call-broker-classifier/1","classification":{"argv":["get","conformance-id"],"stdin_sha256":"%s","reads":[[{"type":"item","id":"conformance-id"},{"type":"project","id":"alpha"}]]}}\n' "$sha"
    ;;
  *)
    printf '{"version":"yolo.call-broker-classifier/1","classification":{"argv":["get","a1"],"stdin_sha256":"%s","reads":[[{"type":"item","id":"a1"},{"type":"project","id":"alpha"}]]}}\n' "$sha"
    ;;
esac
`
	if err := os.WriteFile(filepath.Join(toolsDir, "classifier"), []byte(classifier), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "fixture-cases.v1.json"), []byte(`{
  "fixture_contract": "pack-broker-cli-cases/1",
  "cases": [
    {"name": "read-item", "argv": ["get", "a1"], "expected": {"cell": "read"}}
  ]
}`), 0o644); err != nil {
		t.Fatal(err)
	}

	var out, errw bytes.Buffer
	rc := packMain([]string{"conformance", "--root", "alpha", dir}, &out, &errw, false)
	if rc != 0 {
		t.Fatalf("yolo pack conformance rc=%d\nstdout:\n%s\nstderr:\n%s", rc, out.String(), errw.String())
	}
	if !strings.Contains(out.String(), "demo-broker") || !strings.Contains(out.String(), "1 fixture") || !strings.Contains(out.String(), "1 lookup") {
		t.Errorf("unexpected conformance output:\n%s", out.String())
	}

	out.Reset()
	errw.Reset()
	rc = packMain([]string{"conformance", "--json", "--root", "alpha", dir}, &out, &errw, false)
	if rc != 0 {
		t.Fatalf("yolo pack conformance --json rc=%d\nstdout:\n%s\nstderr:\n%s", rc, out.String(), errw.String())
	}
	var parsed struct {
		Pack      string `json:"pack"`
		Loopholes []struct {
			Loophole string `json:"loophole"`
		} `json:"loopholes"`
	}
	if err := json.Unmarshal(out.Bytes(), &parsed); err != nil {
		t.Fatalf("invalid JSON output: %v\n%s", err, out.String())
	}
	if parsed.Pack != "cli-conformance-pack" || len(parsed.Loopholes) != 1 || parsed.Loopholes[0].Loophole != "demo-broker" {
		t.Fatalf("unexpected JSON report: %+v", parsed)
	}

	out.Reset()
	errw.Reset()
	rc = packMain([]string{"conformance", "--unknown-flag", dir}, &out, &errw, false)
	if rc != 2 {
		t.Fatalf("expected rc=2 for unknown flag, got %d", rc)
	}
}
