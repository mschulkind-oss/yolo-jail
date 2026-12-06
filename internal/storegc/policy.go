// Package storegc is the pure planning half of automatic store maintenance
// (docs/design/automatic-store-gc.md, GC-D3). It reads immutable snapshots of a
// family's candidates and an injected clock, and returns an ordered, bounded plan.
// It performs no filesystem access, takes no locks and never deletes: a family
// authority proves ownership and reader safety and executes the plan under its own
// retirement fence.
package storegc

import (
	"sort"
	"time"
)

// Binary units: GiB is 2^30 bytes, MiB is 2^20 bytes.
const (
	MiB int64 = 1 << 20
	GiB int64 = 1 << 30
)

// Budget bounds one maintenance pass (GC-D3, "Pass work").
type Budget struct {
	// Runtime is the cooperative wall-clock allowance.
	Runtime time.Duration
	// FSOps is the maximum number of filesystem operations.
	FSOps int
	// RetirementStarts is the maximum number of retirements a pass may begin.
	RetirementStarts int
}

// Policy holds the GC-D3 controls. The numbers are unmeasured initial hypotheses.
type Policy struct {
	HighBytes, TargetBytes int64
	HighKeys, TargetKeys   int
	// UnusedWindow is how long since verified use an unpinned capture is kept.
	UnusedWindow time.Duration
	// SupersededWindow is the shorter comfort window of a superseded capture.
	SupersededWindow time.Duration
	// FreeFloor and FreeCeiling clamp the free-space pressure threshold; FreeFractionPercent
	// is the share of filesystem capacity between them.
	FreeFloor, FreeCeiling int64
	FreeFractionPercent    int64
	// FreeRecoveryMargin is how far above the threshold recovery aims, best effort.
	FreeRecoveryMargin int64
	// MetadataTarget bounds disposable GC metadata.
	MetadataTarget int64
	// TemporaryReserve is the capacity a required build must be able to reserve when its
	// size is unknown (a best-effort figure, not a filesystem quota).
	TemporaryReserve int64
	Budget           Budget
}

// DefaultPolicy returns the GC-D3 initial defaults.
func DefaultPolicy() Policy {
	return Policy{
		HighBytes:           8 * GiB,
		TargetBytes:         6 * GiB,
		HighKeys:            1000,
		TargetKeys:          750,
		UnusedWindow:        30 * 24 * time.Hour,
		SupersededWindow:    7 * 24 * time.Hour,
		FreeFloor:           2 * GiB,
		FreeCeiling:         10 * GiB,
		FreeFractionPercent: 5,
		FreeRecoveryMargin:  2 * GiB,
		MetadataTarget:      64 * MiB,
		TemporaryReserve:    512 * MiB,
		Budget:              Budget{Runtime: 30 * time.Second, FSOps: 1000, RetirementStarts: 16},
	}
}

// FreeThreshold is the available-space level below which free-space pressure holds:
// max(floor, min(ceiling, fraction of capacity)).
func (p Policy) FreeThreshold(capacity int64) int64 {
	share := capacity / 100 * p.FreeFractionPercent
	if share > p.FreeCeiling {
		share = p.FreeCeiling
	}
	if share < p.FreeFloor {
		share = p.FreeFloor
	}
	return share
}

// Size is a logical byte count with its honesty labels. Unknown is never zero.
type Size struct {
	Bytes int64
	// Known is false when the size could not be measured; Bytes is then meaningless.
	Known bool
	// Partial marks a lower bound: some of the tree was unreadable.
	Partial bool
}

// KnownSize is a fully measured size.
func KnownSize(n int64) Size { return Size{Bytes: n, Known: true} }

// UnknownSize is an unmeasured size.
func UnknownSize() Size { return Size{} }

// Kind says what an entry is in capture accounting.
type Kind int

const (
	// KindComplete is a complete, admitted capture key.
	KindComplete Kind = iota
	// KindStaging is a producer or retirement workspace.
	KindStaging
	// KindPending is a capture in admission or publication, before its receipt.
	KindPending
	// KindBacklog is a tree whose deletion is already authorized and unfinished.
	KindBacklog
	// KindLegacy is an unresolved legacy tree, retained and counted.
	KindLegacy
)

// Entry is one immutable observation of a capture-store object.
type Entry struct {
	Key  string
	Kind Kind
	Size Size
	// FSOps estimates the filesystem operations retiring the entry costs; 0 means 1.
	FSOps int

	// Protected means some obligation (publication, reader, handed key, good build,
	// current pointer) needs the entry. Pinned is a durable pin (GC-D4).
	Protected bool
	Pinned    bool
	// Reconstructible is true when a bounded regeneration of the entry is demonstrated.
	Reconstructible bool

	// LastUse is the verified use time; LastUseKnown is false for missing or malformed
	// use evidence, which is unknown rather than ancient.
	LastUse      time.Time
	LastUseKnown bool
	// Superseded marks an entry no identity currently selects.
	Superseded bool

	// Authorized marks a deletion backlog entry whose retirement is already recorded.
	Authorized bool
	// DeadProven marks a staging tree whose owner is proven gone.
	DeadProven bool
}

// FreeSpace is the observed filesystem state, kept apart from logical capture bytes.
type FreeSpace struct {
	Known     bool
	Available int64
	Capacity  int64
}

// Snapshot is the immutable input of one planning pass.
type Snapshot struct {
	Entries []Entry
	// Metadata is the disposable GC metadata size.
	Metadata Size
	Free     FreeSpace
}

// Reason names why an action was planned.
type Reason string

const (
	ReasonBacklog     Reason = "deletion-backlog"
	ReasonDeadStaging Reason = "dead-staging"
	ReasonSuperseded  Reason = "superseded-window"
	ReasonUnused      Reason = "unused-window"
	ReasonPressure    Reason = "pressure"
	ReasonCompactMeta Reason = "metadata-over-target"
)

// ActionKind is what a planned action does.
type ActionKind int

const (
	// ActionRetire asks the family authority to retire a capture key (or finish a
	// backlog/staging removal), after its own recheck under the fence.
	ActionRetire ActionKind = iota
	// ActionCompactMetadata asks for disposable GC summaries to be compacted.
	ActionCompactMetadata
)

// Action is one planned step.
type Action struct {
	Kind   ActionKind
	Key    string
	Reason Reason
	// Bytes is the known logical bytes the action releases (0 when unknown).
	Bytes int64
	FSOps int
}

// Plan is the output of Plan: ordered actions within the budget.
type Plan struct {
	Actions []Action
	// Deferred counts eligible actions left for a later pass by the budget.
	Deferred int
	// Deadline is when the pass's cooperative runtime ends.
	Deadline time.Time
	// Pressure lists the pressures that overrode the age windows.
	Pressure Pressure
	// Overage is set when protected/unknown bytes alone exceed the limits.
	Overage Overage
	// Quiet is true for an empty store with nothing to do.
	Quiet bool
	// Accounting is the snapshot's accounting.
	Accounting Accounting
}

// Pressure reports which limits are exceeded.
type Pressure struct {
	Bytes, Keys, FreeSpace bool
}

// Any reports whether any pressure holds.
func (p Pressure) Any() bool { return p.Bytes || p.Keys || p.FreeSpace }

// Overage reports a protected overage: what cannot be retired already exceeds a limit.
type Overage struct {
	Bytes, Keys bool
	// RetainedBytes and RetainedKeys are the figures retained regardless of pressure.
	RetainedBytes int64
	RetainedKeys  int
	// Breakdown of retained entries across non-overlapping categories.
	PinnedBytes     int64
	PinnedKeys      int
	ObligationBytes int64
	ObligationKeys  int
	LegacyBytes     int64
	LegacyKeys      int
	UnknownUseBytes int64
	UnknownUseKeys  int
	// UnknownRetained counts retained entries whose size is unknown.
	UnknownRetained int
}

// Any reports whether the store is in protected overage.
func (o Overage) Any() bool { return o.Bytes || o.Keys }

// merged collapses entries sharing a key: a key serving several identities stays
// protected if any observation needs it, and counts once.
func merged(entries []Entry) []Entry {
	idx := map[string]int{}
	var out []Entry
	for _, e := range entries {
		if e.Kind != KindComplete || e.Key == "" {
			out = append(out, e)
			continue
		}
		i, ok := idx[e.Key]
		if !ok {
			idx[e.Key] = len(out)
			out = append(out, e)
			continue
		}
		m := &out[i]
		m.Protected = m.Protected || e.Protected
		m.Pinned = m.Pinned || e.Pinned
		m.Reconstructible = m.Reconstructible && e.Reconstructible
		m.Superseded = m.Superseded && e.Superseded
		switch {
		case m.LastUseKnown && e.LastUseKnown:
			if e.LastUse.After(m.LastUse) {
				m.LastUse = e.LastUse
			}
		default:
			// One observation without use evidence makes the key's use unknown.
			m.LastUseKnown = false
		}
		if !m.Size.Known || !e.Size.Known {
			m.Size = UnknownSize()
		}
	}
	return out
}

// retainable reports whether an entry may never be retired by policy: protection,
// durable pins, uncertainty and legacy/unresolved state all hold under any pressure.
func (e Entry) retainable() bool {
	switch e.Kind {
	case KindComplete:
		return e.Protected || e.Pinned || !e.Reconstructible || !e.LastUseKnown
	case KindStaging, KindPending, KindLegacy:
		return true
	case KindBacklog:
		return !e.Authorized
	}
	return true
}

// PlanPass plans one bounded pass over snap at time now. It is pure.
func PlanPass(snap Snapshot, p Policy, now time.Time) Plan {
	entries := merged(snap.Entries)
	acct := Account(Snapshot{Entries: entries, Metadata: snap.Metadata, Free: snap.Free})
	plan := Plan{Deadline: now.Add(p.Budget.Runtime), Accounting: acct}

	// Phase 0: already-authorized work, which policy never second-guesses.
	var first, superseded, other []Entry
	for _, e := range entries {
		switch {
		case e.Kind == KindBacklog && e.Authorized:
			first = append(first, e)
		case e.Kind == KindStaging && e.DeadProven && !e.Protected:
			first = append(first, e)
		case e.Kind == KindComplete && !e.retainable():
			if e.Superseded {
				superseded = append(superseded, e)
			} else {
				other = append(other, e)
			}
		}
	}
	byUse := func(s []Entry) {
		sort.SliceStable(s, func(i, j int) bool {
			if !s[i].LastUse.Equal(s[j].LastUse) {
				return s[i].LastUse.Before(s[j].LastUse)
			}
			return s[i].Key < s[j].Key
		})
	}
	sort.SliceStable(first, func(i, j int) bool { return first[i].Key < first[j].Key })
	byUse(superseded)
	byUse(other)

	var actions []Action
	freed, freedKeys := int64(0), 0
	add := func(e Entry, r Reason) {
		a := Action{Kind: ActionRetire, Key: e.Key, Reason: r, FSOps: max(e.FSOps, 1)}
		if e.Size.Known {
			a.Bytes = e.Size.Bytes
			freed += e.Size.Bytes
		}
		if e.Kind == KindComplete {
			freedKeys++
		}
		actions = append(actions, a)
	}
	for _, e := range first {
		r := ReasonBacklog
		if e.Kind == KindStaging {
			r = ReasonDeadStaging
		}
		add(e, r)
	}

	// Pressure is judged on what the pass leaves behind, and clears at the TARGET once it
	// has been reached from above HIGH.
	total := acct.CaptureBytes - freed
	keys := acct.CompleteKeys - freedKeys
	plan.Pressure.Bytes = acct.CaptureBytes > p.HighBytes
	plan.Pressure.Keys = acct.CompleteKeys > p.HighKeys
	var freeWant int64
	if snap.Free.Known {
		threshold := p.FreeThreshold(snap.Free.Capacity)
		if snap.Free.Available < threshold {
			plan.Pressure.FreeSpace = true
			freeWant = threshold + p.FreeRecoveryMargin - snap.Free.Available - freed
		}
	}
	satisfied := func() bool {
		if plan.Pressure.Bytes && total > p.TargetBytes {
			return false
		}
		if plan.Pressure.Keys && keys > p.TargetKeys {
			return false
		}
		if plan.Pressure.FreeSpace && freeWant > 0 {
			return false
		}
		return true
	}
	aged := func(e Entry) (Reason, bool) {
		window, reason := p.UnusedWindow, ReasonUnused
		if e.Superseded {
			window, reason = p.SupersededWindow, ReasonSuperseded
		}
		return reason, !now.Before(e.LastUse.Add(window))
	}
	// Superseded least-used first, then the rest: a candidate is taken when its age
	// window has passed, or when pressure still holds. Pressure overrides windows only.
	for _, group := range [][]Entry{superseded, other} {
		for _, e := range group {
			reason, old := aged(e)
			switch {
			case old:
			case plan.Pressure.Any() && !satisfied():
				reason = ReasonPressure
			default:
				continue
			}
			before := freed
			add(e, reason)
			total -= freed - before
			keys--
			freeWant -= freed - before
		}
	}

	// Metadata compaction touches only disposable summaries.
	if snap.Metadata.Known && snap.Metadata.Bytes > p.MetadataTarget {
		actions = append(actions, Action{Kind: ActionCompactMetadata, Reason: ReasonCompactMeta,
			Bytes: snap.Metadata.Bytes - p.MetadataTarget, FSOps: 1})
	}

	plan.Overage = overage(entries, p)
	plan.Actions, plan.Deferred = applyBudget(actions, p.Budget)
	plan.Quiet = len(snap.Entries) == 0 && len(plan.Actions) == 0 && snap.Metadata.Bytes == 0
	return plan
}

// overage computes what stays regardless of pressure against the HIGH limits.
func overage(entries []Entry, p Policy) Overage {
	var o Overage
	for _, e := range entries {
		if e.Kind == KindBacklog && e.Authorized || e.Kind == KindStaging && e.DeadProven && !e.Protected {
			continue
		}
		if e.Kind == KindComplete && !e.retainable() {
			continue
		}
		if e.Kind == KindComplete {
			o.RetainedKeys++
		}
		var bytes int64
		if e.Size.Known {
			bytes = e.Size.Bytes
			o.RetainedBytes += bytes
		} else {
			o.UnknownRetained++
		}
		switch {
		case e.Kind == KindLegacy:
			o.LegacyKeys++
			o.LegacyBytes += bytes
		case e.Kind == KindComplete && e.Pinned:
			o.PinnedKeys++
			o.PinnedBytes += bytes
		case e.Protected || e.Kind == KindStaging || e.Kind == KindPending || e.Kind == KindBacklog:
			if e.Kind == KindComplete {
				o.ObligationKeys++
			}
			o.ObligationBytes += bytes
		case e.Kind == KindComplete && !e.LastUseKnown:
			o.UnknownUseKeys++
			o.UnknownUseBytes += bytes
		}
	}
	o.Bytes = o.RetainedBytes > p.HighBytes
	o.Keys = o.RetainedKeys > p.HighKeys
	return o
}

// applyBudget cuts the ordered actions at the fs-op and retirement-start limits.
func applyBudget(actions []Action, b Budget) ([]Action, int) {
	var out []Action
	ops, starts := 0, 0
	for i, a := range actions {
		retire := a.Kind == ActionRetire
		if retire && starts >= b.RetirementStarts || ops+a.FSOps > b.FSOps && len(out) > 0 {
			// An action past the limit waits for the next pass. The first action always
			// runs when it alone exceeds the op limit, so an oversized object is never
			// permanently skipped (it resumes incrementally in the authority).
			return out, len(actions) - i
		}
		ops += a.FSOps
		if retire {
			starts++
		}
		out = append(out, a)
	}
	return out, 0
}
