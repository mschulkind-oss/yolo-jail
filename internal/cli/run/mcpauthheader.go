package run

// mcpauthheader.go is the header route at `yolo host` (docs/design/mcp-auth-sharing.md §9.6, the
// plan's ID-22): `yolo mcp-auth header <server>` run on the host, where no broker runs for the
// caller, answers from the broker's own canonical store with the daemon's own code
// (mcpauthdaemon.HostHeader), so a sign-in any jail's broker or a `yolo host` session adopted is
// served to an agent at the host too.

import (
	"context"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/claudeview"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholes"
	"github.com/mschulkind-oss/yolo-jail/internal/mcpauth"
	"github.com/mschulkind-oss/yolo-jail/internal/mcpauthdaemon"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

// hostHeaderGOOS is the host OS the route reads, a variable so a test can stand in for a Mac.
var hostHeaderGOOS = runtime.GOOS

// HostHeaderShare is the share the host's header route answers with: cfg is the user-scope
// config and packs its selection, as at `yolo host`, where every server composed is the user's
// (mcp-auth-sharing.md §6). Linux sources describe placement/capture facts; the
// short-lived header reader never opens them for adoption or writeback. On darwin the only
// source is Claude's login Keychain item (KH-D1), and only when the credential view is off.
func HostHeaderShare(cfg *jsonx.OrderedMap, packs []*packload.Pack, home, workspace string) (mcpauth.Share, error) {
	servers := packload.ComposeMCPServers(cfgMap(cfg, "mcp_servers"), packs, home)
	wsCfg, _ := config.LoadWorkspaceConfig(workspace, true, func(string) {})
	approved, _ := config.ReadApprovedAuthServices(workspace)
	grants, _ := config.ResolveAuthServiceGrants(cfg, wsCfg, approved)
	in := LaunchInputContext{Workspace: workspace, Container: HostOnceJail, EffectiveMCPServers: servers,
		UserOnlyMCPServers: cfgMap(cfg, "mcp_servers"), MCPScopes: packload.MCPServerScopes(servers, cfgMap(cfg, "mcp_servers")), MCPProven: true,
		GrantedAuthServices: grants.Granted, GrantedMCPServers: mcpServerGrantsIn(cfg, workspace)}
	if in.UserOnlyMCPServers == nil {
		in.UserOnlyMCPServers = servers
		in.MCPScopes = packload.MCPServerScopes(servers, servers)
	}
	share := mcpauth.Share{Version: 1, Jail: HostOnceJail, Workspace: workspace, WrittenAt: time.Now().UTC(), Replicas: []mcpauth.Replica{}}
	var err error
	if hostHeaderGOOS == "linux" {
		if share.Once, share.Sources, err = onceShareFrom(in, packs, func(_ *packload.Pack, store string) string {
			return filepath.Join(home, filepath.FromSlash(path.Dir(store)))
		}); err != nil {
			return mcpauth.Share{}, err
		}
	}
	if hostHeaderGOOS == "darwin" {
		environ := os.Environ()
		claudeOnly := func(pack *packload.Pack, store string) string {
			if pack.Name != "claude" || environValue(environ, claudeview.SecureStorageEnv) != "" {
				return ""
			}
			return filepath.Join(home, filepath.FromSlash(path.Dir(store)))
		}
		if share.Once, share.Sources, err = onceShareFrom(in, packs, claudeOnly); err != nil {
			return mcpauth.Share{}, err
		}
		storageDir, service, account := claudeKeychainIdentity(environ, home)
		for i := range share.Sources {
			if share.Sources[i].Pack != "claude" {
				continue
			}
			share.Sources[i].Dir = storageDir
			share.Sources[i].Store = ""
			share.Sources[i].Keychain = &mcpauth.KeychainSource{Service: service, Account: account}
			if err := share.Sources[i].Validate(); err != nil {
				return mcpauth.Share{}, err
			}
		}
	}
	if len(share.Once) == 0 {
		if share.Once, err = onceServersOf(in); err != nil {
			return mcpauth.Share{}, err
		}
	}
	share.SignIn = hostDeliveredMCPSignIn(share.Once, packs, home, share.Sources)
	names := []string{}
	for _, pack := range packs {
		if pack != nil {
			names = append(names, pack.Name)
		}
	}
	share.SignIn.Advice = MCPAdviceContext(cfg, packs, names)
	return share, nil
}

// HostHeader strictly issues an unexpired token from existing canonical state;
// it never redeems or writes back. A refusal names the next step.
func HostHeader(ctx context.Context, share mcpauth.Share, server string, warn func(string)) (string, error) {
	return mcpauthdaemon.HostHeader(ctx, loopholes.StateDirFor(selectedMCPHostService), share, server, warn)
}
