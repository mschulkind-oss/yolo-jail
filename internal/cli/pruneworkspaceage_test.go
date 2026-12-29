package cli

import (
	"strings"
	"testing"
)

// TestRemovedWorkspaceAgeFlagsAreRefused pins the removal of --workspace-durable-age,
// --workspace-setups-age, and --workspace-unified-home-age. Both spellings must make
// runPrune refuse with a non-zero exit and a message that names the flag and why it
// is gone. The refusal runs before prune.Run, so a refused call never scans or
// mutates the disk.
func TestRemovedWorkspaceAgeFlagsAreRefused(t *testing.T) {
	for _, flag := range []string{
		"--workspace-durable-age",
		"--workspace-setups-age",
		"--workspace-unified-home-age",
	} {
		for _, args := range [][]string{
			{"prune", flag, "30"},
			{"prune", flag + "=30"},
		} {
			var rc int
			stderr := captureStderr(t, func() {
				rc = runPrune(args)
			})
			if rc == 0 {
				t.Errorf("runPrune(%v) = 0, want a refusal", args)
			}
			if !strings.Contains(stderr, flag+" was removed") {
				t.Errorf("runPrune(%v) stderr %q does not say %s was removed", args, stderr, flag)
			}
			if !strings.Contains(stderr, "can corrupt its worktrees and lose user data") {
				t.Errorf("runPrune(%v) stderr %q does not explain the data-loss risk", args, stderr)
			}
		}
	}
}
