package companiondocs

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

var sample = Doc{Name: "yolo-x", Summary: "does x", Usage: []string{"yolo-x [--a]"},
	Flags: []Flag{{"--a", "a"}}, Examples: []string{"yolo-x --a  # go"}, ExitCodes: StandardExits()}

func TestRenderProjections(t *testing.T) {
	var b bytes.Buffer
	if err := Render(&b, sample, "", false); err != nil || !strings.Contains(b.String(), "Examples:") {
		t.Fatalf("overview: %v %q", err, b.String())
	}
	b.Reset()
	if err := Render(&b, sample, "reference", false); err != nil || !strings.Contains(b.String(), "## Exit codes") {
		t.Fatalf("reference: %v %q", err, b.String())
	}
	b.Reset()
	if err := Render(&b, sample, "", true); err != nil {
		t.Fatal(err)
	}
	var got Doc
	if err := json.Unmarshal(b.Bytes(), &got); err != nil || got.Name != "yolo-x" {
		t.Fatalf("json: %v %q", err, b.String())
	}
	if err := Render(&b, sample, "nope", false); err == nil {
		t.Error("unknown topic must error")
	}
	if strings.Contains(b.String(), "\x1b[") {
		t.Error("ANSI in output")
	}
}

func TestWantsJSON(t *testing.T) {
	for _, a := range [][]string{{"--json"}, {"--output", "json"}, {"--format=json"}} {
		if !WantsJSON(a) {
			t.Errorf("WantsJSON(%v) = false", a)
		}
	}
	if WantsJSON([]string{"--output", "table"}) {
		t.Error("table is not json")
	}
}

func TestExampleCommandsStripComments(t *testing.T) {
	if got := ExampleCommands(sample); got[0] != "yolo-x --a" {
		t.Errorf("got %q", got[0])
	}
}

func TestHintsUseTheBinarysDocsInvocation(t *testing.T) {
	d := sample
	d.DocsCmd = "yolo-x --docs"
	var b bytes.Buffer
	if err := Render(&b, d, "", false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), "yolo-x --docs reference") || strings.Contains(b.String(), "yolo-x docs") {
		t.Errorf("overview hint: %q", b.String())
	}
	b.Reset()
	err := Render(&b, d, "nope", false)
	if err == nil || !strings.Contains(err.Error(), "yolo-x --docs reference") {
		t.Errorf("unknown-topic hint: %v", err)
	}
}
