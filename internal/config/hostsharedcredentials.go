package config

import (
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
)

// HostSharedCredentialsKey is the top-level user-scope opt-in for sharing machine-scope
// credentials with `yolo host -- <agent>` through yolo-managed host views
// (docs/design/universal-login-sharing.md §4.3, ULS-D2).
const HostSharedCredentialsKey = "host_shared_credentials"

// HostSharedCredentialsEnabled reports whether the user has opted into sharing machine-scope
// agent credentials with `yolo host -- <agent>` through yolo-managed host views
// (docs/design/universal-login-sharing.md ULS-D1, ULS-D2).
//
// Default is false (opt-in). Read directly from user scope so workspace/project config can
// never enable it, and fails closed (false) on any read or parse error.
func HostSharedCredentialsEnabled() bool {
	return hostSharedCredentialsValue(UserScopeConfigOrEmpty())
}

// hostSharedCredentialsValue reads host_shared_credentials out of an already-loaded user config.
func hostSharedCredentialsValue(cfg *jsonx.OrderedMap) bool {
	v, present := cfg.Get(HostSharedCredentialsKey)
	if present && v != nil {
		b, ok := v.(bool)
		return ok && b
	}
	return false
}
