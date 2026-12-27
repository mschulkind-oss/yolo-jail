package check

import (
	"fmt"
	"os"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/buildledger"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/prune"
)

// duplicateBuildsTopN is how many rebuilt groups the duplicate-build line names before "...".
const duplicateBuildsTopN = 3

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

// sectionDuplicateBuilds reports the packs the build ledger shows built more than once for the same
// input. It is READ-ONLY and prints nothing when the ledger is missing, unreadable, or has no
// duplicate group: a clean machine sees no line at all.
func (o *Options) sectionDuplicateBuilds(r *reporter) {
	path := o.BuildLedgerPath
	if path == "" {
		path = paths.BuildLedgerFile()
	}
	entries, err := buildledger.Read(path)
	if err != nil {
		return
	}
	dups := buildledger.SummarizeDuplicates(entries)
	if len(dups) == 0 {
		return
	}
	var top []string
	for i, d := range dups {
		if i == duplicateBuildsTopN {
			break
		}
		top = append(top, fmt.Sprintf("%s x%d", d.Bin, d.Builds))
	}
	r.sectionHeader("Pack builds (build ledger)")
	r.dim(fmt.Sprintf("Duplicate pack builds: %d key(s) rebuilt multiple times (top: %s)",
		len(dups), strings.Join(top, ", ")))
	r.blank()
}
