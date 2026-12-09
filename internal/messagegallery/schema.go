// Package messagegallery implements the startup message gallery's capture schema,
// synchronous/witnessed stream recorder, AST-based emit-site identity, refuse-first
// sanitization, and test harness (docs/design/startup-message-gallery.md).
package messagegallery

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Schema is the capture format's version. A field may be added within a schema;
// a removal or a change of meaning bumps it.
const Schema = 1

// ModulePath is the Go module path used to normalize -trimpath frame paths
// and identify repository-owned stack frames.
const ModulePath = "github.com/mschulkind-oss/yolo-jail"

// Evidence classes (D-SMG2).
const (
	EvidenceCaller = "caller"
	EvidenceHelper = "helper"
	EvidenceNative = "native"
)

// Attributions (D-SMG2).
const (
	AttrSync   = "sync"
	AttrDriven = "driven"
	AttrAsync  = "async"
)

// Streams (D-SMG4).
const (
	StreamStderr  = "stderr"
	StreamStdout  = "stdout"
	StreamLogOnly = "log-only"
	StreamBootLog = "boot-log"
)

// Support levels (D-SMG1).
const (
	SupportSupported = "supported"
	SupportSynthetic = "synthetic"
)

// Outcomes (D-SMG5, design stages).
const (
	OutcomeProceeds   = "proceeds"
	OutcomeAsks       = "asks"
	OutcomeDoesNotAsk = "does-not-ask"
	OutcomeRefuses    = "refuses"
)

// Declarations that relax specific sanitization/preview rules.
const (
	DeclPathSubstituted = "path-substituted"
	DeclHostileInput    = "hostile-input"
)

// Closed vocabularies.
var (
	EvidenceClasses = []string{EvidenceCaller, EvidenceHelper, EvidenceNative}
	Attributions    = []string{AttrSync, AttrDriven, AttrAsync}
	Streams         = []string{StreamStderr, StreamStdout, StreamLogOnly, StreamBootLog}
	Supports        = []string{SupportSupported, SupportSynthetic}
	Outcomes        = []string{OutcomeProceeds, OutcomeAsks, OutcomeDoesNotAsk, OutcomeRefuses}
)

var idPattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// Capture is the committed JSON record of a scenario's variants and segments.
// It deliberately omits all source line numbers (D-SMG3, B10).
type Capture struct {
	Schema        int               `json:"schema"`
	ID            string            `json:"id"`
	Title         string            `json:"title"`
	Domain        string            `json:"domain"`
	Story         string            `json:"story"`
	OwnerPackage  string            `json:"owner_package"`
	OwnerTest     string            `json:"owner_test"`
	Entry         string            `json:"entry"`
	EvidenceClass string            `json:"evidence_class"`
	Supplements   string            `json:"supplements,omitempty"`
	Support       string            `json:"support"`
	Outcome       string            `json:"outcome"`
	Status        string            `json:"status,omitempty"`
	HelperLabel   string            `json:"helper_label,omitempty"`
	Uncovered     *Uncovered        `json:"uncovered,omitempty"`
	Declarations  []string          `json:"declarations,omitempty"`
	ConfigOrigin  map[string]string `json:"config_origin,omitempty"`
	WordingPins   []WordingPin      `json:"wording_pins,omitempty"`
	Variants      []Variant         `json:"variants,omitempty"`
}

// Uncovered records why a registered scenario cannot be captured yet (D-SMG1).
type Uncovered struct {
	Reason  string `json:"reason"`
	Details string `json:"details,omitempty"`
}

// WordingPin pins an ambiguous wording match to a specific symbol (D-SMG3, A5).
type WordingPin struct {
	Symbol string `json:"symbol"`
	File   string `json:"file,omitempty"`
}

// Variant is one run of a scenario under a named terminal environment.
type Variant struct {
	Name           string            `json:"name"`
	Width          int               `json:"width"`
	WidthNotProbed bool              `json:"width_not_probed,omitempty"`
	TTY            bool              `json:"tty"`
	Color          bool              `json:"color"`
	Platform       string            `json:"platform,omitempty"`
	Outcome        string            `json:"outcome"`
	Declarations   []string          `json:"declarations,omitempty"`
	ConfigOrigin   map[string]string `json:"config_origin,omitempty"`
	Segments       []Segment         `json:"segments,omitempty"`
	Marks          []Mark            `json:"marks,omitempty"`
}

// EmitSiteRef identifies an emit call expression by declaration and ordinal,
// without committing a line number (D-SMG3).
type EmitSiteRef struct {
	Site       string   `json:"site"`
	CallForm   string   `json:"call_form"`
	File       string   `json:"file"`
	Ambiguous  bool     `json:"ambiguous,omitempty"`
	Candidates []string `json:"candidates,omitempty"`
}

// StackFrame is a single frame in a caller chain or mark stack, omitting line numbers.
type StackFrame struct {
	Func string `json:"func"`
	File string `json:"file"`
}

// Segment is one Write (or WriteTransient) call as recorded.
type Segment struct {
	Stream        string       `json:"stream"`
	Transient     bool         `json:"transient,omitempty"`
	Text          string       `json:"text"`
	ClockOffsetNS int64        `json:"clock_offset_ns,omitempty"`
	Attribution   string       `json:"attribution"`
	WitnessMark   string       `json:"witness_mark,omitempty"`
	Emitter       string       `json:"emitter"`
	EmitSite      *EmitSiteRef `json:"emit_site,omitempty"`
	CallerChain   []StackFrame `json:"caller_chain,omitempty"`
}

// Mark is a named event a fake records through the harness when production calls it,
// used for "before mark X" ordering and non-synchronous witnesses (D-SMG2, B3).
type Mark struct {
	Name          string       `json:"name"`
	ClockOffsetNS int64        `json:"clock_offset_ns,omitempty"`
	SegmentIndex  int          `json:"segment_index"`
	Stack         []StackFrame `json:"stack,omitempty"`
}

// RequiredFact asserts that a detail must appear on a terminal-visible stream,
// optionally before a named mark (B3, B4).
type RequiredFact struct {
	Description string
	Substring   string
	Pattern     *regexp.Regexp
	Check       func(text string) bool
	Streams     []string
	BeforeMark  string
	NextStep    bool
}

// EffectExpectation declares the side effects a scenario permits in its fake world (D1, D2).
type EffectExpectation struct {
	AllowedFiles    []string
	AllowedCommands []string
}

// VariantSpec defines one variant to execute in a Scenario.
type VariantSpec struct {
	Name           string
	Width          int
	WidthNotProbed bool
	TTY            bool
	Color          bool
	Platform       string
	WitnessMark    string
	Declarations   []string
	ConfigOrigin   map[string]string
	Run            func(v *VariantContext) (outcome string, err error)
}

// Scenario is the Go-source registration of a gallery scenario in an owning package's _test.go.
type Scenario struct {
	ID            string
	Title         string
	Domain        string
	Story         string
	OwnerPackage  string
	OwnerTest     string
	Entry         string
	EvidenceClass string
	Supplements   string
	Support       string
	Stage         int
	WitnessMark   string
	Uncovered     *Uncovered
	Declarations  []string
	RequiredFacts []RequiredFact
	Effects       EffectExpectation
	WordingPins   []WordingPin
	Variants      []VariantSpec
}

// Encode returns the canonical JSON representation of c: two-space indented,
// no HTML escaping, deterministic slice ordering, and a trailing newline (B10).
func Encode(c Capture) ([]byte, error) {
	c = normalizeCapture(c)
	if err := c.Validate(); err != nil {
		return nil, err
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(c); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

func normalizeCapture(c Capture) Capture {
	if len(c.Declarations) > 0 {
		decls := slices.Clone(c.Declarations)
		slices.Sort(decls)
		c.Declarations = slices.Compact(decls)
	}
	if len(c.Variants) > 0 {
		variants := make([]Variant, len(c.Variants))
		for i, v := range c.Variants {
			if len(v.Declarations) > 0 {
				decls := slices.Clone(v.Declarations)
				slices.Sort(decls)
				v.Declarations = slices.Compact(decls)
			}
			variants[i] = v
		}
		c.Variants = variants
	}
	return c
}

// ParseCapture decodes a capture JSON payload, refusing unknown fields, and validates it.
func ParseCapture(b []byte) (Capture, error) {
	var c Capture
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return c, err
	}
	return c, c.Validate()
}

// Validate checks schema invariants and closed vocabularies on c.
func (c Capture) Validate() error {
	var errs []string
	bad := func(format string, a ...any) { errs = append(errs, fmt.Sprintf(format, a...)) }

	if c.Schema != Schema {
		bad("schema is %d, want %d", c.Schema, Schema)
	}
	if !idPattern.MatchString(c.ID) {
		bad("id %q must be lowercase alphanumeric words joined by '-'", c.ID)
	}
	for _, f := range []struct{ name, v string }{
		{"title", c.Title},
		{"domain", c.Domain},
		{"story", c.Story},
		{"owner_package", c.OwnerPackage},
		{"owner_test", c.OwnerTest},
		{"entry", c.Entry},
	} {
		if strings.TrimSpace(f.v) == "" {
			bad("%s is empty", f.name)
		}
	}

	oneOf := func(name, v string, set []string) {
		if !slices.Contains(set, v) {
			bad("%s %q is not one of %s", name, v, strings.Join(set, ", "))
		}
	}
	oneOf("evidence_class", c.EvidenceClass, EvidenceClasses)
	oneOf("support", c.Support, Supports)
	oneOf("outcome", c.Outcome, Outcomes)

	if c.EvidenceClass == EvidenceHelper && strings.TrimSpace(c.Supplements) == "" {
		bad("helper capture must name supplements (a caller scenario ID or \"uncovered\")")
	}

	if c.Status == "uncovered" {
		if c.Uncovered == nil || strings.TrimSpace(c.Uncovered.Reason) == "" {
			bad("uncovered capture must include uncovered.reason")
		}
	}

	for vi, v := range c.Variants {
		vp := fmt.Sprintf("variants[%d]", vi)
		if strings.TrimSpace(v.Name) == "" {
			bad("%s.name is empty", vp)
		}
		oneOf(vp+".outcome", v.Outcome, Outcomes)
		for si, s := range v.Segments {
			sp := fmt.Sprintf("%s.segments[%d]", vp, si)
			oneOf(sp+".stream", s.Stream, Streams)
			oneOf(sp+".attribution", s.Attribution, Attributions)
			if strings.TrimSpace(s.Emitter) == "" {
				bad("%s.emitter is empty", sp)
			}
		}
	}

	if len(errs) > 0 {
		return fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	return nil
}
