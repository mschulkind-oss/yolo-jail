package config

import "github.com/mschulkind-oss/yolo-jail/internal/jsonx"

// WorkspaceEmptyListReset describes a workspace config key whose explicit empty list (`[]`)
// resets a non-empty user-scope list.
type WorkspaceEmptyListReset struct {
	Key         string
	UserEntries []any
}

// WorkspaceEmptyListResets returns every key where a workspace config's explicit `[]`
// resets a non-empty user-scope list across the user -> workspace boundary (RC-D76).
func WorkspaceEmptyListResets(userConfig, workspaceConfig *jsonx.OrderedMap, wsSrc *Sources) []WorkspaceEmptyListReset {
	if userConfig == nil || workspaceConfig == nil || wsSrc == nil {
		return nil
	}
	var out []WorkspaceEmptyListReset
	var walk func(u, w *jsonx.OrderedMap, path []string, prefix string)
	walk = func(u, w *jsonx.OrderedMap, path []string, prefix string) {
		for _, k := range w.Keys() {
			wv, _ := w.Get(k)
			uv, ok := u.Get(k)
			if !ok {
				continue
			}
			nextPath := append(path[:len(path):len(path)], k)
			keyPath := k
			if prefix != "" {
				keyPath = prefix + "." + k
			}
			if um, ok := uv.(*jsonx.OrderedMap); ok {
				if wm, ok := wv.(*jsonx.OrderedMap); ok {
					walk(um, wm, nextPath, keyPath)
					continue
				}
			}
			wl, wOK := wv.([]any)
			ul, uOK := uv.([]any)
			if wOK && uOK && len(wl) == 0 && len(ul) > 0 && RemovalClearsAcrossScopes(nextPath) && wsSrc.ClearsList("config."+keyPath) {
				out = append(out, WorkspaceEmptyListReset{
					Key:         keyPath,
					UserEntries: ul,
				})
			}
		}
	}
	walk(userConfig, workspaceConfig, nil, "")
	return out
}
