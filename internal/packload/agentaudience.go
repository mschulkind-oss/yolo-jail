package packload

// agentaudience.go answers FS-D6 (docs/reference/pack-system.md#FS-D6): an
// `agents` selector naming an agent no SELECTED pack provides is SKIPPED — the contribution
// delivers nothing for that name and the launch runs. It used to be the P3 refusal; the
// maintainer ruled it out on 2026-10-31: "There's no way to know what packs could be selected.
// The premise is false. We just need to skip by default. There's no way to warn about the typo.
// You can't have both."
//
// # The one question this file answers, and the one it does not
//
//   - IS THE NAME IN THE SELECTED VOCABULARY? "Does any selected pack claim an agent called
//     `agy`?" Decidable from the claim set alone. When the answer is no, the content addressed to
//     that name is SKIPPED and the skip is disclosed — this file. A misspelling and a real agent
//     the user did not select read the same way, because yolo cannot tell them apart: a name
//     outside the selection may belong to a pack yolo has never seen.
//   - DID THE NAME REACH A DESTINATION OF THIS KIND? "The pack that owns `claude` is here, but
//     does it declare a `skills` destination carrying `agent: claude`?" That is R1's question —
//     REPORTED, through Destinations.Addressed/Orphaned, where the remedy is a line in the owning
//     pack. It is asked only of names in the vocabulary; a skipped name is not reported twice.

import (
	"fmt"
	"sort"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
)

// AudienceSkip is one (pack, kind, agent) whose content is not delivered because no selected
// pack provides the agent (FS-D6).
type AudienceSkip struct {
	Pack  string        // the addressing pack
	Kind  packdecl.Kind // the contribution kind (briefing, skills, files)
	Agent string        // the agent as the manifest wrote it
	// Provider is the pack yolo SHIPS that provides Agent, or "" when none does. Read for
	// advice only: it reserves nothing and refuses nothing (docs/reference/pack-system.md#FS-D8).
	Provider string
}

// Line is the disclosure: what was skipped and why. `yolo check` prints it as a [SKIP] row and
// the launch and `yolo host apply` print it beside their pack lines.
func (s AudienceSkip) Line() string {
	return fmt.Sprintf("pack %s: yolo skipped its %s for %s, because no selected pack installs %s",
		s.Pack, s.Kind, s.Agent, s.Agent)
}

// NextStep is the step that makes the content apply, or "" when yolo cannot name one: only a
// pack yolo ships is known to provide a name, and any other name — a misspelling included —
// stands alone, as written.
func (s AudienceSkip) NextStep() string {
	if s.Provider == "" {
		return ""
	}
	return "If you want it here:  yolo pack add " + s.Provider
}

// AudienceKnown reports whether any name in `agents` is in `vocab` (AgentNames of the selected
// set, as a set). A contribution none of whose names is known was skipped whole, so the R1
// reports ask it before calling an addressed contribution unmatched.
func AudienceKnown(agents []string, vocab map[string]bool) bool {
	for _, a := range agents {
		if vocab[a] {
			return true
		}
	}
	return false
}

// AgentVocabulary is AgentNames as a set.
func AgentVocabulary(packs []*Pack) map[string]bool {
	out := map[string]bool{}
	for _, n := range AgentNames(packs) {
		out[n] = true
	}
	return out
}

// AgentAudienceSkips returns every `agents` name in `selected` that no selected pack provides,
// one per (pack, kind, name), in a deterministic order. `shipped` is the set yolo ships
// (packload.Embedded() at every caller), read only to name a provider in the next step.
//
// EMPTY MEANS EVERY ADDRESSED NAME IS HERE. Every caller DISCLOSES each skip — the launch in its
// pack lines, `yolo host apply` in its report, `yolo check` as a [SKIP] row — and none refuses.
func AgentAudienceSkips(selected, shipped []*Pack) []AudienceSkip {
	known := AgentVocabulary(selected)
	providers, _ := agentNameClaims(shipped)
	type key struct {
		pack  string
		kind  packdecl.Kind
		agent string
	}
	var found []key
	for _, p := range selected {
		if p == nil || p.Decl == nil {
			continue
		}
		// Over EVERY contribution rather than a kind list: validateContribution refuses `agents`
		// on anything but `briefing`, `skills` and `files`, so a kind added tomorrow inherits
		// the refusal there, and this reader stays total.
		for _, c := range p.Decl.Contributions() {
			for _, a := range c.Agents {
				if a == "" || known[a] {
					// Empty is the validator's problem (validateContribution: "empty agent name").
					continue
				}
				found = append(found, key{p.Name, c.Kind, a})
			}
			for _, addr := range c.To {
				agent, _, err := packdecl.ParseSlotAddress(addr)
				if err != nil || known[agent] {
					continue
				}
				found = append(found, key{p.Name, c.Kind, agent})
			}
		}
	}
	sort.SliceStable(found, func(i, j int) bool {
		if found[i].pack != found[j].pack {
			return found[i].pack < found[j].pack
		}
		if found[i].kind != found[j].kind {
			return found[i].kind < found[j].kind
		}
		return found[i].agent < found[j].agent
	})
	var out []AudienceSkip
	seen := map[key]bool{}
	for _, f := range found {
		if seen[f] {
			continue // one line per skip, even if the manifest repeats it
		}
		seen[f] = true
		s := AudienceSkip{Pack: f.pack, Kind: f.kind, Agent: f.agent}
		if claims := providers[f.agent]; len(claims) > 0 {
			s.Provider = claims[0].pack
		}
		out = append(out, s)
	}
	return out
}

// MissingSlotNotice is SC-D6 arm 3: a `to = "<agent>/<slot>"` contribution where a selected
// pack provides `<agent>`, but exposes no slot named `<slot>`. Reported non-fatally at launch
// pre-flight, `yolo host apply`, and `yolo check`, naming `<agent>`'s exposed slots.
type MissingSlotNotice struct {
	Pack         string
	Kind         packdecl.Kind
	Target       string
	Agent        string
	Slot         string
	ExposedSlots []string
}

// Line returns the non-fatal report line for a missing slot, naming the exposed slots.
func (m MissingSlotNotice) Line() string {
	exposed := "none"
	if len(m.ExposedSlots) > 0 {
		exposed = strings.Join(m.ExposedSlots, ", ")
	}
	return fmt.Sprintf("pack %s: yolo skipped its %s for %q, because %s has no %q slot (its slots: %s)",
		m.Pack, m.Kind, m.Target, m.Agent, m.Slot, exposed)
}

// SlotAcceptsMismatch is SC-D6 arm 4: a `to = "<agent>/<slot>"` contribution where `<agent>`
// exposes `<slot>`, but the slot's `accepts` shape rejects the contribution's kind. Fatal at
// launch pre-flight, `yolo host apply`, and `yolo check` (and at `yolo pack lint` when the
// same pack owns the slot).
type SlotAcceptsMismatch struct {
	Pack        string
	Owner       string
	Kind        packdecl.Kind
	Target      string
	Slot        string
	Accepts     string
	WantAccepts string
}

// Message returns the fatal error message naming the slot, what it accepts, and the kind sent.
func (e SlotAcceptsMismatch) Message() string {
	return fmt.Sprintf("pack %s: its %s entry for %q cannot go in slot %q, which accepts %q and not %q (this entry produces %q)",
		e.Pack, e.Kind, e.Target, e.Slot, e.Accepts, e.Kind, e.WantAccepts)
}

// SlotTargetDiagnostics holds the SC-D6 arm 3 (non-fatal missing slot) and arm 4 (fatal
// incompatible `accepts`) findings for a pack set. Arm 1 (malformed `to`) is caught at strict
// load, and arm 2 (unknown `<agent>`) by AgentAudienceSkips.
type SlotTargetDiagnostics struct {
	MissingSlots      []MissingSlotNotice
	AcceptsMismatches []SlotAcceptsMismatch
}

// CheckSlotTargets evaluates every `to = "<agent>/<slot>"` contribution in `packs` against
// the slots exposed by `packs`, returning non-fatal missing-slot notices (SC-D6 arm 3) and
// fatal incompatible-accepts errors (SC-D6 arm 4).
func CheckSlotTargets(packs []*Pack) SlotTargetDiagnostics {
	vocab := AgentVocabulary(packs)
	type ownedSlot struct {
		owner string
		slot  packdecl.Slot
	}
	slotsByAgent := map[string]map[string]ownedSlot{}
	exposedNames := map[string][]string{}
	for _, p := range packs {
		if p == nil || p.Decl == nil {
			continue
		}
		for _, s := range p.Decl.Slots() {
			if s.Agent == "" || s.Name == "" {
				continue
			}
			if slotsByAgent[s.Agent] == nil {
				slotsByAgent[s.Agent] = map[string]ownedSlot{}
			}
			if _, exists := slotsByAgent[s.Agent][s.Name]; !exists {
				slotsByAgent[s.Agent][s.Name] = ownedSlot{owner: p.Name, slot: s}
				exposedNames[s.Agent] = append(exposedNames[s.Agent], s.Name)
			}
		}
	}
	for agent := range exposedNames {
		sort.Strings(exposedNames[agent])
	}

	var diag SlotTargetDiagnostics
	seenMissing := map[string]bool{}
	seenMismatch := map[string]bool{}
	for _, p := range packs {
		if p == nil || p.Decl == nil {
			continue
		}
		for _, c := range p.Decl.Contributions() {
			for _, addr := range c.To {
				agent, slotName, err := packdecl.ParseSlotAddress(addr)
				if err != nil {
					continue // SC-D6 arm 1: fatal at strict load
				}
				if !vocab[agent] {
					continue // SC-D6 arm 2: skipped and disclosed by AgentAudienceSkips
				}
				owned, ok := slotsByAgent[agent][slotName]
				if !ok {
					key := p.Name + "\x00" + string(c.Kind) + "\x00" + addr
					if !seenMissing[key] {
						seenMissing[key] = true
						diag.MissingSlots = append(diag.MissingSlots, MissingSlotNotice{
							Pack:         p.Name,
							Kind:         c.Kind,
							Target:       addr,
							Agent:        agent,
							Slot:         slotName,
							ExposedSlots: append([]string(nil), exposedNames[agent]...),
						})
					}
					continue
				}
				eff := owned.slot.EffectiveAccepts()
				if !packdecl.KindMatchesAccepts(c.Kind, eff) {
					key := p.Name + "\x00" + string(c.Kind) + "\x00" + addr
					if !seenMismatch[key] {
						seenMismatch[key] = true
						diag.AcceptsMismatches = append(diag.AcceptsMismatches, SlotAcceptsMismatch{
							Pack:        p.Name,
							Owner:       owned.owner,
							Kind:        c.Kind,
							Target:      addr,
							Slot:        slotName,
							Accepts:     eff,
							WantAccepts: packdecl.KindAccepts(c.Kind),
						})
					}
				}
			}
		}
	}
	return diag
}
