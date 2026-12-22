package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/mcpauth"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/runtime"
)

const authServicesApprovalSuffix = ".auth-services.json"

// ApprovalAuthServicesPath returns the host-only per-workspace approval record path for
// [auth_services.*] grants: $HOME/.local/share/yolo-jail/approvals/<container-name>.auth-services.json.
func ApprovalAuthServicesPath(workspace string) string {
	if workspace == "" {
		workspace = cwd()
	}
	return filepath.Join(paths.ApprovalsDir(), runtime.FromWorkspace(workspace)+authServicesApprovalSuffix)
}

// AuthServiceCeiling is the user's [allow.auth_services] ceiling (GS-D4 §6).
// When absent or empty, zero services are granted to any workspace (default-off).
type AuthServiceCeiling struct {
	Always    []string
	OnRequest []string
	Never     []string
}

// AuthServiceGrantStatus is the resolved standing of a service for one workspace.
type AuthServiceGrantStatus string

const (
	AuthServiceGrantGranted AuthServiceGrantStatus = "granted"
	AuthServiceGrantPending AuthServiceGrantStatus = "pending"
	AuthServiceGrantDenied  AuthServiceGrantStatus = "denied"
)

// AuthServiceGrantResult holds the resolved per-workspace auth_services grant sets.
type AuthServiceGrantResult struct {
	Granted []string
	Pending []string
	Denied  []string
}

// IsGranted reports whether service is approved for this workspace.
func (r AuthServiceGrantResult) IsGranted(service string) bool {
	return slices.Contains(r.Granted, service)
}

// StatusOf returns the resolved standing of service for this workspace.
func (r AuthServiceGrantResult) StatusOf(service string) AuthServiceGrantStatus {
	if slices.Contains(r.Granted, service) {
		return AuthServiceGrantGranted
	}
	if slices.Contains(r.Pending, service) {
		return AuthServiceGrantPending
	}
	return AuthServiceGrantDenied
}

// ReadAuthServiceCeiling extracts [allow.auth_services] from userCfg.
func ReadAuthServiceCeiling(userCfg *jsonx.OrderedMap) (AuthServiceCeiling, error) {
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
	rawAS, hasAS := allowMap.Get("auth_services")
	if !hasAS || rawAS == nil {
		return ceiling, nil
	}
	asMap, ok := asMap(rawAS)
	if !ok {
		return ceiling, errors.New("config.allow.auth_services: expected an object")
	}
	for _, key := range asMap.Keys() {
		if key != "always" && key != "on_request" && key != "never" {
			return ceiling, fmt.Errorf("config.allow.auth_services.%s: unknown key (expected always, on_request, or never)", key)
		}
	}
	var err error
	if ceiling.Always, err = readServiceNameList(asMap, "always", "config.allow.auth_services.always"); err != nil {
		return ceiling, err
	}
	if ceiling.OnRequest, err = readServiceNameList(asMap, "on_request", "config.allow.auth_services.on_request"); err != nil {
		return ceiling, err
	}
	if ceiling.Never, err = readServiceNameList(asMap, "never", "config.allow.auth_services.never"); err != nil {
		return ceiling, err
	}
	return ceiling, nil
}

// ReadAuthServiceRequests extracts [requests].auth_services from wsCfg.
func ReadAuthServiceRequests(wsCfg *jsonx.OrderedMap) ([]string, error) {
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
	return readServiceNameList(reqMap, "auth_services", "config.requests.auth_services")
}

func readServiceNameList(m *jsonx.OrderedMap, key, path string) ([]string, error) {
	raw, present := m.Get(key)
	if !present || raw == nil {
		return nil, nil
	}
	items, ok := asList(raw)
	if !ok {
		return nil, fmt.Errorf("%s: expected a list of service names", path)
	}
	out := make([]string, 0, len(items))
	seen := map[string]bool{}
	for idx, item := range items {
		name, ok := asStr(item)
		if !ok || !mcpauth.ServiceNamePattern.MatchString(name) {
			return nil, fmt.Errorf("%s[%d]: invalid service name %s (must match [a-z0-9][a-z0-9_-]{0,63})", path, idx, pyReprValue(item))
		}
		if !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	return out, nil
}

// ResolveAuthServiceGrants computes the default-off per-workspace grant set from the user's
// ceiling ([allow.auth_services]), the workspace's requests ([requests].auth_services), and
// the workspace's approved gate record (approved).
func ResolveAuthServiceGrants(userCfg, wsCfg *jsonx.OrderedMap, approved []string) (AuthServiceGrantResult, error) {
	ceiling, err := ReadAuthServiceCeiling(userCfg)
	if err != nil {
		return AuthServiceGrantResult{}, err
	}
	requested, err := ReadAuthServiceRequests(wsCfg)
	if err != nil {
		return AuthServiceGrantResult{}, err
	}
	return resolveGrantSet(ceiling, requested, approved), nil
}

// resolveGrantSet is the default-off grant precedence shared by auth_services and mcp_servers:
// never refuses, always grants, on_request grants only once the workspace gate approved it.
func resolveGrantSet(ceiling AuthServiceCeiling, requested, approved []string) AuthServiceGrantResult {
	var result AuthServiceGrantResult
	neverSet := toStringSet(ceiling.Never)
	alwaysSet := toStringSet(ceiling.Always)
	onRequestSet := toStringSet(ceiling.OnRequest)
	approvedSet := toStringSet(approved)

	grantedSet := map[string]bool{}
	for svc := range alwaysSet {
		if !neverSet[svc] {
			grantedSet[svc] = true
		}
	}
	for _, svc := range requested {
		if neverSet[svc] {
			result.Denied = append(result.Denied, svc)
			continue
		}
		if alwaysSet[svc] {
			grantedSet[svc] = true
			continue
		}
		if onRequestSet[svc] {
			if approvedSet[svc] {
				grantedSet[svc] = true
			} else {
				result.Pending = append(result.Pending, svc)
			}
			continue
		}
		result.Denied = append(result.Denied, svc)
	}
	for svc := range grantedSet {
		result.Granted = append(result.Granted, svc)
	}
	sort.Strings(result.Granted)
	sort.Strings(result.Pending)
	sort.Strings(result.Denied)
	return result
}

func toStringSet(items []string) map[string]bool {
	out := make(map[string]bool, len(items))
	for _, item := range items {
		out[item] = true
	}
	return out
}

// authServiceApprovalSchemaVersion is the only approval record schema this reader accepts. A
// missing, zero, negative, or other version fails closed rather than granting from an unknown layout.
const authServiceApprovalSchemaVersion = 1

type authServiceApprovalRecord struct {
	Version  int      `json:"version"`
	Approved []string `json:"approved"`
}

// ReadApprovedAuthServices reads the host-only per-workspace approval record for
// auth_services. Missing file returns nil, nil (default-off). A record whose version is missing
// or not authServiceApprovalSchemaVersion is an error, so nothing is granted from it.
func ReadApprovedAuthServices(workspace string) ([]string, error) {
	path := ApprovalAuthServicesPath(workspace)
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read auth_services approval record: %w", err)
	}
	var rec authServiceApprovalRecord
	if err := json.Unmarshal(data, &rec); err != nil {
		return nil, fmt.Errorf("parse auth_services approval record: %w", err)
	}
	if rec.Version != authServiceApprovalSchemaVersion {
		return nil, fmt.Errorf("auth_services approval record %s has missing or unsupported version %d (supported: %d); refusing to grant from it, so re-approve the services with `yolo request auth_services` and `yolo config apply`", path, rec.Version, authServiceApprovalSchemaVersion)
	}
	out := make([]string, 0, len(rec.Approved))
	for _, svc := range rec.Approved {
		if mcpauth.ServiceNamePattern.MatchString(svc) {
			out = append(out, svc)
		}
	}
	sort.Strings(out)
	return out, nil
}

// WriteApprovedAuthServices persists the host-only per-workspace approval record at 0600.
func WriteApprovedAuthServices(workspace string, approved []string) error {
	path := ApprovalAuthServicesPath(workspace)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	clean := make([]string, 0, len(approved))
	seen := map[string]bool{}
	for _, svc := range approved {
		if !mcpauth.ServiceNamePattern.MatchString(svc) {
			return fmt.Errorf("invalid auth_service name %q", svc)
		}
		if !seen[svc] {
			seen[svc] = true
			clean = append(clean, svc)
		}
	}
	sort.Strings(clean)
	data, err := json.MarshalIndent(authServiceApprovalRecord{Version: 1, Approved: clean}, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	// Atomic replace: a live daemon re-reading the record sees the old or the new set, never a torn one.
	return writeFileAtomic(path, data)
}

// LiveAuthServiceGrant re-resolves, now, whether workspace still grants service (GS-D5,
// generalized-service-sign-in.md §6). It reads the user's current [allow.auth_services] ceiling,
// the workspace's current [requests].auth_services, and the host-only approval record. It never
// reads loopholegrant's operational grant file, and it fails closed: any unreadable input is an
// error, and an error means the grant is not held.
func LiveAuthServiceGrant(workspace, service string) error {
	if workspace == "" {
		return fmt.Errorf("auth_service %q: no workspace is bound to this request, so nothing was sent", service)
	}
	userCfg, err := UserScopeConfig(true, func(string) {})
	if err != nil {
		return fmt.Errorf("auth_service %q: cannot read user config, so nothing was sent: %w", service, err)
	}
	wsCfg, err := LoadWorkspaceConfig(workspace, true, func(string) {})
	if err != nil {
		return fmt.Errorf("auth_service %q: cannot read the workspace config, so nothing was sent: %w", service, err)
	}
	approved, err := ReadApprovedAuthServices(workspace)
	if err != nil {
		return fmt.Errorf("auth_service %q: %w, so nothing was sent", service, err)
	}
	res, err := ResolveAuthServiceGrants(userCfg, wsCfg, approved)
	if err != nil {
		return fmt.Errorf("auth_service %q: cannot resolve grants, so nothing was sent: %w", service, err)
	}
	if !res.IsGranted(service) {
		return fmt.Errorf("auth_service %q is not granted to this workspace now (revoked or not approved), so nothing was sent; "+
			"re-approve it with `yolo request auth_services %s` and `yolo allow auth_services on_request %s`, then run `yolo config apply`", service, service, service)
	}
	return nil
}

// CheckAuthServiceGrant verifies that service is granted to workspace under the default-off
// per-workspace grant gate. Unapproved workspaces are refused with an actionable next step.
func CheckAuthServiceGrant(workspace string, userCfg, wsCfg *jsonx.OrderedMap, service string) error {
	approved, err := ReadApprovedAuthServices(workspace)
	if err != nil {
		return err
	}
	res, err := ResolveAuthServiceGrants(userCfg, wsCfg, approved)
	if err != nil {
		return err
	}
	switch res.StatusOf(service) {
	case AuthServiceGrantGranted:
		return nil
	case AuthServiceGrantPending:
		return fmt.Errorf("auth_service %q is requested by this workspace and permitted by allow.auth_services.on_request, "+
			"but has not been approved at the workspace gate yet; approve it on the host before launching", service)
	default:
		return fmt.Errorf("auth_service %q is not granted to this workspace (default-off); "+
			"add %q to [requests].auth_services with `yolo request auth_services %s` and allow it in your user config with `yolo allow auth_services on_request %s`",
			service, service, service, service)
	}
}

// authServicesName is the core-owned auth_services table under [allow] and [requests]: neither a
// broker source nor a pack, so the readers skip it and validateAuthServiceGrantsConfig judges it.
const authServicesName = "auth_services"

func validateAuthServiceGrantsConfig(config *jsonx.OrderedMap, errs *[]string) {
	if _, err := ReadAuthServiceCeiling(config); err != nil {
		add(errs, err.Error())
	}
	if _, err := ReadAuthServiceRequests(config); err != nil {
		add(errs, err.Error())
	}
}
