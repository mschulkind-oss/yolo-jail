package run

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

// TestRealPackLaunchContract exercises real-world user pack shapes through the actual live-files
// boot staging and macos-user staging paths so toy single-segment/flat-text fixtures cannot hide
// launch-breaking regressions:
//   - multi-segment pack names ("yolo-packs/matt-mods")
//   - TypeScript/ESM extension preservation + sibling relative imports executed by real `node`
//   - Podman and macos-user live-files parity and ReadLiveFilesRoutes round-trip
func TestRealPackLaunchContract(t *testing.T) {
	root := evalTempDir(t)
	packRoot := filepath.Join(root, "pack")
	if err := os.MkdirAll(filepath.Join(packRoot, "ext/tok-stats"), 0o755); err != nil {
		t.Fatal(err)
	}
	const entrySrc = "import { value } from './tok-stats/pi-adapter.mjs';\nconsole.log('loaded:' + value);\n"
	const helperSrc = "export const value = 'sibling-ok';\n"
	if err := os.WriteFile(filepath.Join(packRoot, "ext/tok-stats.mjs"), []byte(entrySrc), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(packRoot, "ext/tok-stats/pi-adapter.mjs"), []byte(helperSrc), 0o644); err != nil {
		t.Fatal(err)
	}

	p := filesPack(t, "support", "files", "support-target", nil)
	p.Name = "yolo-packs/matt-mods"
	p.Root = packRoot
	p.Decl.Contributes = []packdecl.Contribution{
		{Kind: packdecl.KindFiles, From: "ext/tok-stats.mjs", Into: ".pi/agent/extensions/tok-stats.mjs"},
		{Kind: packdecl.KindFiles, From: "ext/tok-stats", Into: ".pi/agent/extensions/tok-stats"},
	}

	t.Run("podman-live-files-multi-segment-and-node-relative-import", func(t *testing.T) {
		plan := planPackFilesMounts([]*packload.Pack{p}, nil, root)
		boot, err := prepareLiveFilesBoot(filepath.Join(root, "podman-live-files"), newConfig(), []*packload.Pack{p}, plan)
		if err != nil {
			t.Fatalf("prepareLiveFilesBoot(multi-segment pack): %v", err)
		}
		for _, dest := range []string{".pi/agent/extensions/tok-stats.mjs", ".pi/agent/extensions/tok-stats"} {
			if _, ok := boot.candidates[dest]; !ok {
				t.Fatalf("missing candidate for %s", dest)
			}
			boot.routed[dest] = true
		}
		if err := boot.recordRoutes(); err != nil {
			t.Fatalf("recordRoutes: %v", err)
		}
		routes, err := ReadLiveFilesRoutes(boot.dir)
		if err != nil {
			t.Fatalf("ReadLiveFilesRoutes: %v", err)
		}
		if _, ok := routes.RouteFor(p.Name, ".pi/agent/extensions/tok-stats.mjs"); !ok {
			t.Fatalf("RouteFor missing multi-segment pack route: %+v", routes.Routes)
		}

		// Mirror the in-jail symlink layout: workspace home symlink -> host anchor current/<dest>,
		// then execute with real `node` if available so symlink realpath + relative import resolution
		// is verified against an actual JS runtime, not just os.Stat.
		packDir := LiveFilesPackDir(p.Name)
		wsExtDir := filepath.Join(root, "ws-home", ".pi/agent/extensions")
		if err := os.MkdirAll(wsExtDir, 0o755); err != nil {
			t.Fatal(err)
		}
		entryLink := filepath.Join(wsExtDir, "tok-stats.mjs")
		entryTarget := filepath.Join(boot.dir, packDir, "current", ".pi/agent/extensions/tok-stats.mjs")
		if err := os.Symlink(entryTarget, entryLink); err != nil {
			t.Fatal(err)
		}
		if nodeBin, err := exec.LookPath("node"); err == nil {
			out, err := exec.Command(nodeBin, entryLink).CombinedOutput()
			if err != nil {
				t.Fatalf("node failed to load symlinked live-file with relative sibling import: %v\n%s", err, out)
			}
			if !strings.Contains(string(out), "loaded:sibling-ok") {
				t.Fatalf("unexpected node output: %q", out)
			}
		}
	})

	t.Run("macos-user-live-files-multi-segment-and-sibling-path", func(t *testing.T) {
		anchor := filepath.Join(root, "macos-live-files")
		targets := []packFilesTarget{
			{Pack: p.Name, Src: filepath.Join(packRoot, "ext/tok-stats.mjs"), Dest: ".pi/agent/extensions/tok-stats.mjs"},
			{Pack: p.Name, Src: filepath.Join(packRoot, "ext/tok-stats"), Dest: ".pi/agent/extensions/tok-stats"},
		}
		routed, err := stageMacosLiveFiles(anchor, targets, []*packload.Pack{p})
		if err != nil {
			t.Fatalf("stageMacosLiveFiles(multi-segment pack): %v", err)
		}
		if !routed[".pi/agent/extensions/tok-stats.mjs"] || !routed[".pi/agent/extensions/tok-stats"] {
			t.Fatalf("macos-user routed = %v, want both entry and sibling dir", routed)
		}
		resolved := routedAnchorPaths(anchor, targets, routed)
		entry := resolved[".pi/agent/extensions/tok-stats.mjs"]
		sibling := filepath.Join(filepath.Dir(entry), "tok-stats", "pi-adapter.mjs")
		if _, err := os.Stat(sibling); err != nil {
			t.Fatalf("macos-user sibling missing at %s: %v", sibling, err)
		}
		if _, err := ReadLiveFilesRoutes(anchor); err != nil {
			t.Fatalf("ReadLiveFilesRoutes(macos-user): %v", err)
		}
	})
}
