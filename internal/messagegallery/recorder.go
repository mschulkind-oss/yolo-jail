package messagegallery

import (
	"fmt"
	"io"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
)

// Recorder captures output segments and marks from production code under test.
// It is safe for concurrent use by production goroutines.
type Recorder struct {
	repoRoot    string
	entry       string
	evidence    string
	stage       int
	witnessMark string
	clockNS     atomic.Int64

	// allowTestProductionFrames is only for unit tests inside package messagegallery
	// that cannot place fake production functions in another non-test package.
	allowTestProductionFrames bool

	mu         sync.Mutex
	segments   []Segment
	segWriters []*StreamWriter
	marks      []Mark
	errs       []error
	writers    map[string]*StreamWriter
}

// RecorderConfig configures a Recorder for one variant run.
type RecorderConfig struct {
	RepoRoot      string
	Entry         string
	EvidenceClass string
	Stage         int
	WitnessMark   string
}

// NewRecorder creates a Recorder for a single variant run.
func NewRecorder(cfg RecorderConfig) *Recorder {
	stage := cfg.Stage
	if stage == 0 {
		stage = 1
	}
	return &Recorder{
		repoRoot:    cfg.RepoRoot,
		entry:       cfg.Entry,
		evidence:    cfg.EvidenceClass,
		stage:       stage,
		witnessMark: cfg.WitnessMark,
		writers:     make(map[string]*StreamWriter),
	}
}

// Writer returns an io.Writer (also implementing WriteTransient for progress.TransientWriter)
// bound to the named stream (stderr, stdout, log-only, boot-log).
func (r *Recorder) Writer(stream string) *StreamWriter {
	r.mu.Lock()
	defer r.mu.Unlock()
	if w, ok := r.writers[stream]; ok {
		return w
	}
	w := &StreamWriter{rec: r, stream: stream, exclusive: true}
	r.writers[stream] = w
	return w
}

// SharedWriter returns the StreamWriter for stream and marks it as shared
// (not handed exclusively to the production entry).
func (r *Recorder) SharedWriter(stream string) *StreamWriter {
	w := r.Writer(stream)
	w.MarkShared()
	return w
}

// AdvanceClock advances the fake clock by deltaNS nanoseconds and runs fn under
// the harness clock driver frame (used for driven attribution in Stage 2+).
func (r *Recorder) AdvanceClock(deltaNS int64, fn func()) {
	r.clockNS.Add(deltaNS)
	if fn != nil {
		clockDriverInvoke(fn)
	}
}

// clockDriverInvoke is the named frame recognized by attribution analysis as
// the harness's own clock driver (D-SMG2).
//
//go:noinline
func clockDriverInvoke(fn func()) {
	fn()
}

// ClockOffsetNS returns the current fake-clock offset in nanoseconds.
func (r *Recorder) ClockOffsetNS() int64 {
	return r.clockNS.Load()
}

// Mark records a named event when a fake is called by production code.
// It captures the current segment index (for "before mark X" checks) and
// the call stack without line numbers.
func (r *Recorder) Mark(name string) {
	frames := captureFrames(2)
	var stack []StackFrame
	for _, f := range frames {
		rel, _, ok := NormalizeFramePath(f.File, r.repoRoot)
		if !ok {
			continue
		}
		if isMessageGalleryRuntimeFile(rel) {
			continue
		}
		stack = append(stack, StackFrame{
			Func: shortFuncName(f.Function),
			File: rel,
		})
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.marks = append(r.marks, Mark{
		Name:          name,
		ClockOffsetNS: r.clockNS.Load(),
		SegmentIndex:  len(r.segments),
		Stack:         stack,
	})
}

// Segments returns a copy of all recorded segments.
func (r *Recorder) Segments() []Segment {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]Segment, len(r.segments))
	copy(out, r.segments)
	return out
}

// Marks returns a copy of all recorded marks.
func (r *Recorder) Marks() []Mark {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]Mark, len(r.marks))
	copy(out, r.marks)
	return out
}

// Errors returns all attribution or emit-site resolution errors observed during recording.
func (r *Recorder) Errors() []error {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]error, len(r.errs))
	copy(out, r.errs)
	return out
}

// StreamWriter wraps a Recorder stream as an io.Writer and progress.TransientWriter.
type StreamWriter struct {
	rec       *Recorder
	stream    string
	mu        sync.Mutex
	exclusive bool
}

var _ io.Writer = (*StreamWriter)(nil)

// MarkShared marks this writer as shared with callers other than the production entry.
func (w *StreamWriter) MarkShared() {
	w.mu.Lock()
	w.exclusive = false
	w.mu.Unlock()
}

// IsExclusive reports whether this writer is still handed exclusively to the entry.
func (w *StreamWriter) IsExclusive() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.exclusive
}

// Write records a persistent segment on the stream.
func (w *StreamWriter) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	w.rec.record(w, w.stream, false, string(p))
	return len(p), nil
}

// WriteTransient records a transient redraw segment (progress.TransientWriter).
func (w *StreamWriter) WriteTransient(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	w.rec.record(w, w.stream, true, string(p))
	return len(p), nil
}

func (r *Recorder) record(w *StreamWriter, stream string, transient bool, text string) {
	frames := captureFrames(3)
	seg, err := r.analyzeStack(stream, transient, text, frames)

	r.mu.Lock()
	defer r.mu.Unlock()
	if err != nil {
		r.errs = append(r.errs, err)
		if w != nil {
			w.MarkShared()
		}
	}
	r.segments = append(r.segments, seg)
	r.segWriters = append(r.segWriters, w)
}

func captureFrames(skip int) []runtime.Frame {
	pcs := make([]uintptr, 64)
	n := runtime.Callers(skip, pcs)
	if n == 0 {
		return nil
	}
	it := runtime.CallersFrames(pcs[:n])
	var out []runtime.Frame
	for {
		f, more := it.Next()
		out = append(out, f)
		if !more {
			break
		}
	}
	return out
}

func (r *Recorder) analyzeStack(stream string, transient bool, text string, frames []runtime.Frame) (Segment, error) {
	seg := Segment{
		Stream:        stream,
		Transient:     transient,
		Text:          text,
		ClockOffsetNS: r.clockNS.Load(),
	}

	emitterIdx := -1
	var emitterRel string
	skipProgress := !strings.Contains(r.entry, "progress.") && !strings.HasPrefix(r.entry, "progress")
	for i, f := range frames {
		rel, _, ok := NormalizeFramePath(f.File, r.repoRoot)
		if !ok {
			// Outside repository (stdlib / external).
			continue
		}
		if isRenderingPlumbing(rel, f.Function, skipProgress) {
			continue
		}
		emitterIdx = i
		emitterRel = rel
		break
	}
	if emitterIdx < 0 && skipProgress {
		// Background progress goroutine (e.g. progress.Line ticker) has no caller
		// outside internal/progress; use its redraw frame as the emitter.
		for i, f := range frames {
			rel, _, ok := NormalizeFramePath(f.File, r.repoRoot)
			if !ok {
				continue
			}
			if isRenderingPlumbing(rel, f.Function, false) {
				continue
			}
			emitterIdx = i
			emitterRel = rel
			break
		}
	}

	if emitterIdx < 0 {
		seg.Attribution = AttrSync
		seg.Emitter = "unknown"
		return seg, fmt.Errorf("no non-plumbing repository emitter frame found on stack")
	}

	ef := frames[emitterIdx]
	seg.Emitter = shortFuncName(ef.Function)

	siteRef, siteErr := ResolveEmitSite(r.repoRoot, ef.File, ef.Line)
	if siteErr != nil {
		return seg, siteErr
	}
	seg.EmitSite = &siteRef

	// Determine attribution and build caller chain from emitter upward.
	attr, chain, attrErr := r.classifyAttribution(frames[emitterIdx:], emitterRel)
	seg.Attribution = attr
	seg.CallerChain = chain
	if attrErr != nil {
		return seg, attrErr
	}

	if r.stage <= 1 && attr != AttrSync {
		return seg, fmt.Errorf("stage 1 accepts %s segments only; got %s from %s", AttrSync, attr, seg.Emitter)
	}
	return seg, nil
}

func (r *Recorder) classifyAttribution(fromEmitter []runtime.Frame, _ string) (string, []StackFrame, error) {
	var chain []StackFrame
	entryIdx := -1
	clockDriverIdx := -1
	hasTestFrame := false
	testBeforeEntry := false

	for i, f := range fromEmitter {
		if isTestingPackageFrame(f.Function) {
			hasTestFrame = true
			continue
		}
		if strings.HasSuffix(f.Function, ".clockDriverInvoke") || strings.Contains(f.Function, "messagegallery.clockDriverInvoke") {
			if clockDriverIdx < 0 {
				clockDriverIdx = i
			}
			continue
		}
		rel, _, ok := NormalizeFramePath(f.File, r.repoRoot)
		if !ok {
			continue
		}
		if isMessageGalleryRuntimeFile(rel) {
			continue
		}
		fnName := shortFuncName(f.Function)
		isTestFile := strings.HasSuffix(rel, "_test.go")
		if isTestFile && !r.allowTestProductionFrames {
			hasTestFrame = true
		}

		// Record caller chain up to and including entry (if found).
		if entryIdx < 0 {
			chain = append(chain, StackFrame{Func: fnName, File: rel})
		}

		if r.entry != "" && matchesEntry(f.Function, fnName, r.entry) {
			if entryIdx < 0 {
				entryIdx = i
				// Check if any test frame sat between emitter and entry.
				if hasTestFrame {
					testBeforeEntry = true
				}
			}
		}
	}

	if entryIdx >= 0 {
		if testBeforeEntry {
			return AttrSync, chain, fmt.Errorf("test frame appeared between entry %q and emitter %q", r.entry, chain[0].Func)
		}
		return AttrSync, chain, nil
	}

	// Entry is not on the stack.
	if clockDriverIdx >= 0 {
		// Driven only if no non-driver test frame sits below/at the clock driver.
		for i := 0; i < clockDriverIdx; i++ {
			f := fromEmitter[i]
			if isTestingPackageFrame(f.Function) {
				return AttrDriven, chain, fmt.Errorf("test frame %q above production code without clock driver", shortFuncName(f.Function))
			}
			rel, _, ok := NormalizeFramePath(f.File, r.repoRoot)
			if ok && strings.HasSuffix(rel, "_test.go") && !r.allowTestProductionFrames {
				return AttrDriven, chain, fmt.Errorf("test frame %q called production redraw directly instead of clock driver", shortFuncName(f.Function))
			}
		}
		return AttrDriven, chain, nil
	}

	if !hasTestFrame {
		return AttrAsync, chain, nil
	}

	// A test frame is on the stack, and the declared entry is not (B2).
	return AttrSync, chain, fmt.Errorf("entry %q not on stack for %s evidence (direct helper call or test-driven write)", r.entry, r.evidence)
}

func matchesEntry(fullFunc, shortFunc, entry string) bool {
	if fullFunc == entry || shortFunc == entry {
		return true
	}
	return strings.HasSuffix(shortFunc, "."+entry) || strings.HasSuffix(fullFunc, "."+entry)
}

func shortFuncName(full string) string {
	// Strip module path prefix if present, keeping pkg.Symbol.
	if strings.HasPrefix(full, ModulePath+"/") {
		rest := strings.TrimPrefix(full, ModulePath+"/")
		if idx := strings.LastIndex(rest, "/"); idx >= 0 {
			return rest[idx+1:]
		}
		return rest
	}
	if idx := strings.LastIndex(full, "/"); idx >= 0 {
		return full[idx+1:]
	}
	return full
}

func isTestingPackageFrame(fn string) bool {
	return strings.HasPrefix(fn, "testing.")
}

func isMessageGalleryRuntimeFile(rel string) bool {
	return strings.HasPrefix(rel, "internal/messagegallery/") && !strings.HasSuffix(rel, "_test.go")
}

func isRenderingPlumbing(rel, fn string, skipProgress bool) bool {
	if isMessageGalleryRuntimeFile(rel) {
		return true
	}
	if strings.HasPrefix(rel, "internal/richtext/") {
		return true
	}
	if skipProgress && strings.HasPrefix(rel, "internal/progress/") {
		return true
	}
	if filepath.ToSlash(rel) == "internal/cli/run/console.go" {
		return true
	}
	// Tee / log rewriter wrappers.
	if strings.Contains(fn, "WriteLog") || strings.Contains(fn, "buildJailLogRewriter") {
		return true
	}
	return false
}
