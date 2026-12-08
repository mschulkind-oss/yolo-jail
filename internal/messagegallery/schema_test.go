package messagegallery

import (
	"bytes"
	"strings"
	"testing"
)

func baseCapture() Capture {
	return Capture{
		Schema:        Schema,
		ID:            "scope-root-addition",
		Title:         "Scope root addition",
		Domain:        "scope",
		Story:         "A workspace adds a new root.",
		OwnerPackage:  "internal/cli/run",
		OwnerTest:     "TestScopeTrio",
		Entry:         "run.(*changePrompter).PromptReport",
		EvidenceClass: EvidenceCaller,
		Support:       SupportSupported,
		Outcome:       OutcomeAsks,
		Declarations:  []string{DeclPathSubstituted, DeclHostileInput},
		Variants: []Variant{
			{
				Name:    "width80-tty-color",
				Width:   80,
				TTY:     true,
				Color:   true,
				Outcome: OutcomeAsks,
				Segments: []Segment{
					{
						Stream:      StreamStderr,
						Text:        "Repository scope changed since last run:\n",
						Attribution: AttrSync,
						Emitter:     "run.(*changePrompter).PromptReport",
						EmitSite: &EmitSiteRef{
							Site:     "run.(*changePrompter).PromptReport#1",
							CallForm: "console.print",
							File:     "internal/cli/run/preflight.go",
						},
						CallerChain: []StackFrame{
							{Func: "run.(*changePrompter).PromptReport", File: "internal/cli/run/preflight.go"},
						},
					},
				},
			},
		},
	}
}

func TestSchemaEncodeDeterminismAndNoHTMLescape(t *testing.T) {
	c1 := baseCapture()
	c1.Variants[0].Segments[0].Text = "Proceed? [y/N] <tag>\n"
	c2 := baseCapture()
	c2.Declarations = []string{DeclHostileInput, DeclPathSubstituted} // reversed order
	c2.Variants[0].Segments[0].Text = "Proceed? [y/N] <tag>\n"

	b1, err := Encode(c1)
	if err != nil {
		t.Fatalf("Encode c1: %v", err)
	}
	b2, err := Encode(c2)
	if err != nil {
		t.Fatalf("Encode c2: %v", err)
	}
	if !bytes.Equal(b1, b2) {
		t.Fatalf("Encode not deterministic:\n%s\n---\n%s", b1, b2)
	}
	if !strings.Contains(string(b1), "<tag>") {
		t.Fatalf("Encode escaped HTML unexpectedly: %s", b1)
	}
	if strings.Contains(string(b1), `"line"`) {
		t.Fatalf("Encode must omit line numbers: %s", b1)
	}

	parsed, err := ParseCapture(b1)
	if err != nil {
		t.Fatalf("ParseCapture: %v", err)
	}
	if parsed.ID != c1.ID || parsed.Schema != Schema {
		t.Fatalf("round-trip mismatch: %+v", parsed)
	}
}

func TestSchemaValidationRejectsBadFields(t *testing.T) {
	c := baseCapture()
	c.Schema = 99
	if err := c.Validate(); err == nil {
		t.Fatal("expected schema version error")
	}

	c = baseCapture()
	c.EvidenceClass = EvidenceHelper
	if err := c.Validate(); err == nil {
		t.Fatal("expected helper without supplements error")
	}

	c = baseCapture()
	c.Outcome = "invalid-outcome"
	if err := c.Validate(); err == nil {
		t.Fatal("expected invalid outcome error")
	}

	if _, err := ParseCapture([]byte(`{"schema":1,"unknown_field":true}`)); err == nil {
		t.Fatal("expected unknown field error")
	}
}
