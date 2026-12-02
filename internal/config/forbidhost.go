package config

import (
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
)

// ForbidHostKey is the top-level user-scope policy switch forbidding `yolo host`
// on this machine (docs/design/environment-manager-user-stories.md US-D7).
const ForbidHostKey = "forbid_host"

// ForbidHostEnabled reports whether user config forbids `yolo host` on this machine
// (docs/design/environment-manager-user-stories.md US-D7).
//
// Default is false. Read directly from user scope so workspace/project config can
// never toggle it, and fails closed (false) on any read or parse error.
func ForbidHostEnabled() bool {
	return forbidHostValue(UserScopeConfigOrEmpty())
}

// forbidHostValue reads forbid_host out of an already-loaded user config.
func forbidHostValue(cfg *jsonx.OrderedMap) bool {
	v, present := cfg.Get(ForbidHostKey)
	if present && v != nil {
		b, ok := v.(bool)
		return ok && b
	}
	return false
}
