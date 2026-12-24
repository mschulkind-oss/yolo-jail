package runtime

import (
	"encoding/json"
	"strings"
)

// PodmanMachinesStopped reports whether a `podman machine list --format json` answer proves that
// no Podman machine runs: the list parses, names at least one machine, and none is running or
// starting. Any other answer is not proof, so a caller must not read the runtime as stopped.
func PodmanMachinesStopped(stdout string) bool {
	var rows []struct {
		Running  bool
		Starting bool
		State    string
	}
	if err := json.Unmarshal([]byte(stdout), &rows); err != nil || len(rows) == 0 {
		return false
	}
	for _, r := range rows {
		state := strings.ToLower(r.State)
		if r.Running || r.Starting || state == "running" || state == "starting" {
			return false
		}
	}
	return true
}
