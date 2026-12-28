package prune

import (
	"context"
	"fmt"
	"os"
	"sort"

	"github.com/mschulkind-oss/yolo-jail/internal/sharedartifacts"
)

// SharedArtifactsReap summarizes one pin-aware LRU pass over the host shared
// data artifacts store (OQ-SDA1).
type SharedArtifactsReap struct {
	Absent           bool
	TotalBytesBefore int64
	TotalBytesAfter  int64
	MaxBytes         int64
	EvictedBytes     int64
	EvictedDigests   []string
	PinnedSkipped    int
	TotalArtifacts   int
	PinnedArtifacts  int
	// Tiers is every configured tier with its capabilities and per-consumer full-copy attribution.
	Tiers []sharedartifacts.TierReport
}

// PruneSharedArtifacts runs a pin-aware LRU sweep over the shared data artifacts store across
// every configured tier (the default root and any [storage] fast/cold roots). Artifacts pinned by
// any running jail are NEVER evicted (OQ-SDA1). When apply is false, it computes the exact dry-run
// eviction plan without deleting any files.
func PruneSharedArtifacts(tiers sharedartifacts.TierConfig, maxBytes int64, apply bool) (SharedArtifactsReap, error) {
	present := false
	for _, tier := range tiers.AllConfiguredTiers() {
		info, err := os.Stat(tier.Root)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return SharedArtifactsReap{}, err
		}
		if !info.IsDir() {
			return SharedArtifactsReap{}, fmt.Errorf("shared artifacts root %s is not a directory", tier.Root)
		}
		present = true
	}
	if !present {
		return SharedArtifactsReap{Absent: true}, nil
	}

	reports := sharedartifacts.ReportTiers(tiers)
	st := sharedartifacts.NewStore(tiers)
	if maxBytes > 0 {
		st.MaxBytes = maxBytes
	} else {
		maxBytes = sharedartifacts.DefaultMaxBytes
	}

	status, err := st.Status()
	if err != nil {
		return SharedArtifactsReap{}, err
	}

	pinnedCount := 0
	for _, rec := range status.Artifacts {
		if len(status.PinnedDigests[rec.Digest]) > 0 {
			pinnedCount++
		}
	}

	if !apply {
		var unpinned []sharedartifacts.ArtifactRecord
		for _, rec := range status.Artifacts {
			if len(status.PinnedDigests[rec.Digest]) > 0 {
				continue
			}
			unpinned = append(unpinned, rec)
		}
		sort.Slice(unpinned, func(i, j int) bool {
			if !unpinned[i].LastUsedAt.Equal(unpinned[j].LastUsedAt) {
				return unpinned[i].LastUsedAt.Before(unpinned[j].LastUsedAt)
			}
			return unpinned[i].Digest < unpinned[j].Digest
		})

		after := status.TotalBytes
		var evictedBytes int64
		var evictedDigests []string
		for _, rec := range unpinned {
			if after <= maxBytes {
				break
			}
			evictedDigests = append(evictedDigests, rec.Digest)
			evictedBytes += rec.SizeBytes
			after -= rec.SizeBytes
		}
		return SharedArtifactsReap{
			TotalBytesBefore: status.TotalBytes,
			TotalBytesAfter:  after,
			MaxBytes:         maxBytes,
			EvictedBytes:     evictedBytes,
			EvictedDigests:   evictedDigests,
			PinnedSkipped:    pinnedCount,
			TotalArtifacts:   len(status.Artifacts),
			PinnedArtifacts:  pinnedCount,
			Tiers:            reports,
		}, nil
	}

	ev, err := st.EvictLRU(context.Background())
	if err != nil {
		return SharedArtifactsReap{}, err
	}
	return SharedArtifactsReap{
		TotalBytesBefore: ev.TotalBytesBefore,
		TotalBytesAfter:  ev.TotalBytesAfter,
		MaxBytes:         maxBytes,
		EvictedBytes:     ev.EvictedBytes,
		EvictedDigests:   ev.EvictedDigests,
		PinnedSkipped:    ev.PinnedSkipped,
		TotalArtifacts:   len(status.Artifacts),
		PinnedArtifacts:  pinnedCount,
		Tiers:            reports,
	}, nil
}
