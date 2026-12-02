package packmigrate

// slotspelling.go is `yolo pack migrate` on a pack.toml that still writes legacy destination
// entries (`[[briefing]]`/`[[skills]]`/`[[files]]` with `agent` + `into`) or legacy audience
// selectors (`agents = [...]`) (docs/design/slots-and-contributions.md SC-D4):
//
//   - Legacy `{agent, into}` destinations become `[[exposes]]` entries (with `name = "briefing"`,
//     `"skills"`, or `"files"` + `accepts = "tree"`), and the destination's `agent` lifts to a
//     single top-level `agent = "<agent>"` declaration (OQ-D5).
//   - Legacy `agents = [...]` selectors on `[[briefing]]`, `[[skills]]`, and `[[files]]` become
//     `to = "<agent>/<slot>"` (or `to = [...]` when more than one agent is named, SC-D5).
//
// Like providerspelling.go, this is a text rewrite over byte spans (configdoc's TOML index), so
// comments and untouched lines stay where they were, and it PROVES SEMANTIC PARITY OR WRITES
// NOTHING.

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/configdoc"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

// SlotSpellingRewrite is the result of rewriting a pack.toml's legacy slot destinations and
// audience selectors to pack-scope `agent`, `[[exposes]]`, and `to`.
type SlotSpellingRewrite struct {
	Manifest   []byte
	Exposes    int // legacy {agent, into} destinations moved to [[exposes]]
	Addressed  int // legacy `agents = [...]` entries rewritten to `to`
	LiftedName string
}

// hasLegacySlotSpellings reports whether m contains any legacy `{agent, into}` destination or
// legacy `agents` audience selector that `yolo pack migrate` rewrites.
func hasLegacySlotSpellings(m *packdecl.Manifest) bool {
	if m == nil {
		return false
	}
	for _, c := range m.Contributes {
		switch c.Kind {
		case packdecl.KindBriefing, packdecl.KindSkills, packdecl.KindFiles:
			if (c.Agent != "" && c.Into != "") || len(c.Agents) > 0 {
				return true
			}
		}
	}
	return false
}

// slotSpellingsPending reports whether the pack.toml at dir still writes legacy slot destinations
// or `agents` audience selectors.
func slotSpellingsPending(dir string) ([]byte, bool) {
	data, err := os.ReadFile(filepath.Join(dir, packdecl.ManifestTOMLName))
	if err != nil {
		return nil, false
	}
	m, problems := packdecl.DecodeTOML(data)
	if len(problems) != 0 || m == nil {
		return nil, false
	}
	return data, hasLegacySlotSpellings(m)
}

// slotTargetForLegacyAgent maps a legacy `(kind, agent)` audience pair to its `<agent>/<slot>`
// address. Reserved kinds (`briefing`, `skills`) always use their kind name (SC-D2); for `files`,
// `pi` targets its shipped `packages` slot and other agents target `<agent>/files`.
func slotTargetForLegacyAgent(kind packdecl.Kind, agent string) string {
	switch kind {
	case packdecl.KindBriefing:
		return agent + "/briefing"
	case packdecl.KindSkills:
		return agent + "/skills"
	case packdecl.KindFiles:
		if agent == "pi" {
			return "pi/packages"
		}
		return agent + "/files"
	default:
		return agent + "/" + string(kind)
	}
}

// RewriteSlotSpellings rewrites legacy `{agent, into}` destinations and `agents = [...]`
// selectors in a pack.toml to pack-scope `agent`, `[[exposes]]`, and `to`. Returns nil with a
// nil error when data has no legacy slot spellings.
func RewriteSlotSpellings(data []byte) (*SlotSpellingRewrite, error) {
	base, problems := packdecl.DecodeTOML(data)
	if len(problems) != 0 || base == nil {
		return nil, fmt.Errorf("does not read cleanly, so it cannot be proven equal after migration:\n  %s", strings.Join(problems, "\n  "))
	}
	if !hasLegacySlotSpellings(base) {
		return nil, nil
	}
	doc, err := configdoc.Parse(data, configdoc.TOML)
	if err != nil {
		return nil, err
	}

	// Collect any distinct destination agent identity to lift to top-level `agent`.
	packAgent := base.Agent
	lifted := ""
	for _, c := range base.Contributes {
		switch c.Kind {
		case packdecl.KindBriefing, packdecl.KindSkills, packdecl.KindFiles:
			if c.Agent != "" && c.Into != "" {
				if packAgent == "" {
					packAgent = c.Agent
					lifted = c.Agent
				} else if packAgent != c.Agent {
					return nil, fmt.Errorf("destinations declare two different agents (%q and %q); "+
						"pack-scope `agent` accepts at most one agent per pack (OQ-D5) — split into two packs",
						packAgent, c.Agent)
				}
			}
		}
	}

	var edits []textEdit
	if lifted != "" {
		insertAt := 0
		if name, ok, _ := doc.Index.Member(kstep("name")); ok {
			insertAt = lineStartAt(data, name.Start)
		}
		edits = append(edits, textEdit{insertAt, insertAt, "agent = " + strconv.Quote(lifted) + "\n"})
	}

	exposesCount := 0
	addressedCount := 0
	for _, kind := range []packdecl.Kind{packdecl.KindBriefing, packdecl.KindSkills, packdecl.KindFiles} {
		groupKey := string(kind)
		raw, ok := doc.Values.Get(groupKey)
		if !ok {
			continue
		}
		items, ok := raw.([]any)
		if !ok {
			continue
		}
		for k, item := range items {
			fields, ok := item.(*jsonx.OrderedMap)
			if !ok {
				continue
			}
			agentVal, _ := fields.Get("agent")
			agentStr, _ := agentVal.(string)
			intoVal, _ := fields.Get("into")
			intoStr, _ := intoVal.(string)
			agentsVal, hasAgents := fields.Get("agents")

			if agentStr != "" && intoStr != "" {
				span, ok, _ := doc.Index.Item(kstep(groupKey), kelem(k))
				if !ok {
					return nil, fmt.Errorf("cannot locate [[%s]] number %d", groupKey, k+1)
				}
				headerEnd := lineAfter(data, span.Start)
				var header strings.Builder
				header.WriteString("[[exposes]]\n")
				fmt.Fprintf(&header, "name = %s\n", strconv.Quote(string(kind)))
				if kind == packdecl.KindFiles {
					fmt.Fprintf(&header, "accepts = %s\n", strconv.Quote(packdecl.AcceptsTree))
				}
				edits = append(edits, textEdit{span.Start, headerEnd, header.String()})
				if agentSpan, has, _ := doc.Index.Member(kstep(groupKey), kelem(k), kstep("agent")); has {
					edits = append(edits, textEdit{lineStartAt(data, agentSpan.Start), lineAfter(data, agentSpan.End), ""})
				}
				exposesCount++
				continue
			}

			if hasAgents {
				rawList, ok := agentsVal.([]any)
				if !ok || len(rawList) == 0 {
					continue
				}
				targets := make([]string, 0, len(rawList))
				for _, elem := range rawList {
					s, ok := elem.(string)
					if !ok || s == "" {
						continue
					}
					targets = append(targets, slotTargetForLegacyAgent(kind, s))
				}
				if len(targets) == 0 {
					continue
				}
				agentsSpan, has, _ := doc.Index.Member(kstep(groupKey), kelem(k), kstep("agents"))
				if !has {
					return nil, fmt.Errorf("cannot locate agents on [[%s]] number %d", groupKey, k+1)
				}
				edits = append(edits, textEdit{agentsSpan.Start, agentsSpan.End, "to = " + tomlNames(targets)})
				addressedCount++
			}
		}
	}

	out, err := applyEdits(data, edits)
	if err != nil {
		return nil, err
	}
	out = []byte(strings.TrimRight(string(out), "\n") + "\n")

	got, problems := packdecl.DecodeTOML(out)
	if len(problems) != 0 || got == nil {
		return nil, fmt.Errorf("the rewritten pack.toml does not read back:\n  %s", strings.Join(problems, "\n  "))
	}
	if hasLegacySlotSpellings(got) {
		return nil, fmt.Errorf("the rewritten pack.toml still carries legacy slot or audience spellings")
	}
	if diffs := slotMigrationDifferences(base, got); len(diffs) != 0 {
		return nil, fmt.Errorf("the rewritten pack.toml would change what the pack declares:\n  %s", strings.Join(diffs, "\n  "))
	}

	return &SlotSpellingRewrite{
		Manifest:   out,
		Exposes:    exposesCount,
		Addressed:  addressedCount,
		LiftedName: lifted,
	}, nil
}

// slotMigrationDifferences verifies that migrating legacy `{agent, into}` and `agents` to
// pack-scope `agent`, `[[exposes]]`, and `to` preserves the pack's slots and contributions.
func slotMigrationDifferences(old, got *packdecl.Manifest) []string {
	var diffs []string
	oldSlots := old.Slots()
	gotSlots := got.Slots()
	if !reflect.DeepEqual(oldSlots, gotSlots) {
		diffs = append(diffs, fmt.Sprintf("slots differ: %+v vs %+v", oldSlots, gotSlots))
	}
	// Compare non-destination contributions: every legacy destination became a Slot above, and
	// every legacy `agents` list became its mapped `to` list.
	var wantContribs []packdecl.Contribution
	for _, c := range old.Contributes {
		if (c.Kind == packdecl.KindBriefing || c.Kind == packdecl.KindSkills || c.Kind == packdecl.KindFiles) &&
			c.Agent != "" && c.Into != "" {
			continue
		}
		if (c.Kind == packdecl.KindBriefing || c.Kind == packdecl.KindSkills || c.Kind == packdecl.KindFiles) &&
			len(c.Agents) > 0 {
			targets := make(packdecl.SlotTargets, 0, len(c.Agents))
			for _, a := range c.Agents {
				targets = append(targets, slotTargetForLegacyAgent(c.Kind, a))
			}
			c.Agents = nil
			c.To = targets
		}
		wantContribs = append(wantContribs, c)
	}
	if len(wantContribs) != len(got.Contributes) {
		return append(diffs, fmt.Sprintf("contribution count %d vs %d", len(wantContribs), len(got.Contributes)))
	}
	for i := range wantContribs {
		ca, err := canonicalContribution(wantContribs[i])
		if err != nil {
			return append(diffs, err.Error())
		}
		cb, err := canonicalContribution(got.Contributes[i])
		if err != nil {
			return append(diffs, err.Error())
		}
		if !reflect.DeepEqual(ca, cb) {
			diffs = append(diffs, fmt.Sprintf("contribution %d (%s): %s vs %s", i, wantContribs[i].Kind, compact(ca), compact(cb)))
		}
	}
	return diffs
}

// planSlotSpellings is the migration of a pack.toml still writing legacy `{agent, into}`
// destinations or `agents = [...]` selectors: the rewrite, in place, plus any loophole module
// still on manifest.jsonc.
func planSlotSpellings(dir string, data []byte) (*Migration, error) {
	rewrite, err := RewriteSlotSpellings(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %s: %w", dir, packdecl.ManifestTOMLName, err)
	}
	if rewrite == nil {
		return planLoopholesOnly(dir)
	}
	pack, problems := packload.LoadDir(dir, "")
	if len(problems) != 0 || pack == nil {
		return nil, fmt.Errorf("%s: the pack does not load:\n  %s\nFix those, check with `yolo pack lint %s`, then migrate", dir, strings.Join(problems, "\n  "), dir)
	}
	m := &Migration{
		Dir:         dir,
		Legacy:      packdecl.ManifestTOMLName,
		Manifest:    rewrite.Manifest,
		legacyBytes: data,
		inPlace:     true,
	}
	var err2 error
	if m.delivery, err2 = Delivery(pack); err2 != nil {
		return nil, fmt.Errorf("%s: reading what the pack delivers: %w", dir, err2)
	}
	if m.Loopholes, err2 = planLoopholes(dir, pack.Decl.LoopholeSources()); err2 != nil {
		return nil, err2
	}
	return m, nil
}
