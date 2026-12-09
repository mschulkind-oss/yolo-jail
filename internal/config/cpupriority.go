package config

import (
	"fmt"
	"path/filepath"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/pytext"
)

// CPUPriority is a declared `resources.cpu_priority` / `machine.resources.cpu_priority`.
type CPUPriority string

const (
	CPUPriorityIdle   CPUPriority = "idle"
	CPUPriorityNormal CPUPriority = "normal"
)

const cpuPriorityKey = "cpu_priority"

// ParseCPUPriority reads one `cpu_priority` value and returns the priority it declares, plus
// every problem with it prefixed with path. An unset or nil value defaults to "idle".
func ParseCPUPriority(v any, path string) (CPUPriority, []string) {
	if v == nil {
		return CPUPriorityIdle, nil
	}
	s, ok := asStr(v)
	if !ok {
		return "", []string{fmt.Sprintf("%s: expected a string (%q or %q, got %s)", path, CPUPriorityIdle, CPUPriorityNormal, reprAny(v))}
	}
	switch CPUPriority(s) {
	case CPUPriorityIdle:
		return CPUPriorityIdle, nil
	case CPUPriorityNormal:
		return CPUPriorityNormal, nil
	default:
		return "", []string{fmt.Sprintf("%s: expected %q or %q (got %s)", path, CPUPriorityIdle, CPUPriorityNormal, pytext.Repr(s))}
	}
}

// ResourcesCPUPriority returns the effective CPU priority from cfg (checking both legacy
// `resources.cpu_priority` and readable `machine.resources.cpu_priority`), defaulting to "idle".
func ResourcesCPUPriority(cfg *jsonx.OrderedMap) CPUPriority {
	if cfg == nil {
		return CPUPriorityIdle
	}
	for _, res := range []*jsonx.OrderedMap{nestedMap(cfg, "resources"), nestedMap(cfg, "machine", "resources")} {
		if res == nil {
			continue
		}
		if v, present := res.Get(cpuPriorityKey); present && v != nil {
			if p, problems := ParseCPUPriority(v, "config.resources.cpu_priority"); len(problems) == 0 {
				return p
			}
		}
	}
	return CPUPriorityIdle
}

func nestedMap(m *jsonx.OrderedMap, keys ...string) *jsonx.OrderedMap {
	cur := m
	for _, k := range keys {
		if cur == nil {
			return nil
		}
		v, ok := cur.Get(k)
		if !ok || v == nil {
			return nil
		}
		next, ok := asMap(v)
		if !ok {
			return nil
		}
		cur = next
	}
	return cur
}

func hasWorkspaceCPUPriority(cfg *jsonx.OrderedMap) bool {
	for _, res := range []*jsonx.OrderedMap{nestedMap(cfg, "resources"), nestedMap(cfg, "machine", "resources")} {
		if res == nil {
			continue
		}
		if _, present := res.Get(cpuPriorityKey); present {
			return true
		}
	}
	return false
}

func cpuPriorityWorkspaceRefusal(fileScope string) string {
	return "only your own config can set CPU priority, so yolo refuses it in a workspace config. Remove `cpu_priority` from " + fileScope +
		" and run the command again. To set your own, run on the host: yolo config set machine.resources.cpu_priority normal --user"
}

func cpuPriorityWorkspaceFileScope(label, via string) string {
	if via != "" {
		return "this included file"
	}
	switch filepath.Base(label) {
	case WorkspaceLocalTOMLConfigName, WorkspaceLocalLegacyConfigName:
		return "this local file"
	default:
		return "this project file"
	}
}
