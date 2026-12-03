package packdecl

import (
	"strings"
	"testing"
)

func TestFilesWhenPackAndProvenanceValidation(t *testing.T) {
	t.Run("valid files with when_pack and provenance in TOML", func(t *testing.T) {
		toml := `
name = "herdr"
description = "herdr integrations"

[[files]]
from = "files/pi/herdr-agent-state.ts"
into = ".pi/agent/extensions/herdr-agent-state.ts"
when_pack = "pi"
provenance = "provenance.json"
`
		m, probs := DecodeTOML([]byte(toml))
		if len(probs) > 0 {
			t.Fatalf("unexpected problems: %v", probs)
		}
		if len(m.Contributes) != 1 {
			t.Fatalf("got %d contributions, want 1", len(m.Contributes))
		}
		c := m.Contributes[0]
		if c.WhenPack != "pi" || c.Provenance != "provenance.json" {
			t.Errorf("got WhenPack=%q Provenance=%q, want pi / provenance.json", c.WhenPack, c.Provenance)
		}
	})

	cases := []struct {
		name string
		c    Contribution
		want string
	}{
		{
			name: "when_pack on non-files kind",
			c:    Contribution{Kind: KindSkills, From: "skills", Into: ".claude/skills", WhenPack: "pi"},
			want: `does not take "when_pack"`,
		},
		{
			name: "when_pack on files destination",
			c:    Contribution{Kind: KindFiles, Agent: "pi", Into: ".pi/agent/yolo-packs", WhenPack: "pi"},
			want: `does not take "when_pack"`,
		},
		{
			name: "when_pack without into",
			c:    Contribution{Kind: KindFiles, From: "tree", Agents: []string{"pi"}, WhenPack: "pi"},
			want: `"when_pack" requires "into"`,
		},
		{
			name: "when_pack invalid pack name",
			c:    Contribution{Kind: KindFiles, From: "f", Into: ".pi/f", WhenPack: "../bad"},
			want: `not a valid pack name`,
		},
		{
			name: "provenance on non-files kind",
			c:    Contribution{Kind: KindSkills, From: "skills", Into: ".claude/skills", Provenance: "provenance.json"},
			want: `does not take "provenance"`,
		},
		{
			name: "provenance with traversal",
			c:    Contribution{Kind: KindFiles, From: "f", Into: ".pi/f", Provenance: "../escape.json"},
			want: `provenance`,
		},
		{
			name: "host_only on non-supported kind",
			c:    Contribution{Kind: KindSkills, From: "skills", Into: ".claude/skills", HostOnly: true},
			want: `does not take "host_only"`,
		},
		{
			name: "host_only and jail_only together",
			c:    Contribution{Kind: KindConfigList, Surface: "claude/settings", Path: "/hooks/SessionStart", RemoveMatching: []string{"herdr"}, HostOnly: true, JailOnly: true},
			want: `cannot both be true`,
		},
		{
			name: "remove_matching empty pattern",
			c:    Contribution{Kind: KindConfigList, Surface: "claude/settings", Path: "/hooks/SessionStart", RemoveMatching: []string{""}},
			want: `must not be empty`,
		},
		{
			name: "remove_matching on non-config-list",
			c:    Contribution{Kind: KindConfigOverlay, Surface: "claude/settings", Raw: []byte(`{"managed":{"a":1}}`), RemoveMatching: []string{"x"}},
			want: `does not take "remove_matching"`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := &Manifest{Name: "p", Contributes: []Contribution{tc.c}}
			probs := m.Validate()
			joined := strings.Join(probs, "\n")
			if !strings.Contains(joined, tc.want) {
				t.Errorf("problems = %q, want substring %q", joined, tc.want)
			}
		})
	}
}
