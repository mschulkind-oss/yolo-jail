package storegc

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var hT0 = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

func hEntry(key string, n int64, mut func(*Entry)) Entry {
	e := Entry{Key: key, Kind: KindComplete, Size: KnownSize(n), Reconstructible: true, LastUse: hT0.Add(-90 * 24 * time.Hour), LastUseKnown: true}
	if mut != nil {
		mut(&e)
	}
	return e
}

func TestBuildViewSeparatesCandidateProtectedUnknownDeferred(t *testing.T) {
	p := DefaultPolicy()
	p.Budget.RetirementStarts = 1
	snap := Snapshot{Entries: []Entry{
		hEntry("old-a", 100, nil),
		hEntry("old-b", 200, nil),
		hEntry("pinned", 400, func(e *Entry) { e.Pinned = true }),
		hEntry("held", 800, func(e *Entry) { e.Protected = true }),
		{Key: "mystery", Kind: KindComplete, Size: UnknownSize()},
	}}
	v := BuildView(snap, p, hT0)
	if v.CandidateBytes+v.DeferredBytes != 300 || v.CandidateBytes == 0 || v.DeferredBytes == 0 {
		t.Fatalf("candidate %d + deferred %d, want a split of 300", v.CandidateBytes, v.DeferredBytes)
	}
	if v.PinnedBytes != 400 || v.PinnedKeys != 1 {
		t.Fatalf("pins in accounting: %d bytes %d keys", v.PinnedBytes, v.PinnedKeys)
	}
	if v.ProtectedBytes != 1200 {
		t.Fatalf("protected = %d, want pinned+held 1200", v.ProtectedBytes)
	}
	if v.UnknownEntries != 1 || v.Exact {
		t.Fatalf("unknown entries %d exact %v", v.UnknownEntries, v.Exact)
	}
}

func TestDurablePinSurvivesPressure(t *testing.T) {
	p := DefaultPolicy()
	p.HighBytes, p.TargetBytes = 10, 1
	snap := Snapshot{Entries: []Entry{
		hEntry("pinned", 1000, func(e *Entry) { e.Pinned = true; e.LastUse = hT0 }),
		hEntry("loose", 1000, func(e *Entry) { e.LastUse = hT0 }),
	}}
	plan := PlanPass(snap, p, hT0)
	for _, a := range plan.Actions {
		if a.Key == "pinned" {
			t.Fatalf("pressure retired a durable pin: %+v", a)
		}
	}
	if !plan.Overage.Any() {
		t.Fatal("a pin alone over the limit must be reported as protected overage")
	}
}

func TestRecordCountsConsecutiveFailuresAndRecovers(t *testing.T) {
	var h Health
	fail := Report{Results: []Result{{Family: FamilyImages, Verdict: VerdictUnknown, Reason: "no runtime"}, {Family: FamilyCaptures, Verdict: VerdictDone}}}
	for i := 0; i < PersistentFailureThreshold; i++ {
		h.Record(fail, &View{}, hT0.Add(time.Duration(i)*time.Hour))
	}
	if got := h.Families[FamilyImages]; got.Failures != PersistentFailureThreshold || !got.Since.Equal(hT0) {
		t.Fatalf("images health = %+v", got)
	}
	h.Record(Report{Deferred: true}, &View{}, hT0.Add(10*time.Hour))
	if h.Families[FamilyImages].Failures != PersistentFailureThreshold || !h.LastDeferred {
		t.Fatalf("a deferred pass must not change failures: %+v", h)
	}
	h.Record(Report{Results: []Result{{Family: FamilyImages, Verdict: VerdictDone}}}, &View{}, hT0.Add(11*time.Hour))
	if h.Families[FamilyImages].Failures != 0 {
		t.Fatalf("a done pass must clear failures: %+v", h.Families[FamilyImages])
	}
}

func TestRecordTracksBacklogAgeRootReleasesAndFreeChanges(t *testing.T) {
	var h Health
	busy := View{CandidateBytes: 5, Free: FreeSpace{Known: true, Available: 100}}
	h.Record(Report{Results: []Result{{Family: FamilyImageRoots, Verdict: VerdictDone, Released: 3}}}, &busy, hT0)
	busy.Free.Available = 100 // unchanged reading is not re-recorded
	h.Record(Report{}, &busy, hT0.Add(time.Hour))
	if got := h.BacklogAge(hT0.Add(2 * time.Hour)); got != 2*time.Hour {
		t.Fatalf("backlog age = %v", got)
	}
	if h.RootReleases != 3 || !h.LastRootRelease.Equal(hT0) {
		t.Fatalf("root releases = %d at %v", h.RootReleases, h.LastRootRelease)
	}
	busy.Free.Available = 250
	h.Record(Report{}, &busy, hT0.Add(3*time.Hour))
	if len(h.FreeHistory) != 2 || h.FreeHistory[1].Available != 250 {
		t.Fatalf("free history = %+v", h.FreeHistory)
	}
	h.Record(Report{}, &View{}, hT0.Add(4*time.Hour))
	if h.BacklogAge(hT0.Add(5*time.Hour)) != 0 {
		t.Fatal("an empty backlog must clear its age")
	}
}

func TestHealthStoreRoundTripAndMalformed(t *testing.T) {
	s := HealthStore{Path: filepath.Join(t.TempDir(), "sub", "health.json")}
	if h, err := s.Load(); err != nil || !h.LastAttempt.IsZero() {
		t.Fatalf("absent file = %+v %v", h, err)
	}
	want := Health{Scheduler: SchedulerState{Mode: SchedulerDegraded, Detail: "no systemd"}, LastAttempt: hT0}
	if err := s.Save(want); err != nil {
		t.Fatal(err)
	}
	got, err := s.Load()
	if err != nil || got.Scheduler != want.Scheduler || !got.LastAttempt.Equal(hT0) {
		t.Fatalf("round trip = %+v %v", got, err)
	}
	if err := writeFileForTest(s.Path, "{nope"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Load(); err == nil {
		t.Fatal("a malformed record must be an error, not an empty health")
	}
}

func TestEveryProblemConditionNamesANextStep(t *testing.T) {
	h := Health{Scheduler: SchedulerState{Mode: SchedulerDegraded, Detail: "launchctl missing"},
		Families: map[Family]FamilyHealth{FamilyImages: {Verdict: "failed", Reason: "boom", Failures: 3}}}
	v := &View{Overage: Overage{Bytes: true, RetainedBytes: 9 * GiB, RetainedKeys: 2},
		Admission: RefusalProtectedOverage, AdmissionMessage: "over", AdmissionNextStep: "do x",
		Pressure: Pressure{FreeSpace: true}, Free: FreeSpace{Known: true, Available: GiB}}
	conds := Conditions(h, v)
	keys := map[string]bool{}
	for _, c := range conds {
		keys[c.Key] = true
		if strings.TrimSpace(c.NextStep) == "" || c.Message == "" {
			t.Errorf("%s lacks a message or next step: %+v", c.Key, c)
		}
	}
	for _, k := range []string{"scheduler-degraded", "protected-overage", "admission-refused", "free-space-pressure", "recovery-failure:runtime-images"} {
		if !keys[k] {
			t.Errorf("missing condition %s in %v", k, keys)
		}
	}
	if got := Conditions(Health{Scheduler: SchedulerState{Mode: SchedulerActive}}, &View{}); len(got) != 0 {
		t.Fatalf("a healthy store has conditions: %+v", got)
	}
}

func TestNoticesAreRateLimitedAndQuietOnSuccess(t *testing.T) {
	var h Health
	if due, changed := DueNotices(&h, nil, hT0); len(due) != 0 || changed {
		t.Fatalf("routine success must be silent: %+v", due)
	}
	c := Condition{Key: "admission-refused", Fingerprint: "admission-refused:free-space-pressure", Message: "m", NextStep: "n"}
	if due, _ := DueNotices(&h, []Condition{c}, hT0); len(due) != 1 || !strings.Contains(due[0].Text(), "n") {
		t.Fatalf("first sight must announce with its next step: %+v", due)
	}
	if due, changed := DueNotices(&h, []Condition{c}, hT0.Add(time.Hour)); len(due) != 0 || changed {
		t.Fatalf("an unchanged condition inside the interval repeated: %+v", due)
	}
	changed := c
	changed.Fingerprint = "admission-refused:protected-overage"
	if due, _ := DueNotices(&h, []Condition{changed}, hT0.Add(2*time.Hour)); len(due) != 1 {
		t.Fatalf("a changed refusal reason must re-announce: %+v", due)
	}
	if due, _ := DueNotices(&h, []Condition{changed}, hT0.Add(2*time.Hour+NoticeInterval)); len(due) != 1 {
		t.Fatalf("a persisting condition must re-announce after the interval: %+v", due)
	}
	DueNotices(&h, nil, hT0.Add(20*time.Hour))
	if len(h.Notices) != 0 {
		t.Fatalf("a cleared condition must be forgotten: %+v", h.Notices)
	}
	if due, _ := DueNotices(&h, []Condition{changed}, hT0.Add(21*time.Hour)); len(due) != 1 {
		t.Fatal("a recurrence after clearing must announce")
	}
}

func writeFileForTest(path, s string) error { return osWriteFile(path, []byte(s)) }
