package check

import (
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/agentcoremcp"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

// agentCoreWebSearchReport validates AGENTCORE_WEB_SEARCH_GATEWAY whenever a composed
// provider declares platform = "aws-bedrock" (docs/design/bedrock-web-search.md, §7, BWS-D1,
// BWS-D2). When unset, check notes that the preset will be absent; when set to a malformed
// URL, check fails and names the expected AgentCore gateway host pattern.
func (o *Options) agentCoreWebSearchReport(r *reporter, loaded []*packload.Pack, merged *jsonx.OrderedMap, hydrated *config.HydratedEnv) {
	if !hasBedrockProvider(loaded, merged) {
		return
	}
	if mcpServerDisabled(merged, "agentcore-web-search") {
		return
	}

	rawURL := resolveAgentCoreGatewayURL(loaded, hydrated, o.getenv)
	if strings.TrimSpace(rawURL) == "" {
		r.note("AgentCore web search: " + agentcoremcp.GatewayEnvVar + " is not set — " +
			"the agentcore-web-search preset will be skipped on Bedrock profiles " +
			"(set it in a pack's [[env]], user [env], or env_sources)")
		return
	}
	u, region, err := agentcoremcp.ParseGatewayURL(rawURL)
	if err != nil {
		r.fail("AgentCore web search: "+err.Error(),
			"Set "+agentcoremcp.GatewayEnvVar+" to "+agentcoremcp.GatewayURLPattern+
				" (or disable the preset with `yolo config set mcp_servers.agentcore-web-search off --user`)")
		return
	}
	r.ok("AgentCore web search: " + u.Hostname() + " (region " + region + ")")
}

func hasBedrockProvider(loaded []*packload.Pack, merged *jsonx.OrderedMap) bool {
	var userProviders *jsonx.OrderedMap
	if merged != nil {
		if v, ok := merged.Get("providers"); ok {
			userProviders, _ = v.(*jsonx.OrderedMap)
		}
	}
	composed, err := packload.ComposeProviders(userProviders, loaded)
	if err != nil || composed == nil {
		return false
	}
	for _, name := range composed.Keys() {
		v, _ := composed.Get(name)
		row, ok := v.(*jsonx.OrderedMap)
		if !ok {
			continue
		}
		if p, ok := row.Get("platform"); ok && p == "aws-bedrock" {
			return true
		}
	}
	return false
}

func mcpServerDisabled(merged *jsonx.OrderedMap, name string) bool {
	if merged == nil {
		return false
	}
	v, ok := merged.Get("mcp_servers")
	if !ok {
		return false
	}
	servers, ok := v.(*jsonx.OrderedMap)
	if !ok {
		return false
	}
	entry, exists := servers.Get(name)
	if !exists {
		return false
	}
	return entry == nil || entry == "off"
}

func resolveAgentCoreGatewayURL(loaded []*packload.Pack, hydrated *config.HydratedEnv, getenv func(string) string) string {
	// 1. User [env] / env_sources (highest precedence over pack [[env]]).
	if hydrated != nil && hydrated.Values() != nil {
		if v, ok := hydrated.Values().Get(agentcoremcp.GatewayEnvVar); ok {
			if s, isStr := v.(string); isStr && strings.TrimSpace(s) != "" {
				return s
			}
		}
	}
	// 2. Pack [[env]] contributions (unconditional or platform = "aws-bedrock").
	var fromPack string
	for _, p := range loaded {
		if p == nil || p.Decl == nil {
			continue
		}
		if v := p.Decl.EnvContributions()[agentcoremcp.GatewayEnvVar]; v != "" {
			fromPack = v
		}
		for _, g := range p.Decl.GatedEnvContributions() {
			if g.Platform == "aws-bedrock" {
				if v := g.Vars[agentcoremcp.GatewayEnvVar]; v != "" {
					fromPack = v
				}
			}
		}
	}
	if strings.TrimSpace(fromPack) != "" {
		return fromPack
	}
	// 3. Ambient environment fallback.
	if getenv != nil {
		return getenv(agentcoremcp.GatewayEnvVar)
	}
	return ""
}
