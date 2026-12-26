package run

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/agentcfg/luahook"
	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/mcpauth"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

func produceMCPAuthShare(in LaunchInputContext) ([]byte, error) {
	// This slice has one kernel and Codex's flock. A different backend must never
	// receive an access-token replica as if its lock or credential store were known.
	if (in.Runtime != "podman" && in.Runtime != hostNotchRuntime) || runtime.GOOS != "linux" || !in.MCPProven {
		return json.Marshal(mcpauth.Share{Version: 1, Jail: in.Container, Workspace: in.Workspace, Home: shareHomeRel(in), WrittenAt: time.Now().UTC(), Replicas: []mcpauth.Replica{}})
	}
	var packs []*packload.Pack
	if in.Runtime == hostNotchRuntime && len(in.HostPacks) > 0 {
		packs = in.HostPacks
	} else {
		if in.PackTree == "" {
			return nil, fmt.Errorf("mcp-auth: selected staged pack tree is absent; retry the launch")
		}
		var err error
		packs, err = loadPackTree(in.PackTree)
		if err != nil {
			return nil, fmt.Errorf("mcp-auth: cannot read selected staged packs; retry with a readable pack tree: %w", err)
		}
	}
	return mcpShareFromPacks(in, packs)
}

func mcpShareFromPacks(in LaunchInputContext, packs []*packload.Pack) ([]byte, error) {
	share := mcpauth.Share{Version: 1, Jail: in.Container, Workspace: in.Workspace, Home: shareHomeRel(in), WrittenAt: time.Now().UTC(), Replicas: []mcpauth.Replica{}, SignIn: in.MCPSignIn}
	names := in.EffectiveMCPServers.Keys()
	sort.Strings(names)
	for _, pack := range packs {
		if pack == nil || pack.Decl == nil || pack.Decl.MCPAuth == nil {
			continue
		}
		decl := pack.Decl.MCPAuth
		if decl.Format != "json" || decl.Lock == nil || decl.Lock.Protocol != "flock" {
			continue
		}
		if in.Runtime == hostNotchRuntime {
			if in.MCPSignInStore != config.MCPSignInStoreFile {
				continue
			}
			if in.HostAgent != "" && !packInstallsAgent(pack, in.HostAgent) {
				continue
			}
		}
		var replica mcpauth.Replica
		if in.Runtime == hostNotchRuntime {
			if in.Home == "" || !filepath.IsAbs(in.Home) {
				return nil, fmt.Errorf("mcp-auth: %s: host home is unavailable", pack.Name)
			}
			replica = mcpauth.Replica{
				Pack:       pack.Name,
				DeriveFile: filepath.Join(pack.Root, "derive.lua"),
				RootDir:    &mcpauth.ReplicaRoot{Dir: filepath.Clean(in.Home)},
				Store:      filepath.ToSlash(path.Clean(decl.Store)),
				Lock:       *decl.Lock,
				Decl:       *decl,
				Shared:     []mcpauth.SharedEntry{},
			}
			replica.Lock.Path = filepath.ToSlash(path.Clean(decl.Lock.Path))
			replica.Decl.Lock = &replica.Lock
		} else {
			rootPart, store, lock, err := replicaPaths(decl.Store, decl.Lock.Path)
			if err != nil {
				return nil, fmt.Errorf("mcp-auth: %s: %w", pack.Name, err)
			}
			replica = mcpauth.Replica{Pack: pack.Name, DeriveFile: filepath.Join(pack.Root, "derive.lua"), Root: []string{"home", rootPart}, Store: store, Lock: *decl.Lock, Decl: *decl, Shared: []mcpauth.SharedEntry{}}
			replica.Lock.Path = lock
			replica.Decl.Lock = &replica.Lock
		}
		refs := make([]luahook.MCPServerRef, 0, len(names))
		identities := map[string]string{}
		clientIDs := map[string]string{}
		for _, name := range names {
			if in.MCPScopes[name].Level != "user" {
				continue
			}
			raw, _ := in.EffectiveMCPServers.Get(name)
			server, ok := jsonx.Plain(raw).(map[string]any)
			if !ok {
				continue
			}
			// Boot evaluates requires_env per agent and derives provider capability
			// eligibility. Neither per-agent environment nor provider facts are in
			// this frozen input; never infer eligibility from the host's environment.
			if _, conditional := server["requires_env"]; conditional {
				continue
			}
			if _, conditional := server["provides"]; conditional {
				continue
			}
			url, remote := server["url"].(string)
			if !remote || url == "" {
				continue
			}
			transport, _ := server["transport"].(string)
			if transport == "" {
				transport = "http"
			}
			// The pack's derive only renders declared remote transports.
			supported := false
			for _, form := range pack.Decl.MCPRemoteTransports() {
				if form == transport {
					supported = true
				}
			}
			if !supported {
				continue
			}
			headers := map[string]string{}
			if rawHeaders, ok := server["headers"].(map[string]any); ok {
				for key, value := range rawHeaders {
					v, ok := value.(string)
					if !ok {
						return nil, fmt.Errorf("mcp-auth: %s: invalid headers in approved MCP server", name)
					}
					headers[key] = v
				}
			}
			clientID := ""
			if oauth, ok := server["oauth"].(map[string]any); ok {
				clientID, _ = oauth["client_id"].(string)
			}
			digest, err := mcpIdentity(url, transport, headers, clientID)
			if err != nil {
				return nil, err
			}
			refs = append(refs, luahook.MCPServerRef{Name: name, URL: url, Transport: transport, Headers: headers, ClientID: clientID})
			identities[name] = digest
			clientIDs[name] = clientID
		}
		if len(refs) == 0 {
			continue
		}
		script := packload.DeriveScript(pack)
		if script == "" {
			return nil, fmt.Errorf("mcp-auth: selected pack %s has no store key function; repair its derive and retry", pack.Name)
		}
		keys, err := luahook.MCPAuthKeys(script, pack.Name, refs)
		if err != nil {
			return nil, fmt.Errorf("mcp-auth: selected pack %s cannot derive a store key: %w", pack.Name, err)
		}
		for _, server := range refs {
			key := keys[server.Name]
			if key == "" {
				return nil, fmt.Errorf("mcp-auth: %s: missing derived store key; repair the selected pack", server.Name)
			}
			replica.Shared = append(replica.Shared, mcpauth.SharedEntry{Name: server.Name, Identity: identities[server.Name], URL: server.URL, Key: key, ClientID: clientIDs[server.Name]})
		}
		share.Replicas = append(share.Replicas, replica)
	}
	if in.Runtime != hostNotchRuntime {
		var err error
		if share.Once, share.Sources, err = onceShare(in, packs); err != nil {
			return nil, err
		}
		onceAll, withheld, withheldMCP, err := onceServersAndWithheldOf(in)
		if err != nil {
			return nil, err
		}
		share.WithheldAuthServices = withheld
		share.WithheldMCPServers = withheldMCP
		// With no store to adopt from, the broker still serves the header route for these servers
		// (ID-22): a sign-in another jail's broker or `yolo host` adopted is in the one canonical
		// store, and an agent that sends the token as a header (pi) reads it from there. Nothing
		// adopts or writes back without a source, so OQ-MA8's both-or-neither rule for adoption holds.
		if len(share.Once) == 0 {
			share.Once = onceAll
		}
	}
	if err := share.Validate(); err != nil {
		return nil, err
	}
	return json.Marshal(share)
}

// onceShare is the one-sign-in half of the share (MA-D17, docs/design/mcp-auth-sharing.md
// §16 item 4): the user's own `sign_in = "once"` remote servers, and the machine-wide agent
// stores their sign-ins are adopted from. Both, or neither: a server with no store to adopt
// from is left to each agent's own sign-in (OQ-MA8).
//
// A store qualifies when its pack's `shared_credentials` hook links the declared store into a
// machine-scope directory and this launch bridges exactly that directory (CL-D22): every jail's
// agent then reads the one file the broker writes back to. Only a JSON store under
// proper-lockfile is supported here; flock stores are per-workspace replicas above.
func onceShare(in LaunchInputContext, packs []*packload.Pack) ([]mcpauth.OnceServer, []mcpauth.Source, error) {
	if in.SharedCredentialDir == "" {
		return nil, nil, nil
	}
	home := in.SharedCredentialHome
	if home == "" {
		home = paths.GlobalHome()
	}
	return onceShareFrom(in, packs, func(pack *packload.Pack, store string) string {
		dir := sharedStoreDir(pack, store)
		if dir == "" || filepath.Join(home, filepath.FromSlash(dir)) != in.SharedCredentialDir {
			return ""
		}
		return in.SharedCredentialDir
	})
}

// onceShareFrom is onceShare over any placement of the agents' stores: sourceDir is the absolute
// host directory pack's declared store is adopted from and written back to, "" for a pack whose
// store this launch does not act on. A jail's is the machine-wide bridged directory (onceShare);
// `yolo host`'s on Linux is the real home's own (HostOnceSession, ID-21).
func onceShareFrom(in LaunchInputContext, packs []*packload.Pack,
	sourceDir func(pack *packload.Pack, store string) string) ([]mcpauth.OnceServer, []mcpauth.Source, error) {
	if in.UserOnlyMCPServers == nil || in.EffectiveMCPServers == nil {
		return nil, nil, nil
	}
	var sources []mcpauth.Source
	for _, pack := range packs {
		if pack == nil || pack.Decl == nil || pack.Decl.MCPAuth == nil {
			continue
		}
		decl := pack.Decl.MCPAuth
		if decl.Format != "json" || decl.Lock == nil || decl.Lock.Protocol != "proper-lockfile" ||
			path.Dir(decl.Store) != path.Dir(decl.Lock.Path) {
			continue
		}
		dir := sourceDir(pack, decl.Store)
		if dir == "" {
			continue
		}
		adapter := packload.MCPAuthAdapterFor(pack)
		if adapter == "" && filepath.Base(pack.Name) != pack.Name {
			continue // no declared executable adapter: native plain, never capturable
		}
		source := mcpauth.Source{Pack: pack.Name, Adapter: adapter, DeriveFile: filepath.Join(pack.Root, "derive.lua"),
			Dir: dir, Store: path.Base(decl.Store), LockDir: path.Base(decl.Lock.Path), Decl: *decl}
		if err := source.Validate(); err != nil {
			return nil, nil, err
		}
		sources = append(sources, source)
	}
	if len(sources) == 0 {
		return nil, nil, nil
	}
	once, err := onceServersOf(in)
	if err != nil || len(once) == 0 {
		return nil, nil, err
	}
	return once, sources, nil
}

// onceServersOf is the user's own `sign_in = "once"` remote servers this launch composed, each
// with its identity: the list the broker adopts and refreshes for (onceShareFrom), and the one
// its header route serves (`yolo mcp-auth header`, docs/design/mcp-auth-sharing.md §9.6, ID-22).
// A server is served only under the name and identity listed here, so a workspace that changes
// a server's url or headers is refused rather than handed the user's token.
func onceServersOf(in LaunchInputContext) ([]mcpauth.OnceServer, error) {
	once, _, _, err := onceServersAndWithheldOf(in)
	return once, err
}

// onceServersAndWithheldOf returns the sign_in = "once" servers this launch shares, and the ones it
// withholds: an auth_service server the workspace lacks a grant for, and (GS-D5) a plain once server
// the workspace has no mcp_servers grant for. Withholding is default-off, so an empty grant set
// shares none of them.
func onceServersAndWithheldOf(in LaunchInputContext) ([]mcpauth.OnceServer, []mcpauth.WithheldAuthService, []string, error) {
	if in.UserOnlyMCPServers == nil || in.EffectiveMCPServers == nil {
		return nil, nil, nil, nil
	}
	names := in.UserOnlyMCPServers.Keys()
	sort.Strings(names)
	var once []mcpauth.OnceServer
	var withheld []mcpauth.WithheldAuthService
	var withheldMCP []string
	for _, name := range names {
		if in.MCPScopes[name].Level != "user" {
			continue
		}
		rawUser, _ := in.UserOnlyMCPServers.Get(name)
		userServer, _ := jsonx.Plain(rawUser).(map[string]any)
		raw, _ := in.EffectiveMCPServers.Get(name)
		server, ok := jsonx.Plain(raw).(map[string]any)
		if !ok {
			continue
		}
		authService, _ := userServer["auth_service"].(string)
		if authService == "" {
			authService, _ = server["auth_service"].(string)
		}
		if server["sign_in"] != config.MCPSignInOnce && authService == "" {
			continue
		}
		if authService != "" && !slices.Contains(in.GrantedAuthServices, authService) {
			withheld = append(withheld, mcpauth.WithheldAuthService{Server: name, Service: authService})
			continue
		}
		if authService == "" && !slices.Contains(in.GrantedMCPServers, name) {
			withheldMCP = append(withheldMCP, name)
			continue
		}
		url, _ := server["url"].(string)
		if url == "" {
			continue
		}
		transport, _ := server["transport"].(string)
		if transport == "" {
			transport = "http"
		}
		headers := map[string]string{}
		if rawHeaders, ok := server["headers"].(map[string]any); ok {
			for key, value := range rawHeaders {
				v, ok := value.(string)
				if !ok {
					return nil, nil, nil, fmt.Errorf("mcp-auth: %s: invalid headers in approved MCP server", name)
				}
				headers[key] = v
			}
		}
		clientID := ""
		if oauth, ok := server["oauth"].(map[string]any); ok {
			clientID, _ = oauth["client_id"].(string)
		}
		identity, err := mcpIdentity(url, transport, headers, clientID)
		if err != nil {
			return nil, nil, nil, err
		}
		once = append(once, mcpauth.OnceServer{Name: name, Identity: identity, URL: url, Transport: transport, ExpectedClientID: clientID, AuthService: authService})
	}
	return once, withheld, withheldMCP, nil
}

// sharedStoreDir is the home-relative machine-scope directory a pack's `shared_credentials`
// hook links store into, or "" when it links none: the generic form of
// claudeSharedCredentialDir, keyed by the pack's own declared store.
func sharedStoreDir(pack *packload.Pack, store string) string {
	for _, h := range pack.Decl.HookContributions() {
		if h.Name != entrypoint.HookSharedCredentials || h.SharedDir == "" || path.Clean(filepath.ToSlash(h.File)) != path.Clean(store) {
			continue
		}
		for _, d := range pack.Decl.SharedDirContributions() {
			if d == h.SharedDir {
				return path.Clean(filepath.ToSlash(h.SharedDir))
			}
		}
	}
	return ""
}

func replicaPaths(store, lock string) (string, string, string, error) {
	store = wsStateHomeRel("podman", store)
	lock = wsStateHomeRel("podman", lock)
	parts := strings.Split(filepath.ToSlash(store), "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" || !strings.HasPrefix(filepath.ToSlash(lock), parts[0]+"/") {
		return "", "", "", fmt.Errorf("store and lock must share a single declared home directory; correct the pack's mcp_auth paths")
	}
	return parts[0], parts[1], strings.TrimPrefix(filepath.ToSlash(lock), parts[0]+"/"), nil
}

func mcpIdentity(url, transport string, headers map[string]string, clientID string) (string, error) {
	var body bytes.Buffer
	enc := json.NewEncoder(&body)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(map[string]any{"url": url, "transport": transport, "headers": headers, "client_id": clientID}); err != nil {
		return "", err
	}
	sum := sha256.Sum256(bytes.TrimSuffix(body.Bytes(), []byte("\n")))
	return hex.EncodeToString(sum[:]), nil
}

// shareHomeRel is the share's Home: the launch's workspace home relative to <workspace>/.yolo, ""
// for the legacy home, so the broker reconciles the replicas of the home this launch binds
// (docs/reference/named-setups.md#state-per-setup; TestMCPAuthShareNamesTheLaunchsHome).
func shareHomeRel(in LaunchInputContext) string {
	rel, ok := paths.HomeStateRel(in.Workspace, in.Home)
	if !ok || rel == "home" {
		return ""
	}
	return rel
}
