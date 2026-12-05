//go:build !linux

package nixroots

import (
	"context"
	"errors"
)

// Run is Linux-only: the watcher exists for a container jail, whose mount namespace differs
// from the host's. macos-user shares the host's filesystem, so a root made there is already
// one the host honors and no watcher is needed (the design's §5.2).
func (w *Watcher) Run(ctx context.Context) error {
	return errors.New("this only runs in a Linux jail. On macOS, `nix-store --add-root` already keeps a build from being garbage-collected.")
}
