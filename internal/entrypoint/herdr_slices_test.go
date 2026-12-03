package entrypoint

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packoverlay"
	"github.com/mschulkind-oss/yolo-jail/internal/render"
)

// TestHerdrPackSlices2And3HostAndJailRender is the end-to-end call-site test for
// docs/design/herdr-agent-integration.md slices 2 and 3 (G1, G2, G5, G6, HAI-D6, HAI-D11):
//   - On the host (under own, with an apostrophe in HOME): all 7 agents' files and config
//     entries render with exact single-quoted absolute paths; stale host herdr hooks are
//     replaced while user hooks survive.
//   - In a jail (autonomy = true): hook-only agents' overlays/lists are withheld (G6),
//     Claude's host-imported herdr hook is stripped (G2), and opencode's state-authority
//     config-lists still render.
//   - With only pi + herdr selected: zero orphan warnings on both host and jail (when_pack).
func TestHerdrPackSlices2And3HostAndJailRender(t *testing.T) {
	herdr := mustEmbeddedPack(t, "herdr")
	pi := mustEmbeddedPack(t, "pi")
	omp := mustEmbeddedPack(t, "omp")
	opencode := mustEmbeddedPack(t, "opencode")
	claude := mustEmbeddedPack(t, "claude")
	codex := mustEmbeddedPack(t, "codex")
	copilot := mustEmbeddedPack(t, "copilot")
	agy := mustEmbeddedPack(t, "agy")

	allPacks := []*packload.Pack{pi, omp, opencode, claude, codex, copilot, agy, herdr}

	t.Run("no orphans when only pi and herdr are selected", func(t *testing.T) {
		for _, autonomy := range []bool{false, true} {
			set := packoverlay.Collect([]*packload.Pack{pi, herdr}, autonomy, nil)
			if len(set.Problems) > 0 {
				t.Errorf("autonomy=%v: unexpected problems: %v", autonomy, set.Problems)
			}
			if len(set.Orphans) > 0 {
				t.Errorf("autonomy=%v: unexpected orphans: %+v", autonomy, set.Orphans)
			}
		}
	})

	t.Run("host render delivers all 7 agents with apostrophe-safe quoting", func(t *testing.T) {
		base := t.TempDir()
		home := filepath.Join(base, "o'malley")
		if err := os.MkdirAll(filepath.Join(home, ".claude"), 0o755); err != nil {
			t.Fatal(err)
		}
		// Seed a pre-existing claude/settings.json with a user hook and a stale herdr hook.
		seedClaude := `{"hooks":{"SessionStart":[{"matcher":"startup","hooks":[{"type":"command","command":"echo user-hook"}]},{"matcher":"startup","hooks":[{"type":"command","command":"bash ~/.claude/hooks/herdr-agent-state.sh session"}]}]}}`
		if err := os.WriteFile(filepath.Join(home, ".claude", "settings.json"), []byte(seedClaude), 0o644); err != nil {
			t.Fatal(err)
		}

		resolved, _ := packload.ResolveDestinations(allPacks)
		hostSet := packoverlay.Collect(resolved, false, nil)
		if len(hostSet.Problems) > 0 || len(hostSet.Orphans) > 0 {
			t.Fatalf("host Collect: problems=%v orphans=%+v", hostSet.Problems, hostSet.Orphans)
		}

		// Render all files from herdr pack on host.
		var resolvedHerdr *packload.Pack
		for _, p := range resolved {
			if p.Name == "herdr" {
				resolvedHerdr = p
			}
		}
		if _, err := RenderHostFiles(resolvedHerdr, home, filesReq(t), false); err != nil {
			t.Fatalf("RenderHostFiles: %v", err)
		}
		for _, rel := range []string{
			".pi/agent/extensions/herdr-agent-state.ts",
			".oh-omp/agent/extensions/herdr-omp-agent-state.ts",
			".config/opencode/plugins/herdr-agent-state.js",
			".config/opencode/herdr-tui-session.js",
			".config/opencode/herdr-opencode/tui.js",
			".claude/hooks/herdr-agent-state.sh",
			".codex/herdr-agent-state.sh",
			".copilot/hooks/herdr-agent-state.sh",
			".gemini/config/hooks/herdr-agent-state.sh",
		} {
			if _, err := os.Stat(filepath.Join(home, rel)); err != nil {
				t.Errorf("missing host-rendered file %s: %v", rel, err)
			}
		}

		// Render each agent pack's config surfaces via target.Compose (pure, mirrors host apply).
		target := render.Host(home, nil, render.OwnershipOwn)
		escapedHome := strings.ReplaceAll(home, "'", `'"'"'`)

		composeSurface := func(p *packload.Pack, surfaceName string, hostBytes []byte) []byte {
			t.Helper()
			surfaces, _ := p.SurfacesFor(false)
			for _, s := range surfaces {
				if s.Name != surfaceName {
					continue
				}
				_, res, err := target.Compose(s, render.Layers{
					HostBytes: hostBytes,
					Overlays:  hostSet.For(s.Agent, s.Name),
					Lists:     hostSet.ListsFor(s.Agent, s.Name),
				})
				if err != nil {
					t.Fatalf("Compose %s/%s: %v", s.Agent, s.Name, err)
				}
				return res.Encoded
			}
			t.Fatalf("surface %s/%s not found", p.Name, surfaceName)
			return nil
		}

		// Claude: user hook kept, stale herdr hook replaced with apostrophe-quoted canonical hook.
		claudeOut := composeSurface(claude, "settings", []byte(seedClaude))
		var claudeDoc map[string]any
		if err := json.Unmarshal(claudeOut, &claudeDoc); err != nil {
			t.Fatalf("unmarshal claude settings: %v", err)
		}
		ss := claudeDoc["hooks"].(map[string]any)["SessionStart"].([]any)
		if len(ss) != 2 {
			t.Fatalf("claude SessionStart len = %d, want 2: %s", len(ss), claudeOut)
		}
		wantClaudeCmd := "bash '" + escapedHome + "/.claude/hooks/herdr-agent-state.sh' session"
		gotClaudeCmd := ss[1].(map[string]any)["hooks"].([]any)[0].(map[string]any)["command"].(string)
		if gotClaudeCmd != wantClaudeCmd {
			t.Errorf("claude hook cmd = %q, want %q", gotClaudeCmd, wantClaudeCmd)
		}

		// Codex: hooks.json + [features] hooks = true in config.toml.
		codexHooksOut := composeSurface(codex, "hooks", nil)
		var codexHooksDoc map[string]any
		if err := json.Unmarshal(codexHooksOut, &codexHooksDoc); err != nil {
			t.Fatalf("unmarshal codex hooks: %v", err)
		}
		gotCodexCmd := codexHooksDoc["hooks"].(map[string]any)["SessionStart"].([]any)[0].(map[string]any)["hooks"].([]any)[0].(map[string]any)["command"].(string)
		wantCodexCmd := "bash '" + escapedHome + "/.codex/herdr-agent-state.sh' session"
		if gotCodexCmd != wantCodexCmd {
			t.Errorf("codex hook cmd = %q, want %q", gotCodexCmd, wantCodexCmd)
		}
		codexCfgOut := composeSurface(codex, "config", nil)
		if !strings.Contains(string(codexCfgOut), "hooks = true") {
			t.Errorf("codex/config missing hooks = true:\n%s", codexCfgOut)
		}

		// Copilot: settings.json SessionStart with flat bash entry.
		copilotOut := composeSurface(copilot, "settings", nil)
		var copilotDoc map[string]any
		if err := json.Unmarshal(copilotOut, &copilotDoc); err != nil {
			t.Fatalf("unmarshal copilot settings: %v", err)
		}
		gotCopilotCmd := copilotDoc["hooks"].(map[string]any)["SessionStart"].([]any)[0].(map[string]any)["bash"].(string)
		wantCopilotCmd := "bash '" + escapedHome + "/.copilot/hooks/herdr-agent-state.sh'"
		if gotCopilotCmd != wantCopilotCmd {
			t.Errorf("copilot hook cmd = %q, want %q", gotCopilotCmd, wantCopilotCmd)
		}

		// Agy: ~/.gemini/config/hooks.json herdr.PreInvocation.
		agyOut := composeSurface(agy, "hooks", nil)
		var agyDoc map[string]any
		if err := json.Unmarshal(agyOut, &agyDoc); err != nil {
			t.Fatalf("unmarshal agy hooks: %v", err)
		}
		gotAgyCmd := agyDoc["herdr"].(map[string]any)["PreInvocation"].([]any)[0].(map[string]any)["command"].(string)
		wantAgyCmd := "bash '" + escapedHome + "/.gemini/config/hooks/herdr-agent-state.sh' session"
		if gotAgyCmd != wantAgyCmd {
			t.Errorf("agy hook cmd = %q, want %q", gotAgyCmd, wantAgyCmd)
		}

		// Opencode: tui.jsonc plugin + cli.json plugins.
		ocTuiOut := composeSurface(opencode, "tui", nil)
		if !strings.Contains(string(ocTuiOut), "./herdr-tui-session.js") {
			t.Errorf("opencode/tui missing ./herdr-tui-session.js:\n%s", ocTuiOut)
		}
		ocCliOut := composeSurface(opencode, "cli", nil)
		if !strings.Contains(string(ocCliOut), "./herdr-opencode") {
			t.Errorf("opencode/cli missing ./herdr-opencode:\n%s", ocCliOut)
		}
	})

	t.Run("jail render withholds hook-only agents and strips host-imported claude hook", func(t *testing.T) {
		jailSet := packoverlay.Collect(allPacks, true, nil)
		if len(jailSet.Problems) > 0 || len(jailSet.Orphans) > 0 {
			t.Fatalf("jail Collect: problems=%v orphans=%+v", jailSet.Problems, jailSet.Orphans)
		}
		// Hook-only agents' host-only overlays/lists are withheld in jails.
		if got := jailSet.ListsFor("codex", "hooks"); len(got) != 0 {
			t.Errorf("codex/hooks lists in jail = %+v, want none", got)
		}
		if got := jailSet.For("codex", "config"); len(got) != 0 {
			t.Errorf("codex/config overlays in jail = %+v, want none", got)
		}
		if got := jailSet.ListsFor("copilot", "settings"); len(got) != 0 {
			t.Errorf("copilot/settings lists in jail = %+v, want none", got)
		}
		if got := jailSet.ListsFor("agy", "hooks"); len(got) != 0 {
			t.Errorf("agy/hooks lists in jail = %+v, want none", got)
		}
		// Opencode (state-authority) keeps both config-lists in jail.
		if got := jailSet.ListsFor("opencode", "tui"); len(got) == 0 {
			t.Errorf("opencode/tui lists in jail = none, want herdr entry")
		}
		if got := jailSet.ListsFor("opencode", "cli"); len(got) == 0 {
			t.Errorf("opencode/cli lists in jail = none, want herdr entry")
		}
		// Claude's jail_only remove_matching strips host-imported herdr hook without adding one.
		jailTarget := render.Jail("/home/agent", "/workspace", nil)
		hostClaude := []byte(`{"hooks":{"SessionStart":[{"matcher":"startup","hooks":[{"type":"command","command":"echo user-hook"}]},{"matcher":"^(startup|resume|clear|compact|fork)$","hooks":[{"type":"command","command":"bash '/Users/host/.claude/hooks/herdr-agent-state.sh' session","timeout":10}]}]}}`)
		surfaces, _ := claude.SurfacesFor(true)
		for _, s := range surfaces {
			if s.Name != "settings" {
				continue
			}
			_, res, err := jailTarget.Compose(s, render.Layers{
				HostBytes: hostClaude,
				Overlays:  jailSet.For(s.Agent, s.Name),
				Lists:     jailSet.ListsFor(s.Agent, s.Name),
			})
			if err != nil {
				t.Fatalf("jail Compose claude/settings: %v", err)
			}
			if strings.Contains(string(res.Encoded), "herdr-agent-state") {
				t.Errorf("jail claude/settings still contains host herdr hook:\n%s", res.Encoded)
			}
			if !strings.Contains(string(res.Encoded), "echo user-hook") {
				t.Errorf("jail claude/settings lost user hook:\n%s", res.Encoded)
			}
		}
	})
}
