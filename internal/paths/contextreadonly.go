package paths

import (
	"encoding/json"
	"fmt"
	"path"
	"strings"
)

// ReadOnlyContextMountsEnv is the container launch's JSON array of read-only context
// destinations. The entrypoint verifies the kernel's per-mount flags before boot effects.
const ReadOnlyContextMountsEnv = "YOLO_READONLY_CONTEXT_MOUNTS"

// ParseReadOnlyContextMounts validates the frozen contract before either the host
// trusts the entrypoint's generation or the entrypoint selects current live roots.
func ParseReadOnlyContextMounts(raw string) ([]string, error) {
	var roots []string
	if !strings.HasPrefix(strings.TrimSpace(raw), "[") || json.Unmarshal([]byte(raw), &roots) != nil {
		return nil, fmt.Errorf("missing or invalid read-only context mount contract")
	}
	for _, root := range roots {
		if !path.IsAbs(root) || path.Clean(root) != root || root == "/" {
			return nil, fmt.Errorf("read-only context root %q must be a clean absolute non-root path", root)
		}
	}
	return roots, nil
}
