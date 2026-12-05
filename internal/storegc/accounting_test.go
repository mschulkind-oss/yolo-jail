package storegc

import (
	"errors"
	"reflect"
	"testing"
	"time"
)

func TestAccountingIncludesEveryKindAndKeepsLabels(t *testing.T) {
	prot := complete("prot", 5, 0)
	prot.Protected = true
	partial := complete("partial", 7, 0)
	partial.Size.Partial = true
	unknown := complete("unknown", 0, 0)
	unknown.Size = UnknownSize()
	snap := Snapshot{
		Entries: []Entry{
			prot, partial, unknown, complete("shared", 3, 0), complete("shared", 3, 0),
			{Key: "s", Kind: KindStaging, Size: KnownSize(11)},
			{Key: "p", Kind: KindPending, Size: KnownSize(13)},
			{Key: "b", Kind: KindBacklog, Authorized: true, Size: KnownSize(17)},
			{Key: "l", Kind: KindLegacy, Size: KnownSize(19)},
		},
		Metadata: KnownSize(23),
		Free:     FreeSpace{Known: true, Available: 1, Capacity: 100},
	}
	a := Account(snap)
	if a.CaptureBytes != 5+7+3+11+13+17+19 {
		t.Fatalf("bytes %d (unknown must not be zero-counted into a total silently)", a.CaptureBytes)
	}
	if a.CompleteKeys != 4 || a.UnknownEntries != 1 || a.PartialEntries != 1 || a.Exact() {
		t.Fatalf("labels lost: %+v", a)
	}
	if a.ByKind[KindStaging] != 11 || a.ByKind[KindPending] != 13 || a.ByKind[KindBacklog] != 17 || a.ByKind[KindLegacy] != 19 {
		t.Fatalf("by kind: %v", a.ByKind)
	}
	if a.ProtectedBytes != 5+19 {
		t.Fatalf("protected %d", a.ProtectedBytes)
	}
	if a.Metadata.Bytes != 23 || a.Free.Available != 1 || a.CaptureBytes == a.Free.Available {
		t.Fatalf("metadata/free mixed into logical bytes: %+v", a)
	}
}

func TestCompactMetadataTouchesOnlyDisposable(t *testing.T) {
	items := []MetaItem{
		{Name: "receipt", Bytes: 40, Disposable: false, Touched: 1},
		{Name: "manifest", Bytes: 40, Disposable: false, Touched: 2},
		{Name: "drift", Bytes: 10, Disposable: false, Touched: 3},
		{Name: "summary-old", Bytes: 30, Disposable: true, Touched: 4},
		{Name: "index", Bytes: 20, Disposable: true, Touched: 5},
		{Name: "summary-new", Bytes: 30, Disposable: true, Touched: 9},
	}
	drop, fits := CompactMetadata(items, 130)
	if !fits || !reflect.DeepEqual(drop, []string{"summary-old", "index"}) {
		t.Fatalf("drop %v fits %v", drop, fits)
	}
	// Canonical evidence alone exceeds this target: every disposable item goes, nothing else.
	drop, fits = CompactMetadata(items, 50)
	if fits || !reflect.DeepEqual(drop, []string{"summary-old", "index", "summary-new"}) {
		t.Fatalf("drop %v fits %v", drop, fits)
	}
	if drop, fits = CompactMetadata(items, 1000); !fits || len(drop) != 0 {
		t.Fatalf("under target must drop nothing: %v", drop)
	}
}

func TestPlanCompactsMetadataOverTarget(t *testing.T) {
	snap := Snapshot{Metadata: KnownSize(65 * MiB)}
	plan := PlanPass(snap, DefaultPolicy(), t0)
	if len(plan.Actions) != 1 || plan.Actions[0].Kind != ActionCompactMetadata || plan.Actions[0].Bytes != MiB || plan.Quiet {
		t.Fatalf("%+v", plan)
	}
}

func overStore() Snapshot {
	var es []Entry
	for i := 0; i < 5; i++ {
		e := complete(string(rune('a'+i)), 2*GiB, day(100))
		e.Protected = true
		es = append(es, e)
	}
	return Snapshot{Entries: es, Free: FreeSpace{Known: true, Capacity: 500 * GiB, Available: 200 * GiB}}
}

func TestProtectedOverageRefusesDiscretionaryAdmission(t *testing.T) {
	snap := overStore() // 10 GiB protected > 8 GiB high
	plan := PlanPass(snap, DefaultPolicy(), t0)
	if !plan.Overage.Bytes || len(plan.Actions) != 0 {
		t.Fatalf("protected bytes must be retained and overage reported: %+v", plan)
	}
	for _, class := range []Class{Prewarm, Cache} {
		d := Admit(snap, DefaultPolicy(), Request{Class: class, Expected: KnownSize(MiB)})
		if d.Allowed || d.Reason != RefusalProtectedOverage || d.NextStep == "" || d.Message == "" {
			t.Fatalf("class %d: %+v", class, d)
		}
		var r *Refusal
		if !errors.As(d.Err(), &r) {
			t.Fatal("refusal is not an error")
		}
	}
}

func TestRequiredBuildProceedsInOverageWhenCapacityFits(t *testing.T) {
	d := Admit(overStore(), DefaultPolicy(), Request{Class: Required, Expected: KnownSize(GiB)})
	if !d.Allowed || d.Err() != nil {
		t.Fatalf("existing viable launches must continue: %+v", d)
	}
}

func TestRequiredBuildFailsSafelyWithoutCapacity(t *testing.T) {
	snap := overStore()
	snap.Free.Available = 100 * MiB
	d := Admit(snap, DefaultPolicy(), Request{Class: Required, Expected: KnownSize(GiB)})
	if d.Allowed || d.Reason != RefusalNoCapacity || d.NextStep == "" {
		t.Fatalf("%+v", d)
	}
	// Unknown size reserves the policy's figure, not zero.
	d = Admit(snap, DefaultPolicy(), Request{Class: Required})
	if d.Allowed || d.Reason != RefusalNoCapacity {
		t.Fatalf("unknown size admitted as zero: %+v", d)
	}
	// Unobserved free space is best effort: not a refusal.
	snap.Free = FreeSpace{}
	if d = Admit(snap, DefaultPolicy(), Request{Class: Required, Expected: KnownSize(GiB)}); !d.Allowed {
		t.Fatalf("%+v", d)
	}
}

func TestRequiredBuildFailsWhenCorrectnessMetadataCannotFit(t *testing.T) {
	req := Request{Class: Required, Expected: KnownSize(MiB), MetadataBytes: 2 * MiB, CanonicalMetadataBytes: 63 * MiB}
	d := Admit(Snapshot{}, DefaultPolicy(), req)
	if d.Allowed || d.Reason != RefusalMetadata || d.NextStep == "" {
		t.Fatalf("%+v", d)
	}
	req.CanonicalMetadataBytes = 10 * MiB
	if d = Admit(Snapshot{}, DefaultPolicy(), req); !d.Allowed {
		t.Fatalf("%+v", d)
	}
}

func TestDiscretionaryRefusedOnFreeSpacePressureAndUnboundedRetention(t *testing.T) {
	snap := Snapshot{Free: FreeSpace{Known: true, Capacity: 100 * GiB, Available: GiB}}
	if d := Admit(snap, DefaultPolicy(), Request{Class: Prewarm, Expected: KnownSize(MiB)}); d.Allowed || d.Reason != RefusalFreeSpace {
		t.Fatalf("%+v", d)
	}
	unknown := complete("u", 0, day(1))
	unknown.Size = UnknownSize()
	unknown.Protected = true
	big := complete("big", 7*GiB, day(1))
	big.Protected = true
	if d := Admit(Snapshot{Entries: []Entry{unknown, big}}, DefaultPolicy(), Request{Class: Cache}); d.Allowed || d.Reason != RefusalUnboundedSize {
		t.Fatalf("unknown retained bytes admitted as bounded: %+v", d)
	}
	if d := Admit(Snapshot{Entries: []Entry{unknown}}, DefaultPolicy(), Request{Class: Cache}); !d.Allowed {
		t.Fatalf("an unknown entry in an otherwise small store must not block: %+v", d)
	}
	if d := Admit(Snapshot{}, DefaultPolicy(), Request{Class: Prewarm, Expected: KnownSize(MiB)}); !d.Allowed {
		t.Fatalf("healthy store refused: %+v", d)
	}
}

func TestCoordinatorUsesInjectedClock(t *testing.T) {
	c := New(func() time.Time { return t0 })
	snap := Snapshot{Entries: []Entry{complete("old", MiB, day(31))}}
	if got := retired(c.Plan(snap)); got["old"] != ReasonUnused {
		t.Fatalf("%v", got)
	}
	if d := c.Admit(Snapshot{}, Request{Class: Cache, Expected: KnownSize(1)}); !d.Allowed {
		t.Fatal("refused")
	}
}
