package config

// mcpservergrants.go is the default-off per-workspace grant for existing `mcp_servers.<srv>` entries
// that are `sign_in = "once"` and do not bind an auth_service (GS-D5, OQ-GS2 Option B). It is the
// parallel of authservicegrants.go: the user's ceiling is [allow.mcp_servers] (always, on_request,
// never), the workspace asks with [requests].mcp_servers, and the human's gate approval is the
// host-only <cname>.mcp-servers.json record. Keeping it apart from [allow.auth_services] stops a
// server name and an auth_service name from colliding.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/runtime"
)

// mcpServersName is the core-owned mcp_servers table under [allow] and [requests]: neither a broker
// source nor a pack, so the readers skip it and validateMCPServerGrantsConfig judges it.
const mcpServersName = "mcp_servers"

const mcpServersApprovalSuffix = ".mcp-servers.json"

// ApprovalMCPServersPath returns the host-only per-workspace approval record path for legacy
// `sign_in = "once"` MCP server grants: $HOME/.local/share/yolo-jail/approvals/<container-name>.mcp-servers.json.
func ApprovalMCPServersPath(workspace string) string {
	if workspace == "" {
		workspace = cwd()
	}
	return filepath.Join(paths.ApprovalsDir(), runtime.FromWorkspace(workspace)+mcpServersApprovalSuffix)
}

// ReadMCPServerCeiling extracts [allow.mcp_servers] from userCfg (absent or empty: default-off).
func ReadMCPServerCeiling(userCfg *jsonx.OrderedMap) (AuthServiceCeiling, error) {
	var ceiling AuthServiceCeiling
	if userCfg == nil {
		return ceiling, nil
	}
	rawAllow, hasAllow := userCfg.Get("allow")
	if !hasAllow || rawAllow == nil {
		return ceiling, nil
	}
	allowMap, ok := asMap(rawAllow)
	if !ok {
		return ceiling, nil
	}
	rawMCP, hasMCP := allowMap.Get(mcpServersName)
	if !hasMCP || rawMCP == nil {
		return ceiling, nil
	}
	mcpMap, ok := asMap(rawMCP)
	if !ok {
		return ceiling, errors.New("config.allow.mcp_servers: expected an object")
	}
	for _, key := range mcpMap.Keys() {
		if key != "always" && key != "on_request" && key != "never" {
			return ceiling, fmt.Errorf("config.allow.mcp_servers.%s: unknown key (expected always, on_request, or never)", key)
		}
	}
	var err error
	if ceiling.Always, err = readMCPServerNameList(mcpMap, "always", "config.allow.mcp_servers.always"); err != nil {
		return ceiling, err
	}
	if ceiling.OnRequest, err = readMCPServerNameList(mcpMap, "on_request", "config.allow.mcp_servers.on_request"); err != nil {
		return ceiling, err
	}
	if ceiling.Never, err = readMCPServerNameList(mcpMap, "never", "config.allow.mcp_servers.never"); err != nil {
		return ceiling, err
	}
	return ceiling, nil
}

// ReadMCPServerRequests extracts [requests].mcp_servers from wsCfg.
func ReadMCPServerRequests(wsCfg *jsonx.OrderedMap) ([]string, error) {
	if wsCfg == nil {
		return nil, nil
	}
	rawReq, hasReq := wsCfg.Get("requests")
	if !hasReq || rawReq == nil {
		return nil, nil
	}
	reqMap, ok := asMap(rawReq)
	if !ok {
		return nil, nil
	}
	return readMCPServerNameList(reqMap, mcpServersName, "config.requests.mcp_servers")
}

// readMCPServerNameList reads a list of [mcp_servers.<name>] keys. Server names are the user's own
// table keys, not service names, so they are only required to be non-empty strings.
func readMCPServerNameList(m *jsonx.OrderedMap, key, path string) ([]string, error) {
	raw, present := m.Get(key)
	if !present || raw == nil {
		return nil, nil
	}
	items, ok := asList(raw)
	if !ok {
		return nil, fmt.Errorf("%s: expected a list of MCP server names", path)
	}
	out := make([]string, 0, len(items))
	seen := map[string]bool{}
	for idx, item := range items {
		name, ok := asStr(item)
		if !ok || name == "" {
			return nil, fmt.Errorf("%s[%d]: invalid MCP server name %s", path, idx, pyReprValue(item))
		}
		if !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	return out, nil
}

// ResolveMCPServerGrants computes the default-off per-workspace grant set for legacy
// `sign_in = "once"` MCP servers, with the same precedence as ResolveAuthServiceGrants: never
// refuses, always grants, on_request grants only with the gate's approval in approved.
func ResolveMCPServerGrants(userCfg, wsCfg *jsonx.OrderedMap, approved []string) (AuthServiceGrantResult, error) {
	var result AuthServiceGrantResult
	ceiling, err := ReadMCPServerCeiling(userCfg)
	if err != nil {
		return result, err
	}
	requested, err := ReadMCPServerRequests(wsCfg)
	if err != nil {
		return result, err
	}
	return resolveGrantSet(ceiling, requested, approved), nil
}

// ReadApprovedMCPServers reads the host-only per-workspace approval record for MCP server grants.
// A missing file is default-off: nil, nil.
func ReadApprovedMCPServers(workspace string) ([]string, error) {
	data, err := os.ReadFile(ApprovalMCPServersPath(workspace))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read mcp_servers approval record: %w", err)
	}
	var rec authServiceApprovalRecord
	if err := json.Unmarshal(data, &rec); err != nil {
		return nil, fmt.Errorf("parse mcp_servers approval record: %w", err)
	}
	out := make([]string, 0, len(rec.Approved))
	for _, name := range rec.Approved {
		if name != "" {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out, nil
}

// WriteApprovedMCPServers persists the host-only per-workspace MCP server approval record at 0600.
func WriteApprovedMCPServers(workspace string, approved []string) error {
	path := ApprovalMCPServersPath(workspace)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	clean := make([]string, 0, len(approved))
	seen := map[string]bool{}
	for _, name := range approved {
		if name == "" {
			return fmt.Errorf("invalid mcp_servers name %q", name)
		}
		if !seen[name] {
			seen[name] = true
			clean = append(clean, name)
		}
	}
	sort.Strings(clean)
	data, err := json.MarshalIndent(authServiceApprovalRecord{Version: 1, Approved: clean}, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return os.WriteFile(path, data, 0o600)
}

// CheckMCPServerGrant verifies that the legacy MCP server is granted to workspace. Anything else
// is refused (default-off) with the next step on the host.
func CheckMCPServerGrant(workspace string, userCfg, wsCfg *jsonx.OrderedMap, server string) error {
	approved, err := ReadApprovedMCPServers(workspace)
	if err != nil {
		return err
	}
	res, err := ResolveMCPServerGrants(userCfg, wsCfg, approved)
	if err != nil {
		return err
	}
	switch res.StatusOf(server) {
	case AuthServiceGrantGranted:
		return nil
	case AuthServiceGrantPending:
		return fmt.Errorf("mcp_servers %q is requested by this workspace and permitted by allow.mcp_servers.on_request, "+
			"but has not been approved at the workspace gate yet; approve it on the host before launching", server)
	default:
		return fmt.Errorf("mcp_servers %q is not granted to this workspace (default-off); "+
			"add %q to [requests].mcp_servers with `yolo request mcp_servers %s` and allow it with `yolo allow mcp_servers on_request %s`",
			server, server, server, server)
	}
}

// validateMCPServerGrantsConfig judges the [allow.mcp_servers] and [requests].mcp_servers shapes.
func validateMCPServerGrantsConfig(config *jsonx.OrderedMap, errs *[]string) {
	if _, err := ReadMCPServerCeiling(config); err != nil {
		add(errs, err.Error())
	}
	if _, err := ReadMCPServerRequests(config); err != nil {
		add(errs, err.Error())
	}
}

// UserMCPServerDeclaringFile is the one user config file that declares [mcp_servers.<server>],
// as the physical path `yolo allow mcp_servers` writes to. It returns "" when no user file, or
// more than one, declares the server, and the caller keeps its default target then.
func UserMCPServerDeclaringFile(server string) string {
	_, sources, err := UserScopeConfigWithSources(false, func(string) {})
	if err != nil || sources == nil {
		return ""
	}
	files := map[string]bool{}
	for _, o := range sources.root.follow(mcpServersName + "." + server).origins() {
		if o.file == nil || o.file.role != editRoleUser || o.host != "" {
			continue
		}
		files[o.file.path] = true
	}
	if len(files) != 1 {
		return ""
	}
	for p := range files {
		return p
	}
	return ""
}
