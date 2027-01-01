package run

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/perf"
	"github.com/mschulkind-oss/yolo-jail/internal/richtext"
	"github.com/mschulkind-oss/yolo-jail/internal/runtime"
	"github.com/mschulkind-oss/yolo-jail/internal/version"
)

// invocationtrace.go is the LAUNCHER'S half of startup tracing (docs/design/startup-tracing.md,
// "caller ownership, propagation, and finalization"; plan slice U6b3 A): one trace per launch,
// owned by one scope that acquires it at the collector's boundary, publishes the seven public
// metadata keys once when the launch commits to a branch, and closes everything exactly once.
//
// It is built ON the legacy collector, never in place of it: Options.Perf and PerfRef.Log stay the
// real collector with its file and notice sinks, and the trace is a second, trace-only sink set
// installed beside them (perf.Log.InstallIndependentTrace), so host-perf.log and the report read
// exactly as they did. The keeper's join and the argv carrier are slices B and C.

// invocationBranchUnknown names the jail of a launch that ended before it resolved one.
const invocationBranchUnknown = "unknown"

// traceKindIncomplete is the kind of a launch that never committed to a branch.
const traceKindIncomplete = "incomplete"

// InvocationScope owns one launcher invocation's trace. NewInvocationScope allocates only: no gate
// read, path lookup, mint or file effect. Options carries it by pointer, so every copy shares the
// one scope and its once-only close.
type InvocationScope struct {
	mu      sync.Mutex
	storeMu sync.Mutex // leaf lock serializing in-process TraceStore/TraceClaim .admission operations against concurrent sink writes
	done    sync.Once

	// attempted: acquisition has been tried (whatever it came to), so a second Run borrowing
	// this scope never re-acquires.
	attempted bool
	// keeper marks the scope of a keeper process: it joined a launcher's trace through its own
	// claim, so it never publishes and its Finalize only ends its lifetime and releases.
	keeper bool
	warn   func(string)
	warned atomic.Bool
	start  int64 // the original collector start, in unix nanoseconds

	store  *perf.TraceStore
	claim  *perf.TraceClaim
	writer io.Closer
	root   *perf.Span
	// slots are the housekeeping slot spans still open on this scope's trace. A slot outlives the
	// launch's return, so Finalize ends whichever have not ended, as cancelled by process exit.
	slots []*perf.Span
	// closed is set by Finalize under mu: no slot span starts on this trace after it.
	closed bool

	workspace string // the metadata's workspace code
	wsPath    string // the cleaned host workspace path, for the private record
	setupName string // the resolved setup's name, for the private record
	setupKind string // the resolved setup's notch: jail, guest or host
	jail      string // the actual setup-qualified jail name, once resolved

	// committed is the branch kind a launch reached; frozen says publication is over, by success
	// or by a recorded refusal, and nothing publishes again.
	committed     string
	committedJail string
	frozen        bool
}

// NewInvocationScope allocates a scope and nothing else.
func NewInvocationScope() *InvocationScope { return &InvocationScope{} }

// initLauncherTrace acquires this launch's trace, when its scope is supplied and its recording gate
// is on. Called by Run right after initPerf, before the first ordinary production event: a gate
// that is off (o.Perf nil, the gate frozen at the collector's construction) does no lookup, mint
// or file effect. A declined step warns once, unwinds only what it acquired and leaves the launch
// and its legacy log alone.
func (o *Options) initLauncherTrace() {
	s := o.InvocationScope
	if s == nil || o.Perf == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.attempted {
		return
	}
	s.attempted = true
	s.warn = func(msg string) { o.pr(o.Stderr).printf("[dim]yolo: %s[/dim]", richtext.Escape(msg)) }
	s.start = o.Perf.StartTime().UnixNano()
	s.workspace = paths.JailShortHash(runtime.FromWorkspace(o.Workspace))

	// The parents are made here, with the gate on, because the store makes only its own leaf.
	_ = os.MkdirAll(filepath.Dir(paths.TracesDir()), 0o700)
	_ = os.MkdirAll(filepath.Dir(paths.TraceSourcesDir()), 0o700)
	store, err := perf.OpenTraceStore(paths.TracesDir(), paths.TraceSourcesDir())
	if err != nil {
		s.warnOnce(err.Error())
		return
	}
	tr := perf.MintTrace()
	claim, err := store.MintPending(tr.ID.String(), s.start)
	if err != nil {
		_ = store.Close()
		s.warnOnce(err.Error())
		return
	}
	sink, writer, err := perf.AdmittedLauncherTraceSink(claim, tr, s.warnOnce)
	if err != nil {
		_ = claim.Close()
		_ = store.Close()
		s.warnOnce(err.Error())
		return
	}
	if !o.Perf.InstallIndependentTrace(tr, s.serializedSink(sink)) {
		_ = writer.Close()
		_ = claim.Close()
		_ = store.Close()
		s.warnOnce("trace recording declined: the collector could not install the trace sink; keep the legacy timing log")
		return
	}
	root := o.Perf.IndependentLauncherRoot()
	s.store, s.claim, s.writer, s.root = store, claim, writer, root
	if root == nil {
		// Never rescue a nil root with a fabricated span: release now, the launch records on.
		s.releaseLocked()
		s.warnOnce("trace recording declined: the invocation root could not start; keep the legacy timing log")
		return
	}
	if ws := filepath.Clean(o.Workspace); o.Workspace != "" && ws != "" && ws != "." {
		s.wsPath = ws
		s.writeWorkspaceRecordLocked()
	}
}

// writeWorkspaceRecordLocked rewrites the host-private workspace record from what the scope has
// learned so far. The caller holds s.mu.
func (s *InvocationScope) writeWorkspaceRecordLocked() {
	if s.claim == nil || (s.wsPath == "" && s.setupName == "") {
		return
	}
	rec := perf.TraceWorkspaceRecord{Path: s.wsPath, Setup: s.setupName, SetupKind: s.setupKind}
	if data, err := json.Marshal(rec); err == nil {
		if err := s.claim.ReplacePrivate(perf.TraceWorkspaceFile, data); err != nil {
			s.warnOnce(err.Error())
		}
	}
}

// recordSetup notes the resolved setup in the private record, so `yolo trace show` knows it even
// for a trace that stops before any setup-specific span. It never publishes metadata.
func (s *InvocationScope) recordSetup(name, kind string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.keeper || s.claim == nil || name == "" {
		return
	}
	s.setupName, s.setupKind = name, kind
	s.writeWorkspaceRecordLocked()
}

// warnOnce reports a trace failure once per scope. It takes no lock, so the admitted sink may
// call it from an event while Finalize holds s.mu.
func (s *InvocationScope) warnOnce(msg string) {
	if s.warn == nil || !s.warned.CompareAndSwap(false, true) {
		return
	}
	s.warn(msg)
}

// recordResolvedJail notes the actual setup-qualified jail name once the launch resolved it, for
// the metadata a later commit publishes. It never publishes.
func (s *InvocationScope) recordResolvedJail(cname string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.keeper {
		return
	}
	s.jail = cname
}

// commitBranch records the branch this launch actually took ("launch" or "attach") and publishes
// the metadata, once, now: never at readiness, return or End. cname is the actual jail identity
// ("" falls back to the resolved one). Identical repeated reports coalesce; a different report, a
// missing jail or invalid provenance freezes publication with one warning and changes no outcome.
func (s *InvocationScope) commitBranch(kind, cname string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.keeper || s.claim == nil || s.root == nil {
		return
	}
	if cname == "" {
		cname = s.jail
	}
	if s.committed != "" {
		if s.committed != kind || s.committedJail != cname {
			s.frozen = true
			s.warnOnce("trace metadata declined: the launch reported two different branches; the trace stays unpublished")
		}
		return
	}
	s.committed, s.committedJail = kind, cname
	if cname == "" {
		s.frozen = true
		s.warnOnce("trace metadata declined: the launch's jail identity is unknown; the trace stays unpublished")
		return
	}
	s.publishLocked(kind, paths.JailShortHash(cname))
}

// publishLocked makes the one physical publication attempt.
func (s *InvocationScope) publishLocked(kind, jail string) {
	meta := perf.TraceMetadata{
		Trace: s.claim.ID(), Kind: kind, Start: s.start,
		Jail: jail, Workspace: s.workspace, Version: version.Baked(), Commit: version.GitCommit,
	}
	s.frozen = true
	s.storeMu.Lock()
	res, err := s.claim.PublishPending(meta)
	s.storeMu.Unlock()
	if err != nil || res.State != perf.TracePublished {
		msg := "trace metadata unavailable; the trace stays unpublished and the legacy timing log is unchanged"
		if err != nil {
			msg = err.Error()
		}
		s.warnOnce(msg)
	}
}

// Finalize closes the invocation once: a launch that never committed publishes `incomplete`, then
// the root ends, the writer closes, the claim closes and the store closes, each attempted whatever
// the last returned. Safe on nil, and from the signal arms' exit as well as a deferred return.
func (s *InvocationScope) Finalize() {
	if s == nil {
		return
	}
	s.done.Do(func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.closed = true
		s.endOpenSlotsLocked()
		if s.claim == nil || s.root == nil {
			s.releaseLocked()
			return
		}
		if s.keeper {
			s.root.End()
			s.releaseLocked()
			return
		}
		if s.committed == "" && !s.frozen {
			s.committed = traceKindIncomplete
			jail := invocationBranchUnknown
			if s.jail != "" {
				jail = paths.JailShortHash(s.jail)
			}
			s.publishLocked(traceKindIncomplete, jail)
		}
		s.root.End()
		s.releaseLocked()
	})
}

// startSlotSpan starts a housekeeping slot's span and registers it as open on this scope's trace,
// under one hold of the scope lock, so Finalize either sees the span (and ends it as cancelled by
// process exit) or has already closed the scope, in which case no span starts at all. A span that
// started after Finalize would never end on the trace. Nil-safe; returns nil when no span is wanted.
func (o *Options) startSlotSpan() *perf.Span {
	s := o.InvocationScope
	if s == nil {
		return o.Perf.Span("housekeeping.slot")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	sp := o.Perf.Span("housekeeping.slot")
	if sp != nil {
		s.slots = append(s.slots, sp)
	}
	return sp
}

// endOpenSlotsLocked ends every tracked slot span that has not ended itself. End is once-only, so
// a slot that finished first keeps its own outcome; one still running records cancelled/process_exit.
func (s *InvocationScope) endOpenSlotsLocked() {
	for _, sp := range s.slots {
		sp.EndWith(perf.Attr{Key: "status", Value: "cancelled"}, perf.Attr{Key: "reason", Value: "process_exit"})
	}
	s.slots = nil
}

// releaseLocked closes what was acquired, in close order, and forgets it.
func (s *InvocationScope) releaseLocked() {
	s.storeMu.Lock()
	defer s.storeMu.Unlock()
	if s.writer != nil {
		_ = s.writer.Close()
		s.writer = nil
	}
	if s.claim != nil {
		_ = s.claim.Close()
		s.claim = nil
	}
	if s.store != nil {
		_ = s.store.Close()
		s.store = nil
	}
}

// keeperTraceContext is the traceparent the launch hands its keeper through the private plan: the
// context of sp, the launch's ACTUAL waiting span, already started, and only when this launch's
// trace was acquired and the span has a valid context. "" says the keeper records no trace: never
// a guessed root, an ambient carrier or a span that has not started.
func (o *Options) keeperTraceContext(sp *perf.Span) string {
	if o.ParentSpan != nil && o.Perf != nil && !o.Perf.TraceID().IsZero() {
		if ctx, ok := sp.Context(); ok {
			return ctx.String()
		}
		return ""
	}
	s := o.InvocationScope
	if s == nil {
		return ""
	}
	s.mu.Lock()
	acquired := s.claim != nil && s.root != nil
	s.mu.Unlock()
	if !acquired {
		return ""
	}
	ctx, ok := sp.Context()
	if !ok {
		return ""
	}
	return ctx.String()
}

// serializedSink makes an admitted trace sink safe for the process's concurrent spans and
// serializes its TraceStore .admission writes against InvocationScope's own TraceClaim operations
// (publish, jail-source registration/refresh, and release). The collector calls its sinks from
// whatever goroutine ends a span, and both TraceWriter (TryLock) and TraceStore.admission
// (LOCK_EX|LOCK_NB) decline concurrent in-process calls instead of blocking.
func (s *InvocationScope) serializedSink(sink perf.Sink) perf.Sink {
	return func(e perf.Event) {
		s.storeMu.Lock()
		defer s.storeMu.Unlock()
		sink(e)
	}
}

// frozenRecording is the recording gate as the launcher froze it at its collector's construction:
// a collector exists exactly when the gate was on then. The keeper plan carries this, never a
// fresh read of the ambient flags.
func (o *Options) frozenRecording() bool { return o.Perf != nil }

// initKeeperTrace joins the launcher's trace for a keeper, after initPerf and before the keeper's
// first ordinary event. It acts only when the keeper's own collector exists (the plan's gate), the
// plan carries a valid context, and the store admits an independent claim on that trace; every
// other case leaves the keeper recording no trace, with no mint, no fallback and no ambient
// adoption. It never publishes and never borrows the launcher's claim.
func (o *Options) initKeeperTrace(plan *keeperPlan) {
	o.initJoinedTrace(plan.TraceContext, "keeper")
}

// initJoinedTrace joins an existing trace for a separate child process (keeper or fork-build),
// after initPerf and before its first ordinary event. It acts only when the child's collector
// exists, traceCtx parses as a valid W3C traceparent, and the store admits an independent claim on
// that trace; every other case leaves the child recording no trace, with no mint, no replacement
// trace, and no ambient adoption.
func (o *Options) initJoinedTrace(traceCtx, role string) {
	s := o.InvocationScope
	if s == nil || o.Perf == nil || traceCtx == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.attempted {
		return
	}
	s.attempted, s.keeper = true, true
	s.warn = func(msg string) { o.pr(o.Stderr).printf("[dim]yolo: %s[/dim]", richtext.Escape(msg)) }
	ctx, ok := perf.ParseContext(traceCtx)
	if !ok {
		s.warnOnce("trace joining declined: the launch handed no valid trace context")
		return
	}
	store, err := perf.OpenTraceStore(paths.TracesDir(), paths.TraceSourcesDir())
	if err != nil {
		s.warnOnce(err.Error())
		return
	}
	claim, err := store.Join(ctx.Trace.String())
	if err != nil {
		_ = store.Close()
		s.warnOnce(err.Error())
		return
	}
	tr := ctx.Join()
	sink, writer, err := perf.AdmittedTraceSink(claim, role, tr, s.warnOnce)
	if err != nil {
		_ = claim.Close()
		_ = store.Close()
		s.warnOnce(err.Error())
		return
	}
	if !o.Perf.InstallIndependentTrace(tr, s.serializedSink(sink)) {
		_ = writer.Close()
		_ = claim.Close()
		_ = store.Close()
		s.warnOnce("trace joining declined: the collector could not install the trace sink")
		return
	}
	root := o.Perf.IndependentProcessSpan(role)
	s.store, s.claim, s.writer, s.root = store, claim, writer, root
	if root == nil {
		s.releaseLocked()
		s.warnOnce("trace joining declined: the joined lifetime could not start")
	}
}

// registerJailSource registers one confined jail trace source in the host-private registry
// under this trace's claim. Best-effort: a declined registration records a bounded diagnostic
// category and never fails the launch.
func (s *InvocationScope) registerJailSource(ws, setupName, backend, homeRel string, sameClock bool, waitParent *perf.Span, mountSources []string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.claim == nil || s.root == nil {
		return
	}
	waitParentID := ""
	if ctx, ok := waitParent.Context(); ok {
		waitParentID = ctx.Span.String()
	}
	s.storeMu.Lock()
	defer s.storeMu.Unlock()
	if _, diag := registerJailTraceSource(s.claim, s.claim.ID(), ws, setupName, backend, homeRel, sameClock, waitParentID, mountSources); diag != "" {
		_ = s.claim.Diagnostic(diag)
	}
}

// refreshJailSources ingests new rows from all registered jail sources into jail.jsonl and
// persisted bookkeeping. Best-effort: unavailable or unsafe sources preserve the prior snapshot
// and record a bounded diagnostic category.
func (s *InvocationScope) refreshJailSources(hostReadyNS int64) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.claim == nil || s.root == nil {
		return
	}
	s.storeMu.Lock()
	defer s.storeMu.Unlock()
	res := refreshJailTraceSources(s.claim, s.claim.ID(), hostReadyNS)
	if cat := res.primaryDiagnostic(); cat != "" {
		_ = s.claim.Diagnostic(cat)
	}
}
