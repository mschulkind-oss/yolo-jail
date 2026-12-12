package prune

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/hostlease"
)

// HostSnapshotKeep is the rollback cushion of the lease-gated automatic reclaim of host-floor
// programs and host-trees (BGC-D2): the active version plus the two newest superseded ones.
const HostSnapshotKeep = 3

// PruneHostTreesLeased is the AUTOMATIC reclaim of superseded patched-extension builds (BGC-D2),
// the sibling of PruneHostTrees (the explicit cleanup). Per slug it keeps every linked version,
// the HostSnapshotKeep-1 newest unlinked ones by directory mtime, and any version a host session
// holds a lease on (hostlease.Busy). An unlinked version with no lease file predates the lease and
// is kept: nothing proves no session reads it.
//
// Fail-closed like PruneHostTrees: an unreadable or unparseable manifestPath declines with its error
// and nothing removed. apply=false reports without touching disk.
func PruneHostTreesLeased(treesDir, manifestPath string, apply bool) (bytesRemoved int64, itemsRemoved int, names []string, err error) {
	slugs, err := os.ReadDir(treesDir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return 0, 0, nil, nil
		}
		return 0, 0, nil, err
	}
	linked, err := linkedHostTreeTargets(treesDir, manifestPath)
	if err != nil {
		return 0, 0, nil, err
	}
	for _, slug := range slugs {
		if !slug.IsDir() {
			continue
		}
		slugDir := filepath.Join(treesDir, slug.Name())
		versions, verr := os.ReadDir(slugDir)
		if verr != nil {
			continue
		}
		type ranked struct {
			name string
			path string
			t    time.Time
		}
		var unlinked []ranked
		for _, v := range versions {
			if !v.IsDir() || strings.Contains(v.Name(), ".tmp-") {
				continue
			}
			vPath := filepath.Clean(filepath.Join(slugDir, v.Name()))
			if linked[vPath] {
				continue
			}
			info, ierr := v.Info()
			if ierr != nil {
				continue
			}
			unlinked = append(unlinked, ranked{v.Name(), vPath, info.ModTime()})
		}
		sort.Slice(unlinked, func(i, j int) bool { return unlinked[i].t.After(unlinked[j].t) })
		for i, v := range unlinked {
			if i < HostSnapshotKeep-1 || !hostlease.Has(v.path) {
				continue
			}
			if busy, known := hostlease.Busy(v.path); busy || !known {
				continue
			}
			sz := dirSizeBytes(v.path)
			if apply {
				if rerr := os.RemoveAll(v.path); rerr != nil {
					return bytesRemoved, itemsRemoved, names, rerr
				}
			}
			bytesRemoved += sz
			itemsRemoved++
			names = append(names, slug.Name()+"/"+v.name)
		}
	}
	return bytesRemoved, itemsRemoved, names, nil
}

// PruneHostTrees reports and (when apply is true) deletes retained older patched-extension
// builds under treesDir (paths.HostTreesDir) that are no longer referenced by any live link
// recorded in manifestPath (host-skills-manifest.json). Returns
// (bytesRemoved, itemsRemoved, names, err); apply=false reports without touching disk.
//
// Fail-closed: if manifestPath exists and cannot be read or parsed, no build is deleted because
// prune cannot prove which generations remain in use.
//
// Callers must warn that a running host session may still read these bytes: host sessions have
// no process-to-version liveness record, so deleting an unlinked generation while a session is
// reading it can break that session.
func PruneHostTrees(treesDir, manifestPath string, apply bool) (bytesRemoved int64, itemsRemoved int, names []string, err error) {
	slugs, err := os.ReadDir(treesDir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return 0, 0, nil, nil
		}
		return 0, 0, nil, err
	}
	linked, err := linkedHostTreeTargets(treesDir, manifestPath)
	if err != nil {
		return 0, 0, nil, err
	}
	sort.Slice(slugs, func(i, j int) bool { return slugs[i].Name() < slugs[j].Name() })
	for _, slug := range slugs {
		if !slug.IsDir() {
			continue
		}
		slugDir := filepath.Join(treesDir, slug.Name())
		versions, verr := os.ReadDir(slugDir)
		if verr != nil {
			continue
		}
		sort.Slice(versions, func(i, j int) bool { return versions[i].Name() < versions[j].Name() })
		for _, version := range versions {
			if !version.IsDir() {
				continue
			}
			vPath := filepath.Clean(filepath.Join(slugDir, version.Name()))
			if linked[vPath] {
				continue
			}
			if busy, _ := hostlease.Busy(vPath); busy { // a host session holds it: in use
				continue
			}
			sz := dirSizeBytes(vPath)
			if apply {
				if rerr := os.RemoveAll(vPath); rerr != nil {
					return bytesRemoved, itemsRemoved, names, rerr
				}
			}
			bytesRemoved += sz
			itemsRemoved++
			names = append(names, slug.Name()+"/"+version.Name())
		}
		if apply {
			_ = os.Remove(slugDir)
		}
	}
	return bytesRemoved, itemsRemoved, names, nil
}

func linkedHostTreeTargets(treesDir, manifestPath string) (map[string]bool, error) {
	linked := map[string]bool{}
	data, err := os.ReadFile(manifestPath)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return linked, nil
		}
		return nil, fmt.Errorf("cannot read %s (%w); skipping patched-extension builds so live links are not broken", manifestPath, err)
	}
	var man struct {
		Entries map[string]string `json:"entries"`
	}
	if err := json.Unmarshal(data, &man); err != nil {
		return nil, fmt.Errorf("cannot parse %s (%w); skipping patched-extension builds so live links are not broken", manifestPath, err)
	}
	for dest := range man.Entries {
		target, err := os.Readlink(dest)
		if err != nil {
			continue
		}
		rel, err := filepath.Rel(treesDir, target)
		if err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			linked[filepath.Clean(target)] = true
		}
	}
	return linked, nil
}
