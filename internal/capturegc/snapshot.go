// Package capturegc measures the capture store for store-maintenance policy: the one
// read-only snapshot admission, `yolo stores`, `yolo check` and the maintenance pass share.
package capturegc

import (
	"path/filepath"
	"syscall"

	"github.com/mschulkind-oss/yolo-jail/internal/capture"
	"github.com/mschulkind-oss/yolo-jail/internal/capturerecords"
	"github.com/mschulkind-oss/yolo-jail/internal/storegc"
)

// Measure is the production snapshot: logical sizes with their partial/unknown
// labels, protection from obligations, pins and legacy placement, and the observed free space
// of the store's filesystem kept apart from them.
func Measure(store *capture.Store) (storegc.Snapshot, error) {
	return MeasureWithFree(store, ObservedFreeSpace)
}

// MeasureWithFree is Measure with the free-space observation injected: free reports the
// filesystem state under a directory. Production passes ObservedFreeSpace (Measure does);
// a test passes a fixed reading so it does not depend on the host's live headroom.
func MeasureWithFree(store *capture.Store, free func(dir string) storegc.FreeSpace) (storegc.Snapshot, error) {
	usage, err := store.Usage()
	if err != nil {
		return storegc.Snapshot{}, err
	}
	// Winners are the entries an identity currently selects; the rest are superseded. An
	// unreadable selection supersedes nothing (it only shortens what policy may take).
	winners := map[string]bool{}
	if selected, serr := capture.Select(store, capturerecords.Read); serr == nil {
		for _, w := range selected {
			winners[w.Key] = true
		}
	}
	sizeOf := func(t capture.TreeUsage) storegc.Size {
		if t.Unknown {
			return storegc.UnknownSize()
		}
		return storegc.Size{Bytes: t.Bytes, Known: true, Partial: t.Partial}
	}
	var snap storegc.Snapshot
	for _, e := range usage.Entries {
		use := e.Use
		if !e.Legacy && !use.Known {
			use = store.FallbackVerifiedUse(e.Name, capturerecords.Read)
		}
		entry := storegc.Entry{Key: e.Name, Kind: storegc.KindComplete, Size: sizeOf(e.TreeUsage),
			Protected: e.Protected, Pinned: e.Pinned, Reconstructible: !e.Legacy,
			LastUse: use.Time, LastUseKnown: use.Known, Superseded: !winners[e.Name]}
		if e.Legacy {
			entry.Kind = storegc.KindLegacy
		}
		snap.Entries = append(snap.Entries, entry)
	}
	for _, t := range usage.Staging {
		snap.Entries = append(snap.Entries, storegc.Entry{Key: t.Name, Kind: storegc.KindStaging, Size: sizeOf(t)})
	}
	snap.Metadata = sizeOf(usage.Metadata)
	snap.Free = free(store.Dir)
	return snap, nil
}

// ObservedFreeSpace is the filesystem state under dir, or the zero (unknown) value.
func ObservedFreeSpace(dir string) storegc.FreeSpace {
	for d := dir; ; d = filepath.Dir(d) {
		var st syscall.Statfs_t
		if err := syscall.Statfs(d, &st); err == nil {
			bsize := int64(st.Bsize)
			return storegc.FreeSpace{Known: true, Available: int64(st.Bavail) * bsize, Capacity: int64(st.Blocks) * bsize}
		}
		if filepath.Dir(d) == d {
			return storegc.FreeSpace{}
		}
	}
}
