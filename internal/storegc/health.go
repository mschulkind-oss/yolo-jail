package storegc

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// This file is the READ side of store maintenance: the persisted health record a pass and
// the scheduler write, the pure View that `yolo stores` and `yolo check` render, and the
// rate-limited notices a host command may print. Nothing here deletes anything, and the
// readers (Load, BuildView, Conditions) take no lock and never write.

// SchedulerMode is whether the hourly user-level scheduler (GC-D2) is carrying
// maintenance for this user.
type SchedulerMode string

const (
	// SchedulerUnknown means nothing has recorded a scheduler state yet.
	SchedulerUnknown SchedulerMode = "unknown"
	// SchedulerActive means the user-level hourly unit is registered.
	SchedulerActive SchedulerMode = "active"
	// SchedulerOptedOut means the user turned maintenance scheduling off.
	SchedulerOptedOut SchedulerMode = "opted-out"
	// SchedulerDegraded means user scheduling is unavailable, so maintenance runs only on
	// producer events and launches (event/launch-only mode).
	SchedulerDegraded SchedulerMode = "degraded"
)

// SchedulerState is the recorded scheduler registration.
type SchedulerState struct {
	Mode SchedulerMode `json:"mode"`
	// Detail says why a mode is degraded, for the log and `yolo check`.
	Detail string `json:"detail,omitempty"`
}

// FamilyHealth is one family's latest verdict and how long it has been failing.
type FamilyHealth struct {
	Verdict string `json:"verdict"`
	Reason  string `json:"reason,omitempty"`
	// Failures counts consecutive passes that ended Unknown or Failed.
	Failures int `json:"failures"`
	// Since is when the current run of failures began.
	Since time.Time `json:"since,omitempty"`
}

// FreeObservation is one observed free-space reading, kept apart from logical bytes.
type FreeObservation struct {
	At        time.Time `json:"at"`
	Available int64     `json:"available"`
}

// NoticeState remembers when a condition was last announced.
type NoticeState struct {
	At          time.Time `json:"at"`
	Fingerprint string    `json:"fingerprint"`
}

// Health is the persisted maintenance record. A missing file is the zero Health.
type Health struct {
	Scheduler   SchedulerState `json:"scheduler"`
	LastAttempt time.Time      `json:"last_attempt,omitempty"`
	// NextAttempt is when the scheduler or continuation logic next intends to run.
	NextAttempt  time.Time `json:"next_attempt,omitempty"`
	LastDeferred bool      `json:"last_deferred,omitempty"`
	// BacklogSince is when reclaimable bytes were first seen without a clean pass since.
	BacklogSince time.Time `json:"backlog_since,omitempty"`
	// RootReleases counts image GC roots released by maintenance (Result.Released).
	RootReleases    int                     `json:"root_releases"`
	LastRootRelease time.Time               `json:"last_root_release,omitempty"`
	Families        map[Family]FamilyHealth `json:"families,omitempty"`
	FreeHistory     []FreeObservation       `json:"free_history,omitempty"`
	Notices         map[string]NoticeState  `json:"notices,omitempty"`
	// Alerts are the conditions the last pass found, kept so a launch can announce them
	// without measuring the store again.
	Alerts []Alert `json:"alerts,omitempty"`
}

// Alert is a persisted Condition.
type Alert struct {
	Key         string   `json:"key"`
	Fingerprint string   `json:"fingerprint"`
	Message     string   `json:"message"`
	NextStep    string   `json:"next_step"`
	Severity    Severity `json:"severity"`
}

// PendingConditions is what a launch may announce: the last pass's alerts plus whatever the
// record alone shows (scheduler mode, persistent failures), without duplicates.
func (h Health) PendingConditions() []Condition {
	seen := map[string]bool{}
	var out []Condition
	for _, c := range Conditions(h, nil) {
		seen[c.Key] = true
		out = append(out, c)
	}
	for _, a := range h.Alerts {
		if !seen[a.Key] {
			out = append(out, Condition{Key: a.Key, Fingerprint: a.Fingerprint, Message: a.Message, NextStep: a.NextStep, Severity: a.Severity})
		}
	}
	return out
}

// PersistentFailureThreshold is how many consecutive failing passes make a family's
// failure persistent rather than transient.
const PersistentFailureThreshold = 3

// freeHistoryMax bounds the free-space history so the record cannot grow.
const freeHistoryMax = 8

// HealthStore is the file the record lives in.
type HealthStore struct{ Path string }

// Load reads the record. An absent file is the zero Health and no error; a malformed one
// returns the zero Health and the error, so a reader reports it instead of guessing.
func (s HealthStore) Load() (Health, error) {
	data, err := os.ReadFile(s.Path)
	if err != nil {
		if os.IsNotExist(err) {
			return Health{}, nil
		}
		return Health{}, err
	}
	var h Health
	if err := json.Unmarshal(data, &h); err != nil {
		return Health{}, fmt.Errorf("store maintenance health %s is malformed: %w", s.Path, err)
	}
	return h, nil
}

// Save writes the record atomically (temp file and rename in the same directory). It is
// last-writer-wins: writers are the pass under its pass lock and the notice path, and a
// lost update costs at most one repeated notice.
func (s HealthStore) Save(h Health) error {
	data, err := json.MarshalIndent(h, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.Path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.Path), ".health-*")
	if err != nil {
		return err
	}
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if werr != nil || cerr != nil {
		os.Remove(tmp.Name())
		if werr != nil {
			return werr
		}
		return cerr
	}
	if err := os.Rename(tmp.Name(), s.Path); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return nil
}

// View is the pure, read-only summary of one capture snapshot that inspection renders.
type View struct {
	// CandidateBytes is what the next pass would retire within its budget; DeferredBytes
	// is eligible work its budget leaves for a later pass.
	CandidateBytes int64 `json:"candidate_bytes"`
	DeferredBytes  int64 `json:"deferred_bytes"`
	// ProtectedBytes is held by protection, pins and unresolved legacy; PinnedBytes and
	// PinnedKeys are the durable-pin part of it.
	ProtectedBytes int64 `json:"protected_bytes"`
	PinnedBytes    int64 `json:"pinned_bytes"`
	PinnedKeys     int   `json:"pinned_keys"`
	// UnknownEntries counts objects of unknown size: never counted as zero.
	UnknownEntries int   `json:"unknown_entries"`
	CaptureBytes   int64 `json:"capture_bytes"`
	Exact          bool  `json:"exact"`

	Pressure Pressure `json:"pressure"`
	Overage  Overage  `json:"overage"`
	// Admission is why a new cache admission would be refused now ("" when allowed).
	Admission         RefusalReason `json:"admission_refusal,omitempty"`
	AdmissionMessage  string        `json:"admission_message,omitempty"`
	AdmissionNextStep string        `json:"admission_next_step,omitempty"`
	Free              FreeSpace     `json:"free"`
}

// BuildView summarizes snap under p at now. It is pure: it plans with an unbounded budget
// to price deferred work and never executes anything.
func BuildView(snap Snapshot, p Policy, now time.Time) View {
	plan := PlanPass(snap, p, now)
	wide := p
	wide.Budget = Budget{Runtime: p.Budget.Runtime, FSOps: 1 << 30, RetirementStarts: 1 << 30}
	all := PlanPass(snap, wide, now)

	v := View{
		ProtectedBytes: plan.Accounting.ProtectedBytes,
		PinnedBytes:    plan.Accounting.PinnedBytes,
		PinnedKeys:     plan.Accounting.PinnedKeys,
		UnknownEntries: plan.Accounting.UnknownEntries,
		CaptureBytes:   plan.Accounting.CaptureBytes,
		Exact:          plan.Accounting.Exact(),
		Pressure:       plan.Pressure,
		Overage:        plan.Overage,
		Free:           snap.Free,
	}
	var planned, total int64
	for _, a := range plan.Actions {
		planned += a.Bytes
	}
	for _, a := range all.Actions {
		total += a.Bytes
	}
	v.CandidateBytes = planned
	v.DeferredBytes = total - planned
	if d := Admit(snap, p, Request{Class: Cache}); !d.Allowed {
		v.Admission, v.AdmissionMessage, v.AdmissionNextStep = d.Reason, d.Message, d.NextStep
	}
	return v
}

// Record folds one pass into h. It is pure over (h, rep, view, now): the caller persists.
// A deferred pass (busy lock) changes nothing but LastDeferred, and is not a failure. v is nil
// when the capture store could not be measured: the backlog, free-space history and alerts
// then keep what they had, because unknown is not "nothing to do".
func (h *Health) Record(rep Report, v *View, now time.Time) {
	h.LastAttempt = now
	h.LastDeferred = rep.Deferred
	if rep.Deferred {
		return
	}
	if h.Families == nil {
		h.Families = map[Family]FamilyHealth{}
	}
	for _, r := range rep.Results {
		fh := h.Families[r.Family]
		fh.Verdict, fh.Reason = r.Verdict.String(), r.Reason
		switch r.Verdict {
		case VerdictUnknown, VerdictFailed:
			if fh.Failures == 0 {
				fh.Since = now
			}
			fh.Failures++
		case VerdictDone:
			fh.Failures, fh.Since = 0, time.Time{}
		}
		// A skipped family neither fails nor recovers: it did not run.
		h.Families[r.Family] = fh
		if r.Released > 0 && r.Verdict == VerdictDone {
			h.RootReleases += r.Released
			h.LastRootRelease = now
		}
	}
	if v == nil {
		return
	}
	if v.CandidateBytes+v.DeferredBytes > 0 {
		if h.BacklogSince.IsZero() {
			h.BacklogSince = now
		}
	} else {
		h.BacklogSince = time.Time{}
	}
	h.observeFree(v.Free, now)
	h.Alerts = h.Alerts[:0]
	for _, c := range Conditions(*h, v) {
		h.Alerts = append(h.Alerts, Alert{Key: c.Key, Fingerprint: c.Fingerprint, Message: c.Message, NextStep: c.NextStep, Severity: c.Severity})
	}
}

// ObserveFree records a free-space reading when it differs from the last one.
func (h *Health) ObserveFree(f FreeSpace, now time.Time) { h.observeFree(f, now) }

func (h *Health) observeFree(f FreeSpace, now time.Time) {
	if !f.Known {
		return
	}
	if n := len(h.FreeHistory); n > 0 && h.FreeHistory[n-1].Available == f.Available {
		return
	}
	h.FreeHistory = append(h.FreeHistory, FreeObservation{At: now, Available: f.Available})
	if len(h.FreeHistory) > freeHistoryMax {
		h.FreeHistory = h.FreeHistory[len(h.FreeHistory)-freeHistoryMax:]
	}
}

// BacklogAge is how long reclaimable work has been waiting, or zero.
func (h Health) BacklogAge(now time.Time) time.Duration {
	if h.BacklogSince.IsZero() || now.Before(h.BacklogSince) {
		return 0
	}
	return now.Sub(h.BacklogSince)
}

// Severity grades a Condition.
type Severity int

const (
	// SeverityNotice is worth saying once, with a next step.
	SeverityNotice Severity = iota
	// SeverityProblem is a finding `yolo check` warns on.
	SeverityProblem
)

// Condition is one thing wrong with store maintenance. Every Condition carries a next step.
type Condition struct {
	// Key identifies the condition across passes; Fingerprint changes when it changes
	// materially (a different refusal reason), which re-announces it.
	Key         string
	Fingerprint string
	Message     string
	NextStep    string
	Severity    Severity
}

// Conditions lists what is wrong, from the persisted record and a fresh view. view may be
// nil when the store could not be measured. The list is sorted by Key.
func Conditions(h Health, v *View) []Condition {
	var out []Condition
	if h.Scheduler.Mode == SchedulerDegraded {
		msg := "the user-level maintenance scheduler is unavailable, so cleanup runs only on launches and producer events"
		if h.Scheduler.Detail != "" {
			msg += " (" + h.Scheduler.Detail + ")"
		}
		out = append(out, Condition{Key: "scheduler-degraded", Fingerprint: "scheduler-degraded", Message: msg, Severity: SeverityProblem,
			NextStep: "Start a managed host command (`yolo update` or a launch) so yolo retries registration, or run `yolo prune` by hand"})
	}
	if v != nil {
		if v.Overage.Any() {
			out = append(out, Condition{Key: "protected-overage", Fingerprint: "protected-overage", Severity: SeverityProblem,
				Message: fmt.Sprintf("the capture store is over its limit with %s protected (%d keys) that cleanup may not remove",
					formatBytes(v.Overage.RetainedBytes), v.Overage.RetainedKeys),
				NextStep: "Release durable pins you no longer need with `yolo capture unpin <key>` (`yolo capture pins` lists them), then see `yolo stores`"})
		}
		if v.Admission != "" {
			out = append(out, Condition{Key: "admission-refused", Fingerprint: "admission-refused:" + string(v.Admission), Severity: SeverityProblem,
				Message: "new cache admissions are refused: " + v.AdmissionMessage, NextStep: v.AdmissionNextStep})
		}
		if v.Pressure.FreeSpace && v.Admission != RefusalFreeSpace {
			out = append(out, Condition{Key: "free-space-pressure", Fingerprint: "free-space-pressure", Severity: SeverityNotice,
				Message:  fmt.Sprintf("free disk space (%s) is low; cleanup is reclaiming captures early", formatBytes(v.Free.Available)),
				NextStep: "Free disk space, or run `yolo stores` to see what the capture store retains"})
		}
	}
	fams := make([]string, 0, len(h.Families))
	for f := range h.Families {
		fams = append(fams, string(f))
	}
	sort.Strings(fams)
	for _, name := range fams {
		fh := h.Families[Family(name)]
		if fh.Failures >= PersistentFailureThreshold {
			out = append(out, Condition{Key: "recovery-failure:" + name, Fingerprint: "recovery-failure:" + name, Severity: SeverityProblem,
				Message:  fmt.Sprintf("%s cleanup has failed %d passes in a row (%s: %s)", name, fh.Failures, fh.Verdict, fh.Reason),
				NextStep: "Run `yolo check` for the cause; once fixed the next pass recovers by itself, or free space with `yolo prune`"})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

// Notice is a condition to print at a host command or launch boundary.
type Notice struct{ Condition }

// Text renders the notice for a terminal: the problem and the safe next step.
func (n Notice) Text() string {
	return "yolo: store maintenance: " + n.Message + ". " + n.NextStep
}

// NoticeInterval is the least time before the same unchanged condition is announced again.
const NoticeInterval = 6 * time.Hour

// DueNotices returns the conditions to announce now and records them in h.Notices. A
// condition is announced when it is new, when its fingerprint changed, or when
// NoticeInterval has passed since its last announcement; one that has cleared is
// forgotten, so it announces again if it recurs. Routine success has no conditions, so it
// returns nothing: that is the quiet-success invariant. changed reports whether h must be
// saved.
func DueNotices(h *Health, conds []Condition, now time.Time) (due []Notice, changed bool) {
	live := map[string]bool{}
	for _, c := range conds {
		live[c.Key] = true
		prev, seen := h.Notices[c.Key]
		if seen && prev.Fingerprint == c.Fingerprint && now.Sub(prev.At) < NoticeInterval && !now.Before(prev.At) {
			continue
		}
		if h.Notices == nil {
			h.Notices = map[string]NoticeState{}
		}
		h.Notices[c.Key] = NoticeState{At: now, Fingerprint: c.Fingerprint}
		due = append(due, Notice{c})
		changed = true
	}
	for k := range h.Notices {
		if !live[k] {
			delete(h.Notices, k)
			changed = true
		}
	}
	return due, changed
}

// Inspection is the document `yolo stores` renders and `yolo check` reads: one measured view
// plus the persisted record, with nothing in it computed by a mutation.
type Inspection struct {
	// Measured is false when the capture store could not be measured; MeasureError says why
	// and View is nil. An unmeasured store is reported as unknown, never as empty.
	Measured     bool   `json:"measured"`
	MeasureError string `json:"measure_error,omitempty"`
	View         *View  `json:"view,omitempty"`

	Scheduler SchedulerState `json:"scheduler"`
	// SchedulerNote explains the mode in a sentence.
	SchedulerNote string     `json:"scheduler_note"`
	LastAttempt   *time.Time `json:"last_attempt,omitempty"`
	NextAttempt   *time.Time `json:"next_attempt,omitempty"`
	LastDeferred  bool       `json:"last_deferred,omitempty"`
	// BacklogAgeSeconds is how long reclaimable work has waited (0 when none).
	BacklogAgeSeconds int64 `json:"backlog_age_seconds"`

	RootReleases    int        `json:"root_releases"`
	LastRootRelease *time.Time `json:"last_root_release,omitempty"`
	// FreeHistory is the observed free-space readings, oldest first, and FreeChange the
	// signed bytes between the last two (0 with fewer than two readings).
	FreeHistory []FreeObservation `json:"free_history,omitempty"`
	FreeChange  int64             `json:"free_change_bytes"`

	Families   map[Family]FamilyHealth `json:"families,omitempty"`
	Conditions []InspectionCondition   `json:"conditions"`
	// HealthError is set when the persisted record is unreadable.
	HealthError string `json:"health_error,omitempty"`
}

// InspectionCondition is Condition in its JSON form.
type InspectionCondition struct {
	Key      string `json:"key"`
	Message  string `json:"message"`
	NextStep string `json:"next_step"`
}

// SchedulerNote describes a mode in one sentence.
func SchedulerNote(s SchedulerState) string {
	switch s.Mode {
	case SchedulerActive:
		return "the hourly user-level scheduler is registered"
	case SchedulerOptedOut:
		return "scheduling is off by your choice; cleanup runs only when you run it or a launch does"
	case SchedulerDegraded:
		note := "user-level scheduling is unavailable: cleanup runs on producer events and launches only"
		if s.Detail != "" {
			note += " (" + s.Detail + ")"
		}
		return note
	}
	return "no scheduler state has been recorded yet; cleanup runs on producer events and launches until one is"
}

// Inspect builds the Inspection from a record and a view. It is pure and read-only.
func Inspect(h Health, hErr error, v *View, measureErr error, now time.Time) Inspection {
	in := Inspection{
		Measured: v != nil, View: v, Scheduler: h.Scheduler,
		LastDeferred: h.LastDeferred, BacklogAgeSeconds: int64(h.BacklogAge(now).Seconds()),
		RootReleases: h.RootReleases, FreeHistory: h.FreeHistory, Families: h.Families,
		Conditions: []InspectionCondition{},
	}
	if in.Scheduler.Mode == "" {
		in.Scheduler.Mode = SchedulerUnknown
	}
	in.SchedulerNote = SchedulerNote(in.Scheduler)
	if measureErr != nil {
		in.MeasureError = measureErr.Error()
	}
	if hErr != nil {
		in.HealthError = hErr.Error()
	}
	if !h.LastAttempt.IsZero() {
		t := h.LastAttempt
		in.LastAttempt = &t
	}
	if !h.NextAttempt.IsZero() {
		t := h.NextAttempt
		in.NextAttempt = &t
	}
	if !h.LastRootRelease.IsZero() {
		t := h.LastRootRelease
		in.LastRootRelease = &t
	}
	if n := len(h.FreeHistory); n >= 2 {
		in.FreeChange = h.FreeHistory[n-1].Available - h.FreeHistory[n-2].Available
	}
	for _, c := range Conditions(h, v) {
		in.Conditions = append(in.Conditions, InspectionCondition{Key: c.Key, Message: c.Message, NextStep: c.NextStep})
	}
	return in
}
