package packdecl

import (
	"reflect"
	"strings"
	"testing"
)

func TestExposesAndToDecodeRoundTripTOMLAndJSON(t *testing.T) {
	tomlInput := `
name = "pi"
agent = "pi"

[[exposes]]
name = "briefing"
into = ".pi/agent/AGENTS.md"
after = "host:.pi/agent/AGENTS.md"
warns_above_chars = 12000

[[exposes]]
name = "skills"
into = ".pi/agent/skills"
project_dirs = [".pi/skills", ".agents/skills"]
reserved = ["synced"]
reserved_notes = { synced = "managed by pi" }

[[exposes]]
name = "extensions"
into = ".pi/yolo-packages"
accepts = "tree"
expects = ["package.json"]
register = { surface = "pi/settings", path = "/packages", entry = "~/{landing}" }

[[exposes]]
name = "themes"
into = ".pi/agent/themes"
accepts = "tree"

[[briefing]]
to = ["pi/briefing", "claude/briefing"]
from = "briefing/shared.md"

[[files]]
to = "pi/extensions"
from = "pi-ext"
`

	m, probs := DecodeTOML([]byte(tomlInput))
	if len(probs) > 0 {
		t.Fatalf("DecodeTOML unexpected problems: %v", probs)
	}
	if m.Agent != "pi" {
		t.Fatalf("Agent = %q, want %q", m.Agent, "pi")
	}
	if len(m.Exposes) != 4 {
		t.Fatalf("len(Exposes) = %d, want 4", len(m.Exposes))
	}
	if m.Exposes[0].WarnsAboveChars == nil || *m.Exposes[0].WarnsAboveChars != 12000 {
		t.Fatalf("Exposes[0].WarnsAboveChars = %v, want 12000", m.Exposes[0].WarnsAboveChars)
	}
	if m.Exposes[0].After != "host:.pi/agent/AGENTS.md" {
		t.Fatalf("Exposes[0].After = %q", m.Exposes[0].After)
	}
	if !reflect.DeepEqual(m.Exposes[1].ProjectDirs, []string{".pi/skills", ".agents/skills"}) {
		t.Fatalf("Exposes[1].ProjectDirs = %v", m.Exposes[1].ProjectDirs)
	}
	if !reflect.DeepEqual(m.Exposes[1].Reserved, []string{"synced"}) {
		t.Fatalf("Exposes[1].Reserved = %v", m.Exposes[1].Reserved)
	}
	if m.Exposes[1].ReservedNotes["synced"] != "managed by pi" {
		t.Fatalf("Exposes[1].ReservedNotes = %v", m.Exposes[1].ReservedNotes)
	}
	if m.Exposes[2].Register == nil || m.Exposes[2].Register.Surface != "pi/settings" {
		t.Fatalf("Exposes[2].Register = %+v", m.Exposes[2].Register)
	}
	if !reflect.DeepEqual(m.Exposes[2].Expects, []string{"package.json"}) {
		t.Fatalf("Exposes[2].Expects = %v", m.Exposes[2].Expects)
	}
	if !reflect.DeepEqual(m.Contributes[0].To, SlotTargets{"pi/briefing", "claude/briefing"}) {
		t.Fatalf("Contributes[0].To = %v", m.Contributes[0].To)
	}
	if !reflect.DeepEqual(m.Contributes[1].To, SlotTargets{"pi/extensions"}) {
		t.Fatalf("Contributes[1].To = %v", m.Contributes[1].To)
	}

	encoded, err := EncodeTOML(m)
	if err != nil {
		t.Fatalf("EncodeTOML: %v", err)
	}
	if !strings.Contains(string(encoded), "[[exposes]]") {
		t.Fatalf("EncodeTOML output missing [[exposes]]:\n%s", string(encoded))
	}
	if !strings.Contains(string(encoded), `to = "pi/extensions"`) {
		t.Fatalf("EncodeTOML output should encode single `to` as scalar:\n%s", string(encoded))
	}

	roundTripped, probs := DecodeTOML(encoded)
	if len(probs) > 0 {
		t.Fatalf("round-trip DecodeTOML problems: %v\nencoded:\n%s", probs, string(encoded))
	}
	if roundTripped.Agent != m.Agent || len(roundTripped.Exposes) != len(m.Exposes) {
		t.Fatalf("round-trip mismatch: got agent=%q exposes=%d", roundTripped.Agent, len(roundTripped.Exposes))
	}
	if !reflect.DeepEqual(roundTripped.Exposes, m.Exposes) {
		t.Fatalf("round-trip Exposes mismatch:\ngot:  %+v\nwant: %+v", roundTripped.Exposes, m.Exposes)
	}
	if !reflect.DeepEqual(roundTripped.Contributes[0].To, m.Contributes[0].To) ||
		!reflect.DeepEqual(roundTripped.Contributes[1].To, m.Contributes[1].To) {
		t.Fatalf("round-trip To mismatch")
	}

	jsonInput := `{
		"name": "pi",
		"agent": "pi",
		"exposes": [
			{"name": "briefing", "into": ".pi/agent/AGENTS.md", "warns_above_chars": 12000},
			{"name": "extensions", "into": ".pi/yolo-packages", "accepts": "tree", "expects": ["package.json"], "register": {"surface": "pi/settings", "path": "/packages"}}
		],
		"contributes": [
			{"kind": "briefing", "to": ["pi/briefing", "claude/briefing"], "from": "briefing/shared.md"},
			{"kind": "files", "to": "pi/extensions", "from": "pi-ext"}
		]
	}`
	jm, jprobs := Decode([]byte(jsonInput))
	if len(jprobs) > 0 {
		t.Fatalf("JSON Decode unexpected problems: %v", jprobs)
	}
	if jm.Agent != "pi" || len(jm.Exposes) != 2 {
		t.Fatalf("JSON Decode mismatch: agent=%q exposes=%d", jm.Agent, len(jm.Exposes))
	}
	if !reflect.DeepEqual(jm.Contributes[0].To, SlotTargets{"pi/briefing", "claude/briefing"}) {
		t.Fatalf("JSON Contributes[0].To = %v", jm.Contributes[0].To)
	}
	if !reflect.DeepEqual(jm.Contributes[1].To, SlotTargets{"pi/extensions"}) {
		t.Fatalf("JSON Contributes[1].To = %v", jm.Contributes[1].To)
	}
}

func TestSlotStrictValidationSCD1ThroughSCD7(t *testing.T) {
	cases := []struct {
		name     string
		toml     string
		wantSub  string
		wantPass bool
	}{
		{
			name: "SCD1_reserved_briefing_accepts_omitted_ok",
			toml: `agent = "pi"
[[exposes]]
name = "briefing"
into = ".pi/AGENTS.md"`,
			wantPass: true,
		},
		{
			name: "SCD1_reserved_briefing_explicit_matching_accepts_ok",
			toml: `agent = "pi"
[[exposes]]
name = "briefing"
into = ".pi/AGENTS.md"
accepts = "briefing"`,
			wantPass: true,
		},
		{
			name: "SCD1_reserved_briefing_mismatched_accepts_refused",
			toml: `agent = "pi"
[[exposes]]
name = "briefing"
into = ".pi/AGENTS.md"
accepts = "tree"`,
			wantSub: `reserved slot "briefing" accepts "briefing", not "tree"`,
		},
		{
			name: "SCD1_non_reserved_requires_accepts",
			toml: `agent = "pi"
[[exposes]]
name = "extensions"
into = ".pi/ext"`,
			wantSub: `non-reserved slot "extensions" needs "accepts"`,
		},
		{
			name: "SCD1_unknown_accepts_refused",
			toml: `agent = "pi"
[[exposes]]
name = "extensions"
into = ".pi/ext"
accepts = "json"`,
			wantSub: `unknown accepts "json"`,
		},
		{
			name: "SCD3_exposes_without_agent_refused",
			toml: `[[exposes]]
name = "extensions"
into = ".pi/ext"
accepts = "tree"`,
			wantSub: `without a top-level "agent"`,
		},
		{
			name: "SCD4_legacy_user_pack_still_accepted",
			toml: `[[briefing]]
agent = "custom"
into = ".custom/BRIEFING.md"
[[skills]]
agents = ["custom"]
from = "skills"`,
			wantPass: true,
		},
		{
			name: "SCD4_same_slot_in_exposes_and_legacy_refused",
			toml: `agent = "pi"
[[exposes]]
name = "briefing"
into = ".pi/AGENTS.md"
[[briefing]]
agent = "pi"
into = ".pi/AGENTS.md"`,
			wantSub: `duplicates exposes slot "briefing"`,
		},
		{
			name: "SCD4_same_tree_slot_in_exposes_and_legacy_files_refused",
			toml: `agent = "pi"
[[exposes]]
name = "extensions"
into = ".pi/yolo-packages"
accepts = "tree"
[[files]]
agent = "pi"
into = ".pi/yolo-packages"`,
			wantSub: `duplicates exposes slot "extensions"`,
		},
		{
			name: "SCD5_malformed_to_missing_slash",
			toml: `[[briefing]]
to = "pi"
from = "briefing/a.md"`,
			wantSub: `must be "<agent>/<slot>"`,
		},
		{
			name: "SCD5_malformed_to_extra_slash",
			toml: `[[briefing]]
to = "pi/ext/sub"
from = "briefing/a.md"`,
			wantSub: `must be "<agent>/<slot>"`,
		},
		{
			name: "SCD5_malformed_to_empty_segment",
			toml: `[[briefing]]
to = "pi/"
from = "briefing/a.md"`,
			wantSub: `non-empty agent and slot segments`,
		},
		{
			name: "SCD5_malformed_to_whitespace",
			toml: `[[briefing]]
to = "pi/ext ions"
from = "briefing/a.md"`,
			wantSub: `must not contain whitespace`,
		},
		{
			name: "SCD5_empty_to_list_refused",
			toml: `[[briefing]]
to = []
from = "briefing/a.md"`,
			wantSub: `"to" must name at least one slot address`,
		},
		{
			name: "SCD5_duplicate_to_entries_refused",
			toml: `[[briefing]]
to = ["pi/briefing", "pi/briefing"]
from = "briefing/a.md"`,
			wantSub: `duplicate slot address "pi/briefing"`,
		},
		{
			name: "SCD5_to_and_into_refused",
			toml: `[[files]]
to = "pi/extensions"
into = ".pi/ext"
from = "ext"`,
			wantSub: `takes "into" or "to", not both`,
		},
		{
			name: "SCD5_to_and_agents_refused",
			toml: `[[briefing]]
to = "pi/briefing"
agents = ["pi"]
from = "briefing/a.md"`,
			wantSub: `takes "to" or "agents", not both`,
		},
		{
			name: "SCD7_many_uniquely_named_slots_per_agent_allowed",
			toml: `agent = "pi"
[[exposes]]
name = "extensions"
into = ".pi/ext"
accepts = "tree"
[[exposes]]
name = "themes"
into = ".pi/themes"
accepts = "tree"`,
			wantPass: true,
		},
		{
			name: "SCD7_duplicate_slot_name_per_pack_refused",
			toml: `agent = "pi"
[[exposes]]
name = "extensions"
into = ".pi/ext1"
accepts = "tree"
[[exposes]]
name = "extensions"
into = ".pi/ext2"
accepts = "tree"`,
			wantSub: `duplicate slot name "extensions"`,
		},
		{
			name: "SCD7_second_files_to_same_slot_refused",
			toml: `name = "acme"
[[files]]
to = "pi/extensions"
from = "ext1"
[[files]]
to = "pi/extensions"
from = "ext2"`,
			wantSub: `a second addressed "files" tree for slot "pi/extensions"`,
		},
		{
			name: "SCD7_multiple_briefings_to_same_slot_allowed",
			toml: `name = "acme"
[[briefing]]
to = "pi/briefing"
from = "briefing/one.md"
[[briefing]]
to = "pi/briefing"
from = "briefing/two.md"`,
			wantPass: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, probs := DecodeTOML([]byte(tc.toml))
			joined := strings.Join(probs, "; ")
			if tc.wantPass {
				if len(probs) > 0 {
					t.Fatalf("expected valid manifest, got problems: %s", joined)
				}
				return
			}
			if !strings.Contains(joined, tc.wantSub) {
				t.Fatalf("expected problem containing %q, got: %s", tc.wantSub, joined)
			}
		})
	}
}

func TestDecodeTolerantSlotSkewAndDeduplication(t *testing.T) {
	// Unknown accepts is skipped with a skew note; shadowed legacy destination is skipped with a
	// skew note; duplicate `to` entries are deduplicated; authoring-only checks (missing pack
	// `agent`, duplicate slot `name`, empty `to = []`, second `files` to same slot) do not fail
	// boot.
	tomlInput := `
[[exposes]]
name = "future"
into = ".pi/future"
accepts = "wasm-bundle"

[[exposes]]
name = "extensions"
into = ".pi/yolo-packages"
accepts = "tree"

[[exposes]]
name = "extensions"
into = ".pi/yolo-packages-2"
accepts = "tree"

[[briefing]]
to = ["pi/briefing", "claude/briefing", "pi/briefing"]
from = "briefing/a.md"

[[files]]
to = "pi/extensions"
from = "ext1"

[[files]]
to = "pi/extensions"
from = "ext2"
`
	m, probs, skipped := DecodeTOMLTolerant([]byte(tomlInput))
	if len(probs) > 0 {
		t.Fatalf("DecodeTOMLTolerant must not fail on authoring-only checks, got: %v", probs)
	}
	if len(m.Exposes) != 2 {
		t.Fatalf("expected unknown accepts slot skipped, got %d exposes", len(m.Exposes))
	}
	if !strings.Contains(strings.Join(skipped, "\n"), `does not know accepts "wasm-bundle"`) {
		t.Fatalf("expected unknown accepts skew note, got skipped: %v", skipped)
	}
	if !reflect.DeepEqual(m.Contributes[0].To, SlotTargets{"pi/briefing", "claude/briefing"}) {
		t.Fatalf("expected deduplicated To list, got %v", m.Contributes[0].To)
	}

	// Shadowed legacy destination skipped with skew note when pack `agent` matches.
	shadowInput := `
agent = "pi"
[[exposes]]
name = "briefing"
into = ".pi/AGENTS.md"
[[briefing]]
agent = "pi"
into = ".pi/AGENTS.md"
`
	sm, sprobs, sskipped := DecodeTOMLTolerant([]byte(shadowInput))
	if len(sprobs) > 0 {
		t.Fatalf("unexpected problems: %v", sprobs)
	}
	if len(sm.Contributes) != 0 {
		t.Fatalf("expected shadowed legacy destination skipped, got %d contributions", len(sm.Contributes))
	}
	if !strings.Contains(strings.Join(sskipped, "\n"), `shadowed by exposes slot "briefing"`) {
		t.Fatalf("expected shadowed skew note, got: %v", sskipped)
	}
}

func TestManifestSlotsUnifiedViewAndReaders(t *testing.T) {
	// Mix of `exposes` (briefing + skills) and an unshadowed legacy `files` destination.
	m, probs := DecodeTOML([]byte(`
agent = "pi"

[[exposes]]
name = "briefing"
into = ".pi/agent/AGENTS.md"
warns_above_chars = 40000

[[exposes]]
name = "skills"
into = ".pi/agent/skills"
project_dirs = [".pi/skills", ".agents/skills"]

[[files]]
agent = "pi"
into = ".pi/yolo-packages"
register = { surface = "pi/settings", path = "/packages" }
`))
	if len(probs) > 0 {
		t.Fatalf("DecodeTOML problems: %v", probs)
	}
	slots := m.Slots()
	if len(slots) != 3 {
		t.Fatalf("len(Slots()) = %d, want 3", len(slots))
	}
	if slots[0].Agent != "pi" || slots[0].Accepts != AcceptsBriefing || slots[0].WarnsAboveChars == nil || *slots[0].WarnsAboveChars != 40000 {
		t.Fatalf("slots[0] = %+v", slots[0])
	}
	if slots[1].Agent != "pi" || slots[1].Accepts != AcceptsSkills {
		t.Fatalf("slots[1] = %+v", slots[1])
	}
	if slots[2].Agent != "pi" || slots[2].Accepts != AcceptsTree || slots[2].Register == nil || slots[2].Register.Surface != "pi/settings" {
		t.Fatalf("slots[2] = %+v", slots[2])
	}
	if got := m.ProjectSkillDirs(); !reflect.DeepEqual(got, []string{".pi/skills", ".agents/skills"}) {
		t.Fatalf("ProjectSkillDirs() = %v", got)
	}
}
