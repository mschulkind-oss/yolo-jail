package entrypoint

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/agentcoremcp"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

const testAgentCoreGateway = "https://gateway-xyz789.gateway.bedrock-agentcore.us-east-1.amazonaws.com/mcp"

// bedrockSearchJailVars composes YOLO_MCP_SERVERS through packload.ComposeMCPServers over the
// real shipped packs (so packs/bedrock/pack.toml's [[mcp]] entry is exercised end-to-end),
// merges any user MCP entries on top, and wires providers/profiles the way the launcher does.
func bedrockSearchJailVars(
	t *testing.T,
	packs []*packload.Pack,
	userMCP *jsonx.OrderedMap,
	useProfiles map[string]string,
	extraEnv map[string]string,
) map[string]string {
	t.Helper()
	home := "/home/agent"
	composedMCP := packload.ComposeMCPServers(userMCP, packs, home)
	providers, err := packload.ComposeProviders(nil, packs)
	if err != nil {
		t.Fatalf("ComposeProviders: %v", err)
	}
	if providers == nil {
		providers = jsonx.NewOrderedMap()
	}
	resolved, err := resolveShippedProfiles(packs, nil, providers)
	if err != nil {
		t.Fatalf("ResolveProfiles: %v", err)
	}
	use := jsonx.NewOrderedMap()
	for _, agent := range sortedKeysOf(useProfiles) {
		use.Set(agent, useProfiles[agent])
	}
	vars := map[string]string{
		"YOLO_MCP_SERVERS":  dumpJSON(t, composedMCP),
		"YOLO_PROVIDERS":    dumpJSON(t, providers),
		"YOLO_PROFILES":     dumpJSON(t, packload.ProfilesWireTable(resolved)),
		"YOLO_USE_PROFILES": dumpJSON(t, use),
	}
	for k, v := range extraEnv {
		vars[k] = v
	}
	return vars
}

func renderBedrockSearchJail(t *testing.T, packs []*packload.Pack, vars map[string]string) (*Env, string) {
	t.Helper()
	var stderr bytes.Buffer
	e := &Env{
		Home:      t.TempDir(),
		Workspace: t.TempDir(),
		Vars:      vars,
		Stderr:    &stderr,
	}
	ConfigurePackSurfaces(e, packs)
	if failures := e.GenFailures(); len(failures) > 0 {
		t.Fatalf("boot render failed: %v", failures)
	}
	return e, stderr.String()
}

// TestBedrockWebSearchPresetDeliveryAcrossProfilesAndAgents pins OQ-BR22, BWS-D1, and the
// gateway host disclosure end-to-end through ConfigurePackSurfaces:
//   - present on every Bedrock profile (bedrock, bedrock-bridge, bedrock-key, bedrock-key-bridge);
//   - absent on Kilo (non-Bedrock) and on Claude's native subscription;
//   - env_vars projected into ~/.codex/config.toml and never leaked into claude/pi/copilot;
//   - platform and provides never leaked into any rendered file;
//   - launch disclosure names the gateway host once.
func TestBedrockWebSearchPresetDeliveryAcrossProfilesAndAgents(t *testing.T) {
	bedrockProfiles := []string{"bedrock", "bedrock-bridge", "bedrock-key", "bedrock-key-bridge"}
	for _, prof := range bedrockProfiles {
		t.Run("claude_"+prof, func(t *testing.T) {
			packs := capabilityPacks(t, "claude", "bedrock", "wire-bridge")
			vars := bedrockSearchJailVars(t, packs, nil, map[string]string{"claude": prof}, map[string]string{
				agentcoremcp.GatewayEnvVar: testAgentCoreGateway,
			})
			e, stderr := renderBedrockSearchJail(t, packs, vars)
			servers := renderedMCPServers(t, e, "claude")
			entry, ok := servers["agentcore-web-search"].(map[string]any)
			if !ok {
				t.Fatalf("profile %s: agentcore-web-search missing from claude mcpServers: %#v", prof, servers)
			}
			if entry["command"] != "yolo" {
				t.Errorf("command = %v, want yolo", entry["command"])
			}
			for _, leaked := range []string{"platform", "provides", "env_vars", "requires_env"} {
				if _, present := entry[leaked]; present {
					t.Errorf("claude mcpServers.agentcore-web-search leaked key %q: %#v", leaked, entry)
				}
			}
			wantHost := "gateway-xyz789.gateway.bedrock-agentcore.us-east-1.amazonaws.com"
			if !strings.Contains(stderr, wantHost) {
				t.Errorf("stderr missing gateway host disclosure %q:\n%s", wantHost, stderr)
			}
		})
	}

	t.Run("codex_projects_env_vars", func(t *testing.T) {
		packs := capabilityPacks(t, "codex", "bedrock")
		vars := bedrockSearchJailVars(t, packs, nil, map[string]string{"codex": "bedrock"}, map[string]string{
			agentcoremcp.GatewayEnvVar: testAgentCoreGateway,
		})
		e, _ := renderBedrockSearchJail(t, packs, vars)
		raw, err := os.ReadFile(filepath.Join(e.CodexDir(), "config.toml"))
		if err != nil {
			t.Fatalf("read codex config.toml: %v", err)
		}
		text := string(raw)
		for _, want := range []string{
			"[mcp_servers.agentcore-web-search]",
			`command = "yolo"`,
			"env_vars = [",
			`"AGENTCORE_WEB_SEARCH_GATEWAY"`,
			`"AWS_ACCESS_KEY_ID"`,
			`"AWS_CONTAINER_CREDENTIALS_FULL_URI"`,
		} {
			if !strings.Contains(text, want) {
				t.Errorf("codex config.toml missing %q:\n%s", want, text)
			}
		}
		if strings.Contains(text, "platform =") || strings.Contains(text, "provides =") {
			t.Errorf("codex config.toml leaked platform or provides:\n%s", text)
		}
	})

	t.Run("absent_under_kilo_and_native_claude", func(t *testing.T) {
		packs := capabilityPacks(t, "claude", "bedrock", "kilo")
		for _, tc := range []struct {
			name    string
			profile map[string]string
		}{
			{"kilo", map[string]string{"claude": "kilo"}},
			{"native_claude", map[string]string{}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				vars := bedrockSearchJailVars(t, packs, nil, tc.profile, map[string]string{
					agentcoremcp.GatewayEnvVar: testAgentCoreGateway,
				})
				e, stderr := renderBedrockSearchJail(t, packs, vars)
				servers := renderedMCPServers(t, e, "claude")
				if _, ok := servers["agentcore-web-search"]; ok {
					t.Errorf("%s: agentcore-web-search must not be delivered: %#v", tc.name, servers)
				}
				if strings.Contains(stderr, "gateway-xyz789") {
					t.Errorf("%s: gateway host must not be disclosed when preset is absent:\n%s", tc.name, stderr)
				}
			})
		}
	})

	t.Run("per_render_target_isolation_OQ_BR4", func(t *testing.T) {
		// codex on Bedrock, claude on its built-in login: codex gets the preset, claude does not.
		packs := capabilityPacks(t, "claude", "codex", "bedrock")
		vars := bedrockSearchJailVars(t, packs, nil, map[string]string{"codex": "bedrock"}, map[string]string{
			agentcoremcp.GatewayEnvVar: testAgentCoreGateway,
		})
		e, _ := renderBedrockSearchJail(t, packs, vars)
		claudeServers := renderedMCPServers(t, e, "claude")
		if _, ok := claudeServers["agentcore-web-search"]; ok {
			t.Errorf("claude on native login must not receive bedrock preset: %#v", claudeServers)
		}
		codexRaw, err := os.ReadFile(filepath.Join(e.CodexDir(), "config.toml"))
		if err != nil {
			t.Fatalf("read codex config.toml: %v", err)
		}
		if !strings.Contains(string(codexRaw), "[mcp_servers.agentcore-web-search]") {
			t.Errorf("codex on bedrock missing agentcore-web-search:\n%s", string(codexRaw))
		}
	})
}

// TestBedrockWebSearchPrecedenceOverTavilyAndOptOut pins BWS-D3:
//   - when both agentcore-web-search and user tavily (provides = "web_search") are eligible
//     on a Bedrock render, ONLY agentcore-web-search is delivered and a notice names both;
//   - when AGENTCORE_WEB_SEARCH_GATEWAY is unset, tavily is untouched and stderr names the env var;
//   - when mcp_servers.agentcore-web-search = "off", tavily is delivered on Bedrock.
func TestBedrockWebSearchPrecedenceOverTavilyAndOptOut(t *testing.T) {
	makeUserTavily := func(disablePreset bool) *jsonx.OrderedMap {
		m := jsonx.NewOrderedMap()
		tav := jsonx.NewOrderedMap()
		tav.Set("command", "npx")
		tav.Set("args", []any{"-y", "tavily-mcp"})
		tav.Set("provides", "web_search")
		tav.Set("requires_env", []any{"TAVILY_API_KEY"})
		m.Set("tavily", tav)
		if disablePreset {
			m.Set("agentcore-web-search", "off")
		}
		return m
	}

	t.Run("preset_supersedes_tavily_on_bedrock", func(t *testing.T) {
		packs := capabilityPacks(t, "claude", "bedrock")
		vars := bedrockSearchJailVars(t, packs, makeUserTavily(false), map[string]string{"claude": "bedrock"}, map[string]string{
			agentcoremcp.GatewayEnvVar: testAgentCoreGateway,
			"TAVILY_API_KEY":           "tvly-test",
		})
		e, stderr := renderBedrockSearchJail(t, packs, vars)
		servers := renderedMCPServers(t, e, "claude")
		if _, ok := servers["agentcore-web-search"]; !ok {
			t.Fatalf("agentcore-web-search missing: %#v", servers)
		}
		if _, ok := servers["tavily"]; ok {
			t.Fatalf("tavily must be dropped when agentcore-web-search is delivered (BWS-D3): %#v", servers)
		}
		if !strings.Contains(stderr, "tavily") || !strings.Contains(stderr, "agentcore-web-search") {
			t.Errorf("stderr must name both dropped server and superseding preset:\n%s", stderr)
		}
	})

	t.Run("unset_gateway_leaves_tavily_and_notices", func(t *testing.T) {
		packs := capabilityPacks(t, "claude", "bedrock")
		vars := bedrockSearchJailVars(t, packs, makeUserTavily(false), map[string]string{"claude": "bedrock"}, map[string]string{
			"TAVILY_API_KEY": "tvly-test",
		})
		e, stderr := renderBedrockSearchJail(t, packs, vars)
		servers := renderedMCPServers(t, e, "claude")
		if _, ok := servers["agentcore-web-search"]; ok {
			t.Fatalf("agentcore-web-search must be absent without gateway URL: %#v", servers)
		}
		if _, ok := servers["tavily"]; !ok {
			t.Fatalf("tavily must be delivered when preset is gated out: %#v", servers)
		}
		if !strings.Contains(stderr, agentcoremcp.GatewayEnvVar) {
			t.Errorf("stderr must name %s when preset is skipped:\n%s", agentcoremcp.GatewayEnvVar, stderr)
		}
	})

	t.Run("off_restores_tavily_on_bedrock", func(t *testing.T) {
		packs := capabilityPacks(t, "claude", "bedrock")
		vars := bedrockSearchJailVars(t, packs, makeUserTavily(true), map[string]string{"claude": "bedrock"}, map[string]string{
			agentcoremcp.GatewayEnvVar: testAgentCoreGateway,
			"TAVILY_API_KEY":           "tvly-test",
		})
		e, _ := renderBedrockSearchJail(t, packs, vars)
		servers := renderedMCPServers(t, e, "claude")
		if _, ok := servers["agentcore-web-search"]; ok {
			t.Fatalf("agentcore-web-search must be absent when set to off: %#v", servers)
		}
		if _, ok := servers["tavily"]; !ok {
			t.Fatalf("tavily must be restored when agentcore-web-search is off: %#v", servers)
		}
	})

	t.Run("tavily_untouched_on_kilo", func(t *testing.T) {
		packs := capabilityPacks(t, "claude", "bedrock", "kilo")
		vars := bedrockSearchJailVars(t, packs, makeUserTavily(false), map[string]string{"claude": "kilo"}, map[string]string{
			agentcoremcp.GatewayEnvVar: testAgentCoreGateway,
			"TAVILY_API_KEY":           "tvly-test",
		})
		e, _ := renderBedrockSearchJail(t, packs, vars)
		servers := renderedMCPServers(t, e, "claude")
		if _, ok := servers["agentcore-web-search"]; ok {
			t.Fatalf("agentcore-web-search must not reach kilo: %#v", servers)
		}
		if _, ok := servers["tavily"]; !ok {
			t.Fatalf("tavily must remain delivered on kilo: %#v", servers)
		}
	})
}

func TestBedrockWebSearchMissingEnvWarningScopedToBedrockPlatform(t *testing.T) {
	renderWithLogs := func(t *testing.T, packs []*packload.Pack, vars map[string]string) (stderr, logOnly string) {
		t.Helper()
		var errBuf, logBuf bytes.Buffer
		e := &Env{
			Home:      t.TempDir(),
			Workspace: t.TempDir(),
			Vars:      vars,
			Stderr:    &errBuf,
			LogOnly:   &logBuf,
		}
		ConfigurePackSurfaces(e, packs)
		if failures := e.GenFailures(); len(failures) > 0 {
			t.Fatalf("boot render failed: %v", failures)
		}
		return errBuf.String(), logBuf.String()
	}

	t.Run("quiet_on_terminal_when_no_agent_uses_bedrock_platform", func(t *testing.T) {
		packs := capabilityPacks(t, "pi", "copilot-auth", "bedrock")
		vars := bedrockSearchJailVars(t, packs, nil, map[string]string{"pi": "copilot"}, nil)
		stderr, logOnly := renderWithLogs(t, packs, vars)
		if strings.Contains(stderr, agentcoremcp.GatewayEnvVar) || strings.Contains(stderr, "agentcore-web-search") {
			t.Errorf("stderr must not warn about agentcore-web-search when no active profile uses aws-bedrock:\n%s", stderr)
		}
		if !strings.Contains(logOnly, agentcoremcp.GatewayEnvVar) {
			t.Errorf("boot.log (LogOnly) should record the informational note:\n%s", logOnly)
		}
	})

	t.Run("quiet_on_terminal_when_no_profile_is_active", func(t *testing.T) {
		packs := capabilityPacks(t, "claude", "bedrock")
		vars := bedrockSearchJailVars(t, packs, nil, nil, nil)
		stderr, logOnly := renderWithLogs(t, packs, vars)
		if strings.Contains(stderr, agentcoremcp.GatewayEnvVar) {
			t.Errorf("stderr must not warn when no profile uses aws-bedrock:\n%s", stderr)
		}
		if !strings.Contains(logOnly, agentcoremcp.GatewayEnvVar) {
			t.Errorf("boot.log (LogOnly) should record the informational note:\n%s", logOnly)
		}
	})

	t.Run("warns_on_terminal_when_active_profile_uses_bedrock_platform", func(t *testing.T) {
		packs := capabilityPacks(t, "claude", "bedrock")
		vars := bedrockSearchJailVars(t, packs, nil, map[string]string{"claude": "bedrock"}, nil)
		stderr, _ := renderWithLogs(t, packs, vars)
		if !strings.Contains(stderr, agentcoremcp.GatewayEnvVar) {
			t.Errorf("stderr must warn when an active profile uses aws-bedrock:\n%s", stderr)
		}
	})

	t.Run("warns_on_terminal_when_active_set_includes_bedrock_platform", func(t *testing.T) {
		packs := capabilityPacks(t, "claude", "kilo", "bedrock")
		vars := bedrockSearchJailVars(t, packs, nil, nil, nil)
		use := jsonx.NewOrderedMap()
		use.Set("claude", []any{"kilo", "bedrock"})
		vars["YOLO_USE_PROFILES"] = dumpJSON(t, use)
		stderr, _ := renderWithLogs(t, packs, vars)
		if !strings.Contains(stderr, agentcoremcp.GatewayEnvVar) {
			t.Errorf("stderr must warn when an active set includes aws-bedrock:\n%s", stderr)
		}
	})

	t.Run("non_platform_mcp_server_still_warns_without_active_profile", func(t *testing.T) {
		packs := capabilityPacks(t, "claude", "bedrock")
		userMCP := jsonx.NewOrderedMap()
		tav := jsonx.NewOrderedMap()
		tav.Set("command", "npx")
		tav.Set("args", []any{"-y", "tavily-mcp"})
		tav.Set("requires_env", []any{"TAVILY_API_KEY"})
		userMCP.Set("tavily", tav)
		vars := bedrockSearchJailVars(t, packs, userMCP, nil, nil)
		stderr, _ := renderWithLogs(t, packs, vars)
		if !strings.Contains(stderr, "TAVILY_API_KEY") {
			t.Errorf("stderr must still warn for non-platform-gated MCP server:\n%s", stderr)
		}
	})
}
