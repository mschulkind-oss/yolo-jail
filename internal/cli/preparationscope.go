package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
)

// preparationScopedResolver owns both its filtered and working-tree snapshots, not the leased
// process tree. The caller releases after all readers of the returned declarations have finished.
func preparationScopedResolver(ctx context.Context) (func(config.PackEntry) (*packload.Pack, error), func()) {
	var owned []string
	alloc := func(slug string) (string, error) {
		dir, err := packload.ProcessPackDir(slug)
		if err != nil {
			return "", err
		}
		owned = append(owned, filepath.Dir(dir))
		return dir, nil
	}
	resolve := func(e config.PackEntry) (*packload.Pack, error) {
		spec := config.ResolvePackSpec{
			Ctx:            ctx,
			NoWait:         true,
			Detached:       true,
			WorkingTreeDir: func() (string, error) { return alloc(e.Slug()) },
		}
		if len(e.Only) > 0 || len(e.Exclude) > 0 {
			dir, err := alloc(e.Slug())
			if err != nil {
				return nil, err
			}
			spec.Dest = dir
		}
		res, err := config.ResolvePack(e, spec)
		if err != nil {
			if errors.Is(err, packsrc.ErrNotFetched) && !e.IsLocal() && !e.Embedded() {
				return nil, storeMissError{err}
			}
			return nil, err
		}
		return resolvedOrProblems(e, res)
	}
	return resolve, func() {
		for _, dir := range owned {
			_ = os.RemoveAll(dir)
		}
		owned = nil
	}
}
