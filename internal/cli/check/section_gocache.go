package check

import (
	"fmt"
	"os"

	"github.com/mschulkind-oss/yolo-jail/internal/prune"
)

// goCacheWarnThresholdBytes is the default GOCACHE size above which `yolo check` warns (50 GiB).
const goCacheWarnThresholdBytes int64 = 50 << 30

// sectionGoCache checks the resolved Go build cache (GOCACHE) size and warns when it exceeds
// the threshold. It is READ-ONLY and stays silent when GOCACHE=off, when the cache directory
// does not exist or is not a Go build cache, or when its size is within the threshold.
//
// Per OQ-BF11, GOCACHE is an unowned host tool cache, so yolo never deletes it automatically;
// the warning names the worktree cache-busting cause (-trimpath) and the opt-in prune command.
func (o *Options) sectionGoCache(r *reporter) {
	goos := "linux"
	if o.IsMacOS {
		goos = "darwin"
	}
	dir, ok := prune.ResolveGoCacheDir(o.Getenv, goos)
	if !ok || dir == "" {
		return
	}
	measure := o.MeasureGoCache
	if measure == nil {
		if _, err := os.Stat(dir); err != nil {
			return
		}
		measure = prune.MeasureGoCache
	}
	size, _, err := measure(dir)
	if err != nil {
		return
	}
	threshold := o.GoCacheWarnThreshold
	if threshold <= 0 {
		threshold = goCacheWarnThresholdBytes
	}
	if size <= threshold {
		return
	}

	r.sectionHeader("Go build cache (GOCACHE)")
	r.warn(
		fmt.Sprintf("Go build cache at %s is %s (exceeds %s)",
			dir, prune.FmtBytes(size), prune.FmtBytes(threshold)),
		"Go's build cache grows rapidly when builds run across multiple worktrees without -trimpath "+
			"(each worktree path busts the cache key). "+
			"Trim it to 20 GiB with `yolo prune --go-cache-max 20G --apply` "+
			"(or `yolo prune --go-cache` to preview first).\n"+recheckLine,
	)
	r.blank()
}
