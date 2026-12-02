package config

import (
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// imagePasteKey is the user-scope-only boolean toggle for the terminal proxy's Ctrl+V image
// paste arm (docs/design/image-paste.md §4, PA-D16). Default is true; workspace config may
// not set it so a repository cannot silently re-enable host key interception when the user
// has turned it off.
const imagePasteKey = "image_paste"

// ImagePaste reports whether the host terminal proxy's Ctrl+V image paste arm is enabled.
// Read from the USER config directly; default is true when unset or unreadable.
func ImagePaste() bool {
	return imagePasteValue(UserScopeConfigOrEmpty())
}

func imagePasteValue(cfg *jsonx.OrderedMap) bool {
	v, present := cfg.Get(imagePasteKey)
	if !present {
		return true
	}
	b, ok := v.(bool)
	if !ok {
		return true
	}
	return b
}

// validateImagePaste shape-checks the key and refuses a workspace value, which would
// otherwise be a silent no-op (ImagePaste never reads it).
func validateImagePaste(config *jsonx.OrderedMap, workspace string, errs *[]string, edit ...*editValidationContext) {
	v, present := config.Get(imagePasteKey)
	if !present {
		return
	}
	if v != nil && !isBool(v) {
		add(errs, "config."+imagePasteKey+": expected a boolean (got "+pyReprValue(v)+")")
	}
	wsCfg, err := loadValidationWorkspaceConfig(workspace, edit...)
	if err != nil || wsCfg == nil {
		return
	}
	if wsValue, atWorkspace := wsCfg.Get(imagePasteKey); atWorkspace && wsValue != nil && WorkspaceUserScopeOnlyKey(imagePasteKey) {
		add(errs, "config."+imagePasteKey+": user-scope only — it controls host keyboard "+
			"interception for image paste, so it is read from "+paths.UserConfigDisplayPath()+
			" and a workspace value refuses the launch. Set it with `yolo config set --user "+
			imagePasteKey+" false`, or remove it from the workspace config.")
	}
}
