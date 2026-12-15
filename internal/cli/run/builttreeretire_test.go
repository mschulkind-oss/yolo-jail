package run

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

func builtTreeTestPack(t *testing.T, name, extInto string) *packload.Pack {
	t.Helper()
	return &packload.Pack{
		Name: name,
		Root: t.TempDir(),
		Decl: &packdecl.Manifest{
			Name: name,
			Contributes: []packdecl.Contribution{
				{Kind: packdecl.KindState, Scope: "workspace", At: ".pi"},
				{
					Kind:   packdecl.KindFiles,
					Into:   extInto,
					Source: "git+https://example.com/org/ext?ref=main",
				},
			},
		},
	}
}

// TestStayPathsKeepsBuiltTreeParentInSlice verifies that a built-tree extension's parent
// directory (e.g. agent/yolo-patched under .pi) stays in each setup's own slice so unifyHome
// never migrates leftover mountpoint directories into .yolo/unified-home.
func TestStayPathsKeepsBuiltTreeParentInSlice(t *testing.T) {
	packs := []*packload.Pack{
		builtTreeTestPack(t, "local-ext", ".pi/agent/yolo-patched/pi-subagents"),
	}
	stay := stayPaths(packs)
	if !slices.Contains(stay[".pi"], "agent/yolo-patched") {
		t.Fatalf("stayPaths[.pi] = %v, want agent/yolo-patched", stay[".pi"])
	}
}

// TestPreparePackFilesRetiresStaleBuiltTreeSiblingsAndUnifiedSymlink reproduces the stale
// pi-archimedes mountpoint bug:
//   - a pre-manifest empty sibling directory in a built-tree parent dir is retired;
//   - a stale symlink into /workspace/.yolo/unified-home/... is unlinked (without touching its target);
//   - a non-empty user directory and a non-unified symlink are left untouched;
//   - an existing pre-manifest empty directory at an active built-tree destination is adopted into
//     pack-files-mountpoints.json so removing it on a later launch retires it cleanly.
func TestPreparePackFilesRetiresStaleBuiltTreeSiblingsAndUnifiedSymlink(t *testing.T) {
	ws := t.TempDir()
	wsState := filepath.Join(ws, ".yolo", "home")
	parent := filepath.Join(wsState, "pi", "agent", "yolo-patched")
	must(t, os.MkdirAll(parent, 0o755))

	// Pre-manifest empty dir at an active built-tree destination.
	activeDir := filepath.Join(parent, "pi-subagents")
	must(t, os.MkdirAll(activeDir, 0o755))

	// Stale pre-manifest empty sibling dir from a removed extension.
	staleEmpty := filepath.Join(parent, "pi-old")
	must(t, os.MkdirAll(staleEmpty, 0o755))

	// Stale symlink laid by an earlier unifyHome pointing into /workspace/.yolo/unified-home/...
	unifiedTarget := filepath.Join(ws, ".yolo", "unified-home", ".pi", "agent", "yolo-patched", "pi-archimedes")
	must(t, os.MkdirAll(unifiedTarget, 0o755))
	staleLink := filepath.Join(parent, "pi-archimedes")
	symlinkAt(t, jailUnifiedHome+"/.pi/agent/yolo-patched/pi-archimedes", staleLink)

	// Non-empty user directory and non-unified symlink must NOT be touched.
	userDir := filepath.Join(parent, "my-custom-ext")
	writeFixture(t, filepath.Join(userDir, "index.ts"), "export default {}\n")
	outside := t.TempDir()
	otherLink := filepath.Join(parent, "my-link")
	symlinkAt(t, outside, otherLink)

	packs := []*packload.Pack{
		builtTreeTestPack(t, "local-ext", ".pi/agent/yolo-patched/pi-subagents"),
	}
	trees := map[string]string{
		"local-ext/pi-subagents": t.TempDir(),
	}

	_, retired := preparePackFilesReporting(packs, trees, wsState, "podman")

	for _, want := range []string{
		"pi/agent/yolo-patched/pi-archimedes",
		"pi/agent/yolo-patched/pi-old",
	} {
		if !slices.Contains(retired, want) {
			t.Errorf("retired = %v, want %q", retired, want)
		}
	}
	if _, err := os.Lstat(staleEmpty); !os.IsNotExist(err) {
		t.Errorf("stale empty dir still exists: %v", err)
	}
	if _, err := os.Lstat(staleLink); !os.IsNotExist(err) {
		t.Errorf("stale unified-home symlink still exists: %v", err)
	}
	if _, err := os.Stat(unifiedTarget); err != nil {
		t.Errorf("unified-home target was touched through symlink: %v", err)
	}
	if _, err := os.Stat(filepath.Join(userDir, "index.ts")); err != nil {
		t.Errorf("non-empty user directory was harmed: %v", err)
	}
	if _, err := os.Lstat(otherLink); err != nil {
		t.Errorf("unrelated symlink was removed: %v", err)
	}

	// Verify the pre-manifest active empty directory was adopted into the manifest:
	// removing the extension on the next launch must retire it cleanly.
	_, retired2 := preparePackFilesReporting(nil, nil, wsState, "podman")
	if !slices.Contains(retired2, "pi/agent/yolo-patched/pi-subagents") {
		t.Errorf("second launch retired = %v, want pi/agent/yolo-patched/pi-subagents", retired2)
	}
	if _, err := os.Lstat(activeDir); !os.IsNotExist(err) {
		t.Errorf("adopted active dir still exists after pack removal: %v", err)
	}
}
