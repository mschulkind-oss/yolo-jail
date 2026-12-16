package entrypoint

import (
	"strings"
	"testing"
)

// TestBootPathBlockDirFirstLiveDirSecondLaunchDirThird verifies the invariant that BlockDir
// is always first, LiveDir is always second, and LaunchDir is always third in BootPath and
// HomePathDirs, ahead of all install prefixes and system directories (LPU-D4).
func TestBootPathBlockDirFirstLiveDirSecondLaunchDirThird(t *testing.T) {
	home := t.TempDir()
	e := NewEnv(map[string]string{"HOME": home})
	dirs := HomePathDirs(e)
	if len(dirs) < 3 {
		t.Fatalf("HomePathDirs returned %d dirs, want >= 3", len(dirs))
	}
	if dirs[0] != e.BlockDir() {
		t.Errorf("HomePathDirs[0] = %q, want BlockDir %q", dirs[0], e.BlockDir())
	}
	if dirs[1] != e.LiveDir() {
		t.Errorf("HomePathDirs[1] = %q, want LiveDir %q", dirs[1], e.LiveDir())
	}
	if dirs[2] != e.LaunchDir() {
		t.Errorf("HomePathDirs[2] = %q, want LaunchDir %q", dirs[2], e.LaunchDir())
	}

	parts := strings.Split(BootPath(e), ":")
	if len(parts) < 3 || parts[0] != e.BlockDir() || parts[1] != e.LiveDir() || parts[2] != e.LaunchDir() {
		t.Errorf("BootPath = %q, want BlockDir (%q) first, LiveDir (%q) second, and LaunchDir (%q) third",
			BootPath(e), e.BlockDir(), e.LiveDir(), e.LaunchDir())
	}
}
