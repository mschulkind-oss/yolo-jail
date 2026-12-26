//go:build !linux

package mcpauthdaemon

func newReplicaWatcher([]watchTarget) (replicaWatcher, error) {
	return noopWatcher{}, nil
}
