package config

// artifactgrants.go is the private shared-artifact grant (docs/design/shared-data-artifacts.md
// SDA-D2). A private [[artifacts]] entry (one that needs host credentials, local host files, or an
// authenticated endpoint) follows the core grant pattern of auth_services and mcp_servers: the
// user's ceiling is [allow.artifacts] (always, on_request, never), the workspace asks with
// [requests].artifacts, and the human's gate approval is the host-only <cname>.artifacts.json
// record. Approved is never parsed from TOML; it is resolved here from those three inputs and
// fails closed to false whenever one is missing or unreadable.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/runtime"
)

const (
	artifactsGrantName      = "artifacts"
	artifactsApprovalSuffix = ".artifacts.json"
	artifactsAllowKey       = "allow"
	artifactsRequestsKey    = "requests"
)

// ArtifactGrantKey is the canonical identifier of a private artifact grant: the trimmed ref when
// non-empty, otherwise the trimmed url.
func ArtifactGrantKey(ref, url string) string {
	if r := strings.TrimSpace(ref); r != "" {
		return r
	}
	return strings.TrimSpace(url)
}

// ApprovalArtifactsPath returns the host-only per-workspace approval record path for private
// artifact grants: $HOME/.local/share/yolo-jail/approvals/<container-name>.artifacts.json.
func ApprovalArtifactsPath(workspace string) string {
	if workspace == "" {
		workspace = cwd()
	}
	return filepath.Join(paths.ApprovalsDir(), runtime.FromWorkspace(workspace)+artifactsApprovalSuffix)
}

// ReadArtifactCeiling extracts [allow.artifacts] from userCfg (absent: default-off).
func ReadArtifactCeiling(userCfg *jsonx.OrderedMap) (AuthServiceCeiling, error) {
	var ceiling AuthServiceCeiling
	if userCfg == nil {
		return ceiling, nil
	}
	rawAllow, ok := userCfg.Get(artifactsAllowKey)
	if !ok || rawAllow == nil {
		return ceiling, nil
	}
	allowMap, ok := asMap(rawAllow)
	if !ok {
		return ceiling, nil
	}
	rawArt, ok := allowMap.Get(artifactsGrantName)
	if !ok || rawArt == nil {
		return ceiling, nil
	}
	artMap, ok := asMap(rawArt)
	if !ok {
		return ceiling, errors.New("config.allow.artifacts: expected an object")
	}
	for _, key := range artMap.Keys() {
		if key != "always" && key != "on_request" && key != "never" {
			return ceiling, fmt.Errorf("config.allow.artifacts.%s: unknown key (expected always, on_request, or never)", key)
		}
	}
	var err error
	if ceiling.Always, err = readArtifactKeyList(artMap, "always", "config.allow.artifacts.always"); err != nil {
		return ceiling, err
	}
	if ceiling.OnRequest, err = readArtifactKeyList(artMap, "on_request", "config.allow.artifacts.on_request"); err != nil {
		return ceiling, err
	}
	if ceiling.Never, err = readArtifactKeyList(artMap, "never", "config.allow.artifacts.never"); err != nil {
		return ceiling, err
	}
	return ceiling, nil
}

// ReadArtifactRequests extracts [requests].artifacts from wsCfg.
func ReadArtifactRequests(wsCfg *jsonx.OrderedMap) ([]string, error) {
	if wsCfg == nil {
		return nil, nil
	}
	rawReq, ok := wsCfg.Get(artifactsRequestsKey)
	if !ok || rawReq == nil {
		return nil, nil
	}
	reqMap, ok := asMap(rawReq)
	if !ok {
		return nil, nil
	}
	return readArtifactKeyList(reqMap, artifactsGrantName, "config.requests.artifacts")
}

// readArtifactKeyList reads a list of non-empty trimmed grant keys.
func readArtifactKeyList(m *jsonx.OrderedMap, key, path string) ([]string, error) {
	raw, present := m.Get(key)
	if !present || raw == nil {
		return nil, nil
	}
	items, ok := asList(raw)
	if !ok {
		return nil, fmt.Errorf("%s: expected a list of artifact keys (ref or url)", path)
	}
	out := make([]string, 0, len(items))
	seen := map[string]bool{}
	for idx, item := range items {
		s, ok := asStr(item)
		k := strings.TrimSpace(s)
		if !ok || k == "" || hasASCIIControl(k) {
			return nil, fmt.Errorf("%s[%d]: invalid artifact key %s (expected a non-empty ref or url with no control characters)", path, idx, pyReprValue(item))
		}
		if !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
	}
	return out, nil
}

// hasASCIIControl reports whether s holds an ASCII control character (U+0000..U+001F or U+007F).
func hasASCIIControl(s string) bool {
	for i := 0; i < len(s); i++ {
		if c := s[i]; c < 0x20 || c == 0x7f {
			return true
		}
	}
	return false
}

// ResolveArtifactGrants computes the default-off grant set for private artifacts with the same
// precedence as the other core grants: never refuses, always grants, on_request grants only with
// the gate's approval in approved.
func ResolveArtifactGrants(userCfg, wsCfg *jsonx.OrderedMap, approved []string) (AuthServiceGrantResult, error) {
	var result AuthServiceGrantResult
	ceiling, err := ReadArtifactCeiling(userCfg)
	if err != nil {
		return result, err
	}
	requested, err := ReadArtifactRequests(wsCfg)
	if err != nil {
		return result, err
	}
	return resolveGrantSet(ceiling, requested, approved), nil
}

// ReadApprovedArtifacts reads the host-only approval record. A missing file is default-off.
func ReadApprovedArtifacts(workspace string) ([]string, error) {
	data, err := os.ReadFile(ApprovalArtifactsPath(workspace))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read artifacts approval record: %w", err)
	}
	var rec authServiceApprovalRecord
	if err := json.Unmarshal(data, &rec); err != nil {
		return nil, fmt.Errorf("parse artifacts approval record: %w", err)
	}
	if rec.Version != 1 {
		return nil, fmt.Errorf("artifacts approval record: unsupported version %d (expected 1)", rec.Version)
	}
	out := make([]string, 0, len(rec.Approved))
	for _, k := range rec.Approved {
		if k != "" {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out, nil
}

// WriteApprovedArtifacts persists the host-only approval record at 0600 with version 1.
func WriteApprovedArtifacts(workspace string, approved []string) error {
	path := ApprovalArtifactsPath(workspace)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	clean := make([]string, 0, len(approved))
	seen := map[string]bool{}
	for _, k := range approved {
		if k == "" {
			return fmt.Errorf("invalid artifact key %q", k)
		}
		if !seen[k] {
			seen[k] = true
			clean = append(clean, k)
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

// ResolveArtifactApprovals sets Approved on each declared private artifact in arts from the user
// ceiling, the workspace requests, and the host record for workspace. Any unreadable input leaves
// every artifact unapproved and returns the error (fail closed).
// LiveArtifactGrant re-checks, at the moment of use, whether the private artifact key is granted
// for workspace: the user ceiling, the workspace request, and the host-only approval record are
// read again. Any unreadable input, or a key that is not granted, returns false (fail-closed).
func LiveArtifactGrant(workspace, key string) (bool, error) {
	userPath := paths.UserConfigPath()
	userCfg, err := loadUserScopeConfig(userPath, userPath, false, func(string) {})
	if err != nil {
		return false, err
	}
	wsCfg, err := loadValidationWorkspaceConfig(workspace)
	if err != nil {
		return false, err
	}
	approved, err := ReadApprovedArtifacts(workspace)
	if err != nil {
		return false, err
	}
	res, err := ResolveArtifactGrants(userCfg, wsCfg, approved)
	if err != nil {
		return false, err
	}
	return res.StatusOf(key) == AuthServiceGrantGranted, nil
}

func ResolveArtifactApprovals(workspace string, arts []ArtifactConfig) error {
	for i := range arts {
		arts[i].Approved = false
	}
	anyPrivate := false
	for i := range arts {
		anyPrivate = anyPrivate || arts[i].NeedsApproval
	}
	if !anyPrivate {
		// Public artifacts need zero approval (SDA-D2): no config is read for them.
		return nil
	}
	userPath := paths.UserConfigPath()
	userCfg, err := loadUserScopeConfig(userPath, userPath, false, func(string) {})
	if err != nil {
		return err
	}
	wsCfg, err := loadValidationWorkspaceConfig(workspace)
	if err != nil {
		return err
	}
	approved, err := ReadApprovedArtifacts(workspace)
	if err != nil {
		return err
	}
	res, err := ResolveArtifactGrants(userCfg, wsCfg, approved)
	if err != nil {
		return err
	}
	for i := range arts {
		if !arts[i].NeedsApproval {
			continue
		}
		key := ArtifactGrantKey(arts[i].Ref, arts[i].URL)
		arts[i].Approved = res.StatusOf(key) == AuthServiceGrantGranted
	}
	return nil
}

// validateArtifactGrantsConfig judges the [allow.artifacts] and [requests].artifacts shapes.
func validateArtifactGrantsConfig(config *jsonx.OrderedMap, errs *[]string) {
	if _, err := ReadArtifactCeiling(config); err != nil {
		add(errs, err.Error())
	}
	if _, err := ReadArtifactRequests(config); err != nil {
		add(errs, err.Error())
	}
}
