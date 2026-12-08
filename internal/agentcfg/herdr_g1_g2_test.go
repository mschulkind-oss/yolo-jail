package agentcfg

import (
	"encoding/json"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/agentcfg/manifest"
)

// TestSubstituteHomeSingleQuoteMatchesHerdr pins G1's ${home_sq} expansion against the
// measured `herdr 0.9.5` installer output on a home path containing an apostrophe
// (docs/reference/herdr-agent-integration.md#core-pack-primitives-g1g6, G1).
func TestSubstituteHomeSingleQuoteMatchesHerdr(t *testing.T) {
	home := "/Users/o'malley"
	wantCmd := `bash '/Users/o'"'"'malley/.claude/hooks/herdr-agent-state.sh' session`

	raw := json.RawMessage(`[{"matcher":"^(startup|resume|clear|compact|fork)$","hooks":[{"type":"command","command":"bash '${home_sq}/.claude/hooks/herdr-agent-state.sh' session","timeout":10}]}]`)
	list, err := NewListContribution("herdr", "/hooks/SessionStart", raw)
	if err != nil {
		t.Fatalf("NewListContribution: %v", err)
	}
	got := SubstituteHomeLists([]ListContribution{list}, home)
	entry := got[0].Add[0].(map[string]any)
	hooks := entry["hooks"].([]any)
	cmd := hooks[0].(map[string]any)["command"].(string)
	if cmd != wantCmd {
		t.Fatalf("command = %q, want %q", cmd, wantCmd)
	}

	// Verify ${home} expands raw without escaping, and overlays also substitute.
	ov := SubstituteHomeOverlays([]Overlay{{Pack: "p", Data: map[string]any{"dir": "${home}/.codex"}}}, home)
	if dir := ov[0].Data.(map[string]any)["dir"]; dir != "/Users/o'malley/.codex" {
		t.Fatalf("overlay dir = %q, want /Users/o'malley/.codex", dir)
	}
}

// TestConfigListRemoveMatchingStripsHostHookAndKeepsUserHook exercises G2:
// pattern-based removal deletes host-path herdr hooks while preserving unrelated entries,
// and keeps an already-canonical entry in place without reordering.
func TestConfigListRemoveMatchingStripsHostHookAndKeepsUserHook(t *testing.T) {
	s := manifest.Surface{Agent: "claude", Name: "settings", Codec: "json", Path: "~/.claude/settings.json"}
	hostBytes := []byte(`{
		"hooks": {
			"SessionStart": [
				{"matcher": "startup", "hooks": [{"type": "command", "command": "echo user-hook"}]},
				{"matcher": "^(startup|resume|clear|compact|fork)$", "hooks": [{"type": "command", "command": "bash '/Users/alice/.claude/hooks/herdr-agent-state.sh' session", "timeout": 10}]}
			]
		}
	}`)

	t.Run("jail remove_matching strips host herdr hook and keeps user hook", func(t *testing.T) {
		list, err := NewListEditMatching("herdr", "/hooks/SessionStart", nil, nil, []string{"herdr-agent-state"})
		if err != nil {
			t.Fatalf("NewListEditMatching: %v", err)
		}
		res, err := Compose(Inputs{Surface: s, HostBytes: hostBytes, Lists: []ListContribution{list}})
		if err != nil {
			t.Fatalf("Compose: %v", err)
		}
		arr := res.ConfigMap()["hooks"].(map[string]any)["SessionStart"].([]any)
		if len(arr) != 1 {
			t.Fatalf("SessionStart len = %d, want 1 (only user hook): %#v", len(arr), arr)
		}
		if arr[0].(map[string]any)["matcher"] != "startup" {
			t.Fatalf("remaining entry = %#v, want user hook", arr[0])
		}
	})

	t.Run("host remove_matching + add replaces stale herdr hook with canonical", func(t *testing.T) {
		add := json.RawMessage(`[{"matcher":"^(startup|resume|clear|compact|fork)$","hooks":[{"type":"command","command":"bash '/home/bob/.claude/hooks/herdr-agent-state.sh' session","timeout":10}]}]`)
		list, err := NewListEditMatching("herdr", "/hooks/SessionStart", add, nil, []string{"herdr-agent-state"})
		if err != nil {
			t.Fatalf("NewListEditMatching: %v", err)
		}
		res, err := Compose(Inputs{Surface: s, HostBytes: hostBytes, Lists: []ListContribution{list}})
		if err != nil {
			t.Fatalf("Compose: %v", err)
		}
		arr := res.ConfigMap()["hooks"].(map[string]any)["SessionStart"].([]any)
		if len(arr) != 2 {
			t.Fatalf("SessionStart len = %d, want 2: %#v", len(arr), arr)
		}
		gotCmd := arr[1].(map[string]any)["hooks"].([]any)[0].(map[string]any)["command"].(string)
		if gotCmd != "bash '/home/bob/.claude/hooks/herdr-agent-state.sh' session" {
			t.Fatalf("replaced command = %q", gotCmd)
		}
	})

	t.Run("host remove_matching + add preserves position when canonical entry is already present", func(t *testing.T) {
		alreadyCanonical := []byte(`{
			"hooks": {
				"SessionStart": [
					{"matcher": "^(startup|resume|clear|compact|fork)$", "hooks": [{"type": "command", "command": "bash '/home/bob/.claude/hooks/herdr-agent-state.sh' session", "timeout": 10}]},
					{"matcher": "startup", "hooks": [{"type": "command", "command": "echo user-hook"}]}
				]
			}
		}`)
		add := json.RawMessage(`[{"matcher":"^(startup|resume|clear|compact|fork)$","hooks":[{"type":"command","command":"bash '/home/bob/.claude/hooks/herdr-agent-state.sh' session","timeout":10}]}]`)
		list, err := NewListEditMatching("herdr", "/hooks/SessionStart", add, nil, []string{"herdr-agent-state"})
		if err != nil {
			t.Fatalf("NewListEditMatching: %v", err)
		}
		res, err := Compose(Inputs{Surface: s, HostBytes: alreadyCanonical, Lists: []ListContribution{list}})
		if err != nil {
			t.Fatalf("Compose: %v", err)
		}
		arr := res.ConfigMap()["hooks"].(map[string]any)["SessionStart"].([]any)
		if len(arr) != 2 {
			t.Fatalf("SessionStart len = %d, want 2", len(arr))
		}
		if arr[0].(map[string]any)["matcher"] != "^(startup|resume|clear|compact|fork)$" {
			t.Fatalf("canonical entry was reordered: %#v", arr)
		}
	})
}
