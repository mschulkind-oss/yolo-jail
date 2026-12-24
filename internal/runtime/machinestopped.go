package runtime

import (
	"encoding/json"
	"strings"
)

// PodmanMachinesStopped reports whether a `podman machine list --format json` answer proves that
// the default Podman machine runs no jail: the list parses, names at least one machine, and either
// the machine marked Default is stopped (even when another non-default workload machine such as
// yolo-workloads is running) or, when no row marks Default, none is running or starting. Any other
// answer is not proof, so a caller must not read the runtime as stopped.
func PodmanMachinesStopped(stdout string) bool {
	var rows []struct {
		Default  bool
		Running  bool
		Starting bool
		State    string
	}
	if err := json.Unmarshal([]byte(stdout), &rows); err != nil || len(rows) == 0 {
		return false
	}
	isActive := func(running, starting bool, state string) bool {
		s := strings.ToLower(state)
		return running || starting || s == "running" || s == "starting"
	}
	for _, r := range rows {
		if r.Default {
			return !isActive(r.Running, r.Starting, r.State)
		}
	}
	for _, r := range rows {
		if isActive(r.Running, r.Starting, r.State) {
			return false
		}
	}
	return true
}
