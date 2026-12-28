package brokerstore

import (
	"context"
	"errors"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerscope"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// snapshot.go is the one read a briefing composition takes of a source's applied access
// (docs/design/computed-briefings-plan.md C3).

// AccessSnapshot is a source's live scope files and working set as of one instant.
type AccessSnapshot struct {
	// Files are the live scope files of the asked container and workspace.
	Files []brokerscope.LiveFile
	// Working is the workspace's working-set entries for those files' source that are live at
	// the snapshot's instant.
	Working []WorkingEntry
	// ScopeReadError names a scope file that may be this jail's and could not be read.
	ScopeReadError error
}

// ReadAccessSnapshot reads source's live scopes and working set under ONE source transaction,
// bounded by ctx, and releases the lock before returning, so nothing is composed under it. The
// error is a failure of the lock, the store or scope discovery; a single unreadable scope file
// is ScopeReadError instead, for the attach that goes ahead without it.
func ReadAccessSnapshot(ctx context.Context, source, container, workspace string) (AccessSnapshot, error) {
	var snap AccessSnapshot
	if ctx == nil {
		return snap, errors.New("an access snapshot requires a context")
	}
	if source == "" {
		return snap, errors.New("an access snapshot requires a source")
	}
	store := &Store{Dir: paths.BrokerSourceDir(source), Source: source}
	err := store.transactionContext(ctx, func(r *records, now time.Time) error {
		files, err := brokerscope.ReadLiveScopesLocked(source, container, workspace)
		var unread *brokerscope.UnreadableScopeError
		if err != nil && !errors.As(err, &unread) {
			return err
		}
		snap.Files, snap.ScopeReadError = files, err
		for _, w := range r.working {
			if w.LiveAt(now) && SameWorkspace(w.Workspace, workspace) {
				snap.Working = append(snap.Working, w)
			}
		}
		return nil
	})
	if err != nil {
		return AccessSnapshot{}, err
	}
	sortWorking(snap.Working)
	return snap, nil
}
