package storegc

import (
	"fmt"
	"sort"
	"strings"
)

// Accounting is capture accounting over a snapshot. Logical bytes are kept apart from
// observed free space, and an unknown size is counted in UnknownEntries, never as zero.
type Accounting struct {
	// CaptureBytes is the known logical bytes of every capture object: complete
	// entries, staging, pending admission, deletion backlog and legacy trees.
	CaptureBytes int64
	// ByKind is the known logical bytes per object kind.
	ByKind map[Kind]int64
	// CompleteKeys counts distinct complete keys (a shared key counts once).
	CompleteKeys int
	// ProtectedBytes is the known bytes held by protection, pins and unresolved legacy.
	ProtectedBytes int64
	// PinnedBytes and PinnedKeys are the durable-pin part of ProtectedBytes (GC-D4).
	PinnedBytes int64
	PinnedKeys  int
	// UnknownEntries counts objects whose size is unknown; PartialEntries counts those
	// whose size is only a lower bound. Either makes CaptureBytes a floor.
	UnknownEntries int
	PartialEntries int
	// Metadata is disposable GC metadata, with its labels.
	Metadata Size
	// Free is the observed filesystem state, never folded into CaptureBytes.
	Free FreeSpace
}

// Exact reports whether CaptureBytes is a measurement and not a lower bound.
func (a Accounting) Exact() bool { return a.UnknownEntries == 0 && a.PartialEntries == 0 }

// Account tallies a snapshot. Callers pass entries as observed; shared complete keys
// count once.
func Account(snap Snapshot) Accounting {
	a := Accounting{ByKind: map[Kind]int64{}, Metadata: snap.Metadata, Free: snap.Free}
	for _, e := range merged(snap.Entries) {
		if e.Kind == KindComplete {
			a.CompleteKeys++
		}
		if e.Pinned && e.Kind == KindComplete {
			a.PinnedKeys++
		}
		if !e.Size.Known {
			a.UnknownEntries++
		} else {
			a.CaptureBytes += e.Size.Bytes
			a.ByKind[e.Kind] += e.Size.Bytes
			if e.Size.Partial {
				a.PartialEntries++
			}
			if e.Kind == KindLegacy || e.Kind == KindComplete && e.retainable() {
				a.ProtectedBytes += e.Size.Bytes
			}
			if e.Pinned && e.Kind == KindComplete {
				a.PinnedBytes += e.Size.Bytes
			}
		}
	}
	return a
}

// MetaItem is one piece of GC bookkeeping. Only Disposable items may be compacted.
type MetaItem struct {
	Name  string
	Bytes int64
	// Disposable marks coalesced timestamps, active indices and completed summaries that
	// can be regenerated or dropped. Canonical receipts, manifests and drift evidence are
	// never disposable.
	Disposable bool
	// Touched orders disposable items: the oldest are dropped first (unix nanoseconds).
	Touched int64
}

// CompactMetadata chooses disposable items to drop so the total fits target. It never
// selects a non-disposable item, even when the target cannot be met; fits reports
// whether the total after dropping is within target.
func CompactMetadata(items []MetaItem, target int64) (drop []string, fits bool) {
	var total int64
	var disposable []MetaItem
	for _, it := range items {
		total += it.Bytes
		if it.Disposable {
			disposable = append(disposable, it)
		}
	}
	sort.SliceStable(disposable, func(i, j int) bool {
		if disposable[i].Touched != disposable[j].Touched {
			return disposable[i].Touched < disposable[j].Touched
		}
		return disposable[i].Name < disposable[j].Name
	})
	for _, it := range disposable {
		if total <= target {
			break
		}
		drop = append(drop, it.Name)
		total -= it.Bytes
	}
	return drop, total <= target
}

// Class is what an admission is for.
type Class int

const (
	// Prewarm is discretionary: warming a capture nobody has asked for yet.
	Prewarm Class = iota
	// Cache is a new cache admission that is not required for a launch to proceed.
	Cache
	// Required is a build a launch needs and cannot proceed without.
	Required
)

// Request describes an admission under evaluation.
type Request struct {
	Class Class
	// Expected is the expected size of what will be produced; unknown is allowed.
	Expected Size
	// MetadataBytes is the correctness metadata the new obligation must write.
	MetadataBytes int64
	// CanonicalMetadataBytes is the non-disposable metadata already held; it counts
	// against the metadata target because compaction cannot remove it.
	CanonicalMetadataBytes int64
}

// RefusalReason names a storage reason for a refused admission.
type RefusalReason string

const (
	RefusalProtectedOverage RefusalReason = "protected-overage"
	RefusalFreeSpace        RefusalReason = "free-space-pressure"
	RefusalUnboundedSize    RefusalReason = "unknown-size"
	RefusalNoCapacity       RefusalReason = "temporary-capacity"
	RefusalMetadata         RefusalReason = "metadata-capacity"
)

// Decision is an admission verdict.
type Decision struct {
	Allowed bool
	Reason  RefusalReason
	// Message states the storage reason and NextStep the easiest way forward.
	Message  string
	NextStep string
}

// Refusal is the error form of a refused Decision.
type Refusal struct{ Decision }

func (r *Refusal) Error() string { return r.Message + ". " + r.NextStep }

// Err returns nil for an allowed decision and a *Refusal otherwise.
func (d Decision) Err() error {
	if d.Allowed {
		return nil
	}
	return &Refusal{d}
}

const storesNextStep = "Free disk space or release durable pins, then retry; `yolo stores` shows what the capture store retains"

// Admit decides whether a new admission may proceed. Protected overage retains what is
// protected, stops discretionary prewarming and new cache admissions, and leaves a
// required build to fail only when temporary capacity or required correctness metadata
// cannot be had. It is pure over the snapshot; existing launches never consult it.
func Admit(snap Snapshot, p Policy, req Request) Decision {
	over := overage(merged(snap.Entries), p)
	free := snap.Free
	freePressure := free.Known && free.Available < p.FreeThreshold(free.Capacity)

	if req.Class != Required {
		switch {
		case over.Any():
			return refuse(RefusalProtectedOverage, protectedOverageMessage(over), protectedOverageNextStep(over))
		case freePressure:
			return refuse(RefusalFreeSpace, fmt.Sprintf(
				"free disk space (%s) is below %s", formatBytes(free.Available), formatBytes(p.FreeThreshold(free.Capacity))), storesNextStep)
		case over.UnknownRetained > 0 && over.RetainedBytes > p.TargetBytes:
			// Retained entries of unknown size are not zero: with the measured part already past
			// the target, the store cannot be shown to stay bounded by another admission.
			return refuse(RefusalUnboundedSize, fmt.Sprintf(
				"%d retained captures have an unknown size beside %s measured, so the store is not shown to be bounded", over.UnknownRetained, formatBytes(over.RetainedBytes)), storesNextStep)
		}
		return Decision{Allowed: true}
	}

	reserve := p.TemporaryReserve
	if req.Expected.Known {
		reserve = req.Expected.Bytes
	}
	if free.Known && free.Available < reserve {
		return refuse(RefusalNoCapacity, fmt.Sprintf(
			"this build needs about %s of temporary space and %s is available", formatBytes(reserve), formatBytes(free.Available)), storesNextStep)
	}
	if req.MetadataBytes > 0 && req.CanonicalMetadataBytes+req.MetadataBytes > p.MetadataTarget {
		return refuse(RefusalMetadata, "required capture bookkeeping cannot fit within its storage budget", storesNextStep)
	}
	return Decision{Allowed: true}
}

func refuse(r RefusalReason, msg, next string) Decision {
	return Decision{Reason: r, Message: msg, NextStep: next}
}

func protectedOverageMessage(over Overage) string {
	var parts []string
	if over.PinnedKeys > 0 || over.PinnedBytes > 0 {
		parts = append(parts, formatBreakdownPart("durably pinned", over.PinnedBytes, over.PinnedKeys))
	}
	if over.ObligationKeys > 0 || over.ObligationBytes > 0 {
		parts = append(parts, formatBreakdownPart("active obligations", over.ObligationBytes, over.ObligationKeys))
	}
	if over.LegacyKeys > 0 || over.LegacyBytes > 0 {
		parts = append(parts, formatBreakdownPart("legacy", over.LegacyBytes, over.LegacyKeys))
	}
	if over.UnknownUseKeys > 0 || over.UnknownUseBytes > 0 {
		parts = append(parts, formatBreakdownPart("unknown-use", over.UnknownUseBytes, over.UnknownUseKeys))
	}
	base := fmt.Sprintf("the capture store is over its limit with %s protected (%d %s",
		formatBytes(over.RetainedBytes), over.RetainedKeys, pluralKey(over.RetainedKeys))
	if len(parts) == 0 {
		return base + ")"
	}
	return base + ": " + strings.Join(parts, ", ") + ")"
}

func protectedOverageNextStep(over Overage) string {
	if over.PinnedKeys > 0 {
		return "Release durable pins you no longer need with `yolo capture unpin <key>` (`yolo capture pins` lists them), run `yolo prune`, or inspect with `yolo stores`"
	}
	return "Run `yolo prune` to reclaim eligible store data, or `yolo stores` to inspect what the capture store retains"
}

func formatBreakdownPart(label string, bytes int64, keys int) string {
	if keys > 0 {
		return fmt.Sprintf("%s %s (%d %s)", formatBytes(bytes), label, keys, pluralKey(keys))
	}
	return fmt.Sprintf("%s %s", formatBytes(bytes), label)
}

func pluralKey(n int) string {
	if n == 1 {
		return "key"
	}
	return "keys"
}

func formatBytes(n int64) string {
	switch {
	case n >= GiB:
		return fmt.Sprintf("%.1f GiB", float64(n)/float64(GiB))
	case n >= MiB:
		return fmt.Sprintf("%.1f MiB", float64(n)/float64(MiB))
	}
	return fmt.Sprintf("%d bytes", n)
}
