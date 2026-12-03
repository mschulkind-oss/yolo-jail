package entrypoint

import (
	"fmt"
	"net/url"
	"sort"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/agentcfg/luahook"
	"github.com/mschulkind-oss/yolo-jail/internal/agentcfg/manifest"
	"github.com/mschulkind-oss/yolo-jail/internal/agentcoremcp"
)

func (e *Env) recordPlatformAndSupersededMCP(surface manifest.Surface, ctx *luahook.DeriveCtx) {
	if platWithheld := luahook.PlatformWithheldMCPServers(ctx); len(platWithheld) > 0 {
		if e.mcpPlatformWithheld == nil {
			e.mcpPlatformWithheld = map[manifest.SurfaceKey]map[string]string{}
		}
		e.mcpPlatformWithheld[surface.Key()] = platWithheld
	} else {
		delete(e.mcpPlatformWithheld, surface.Key())
	}

	if superseded := luahook.SupersededMCPServers(ctx); len(superseded) > 0 {
		if e.mcpSuperseded == nil {
			e.mcpSuperseded = map[string]map[string]string{}
		}
		if e.mcpSuperseded[surface.Agent] == nil {
			e.mcpSuperseded[surface.Agent] = map[string]string{}
		}
		for dropped, preset := range superseded {
			e.mcpSuperseded[surface.Agent][dropped] = preset
		}
	}

	if delivered := luahook.DeliveredPlatformMCPServers(ctx); len(delivered) > 0 {
		if e.mcpPlatformDelivered == nil {
			e.mcpPlatformDelivered = map[string][]string{}
		}
		for name := range delivered {
			e.mcpPlatformDelivered[name] = append(e.mcpPlatformDelivered[name], surface.Agent)
		}
	}
}

// supersededMCPNotices builds one deduplicated notice per (dropped server, superseding preset)
// pair across all rendered agents (docs/reference/mcp-configuration.md, BWS-D3).
func supersededMCPNotices(superseded map[string]map[string]string) []string {
	type pair struct{ dropped, preset string }
	byPair := map[pair]map[string]bool{}
	for agent, entries := range superseded {
		for dropped, preset := range entries {
			k := pair{dropped: dropped, preset: preset}
			if byPair[k] == nil {
				byPair[k] = map[string]bool{}
			}
			byPair[k][agent] = true
		}
	}
	pairs := make([]pair, 0, len(byPair))
	for k := range byPair {
		pairs = append(pairs, k)
	}
	sort.Slice(pairs, func(i, j int) bool {
		if pairs[i].dropped != pairs[j].dropped {
			return pairs[i].dropped < pairs[j].dropped
		}
		return pairs[i].preset < pairs[j].preset
	})
	var out []string
	for _, k := range pairs {
		agents := make([]string, 0, len(byPair[k]))
		for a := range byPair[k] {
			agents = append(agents, a)
		}
		sort.Strings(agents)
		out = append(out, fmt.Sprintf(
			"notice: MCP server '%s' skipped for %s — superseded by platform preset '%s' "+
				"(to use '%s' instead, set mcp_servers.%s = \"off\")",
			k.dropped, strings.Join(agents, ", "), k.preset, k.dropped, k.preset,
		))
	}
	return out
}

// agentCoreGatewayDisclosure returns the one-line launch disclosure naming the AgentCore
// gateway host when `agentcore-web-search` is delivered to at least one agent (§7).
func agentCoreGatewayDisclosure(e *Env, delivered map[string][]string) string {
	agents := delivered["agentcore-web-search"]
	if len(agents) == 0 {
		return ""
	}
	seen := map[string]bool{}
	unique := make([]string, 0, len(agents))
	for _, a := range agents {
		if !seen[a] {
			seen[a] = true
			unique = append(unique, a)
		}
	}
	sort.Strings(unique)

	rawURL := e.Getenv(agentcoremcp.GatewayEnvVar)
	if rawURL == "" {
		// Check per-agent env files when the variable was scoped to an agent.
		for _, a := range unique {
			if v, ok := agentEnvLookup(e, a)(agentcoremcp.GatewayEnvVar); ok && v != "" {
				rawURL = v
				break
			}
		}
	}
	host := "(unset)"
	if u, _, err := agentcoremcp.ParseGatewayURL(rawURL); err == nil {
		host = u.Hostname()
	} else if u, err := url.Parse(strings.TrimSpace(rawURL)); err == nil && u.Hostname() != "" {
		host = u.Hostname()
	}
	return fmt.Sprintf("MCP web search: agentcore-web-search via %s (for %s)", host, strings.Join(unique, ", "))
}
