package prune

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// RetiredNpmCacheAge is how old a retired private npm cache must be before prune reclaims it.
const RetiredNpmCacheAge = 7 * 24 * time.Hour

// PruneRetiredNpmCaches reclaims the `.npm/_cacache.retired-*` directories a seatbelt-self launch
// moved aside (entrypoint retireNpmCache) in each home of each workspace, once older than
// olderThan. Each home is opened refusing a link (paths.OpenWorkspaceHomeRoot); a link or
// non-directory is never followed or removed. apply=false only reports.
func PruneRetiredNpmCaches(workspaces []string, olderThan time.Duration, apply bool, now time.Time) (bytesRemoved int64, dirsRemoved int) {
	for _, ws := range workspaces {
		for _, home := range paths.WorkspaceHomeStates(ws) {
			r, err := paths.OpenWorkspaceHomeRoot(ws, home)
			if err != nil {
				continue
			}
			npm := filepath.Join(home, ".npm")
			if fi, err := r.Lstat(".npm"); err != nil || !fi.IsDir() {
				r.Close()
				continue
			}
			ents, err := os.ReadDir(npm)
			if err != nil {
				r.Close()
				continue
			}
			for _, e := range ents {
				if !strings.HasPrefix(e.Name(), paths.RetiredNpmCachePrefix) {
					continue
				}
				rel := filepath.Join(".npm", e.Name())
				st, err := r.Lstat(rel)
				// Age is the retirement time stamped in the name, not the directory's mtime,
				// which a rename leaves at the cache's last write.
				secs, perr := strconv.ParseInt(strings.SplitN(strings.TrimPrefix(e.Name(), paths.RetiredNpmCachePrefix), "-", 2)[0], 10, 64)
				if err != nil || perr != nil || !st.IsDir() || now.Sub(time.Unix(secs, 0)) < olderThan {
					continue
				}
				size := dirSizeBytes(filepath.Join(home, rel))
				if apply {
					if err := r.RemoveAll(rel); err != nil {
						continue
					}
				}
				bytesRemoved += size
				dirsRemoved++
			}
			r.Close()
		}
	}
	return
}
