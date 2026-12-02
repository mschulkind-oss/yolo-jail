package packdecl

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Closed vocabulary of `Slot.Accepts` values (docs/design/slots-and-contributions.md SC-D1).
// Sorted alphabetically for deterministic diagnostics.
const (
	AcceptsBriefing = "briefing"
	AcceptsSkills   = "skills"
	AcceptsTree     = "tree"
)

var knownAccepts = []string{AcceptsBriefing, AcceptsSkills, AcceptsTree}

// KnownAccepts reports whether v is a known `accepts` shape in this build.
func KnownAccepts(v string) bool {
	for _, k := range knownAccepts {
		if v == k {
			return true
		}
	}
	return false
}

// KnownAcceptsList returns the closed `accepts` vocabulary, sorted.
func KnownAcceptsList() []string {
	out := make([]string, len(knownAccepts))
	copy(out, knownAccepts)
	return out
}

func acceptsList() string {
	parts := make([]string, len(knownAccepts))
	for i, v := range knownAccepts {
		parts[i] = fmt.Sprintf("%q", v)
	}
	return strings.Join(parts[:len(parts)-1], ", ") + " or " + parts[len(parts)-1]
}

// KindAccepts returns the `accepts` shape a contribution of kind k produces, or "" if k does not
// target slots.
func KindAccepts(k Kind) string {
	switch k {
	case KindBriefing:
		return AcceptsBriefing
	case KindSkills:
		return AcceptsSkills
	case KindFiles:
		return AcceptsTree
	default:
		return ""
	}
}

// KindMatchesAccepts reports whether a contribution of kind k can land in a slot accepting accepts.
func KindMatchesAccepts(k Kind, accepts string) bool {
	want := KindAccepts(k)
	return want != "" && want == accepts
}

// Slot is one named exposure declared by a pack under `[[exposes]]` (or projected from a legacy
// `{agent, into}` destination by `Manifest.Slots()`).
type Slot struct {
	// Agent is the owning agent identity (populated by `Manifest.Slots()`, never serialized
	// inside `[[exposes]]` because pack-scope `agent` declares it once per pack).
	Agent string `json:"-"`

	Name            string            `json:"name,omitempty"`
	Into            string            `json:"into,omitempty"`
	Accepts         string            `json:"accepts,omitempty"`
	After           string            `json:"after,omitempty"`
	WarnsAboveChars *int              `json:"warns_above_chars,omitempty"`
	ProjectDirs     []string          `json:"project_dirs,omitempty"`
	Reserved        []string          `json:"reserved,omitempty"`
	ReservedNotes   map[string]string `json:"reserved_notes,omitempty"`
	Expects         []string          `json:"expects,omitempty"`
	Register        *FilesRegister    `json:"register,omitempty"`
}

// EffectiveAccepts returns the slot's declared `accepts`, or the implicit shape for the reserved
// `briefing` and `skills` slot names (SC-D1, SC-D2).
func (s Slot) EffectiveAccepts() string {
	if s.Accepts != "" {
		return s.Accepts
	}
	switch s.Name {
	case string(KindBriefing):
		return AcceptsBriefing
	case string(KindSkills):
		return AcceptsSkills
	default:
		return ""
	}
}

// SlotTargets is a contribution's `to` field: either a scalar `"<agent>/<slot>"` string or a
// non-empty list of `"<agent>/<slot>"` strings (SC-D5). Marshals a single element as a scalar
// string so TOML/JSON round-trips preserve the concise form.
type SlotTargets []string

// UnmarshalJSON reads a string or a list of strings.
func (t *SlotTargets) UnmarshalJSON(data []byte) error {
	var one string
	if err := json.Unmarshal(data, &one); err == nil {
		*t = SlotTargets{one}
		return nil
	}
	var many []string
	if err := json.Unmarshal(data, &many); err != nil || many == nil {
		return fmt.Errorf("must be a slot address or a list of slot addresses")
	}
	*t = SlotTargets(many)
	return nil
}

// MarshalJSON writes a single target as a string and multiple targets as a list.
func (t SlotTargets) MarshalJSON() ([]byte, error) {
	if len(t) == 1 {
		return json.Marshal(t[0])
	}
	return json.Marshal([]string(t))
}

// ParseSlotAddress splits a `"<agent>/<slot>"` address and validates its syntax (SC-D6 arm 1).
func ParseSlotAddress(addr string) (agent, slot string, err error) {
	if addr == "" {
		return "", "", fmt.Errorf("empty slot address (expected \"<agent>/<slot>\")")
	}
	if strings.ContainsAny(addr, " \t\r\n") {
		return "", "", fmt.Errorf("slot address %q must not contain whitespace", addr)
	}
	parts := strings.Split(addr, "/")
	if len(parts) != 2 {
		return "", "", fmt.Errorf("slot address %q must be \"<agent>/<slot>\"", addr)
	}
	agent, slot = parts[0], parts[1]
	if agent == "" || slot == "" {
		return "", "", fmt.Errorf("slot address %q must have non-empty agent and slot segments", addr)
	}
	if !ValidBinName(agent) || !ValidBinName(slot) {
		return "", "", fmt.Errorf("slot address %q has invalid segment (expected bare names)", addr)
	}
	return agent, slot, nil
}

// SlotAddressProblem returns why addr is malformed as a `"<agent>/<slot>"` address, or "".
func SlotAddressProblem(addr string) string {
	_, _, err := ParseSlotAddress(addr)
	if err == nil {
		return ""
	}
	return err.Error()
}

// unknownAcceptsSkip returns the skew note for an `exposes` slot whose `accepts` names a shape
// this build does not know, or "" when there is nothing to skip (mirroring unknownViaSkip, SC-D1).
func unknownAcceptsSkip(i int, s Slot) string {
	if s.Accepts == "" || KnownAccepts(s.Accepts) {
		return ""
	}
	return fmt.Sprintf(
		"exposes[%d]: skipping unknown accepts %q for slot %q — this build does not know it, "+
			"so the slot is not rendered (version skew; a build that knows the accepts will "+
			"render it: update yolo)", i, s.Accepts, s.Name)
}

func validateSlot(label string, s Slot) []string {
	var problems []string
	if s.Name == "" {
		problems = append(problems, label+": slot needs \"name\"")
	} else if !ValidBinName(s.Name) || strings.ContainsAny(s.Name, " \t\r\n") {
		problems = append(problems, fmt.Sprintf("%s.name %q: must be a bare slot name (no \"/\", whitespace, \":\", \".\" or \"..\")", label, s.Name))
	}
	if s.Into == "" {
		problems = append(problems, label+": slot needs \"into\"")
	}
	problems = appendPathProblems(problems, label+".into", s.Into)
	problems = appendJailPathProblems(problems, label+".into", s.Into)

	reservedShape := ""
	switch s.Name {
	case string(KindBriefing):
		reservedShape = AcceptsBriefing
	case string(KindSkills):
		reservedShape = AcceptsSkills
	}

	if reservedShape != "" {
		if s.Accepts != "" {
			if !KnownAccepts(s.Accepts) {
				problems = append(problems, fmt.Sprintf(
					"%s: unknown accepts %q (%s)", label, s.Accepts, acceptsList()))
			} else if s.Accepts != reservedShape {
				problems = append(problems, fmt.Sprintf(
					"%s: reserved slot %q accepts %q, not %q — omit \"accepts\" or set it to %q",
					label, s.Name, reservedShape, s.Accepts, reservedShape))
			}
		}
	} else {
		if s.Accepts == "" {
			problems = append(problems, fmt.Sprintf(
				"%s: non-reserved slot %q needs \"accepts\" (%s)", label, s.Name, acceptsList()))
		} else if !KnownAccepts(s.Accepts) {
			problems = append(problems, fmt.Sprintf(
				"%s: unknown accepts %q (%s)", label, s.Accepts, acceptsList()))
		}
	}

	eff := s.EffectiveAccepts()
	if eff == "" && reservedShape != "" {
		eff = reservedShape
	}
	if KnownAccepts(eff) {
		if s.After != "" && eff != AcceptsBriefing {
			problems = append(problems, fmt.Sprintf(
				"%s: slot accepting %q does not take \"after\" (only %q slots take it)",
				label, eff, AcceptsBriefing))
		}
		if s.WarnsAboveChars != nil && eff != AcceptsBriefing {
			problems = append(problems, fmt.Sprintf(
				"%s: slot accepting %q does not take \"warns_above_chars\" (only %q slots take it)",
				label, eff, AcceptsBriefing))
		}
		if len(s.ProjectDirs) > 0 && eff != AcceptsSkills {
			problems = append(problems, fmt.Sprintf(
				"%s: slot accepting %q does not take \"project_dirs\" (only %q slots take it)",
				label, eff, AcceptsSkills))
		}
		if len(s.Reserved) > 0 && eff != AcceptsSkills {
			problems = append(problems, fmt.Sprintf(
				"%s: slot accepting %q does not take \"reserved\" (only %q slots take it)",
				label, eff, AcceptsSkills))
		}
		if len(s.ReservedNotes) > 0 && eff != AcceptsSkills {
			problems = append(problems, fmt.Sprintf(
				"%s: slot accepting %q does not take \"reserved_notes\" (only %q slots take it)",
				label, eff, AcceptsSkills))
		}
		if s.Register != nil && eff != AcceptsTree {
			problems = append(problems, fmt.Sprintf(
				"%s: slot accepting %q does not take \"register\" (only %q slots take it)",
				label, eff, AcceptsTree))
		}
		if len(s.Expects) > 0 && eff != AcceptsTree {
			problems = append(problems, fmt.Sprintf(
				"%s: slot accepting %q does not take \"expects\" (only %q slots take it)",
				label, eff, AcceptsTree))
		}
	}

	if s.WarnsAboveChars != nil && (eff == AcceptsBriefing || eff == "") {
		problems = append(problems, warnsAboveCharsValueProblem(label, s.WarnsAboveChars)...)
	}
	if len(s.ProjectDirs) > 0 && (eff == AcceptsSkills || eff == "") {
		problems = append(problems, projectDirsListProblems(label, s.ProjectDirs)...)
	}
	if (len(s.Reserved) > 0 || len(s.ReservedNotes) > 0) && (eff == AcceptsSkills || eff == "") {
		problems = append(problems, reservedProblems(label, s.Reserved, s.ReservedNotes)...)
	}
	if (s.Register != nil || len(s.Expects) > 0) && (eff == AcceptsTree || eff == "") {
		problems = append(problems, filesRegisterAndExpectsProblems(label, s.Register, s.Expects)...)
	}
	return problems
}

func (m *Manifest) validateAgent() []string {
	return binProblem(nil, "agent", m.Agent)
}

// validateExposes runs strict/authoring validation on `exposes`:
//   - SC-D3: `exposes` on a pack without `agent` is refused
//   - SC-D7: duplicate slot `name` per pack is refused
//   - SC-D4: declaring the same slot in both `exposes` and legacy `{agent, into}` is refused
//   - per-slot validation (`validateSlot`)
func (m *Manifest) validateExposes() []string {
	var problems []string
	if len(m.Exposes) > 0 && m.Agent == "" {
		problems = append(problems, "exposes: pack declares \"exposes\" slots without a top-level \"agent\" — declare `agent = \"<bin>\"` so the slots can be addressed")
	}
	seen := map[string]int{}
	for i, s := range m.Exposes {
		label := fmt.Sprintf("exposes[%d]", i)
		problems = append(problems, validateSlot(label, s)...)
		if s.Name != "" {
			if first, dup := seen[s.Name]; dup {
				problems = append(problems, fmt.Sprintf(
					"%s: duplicate slot name %q (first declared at exposes[%d])", label, s.Name, first))
			} else {
				seen[s.Name] = i
			}
		}
	}
	for i, c := range m.Contributes {
		if slot, shadowed := m.legacySlotShadowed(c); shadowed {
			problems = append(problems, fmt.Sprintf(
				"contributes[%d]: legacy %s destination for agent %q duplicates exposes slot %q — remove the legacy destination and keep [[exposes]]",
				i, c.Kind, c.Agent, slot.Name))
		}
	}
	return problems
}

// legacySlotShadowed reports whether a legacy `{agent, into}` contribution c is shadowed by an
// `exposes` slot on m (for the same agent identity).
func (m *Manifest) legacySlotShadowed(c Contribution) (Slot, bool) {
	if c.Agent == "" || m.Agent == "" || c.Agent != m.Agent {
		return Slot{}, false
	}
	for _, s := range m.Exposes {
		eff := s.EffectiveAccepts()
		switch c.Kind {
		case KindBriefing:
			if s.Name == string(KindBriefing) || (eff == AcceptsBriefing && s.Into == c.Into && c.Into != "") {
				return s, true
			}
		case KindSkills:
			if s.Name == string(KindSkills) || (eff == AcceptsSkills && s.Into == c.Into && c.Into != "") {
				return s, true
			}
		case KindFiles:
			if eff == AcceptsTree && (s.Into == c.Into && c.Into != "" || s.Name == string(KindFiles)) {
				return s, true
			}
		}
	}
	return Slot{}, false
}

// Slots returns the unified slot view for this manifest: all `Exposes` entries (with `Agent` and
// `Accepts` normalized) plus any unshadowed legacy `{agent, into}` destinations.
func (m *Manifest) Slots() []Slot {
	out := make([]Slot, 0, len(m.Exposes))
	for _, s := range m.Exposes {
		s.Agent = m.Agent
		if eff := s.EffectiveAccepts(); eff != "" {
			s.Accepts = eff
		}
		out = append(out, s)
	}
	for _, c := range m.Contributions() {
		if c.Agent == "" {
			continue
		}
		if _, shadowed := m.legacySlotShadowed(c); shadowed {
			continue
		}
		switch c.Kind {
		case KindBriefing:
			out = append(out, Slot{
				Agent:           c.Agent,
				Name:            string(KindBriefing),
				Into:            c.Into,
				Accepts:         AcceptsBriefing,
				After:           c.After,
				WarnsAboveChars: c.WarnsAboveChars,
			})
		case KindSkills:
			out = append(out, Slot{
				Agent:         c.Agent,
				Name:          string(KindSkills),
				Into:          c.Into,
				Accepts:       AcceptsSkills,
				ProjectDirs:   c.ProjectDirs,
				Reserved:      c.Reserved,
				ReservedNotes: c.ReservedNotes,
			})
		case KindFiles:
			out = append(out, Slot{
				Agent:    c.Agent,
				Name:     string(KindFiles),
				Into:     c.Into,
				Accepts:  AcceptsTree,
				Expects:  c.Expects,
				Register: c.Register,
			})
		}
	}
	return out
}

func reservedProblems(label string, reserved []string, notes map[string]string) []string {
	var problems []string
	for name, note := range notes {
		found := false
		for _, r := range reserved {
			found = found || r == name
		}
		switch {
		case !found:
			problems = append(problems, fmt.Sprintf(
				"%s: \"reserved_notes\" names %q, which is not in \"reserved\" — a note describes "+
					"a fenced child, so it would describe nothing", label, name))
		case strings.TrimSpace(note) == "" || strings.ContainsAny(note, "\r\n"):
			problems = append(problems, fmt.Sprintf(
				"%s: \"reserved_notes\" entry %q must be one non-empty line — it is printed "+
					"inside a single report line", label, name))
		}
	}
	for _, r := range reserved {
		// A reserved entry is matched against a single directory ENTRY name, so anything
		// carrying path structure could never match and would read as protection that is not
		// there — the worst failure available for a fence.
		if r == "" || r == "." || r == ".." || strings.ContainsAny(r, `/\`) {
			problems = append(problems, fmt.Sprintf(
				"%s: \"reserved\" entry %q must be a bare child name — it is compared against "+
					"one directory entry, so a path could never match and the fence would "+
					"silently protect nothing", label, r))
		}
	}
	return problems
}

func deduplicateSlotTargets(to SlotTargets) SlotTargets {
	if len(to) <= 1 {
		return to
	}
	seen := make(map[string]bool, len(to))
	out := make(SlotTargets, 0, len(to))
	for _, addr := range to {
		if seen[addr] {
			continue
		}
		seen[addr] = true
		out = append(out, addr)
	}
	return out
}
