package prune

import (
	"fmt"
	"path/filepath"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/flakebundle"
)

// FlakeBundlesReap is the outcome of PruneFlakeBundles.
type FlakeBundlesReap struct {
	Removed  []string
	Bytes    int64
	Declined string
}

// PruneFlakeBundles reaps superseded flake-bundle generations under flakebundle.GenerationsDir(stableDir)
// using flakebundle.ReapGuardedKeep with flakebundle.FlakeBundleKeep (BGC-D5).
// Fail-closed: if liveKnown is false or procExes is nil/fails, nothing is removed and Declined is set.
func PruneFlakeBundles(stableDir string, liveSources map[string]bool, liveKnown, apply bool,
	now time.Time, procExes func() ([]string, bool), guard Guard) FlakeBundlesReap {
	var res FlakeBundlesReap
	if stableDir == "" {
		return res
	}
	if !liveKnown {
		res.Declined = "container runtime could not be enumerated"
		return res
	}
	if procExes == nil {
		res.Declined = "process table reader unavailable"
		return res
	}
	exes, exesKnown := procExes()
	if !exesKnown {
		res.Declined = "could not read process table"
		return res
	}
	checkedProcs := func() ([]string, bool) { return exes, true }

	// Measure candidate sizes before apply removes them.
	dry := flakebundle.ReapGuardedKeep(stableDir, liveSources, true, false, now, checkedProcs, flakebundle.FlakeBundleKeep, nil)
	sizes := make(map[string]int64, len(dry))
	for _, gen := range dry {
		sizes[gen] = dirSizeBytes(gen)
	}
	if !apply {
		res.Removed = dry
		for _, gen := range dry {
			res.Bytes += sizes[gen]
		}
		return res
	}
	removed := flakebundle.ReapGuardedKeep(stableDir, liveSources, true, true, now, checkedProcs, flakebundle.FlakeBundleKeep, guard)
	res.Removed = removed
	for _, gen := range removed {
		if sz, ok := sizes[gen]; ok {
			res.Bytes += sz
		}
	}
	return res
}

// FlakeBundleDirUnder returns the stable flake-bundle symlink path under a global storage dir.
func FlakeBundleDirUnder(storageDir string) string {
	if storageDir == "" {
		return ""
	}
	return filepath.Join(storageDir, "flake-bundle")
}

func fmtFlakeBundleDesc() string {
	return fmt.Sprintf("keep current + %d newest + live mounts/processes + 1h grace", flakebundle.FlakeBundleKeep-1)
}
