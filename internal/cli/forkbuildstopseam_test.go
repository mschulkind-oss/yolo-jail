package cli

import "time"

// No test may reach a real container runtime through the parent's fallback stop; a test that
// wants its call replaces the seam itself. The default reports the container not confirmed gone,
// which is what keeps a workspace's fenced state in tests that model a live keeper.
func init() {
	stopForkBuildContainer = func(string, string, time.Duration) bool { return false }
}
