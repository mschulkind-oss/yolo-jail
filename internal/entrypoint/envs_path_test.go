package entrypoint

import (
	"strings"
	"testing"
)

// TestBootPathBlockDirFirstLaunchDirSecond verifies the invariant that BlockDir
// is always first and LaunchDir is always second in BootPath and HomePathDirs,
// ahead of all install prefixes and system directories.
func TestBootPathBlockDirFirstLaunchDirSecond(t *testing.T) {
	home := t.TempDir()
	e := NewEnv(map[string]string{"HOME": home})
	dirs := HomePathDirs(e)
	if len(dirs) < 2 {
		t.Fatalf("HomePathDirs returned %d dirs, want >= 2", len(dirs))
	}
	if dirs[0] != e.BlockDir() {
		t.Errorf("HomePathDirs[0] = %q, want BlockDir %q", dirs[0], e.BlockDir())
	}
	if dirs[1] != e.LaunchDir() {
		t.Errorf("HomePathDirs[1] = %q, want LaunchDir %q", dirs[1], e.LaunchDir())
	}

	parts := strings.Split(BootPath(e), ":")
	if len(parts) < 2 || parts[0] != e.BlockDir() || parts[1] != e.LaunchDir() {
		t.Errorf("BootPath = %q, want BlockDir (%q) first and LaunchDir (%q) second",
			BootPath(e), e.BlockDir(), e.LaunchDir())
	}
}
