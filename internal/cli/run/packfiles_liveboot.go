package run

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/jailcontent"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// podmanWritableHomeBinds shares the source/destination pairs emitted by podmanBaseMounts.
// Internal early binds are directories; internal late binds are single files.
func podmanWritableHomeBinds(cfg *jsonx.OrderedMap, packs []*packload.Pack) []homeBind {
	binds := podmanEarlyHomeBinds()
	for _, b := range podmanLateHomeBinds() {
		if b.Class != jailcontent.PathInternal {
			binds = append(binds, b)
		}
	}
	for _, d := range packload.WritableDirs(packs) {
		binds = append(binds, homeBind{HomeRel: d, Subtree: strings.TrimPrefix(d, ".")})
	}
	for _, d := range config.WritableHomeDirs(cfg, packs) {
		binds = append(binds, homeBind{HomeRel: d, Subtree: filepath.Join(config.WritableHomeBackingSubdir, d)})
	}
	return binds
}

func podmanPackFilesWorkspaceRel(dest string, binds []homeBind) (string, homeBind, bool) {
	var best homeBind
	for _, b := range binds {
		if pathUnderAny(dest, []string{b.HomeRel}) && len(b.HomeRel) > len(best.HomeRel) {
			best = b
		}
	}
	if best.HomeRel == "" {
		return "", best, false
	}
	remainder := strings.TrimPrefix(strings.TrimPrefix(dest, best.HomeRel), "/")
	return filepath.Join(best.Subtree, filepath.FromSlash(remainder)), best, true
}

func liveFilesEligible(m packFilesMount, packs []*packload.Pack) bool {
	if len(m.Packs) != 1 || len(m.Targets) != 1 || m.Targets[0].Tree != "" {
		return false
	}
	excluded := append([]string{".cache", ".yolo/bin/live"}, packload.SharedDirs(packs)...)
	excluded = append(excluded, paths.HomeFileMountpoints()...)
	for _, b := range podmanLateHomeBinds() {
		if b.Class == jailcontent.PathInternal {
			excluded = append(excluded, b.HomeRel)
		}
	}
	for _, r := range paths.HomeFileRedirects() {
		excluded = append(excluded, r.Name)
	}
	return !pathUnderAny(m.Dest, excluded)
}

type liveFilesBoot struct {
	dir        string
	cfg        *jsonx.OrderedMap
	plan       *packFilesPlan
	candidates map[string]LiveFilesRoute
	routed     map[string]bool
	warnings   []string
}

func (b *liveFilesBoot) warn(dest, reason string) {
	b.warnings = append(b.warnings, fmt.Sprintf("Live pack files at %s cannot be routed: %s. Updates to these files require yolo stop && yolo", dest, reason))
}

func liveFilesTarget(r LiveFilesRoute) string {
	return "/run/yolo/live-files/" + LiveFilesPackDir(r.Pack) + "/current/" + r.Dest
}

// prepareLiveFilesBoot stages immutable launch copies before any workspace links are laid.
func prepareLiveFilesBoot(dir string, cfg *jsonx.OrderedMap, packs []*packload.Pack, plan *packFilesPlan) (*liveFilesBoot, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	boot := &liveFilesBoot{dir: dir, cfg: cfg, plan: plan, candidates: map[string]LiveFilesRoute{}, routed: map[string]bool{}}
	staged := map[string]bool{}
	for _, m := range plan.Mounts {
		if !liveFilesEligible(m, packs) {
			continue
		}
		r := LiveFilesRoute{Pack: m.Packs[0], Dest: m.Dest, Slot: LiveFilesSlot(m.Dest), IsDir: m.IsDir}
		if !validLiveFilesPack(r.Pack) {
			return nil, fmt.Errorf("invalid live-files pack %q", r.Pack)
		}
		packDir := LiveFilesPackDir(r.Pack)
		rel := filepath.Join(packDir, "gen-0", filepath.FromSlash(r.Dest))
		if err := copyTreeLinksBeneath(m.Src, root, rel, stagedFileMode); err != nil {
			return nil, err
		}
		staged[packDir] = true
		boot.candidates[m.Dest] = r
	}
	for packDir := range staged {
		if err := root.Symlink("gen-0", filepath.Join(packDir, "current")); err != nil {
			return nil, err
		}
	}
	return boot, nil
}

// recordRoutes freezes only successful links in the host-owned read-only anchor. It must
// finish before argv assembly; the jail-writable scaffold manifest is never routing evidence.
func (b *liveFilesBoot) recordRoutes() error {
	routes := LiveFilesRoutes{Version: 1, Routes: []LiveFilesRoute{}}
	for dest := range b.routed {
		routes.Routes = append(routes.Routes, b.candidates[dest])
	}
	sort.Slice(routes.Routes, func(i, j int) bool { return routes.Routes[i].Dest < routes.Routes[j].Dest })
	body, err := json.MarshalIndent(routes, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(b.dir, ".routes-")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err = tmp.Write(append(body, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err = tmp.Chmod(0o644); err != nil {
		tmp.Close()
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, filepath.Join(b.dir, LiveFilesRoutesFilename))
}
