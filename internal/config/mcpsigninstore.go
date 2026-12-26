package config

import (
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
)

// MCPSignInStoreKey is the user-scope setting that selects whether agents use their own
// default MCP credential store ("agent", the default) or their file store ("file") at
// `yolo host` and `macos-user` so the broker can share sign-ins (MA-D19, MA-D20).
const (
	MCPSignInStoreKey   = "mcp_sign_in_store"
	MCPSignInStoreAgent = "agent"
	MCPSignInStoreFile  = "file"
)

// MCPSignInStore returns the user's configured `mcp_sign_in_store`, defaulting to "agent".
// Read from the user config directly: a workspace config may never set it (MA-D19).
func MCPSignInStore() string {
	return MCPSignInStoreFrom(UserScopeConfigOrEmpty())
}

// MCPSignInStoreFrom returns `mcp_sign_in_store` from cfg, defaulting to "agent".
func MCPSignInStoreFrom(cfg *jsonx.OrderedMap) string {
	if cfg == nil {
		return MCPSignInStoreAgent
	}
	v, _ := cfg.Get(MCPSignInStoreKey)
	if s, ok := v.(string); ok && s == MCPSignInStoreFile {
		return MCPSignInStoreFile
	}
	return MCPSignInStoreAgent
}

func mcpSignInStoreProjectRefusal() string {
	return "is user config only; run yolo config set " + MCPSignInStoreKey + " " + MCPSignInStoreFile + " --user"
}

func validateMCPSignInStore(config *jsonx.OrderedMap, workspace string, errs *[]string, edit ...*editValidationContext) {
	if v, present := config.Get(MCPSignInStoreKey); present && v != nil {
		if s, ok := asStr(v); !ok || (s != MCPSignInStoreAgent && s != MCPSignInStoreFile) {
			add(errs, "config."+MCPSignInStoreKey+`: must be "agent" or "file", got `+pyReprValue(v))
		}
	}
	wsCfg, err := loadValidationWorkspaceConfig(workspace, edit...)
	if err != nil || wsCfg == nil {
		return
	}
	if wsValue, atWorkspace := wsCfg.Get(MCPSignInStoreKey); atWorkspace && wsValue != nil && WorkspaceUserScopeOnlyKey(MCPSignInStoreKey) {
		add(errs, "config."+MCPSignInStoreKey+": "+mcpSignInStoreProjectRefusal())
	}
}
