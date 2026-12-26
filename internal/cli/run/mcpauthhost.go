package run

import (
	"encoding/json"
	"errors"
	"io"
	"runtime"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
	"github.com/mschulkind-oss/yolo-jail/internal/mcpauth"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	yruntime "github.com/mschulkind-oss/yolo-jail/internal/runtime"
)

var hostMCPAuthGOOS = runtime.GOOS

func packInstallsAgent(pack *packload.Pack, agent string) bool {
	if pack == nil || agent == "" {
		return false
	}
	for _, b := range pack.InstallBins() {
		if b == agent {
			return true
		}
	}
	return false
}

func hostFlockMCPPack(packs []*packload.Pack, agent string) *packload.Pack {
	for _, p := range packs {
		if !packInstallsAgent(p, agent) {
			continue
		}
		decl := p.Decl.MCPAuth
		if decl != nil && decl.Format == "json" && decl.Lock != nil && decl.Lock.Protocol == "flock" {
			return p
		}
	}
	return nil
}

func hostEligibleMCPShare(cfg *jsonx.OrderedMap, packs []*packload.Pack, agent, home, workspace string) (*jsonx.OrderedMap, []byte, bool) {
	if hostFlockMCPPack(packs, agent) == nil {
		return nil, nil, false
	}
	servers := packload.ComposeMCPServers(cfgMap(cfg, "mcp_servers"), packs, home)
	if servers == nil || len(servers.Keys()) == 0 {
		return nil, nil, false
	}
	in := LaunchInputContext{
		Workspace:           workspace,
		Home:                home,
		Runtime:             hostNotchRuntime,
		Container:           HostOnceJail,
		EffectiveMCPServers: servers,
		UserOnlyMCPServers:  servers,
		MCPScopes:           packload.MCPServerScopes(servers, servers),
		MCPProven:           true,
		MCPSignInStore:      config.MCPSignInStoreFile,
		HostAgent:           agent,
		HostPacks:           packs,
	}
	data, err := mcpShareFromPacks(in, packs)
	if err != nil {
		return nil, nil, false
	}
	var share mcpauth.Share
	if err := json.Unmarshal(data, &share); err != nil {
		return nil, nil, false
	}
	for _, r := range share.Replicas {
		if len(r.Shared) > 0 {
			return servers, data, true
		}
	}
	return nil, nil, false
}

// HostMCPAuthBrokerNotice returns the MA-D20 not-shared notice when `yolo host` runs an agent
// whose pack uses a file-backed flock MCP store (Codex) and `mcp_sign_in_store` is not "file",
// or "" when sharing is active or no eligible remote MCP servers exist.
func HostMCPAuthBrokerNotice(cfg *jsonx.OrderedMap, packs []*packload.Pack, agent, home, workspace string) string {
	if config.MCPSignInStoreFrom(cfg) == config.MCPSignInStoreFile {
		return ""
	}
	if _, _, ok := hostEligibleMCPShare(cfg, packs, agent, home, workspace); !ok {
		return ""
	}
	return agent + " keeps MCP sign-ins in its own credential store here, so they are not shared. To share them: yolo config set mcp_sign_in_store file --user"
}

// StartHostMCPAuthBroker spawns `mcp-auth-broker` on Linux for `yolo host` when
// `mcp_sign_in_store = "file"` and the launched agent's pack uses a flock MCP store with at
// least one eligible user-level remote MCP server. The returned stop func stops the broker
// and removes its share file when the agent exits.
func StartHostMCPAuthBroker(cfg *jsonx.OrderedMap, packs []*packload.Pack, agent, home, workspace string, stderr io.Writer) (func(), error) {
	if hostMCPAuthGOOS != "linux" || config.MCPSignInStoreFrom(cfg) != config.MCPSignInStoreFile {
		return nil, nil
	}
	servers, _, ok := hostEligibleMCPShare(cfg, packs, agent, home, workspace)
	if !ok {
		return nil, nil
	}
	effectiveJSON, err := jsonx.DumpsCompact(servers)
	if err != nil {
		return nil, err
	}
	o := &Options{
		Stdout:            stderr,
		Stderr:            stderr,
		Workspace:         workspace,
		IsMacOS:           paths.IsMacOS,
		reachSubject:      agent,
		mountsNoWorkspace: true,
		hostHome:          home,
		hostAgent:         agent,
		mcpSignInStore:    config.MCPSignInStoreFile,
		hostPacks:         packs,
		launchInputMCP: frozenLaunchMCP{
			Proven:        true,
			EffectiveJSON: effectiveJSON,
			UserOnlyJSON:  effectiveJSON,
		},
	}
	fillDefaults(o)
	set := loopholes.NewSet(loopholes.DiscoverOptions{
		LoopholesConfig:   loopholes.LaunchBlock(cfg),
		PackModules:       packLoopholeModules(packs),
		PackSupersessions: packSupersessions(packs),
	})
	cname := yruntime.FromWorkspace(workspace)
	allow := func(name string) bool { return name == selectedMCPHostService }
	o.notePackHostExec(packs, allow)
	guard, gerr := o.takeHostDaemonSpawnGuard(cname)
	if gerr != nil {
		return nil, errors.New(hostDaemonSpawnGuardProblem(cname, gerr))
	}
	handles := o.startLoopholesMatching(set, cname, hostNotchRuntime, cfg, allow)
	guard.Close()
	if o.startupRefusal != nil {
		o.endServicesSession(handles)
		return nil, o.startupRefusal
	}
	if len(handles) == 0 {
		o.endServicesSession(handles)
		return nil, nil
	}
	return func() { o.endServicesSession(handles) }, nil
}

// HostMCPAuthShare returns the replica share the Linux host broker is started with for this
// launch (`{ "root": { "dir": <home> } }` replicas), or nil when no replica is eligible.
func HostMCPAuthShare(cfg *jsonx.OrderedMap, packs []*packload.Pack, agent, home, workspace string) []byte {
	_, data, ok := hostEligibleMCPShare(cfg, packs, agent, home, workspace)
	if !ok {
		return nil
	}
	return data
}
