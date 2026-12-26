package run

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// macosLiveFilesEligible reports whether one files target may route through the macos-user
// live-files anchor (LPU-D4, OQ-LPU1): a single-pack, non-built-tree destination that is not a
// shared dir, a home-file mountpoint or redirect, or the live-programs link itself. Everything
// else stays an overlay copy.
func macosLiveFilesEligible(t packFilesTarget, packs []*packload.Pack, dests map[string]int) bool {
	if t.Tree != "" || t.Pack == "" || dests[t.Dest] != 1 {
		return false
	}
	excluded := append([]string{".cache", ".yolo/bin/live"}, packload.SharedDirs(packs)...)
	excluded = append(excluded, paths.HomeFileMountpoints()...)
	for _, r := range paths.HomeFileRedirects() {
		excluded = append(excluded, r.Name)
	}
	return !pathUnderAny(t.Dest, excluded)
}

// stageMacosLiveFiles copies each eligible files target into the host-owned anchor dir as an
// immutable launch copy at <pack>/gen-0/<slot>, points <pack>/current at gen-0, and writes the
// .routes.json that records exactly what was routed. It returns the routed destinations; the
// caller keeps every other target as an overlay copy.
func stageMacosLiveFiles(dir string, targets []packFilesTarget, packs []*packload.Pack) (map[string]bool, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	// A keeper join must reuse the boot record, even after current has advanced.
	if _, err := os.Lstat(filepath.Join(dir, LiveFilesRoutesFilename)); err == nil {
		routes, err := ReadLiveFilesRoutes(dir)
		if err != nil {
			return nil, err
		}
		routed := map[string]bool{}
		for _, r := range routes.Routes {
			routed[r.Dest] = true
		}
		return routed, nil
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	dests := map[string]int{}
	for _, t := range targets {
		// Equal or nested targets merge into one overlay destination and cannot route independently.
		for _, other := range targets {
			if t.Dest == other.Dest || strings.HasPrefix(t.Dest, other.Dest+"/") || strings.HasPrefix(other.Dest, t.Dest+"/") {
				dests[t.Dest]++
			}
		}
	}
	routes := LiveFilesRoutes{Version: 1, Routes: []LiveFilesRoute{}}
	routed := map[string]bool{}
	staged := map[string]bool{}
	for _, t := range targets {
		if !macosLiveFilesEligible(t, packs, dests) || (!isDir(t.Src) && !isFile(t.Src)) {
			continue
		}
		if !validLiveFilesPack(t.Pack) {
			return nil, fmt.Errorf("invalid live-files pack %q", t.Pack)
		}
		packDir := LiveFilesPackDir(t.Pack)
		r := LiveFilesRoute{Pack: t.Pack, Dest: t.Dest, Slot: LiveFilesSlot(t.Dest), IsDir: isDir(t.Src)}
		if err := copyTreeLinksBeneath(t.Src, root, filepath.Join(packDir, "gen-0", filepath.FromSlash(r.Dest)), stagedFileMode); err != nil {
			return nil, err
		}
		staged[packDir] = true
		routed[t.Dest] = true
		routes.Routes = append(routes.Routes, r)
	}
	for pack := range staged {
		if err := root.Symlink("gen-0", filepath.Join(pack, "current")); err != nil && !os.IsExist(err) {
			return nil, err
		}
	}
	sort.Slice(routes.Routes, func(i, j int) bool { return routes.Routes[i].Dest < routes.Routes[j].Dest })
	body, err := json.MarshalIndent(routes, "", "  ")
	if err != nil {
		return nil, err
	}
	tmp, err := os.CreateTemp(dir, ".routes-")
	if err != nil {
		return nil, err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err := tmp.Write(append(body, '\n')); err != nil {
		tmp.Close()
		return nil, err
	}
	if err := tmp.Chmod(0o644); err != nil {
		tmp.Close()
		return nil, err
	}
	if err := tmp.Close(); err != nil {
		return nil, err
	}
	if err := os.Rename(name, filepath.Join(dir, LiveFilesRoutesFilename)); err != nil {
		return nil, err
	}
	return routed, nil
}

// routedAnchorPaths maps each routed destination to its anchor path, <dir>/<pack>/current/<slot>,
// which is where stageMacosLiveFiles put its copy.
func routedAnchorPaths(dir string, targets []packFilesTarget, routed map[string]bool) map[string]string {
	out := map[string]string{}
	for _, t := range targets {
		if routed[t.Dest] {
			out[t.Dest] = filepath.Join(dir, LiveFilesPackDir(t.Pack), "current", filepath.FromSlash(t.Dest))
		}
	}
	return out
}

// linkRoutedFiles marks each files item whose destination was routed through the anchor as a
// symlink to its anchor path (overlayItem.link). routed maps a destination to its anchor path.
func linkRoutedFiles(items []overlayItem, routed map[string]string) []overlayItem {
	for i := range items {
		if items[i].kind != "files" {
			continue
		}
		if target, ok := routed[items[i].dest]; ok {
			items[i].link = target
		}
	}
	return items
}
