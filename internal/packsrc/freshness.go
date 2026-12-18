package packsrc

import "time"

// LaunchCheckThrottle is the launch-time cooldown between remote freshness probes for a moving
// ref (git packs, patched-fork upstreams, patch_branch, and git skill_imports). Zero means every
// fresh launch probes the remote with a single batched `git ls-remote` per repository under
// PackCheckDeadline and fetches/rebuilds only when the remote SHA moved.
const LaunchCheckThrottle time.Duration = 0

// LaunchFreshness is the single launch-time freshness policy shared by every remote source yolo
// checks at startup: git packs, patched-fork upstreams, patch_branch, and git skill_imports.
type LaunchFreshness struct {
	Deadline time.Duration
	Throttle time.Duration
}

// LaunchCheckPolicy returns the unified launch-time freshness policy: one deadline
// (PackCheckDeadline) and one cooldown (LaunchCheckThrottle, 0 = probe every fresh launch).
func LaunchCheckPolicy() LaunchFreshness {
	return LaunchFreshness{
		Deadline: PackCheckDeadline,
		Throttle: LaunchCheckThrottle,
	}
}
