package macosuser

import (
	"strings"
	"testing"
)

// The pack-tree and home-overlay staging copies ask cp for clonefile(2) (-c, which copies ordinarily where it cannot
// clone), still recursive and never preserving, so the staged tree is the same bytes either way.
func TestStagingCopiesCloneWithCpFallback(t *testing.T) {
	has := func(name string, cmds [][]string, srcPrefix string) {
		t.Helper()
		for _, c := range cmds {
			if len(c) == 4 && c[0] == cpBin && strings.HasPrefix(c[2], srcPrefix) {
				if c[1] != "-cR" {
					t.Errorf("%s copy uses %q, want -cR", name, c[1])
				}
				return
			}
		}
		t.Errorf("%s: no cp command from %s", name, srcPrefix)
	}
	has("home overlay", StageHomeOverlayCommands("/host/overlay", "c1", "/s"), "/host/overlay")
	has("pack tree", StagePackCommands("/host/packs", "c1", "/s"), "/host/packs")
	// A clone carries the source's ACLs, which the capture store's NO ACL CROSSES rule forbids, so
	// that copy stays plain.
	if !strings.Contains(stageCaptureScript, cpBin+` -R "$3/." "$tmp"`) || strings.Contains(stageCaptureScript, "-cR") {
		t.Errorf("capture stage script must keep the plain copy: %s", stageCaptureScript)
	}
}

// unclonedForHost rewrites the cloning cp flag to plain -R for a fixture that runs a staging
// command on a host whose cp has no -c (GNU cp). Apple's cp is the one production runs.
func unclonedForHost(argv []string) []string {
	out := make([]string, len(argv))
	for i, a := range argv {
		if i == 1 && len(argv) > 0 && argv[0] == cpBin && a == cpCloneTree {
			a = "-R"
		}
		out[i] = strings.ReplaceAll(a, cpBin+" "+cpCloneTree+" ", cpBin+" -R ")
	}
	return out
}
