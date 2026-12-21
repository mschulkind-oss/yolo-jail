package run

import (
	"runtime"
	"slices"
	"sort"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/mcpauth"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

func mcpUnavailableLines(packs []*packload.Pack, backend string) []string {
	var lines []string
	for _, pack := range packs {
		if pack == nil || pack.Decl == nil || pack.Decl.MCPAuth == nil {
			continue
		}
		decl := pack.Decl.MCPAuth
		if sharedStoreDir(pack, decl.Store) != "" {
			// The store itself is machine-wide (CL-D22), so its sign-ins already reach every jail;
			// what this backend lacks is a running broker, so the launcher keeps a sign_in = "once"
			// server itself (mcpauthboundary.go).
			when := onceTierWhen("container")
			if backend == "macos-user" {
				when = onceTierWhen("macos-user")
			}
			lines = append(lines, "MCP sign-ins for "+pack.Name+" live in one machine-wide file on "+backend+"; no broker runs here, so yolo itself takes over and refreshes a sign_in = \"once\" server's sign-in "+when+".")
			continue
		}
		lines = append(lines, "MCP sign-ins for "+pack.Name+" are not shared on "+backend+" in this yolo yet; each workspace signs in once ("+decl.LoginHint+"). To share them, use a Linux podman jail.")
	}
	return lines
}

func (o *Options) noteMCPAuthShare(in LaunchInputContext, data []byte) {
	share, err := mcpauth.DecodeShare(data)
	if err != nil {
		return
	} // writeLaunchInput already rejects this producer's invalid data.
	for _, replica := range share.Replicas {
		shared := make([]string, 0, len(replica.Shared))
		for _, s := range replica.Shared {
			shared = append(shared, s.Name)
		}
		if len(shared) > 0 {
			o.pr(o.Stderr).print("MCP sign-ins (" + replica.Pack + "): " + strings.Join(shared, ", ") + " eligible for a verified canonical copy at launch. A new native sign-in whose original headers cannot be proved stays in this workspace and is not harvested into user scope; use " + strings.ReplaceAll(replica.Decl.LoginHint, "{name}", "<name>") + " in each workspace until origin can be verified.")
		}
	}
	for _, w := range share.WithheldAuthServices {
		o.pr(o.Stderr).print("MCP server '" + w.Server + "' (bound to auth_service '" + w.Service + "') was withheld from this launch (default-off): request it with `yolo request auth_services " + w.Service + "` and allow it with `yolo allow auth_services on_request " + w.Service + "`.")
	}
	for _, server := range share.WithheldMCPServers {
		o.pr(o.Stderr).print("MCP server '" + server + "' (sign_in = \"once\") was withheld from this launch (default-off): its sign-in is one credential shared by every jail on this machine, but this workspace may use it only after it is granted. Request it with `yolo request mcp_servers " + server + "` and allow it with `yolo allow mcp_servers on_request " + server + "`.")
	}
	if len(share.Once) > 0 {
		names := make([]string, 0, len(share.Once))
		for _, server := range share.Once {
			names = append(names, server.Name)
		}
		for _, source := range share.Sources {
			hint := strings.ReplaceAll(source.Decl.LoginHint, "{name}", "<name>")
			o.pr(o.Stderr).print("MCP one sign-in: " + strings.Join(names, ", ") + " signs in once for every jail on this machine (" + hint +
				" in any jail); the host broker then holds its refresh token and keeps " + source.Pack + "'s copy fresh. " +
				source.Pack + " keeps all its MCP sign-ins in one machine-wide file, so every jail on this machine shares the credential; permission to use it is per workspace (granted servers only). " +
				"Follow adoptions and refreshes with yolo audit --service mcp-auth.")
		}
	}
	if in.Runtime != "podman" || runtime.GOOS != "linux" || !in.MCPProven {
		if in.Runtime != "podman" || runtime.GOOS != "linux" {
			// GS-D2: a granted auth_service server has no header route on this backend, so yolo
			// names the limitation at every launch; it is never suppressed.
			for _, line := range authServiceBackendLines(in) {
				o.pr(o.Stderr).print(line)
			}
			packs, err := loadPackTree(in.PackTree)
			if err != nil {
				o.pr(o.Stderr).print("MCP sign-in status is unavailable because the selected pack tree cannot be read; retry the launch with a readable pack tree.")
				return
			}
			backend := in.Runtime
			if in.Runtime == "podman" {
				backend = "podman on macOS"
			}
			for _, line := range mcpUnavailableLines(packs, backend) {
				o.pr(o.Stderr).print(line)
			}
			return
		}
		o.pr(o.Stderr).print(mcpUnprovenLine(in.MCPUnproven))
		return
	}
	names := make([]string, 0, len(in.MCPScopes))
	for name := range in.MCPScopes {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		scope := in.MCPScopes[name]
		if scope.Level != "workspace" {
			continue
		}
		raw, exists := in.EffectiveMCPServers.Get(name)
		if !exists {
			continue
		}
		server, ok := jsonx.Plain(raw).(map[string]any)
		if !ok || server["url"] == nil {
			continue
		}
		o.pr(o.Stderr).print("MCP sign-in " + name + " kept to this workspace (" + scope.Reason + "). Inspect it with yolo config why mcp_servers." + name + " before moving its declaration into user config.")
	}
}

// mcpUnprovenLine is the launch's one line when it could not tell which MCP servers are the
// user's own: no sign-in is shared, WHY (the reason frozenMCPForLaunch or the selection snapshot
// recorded, which names the pack and the check and ends in the next step), and a fallback next
// step only when no reason was recorded.
// authServiceBackendLines names each granted auth_service MCP server this backend cannot wire:
// without a header route (MCPHeaderRoute) the derive skips the server, and no access-token-only
// store entry is written, so the server is not reachable from this launch.
func authServiceBackendLines(in LaunchInputContext) []string {
	if in.UserOnlyMCPServers == nil {
		return nil
	}
	var lines []string
	for _, name := range in.UserOnlyMCPServers.Keys() {
		raw, _ := in.UserOnlyMCPServers.Get(name)
		server, ok := jsonx.Plain(raw).(map[string]any)
		if !ok {
			continue
		}
		service, _ := server["auth_service"].(string)
		if service == "" || !slices.Contains(in.GrantedAuthServices, service) {
			continue
		}
		lines = append(lines, "MCP server '"+name+"' (bound to auth_service '"+service+"') is not wired on "+in.Runtime+": this backend has no MCP header route, so yolo cannot deliver its token here. Use a Linux podman jail to reach it.")
	}
	return lines
}

func mcpUnprovenLine(why string) string {
	if why == "" {
		return "MCP sign-ins: no sign-in was shared, because which of your packs and servers are yours could not be proved. Retry the launch; if it recurs, check your packs with yolo pack ls."
	}
	return "MCP sign-ins: no sign-in was shared, because " + why + "."
}
