package run

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/macosuser"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/perf"
	"github.com/mschulkind-oss/yolo-jail/internal/setup"
	"github.com/mschulkind-oss/yolo-jail/internal/tracefile"
)

const (
	maxJailSourceInstances      = 16
	maxJailSourceRegistryBytes  = 4096
	clockCalibrationThresholdNS = int64(50 * time.Millisecond)
	continuityDigestWindow      = 4096

	sourceEntryPrefix   = "src-"
	sourceEntrySuffix   = ".json"
	ingestionStateFile  = "ingestion.json"
	ingestionStagedFile = "ingestion.staged.json"
)

// Bounded diagnostic categories for jail source registration and refresh.
// Never include raw spellings, payloads, or filesystem paths in diagnostics.
const (
	diagSourceStale                  = "source_stale"
	diagSourceShortened              = "source_shortened"
	diagSourceReplaced               = "source_replaced"
	diagSourceUnsafe                 = "source_unsafe"
	diagSourceUnavailable            = "source_unavailable"
	diagSourceMalformed              = "source_malformed"
	diagSourceTruncated              = "source_truncated"
	diagSourceBudgetExhausted        = "source_budget_exhausted"
	diagSourceOrphanEnd              = "source_orphan_end"
	diagSourceAmbiguousOverlap       = "source_ambiguous_overlap"
	diagSourceContinuityGap          = "source_continuity_gap"
	diagSourceMissingParent          = "source_missing_parent"
	diagSourceCalibrationUnavailable = "source_calibration_unavailable"
	diagSourceNegativeInterval       = "source_negative_interval"
	diagSourceRegistryFull           = "source_registry_full"
	diagSourceConfinedDeclined       = "source_confined_declined"
)

type jailSourceRegistry struct {
	Sources []registeredJailSource `json:"sources"`
}

type registeredJailSource struct {
	Instance  string `json:"i"`
	Workspace string `json:"w"`
	Setup     string `json:"s,omitempty"`
	Backend   string `json:"b"`
	SourceRel string `json:"r"`
	ParentID  string `json:"p,omitempty"`
	SameClock bool   `json:"c,omitempty"`
}

type jailIngestionState struct {
	Generation          uint64                          `json:"generation"`
	JailSHA256          string                          `json:"jail_sha256,omitempty"`
	Sources             map[string]*jailSourceIngestion `json:"sources,omitempty"`
	AdmittedOccurrences []admittedSourceOccurrence      `json:"admitted_occurrences,omitempty"`
	Spans               []*ingestedJailSpan             `json:"spans,omitempty"`
	Marks               []ingestedJailMark              `json:"marks,omitempty"`
	Streams             map[string]*jailPairingStream   `json:"streams,omitempty"`
}

type admittedSourceOccurrence struct {
	Instance string `json:"instance"`
	Offset   int64  `json:"offset"`
}

type jailSourceIngestion struct {
	Established      bool   `json:"established,omitempty"`
	Dev              uint64 `json:"dev,omitempty"`
	Ino              uint64 `json:"ino,omitempty"`
	ReadOffset       int64  `json:"read_offset,omitempty"`
	HeadLen          int    `json:"head_len,omitempty"`
	HeadHash         string `json:"head_hash,omitempty"`
	TailOffset       int64  `json:"tail_offset,omitempty"`
	TailLen          int    `json:"tail_len,omitempty"`
	TailHash         string `json:"tail_hash,omitempty"`
	Calibrated       bool   `json:"calibrated,omitempty"`
	OffsetNS         int64  `json:"offset_ns,omitempty"`
	CalibratedAtNS   int64  `json:"calibrated_at_ns,omitempty"`
	CalibrationNoted bool   `json:"calibration_noted,omitempty"`
	Stale            bool   `json:"stale,omitempty"`
}

type ingestedJailSpan struct {
	SpanID        string `json:"span_id"`
	Instance      string `json:"instance"`
	StartOffset   int64  `json:"start_offset"`
	EndOffset     int64  `json:"end_offset,omitempty"`
	PID           int    `json:"pid"`
	Name          string `json:"name"`
	MatchName     string `json:"match_name,omitempty"`
	Eligible      bool   `json:"eligible,omitempty"`
	StartNS       int64  `json:"start_ns"`
	EndNS         int64  `json:"end_ns,omitempty"`
	Ended         bool   `json:"ended,omitempty"`
	ParentID      string `json:"parent_id,omitempty"`
	CoarseSeconds bool   `json:"coarse_seconds,omitempty"`
}

type ingestedJailMark struct {
	Instance      string `json:"instance"`
	Offset        int64  `json:"offset"`
	TimeNS        int64  `json:"time_ns"`
	Name          string `json:"name"`
	CoarseSeconds bool   `json:"coarse_seconds,omitempty"`
}

type jailPairingStream struct {
	OpenStarts []string `json:"open_starts,omitempty"`
	Ambiguous  bool     `json:"ambiguous,omitempty"`
	Gap        bool     `json:"gap,omitempty"`
}

// JailSourceRefreshResult reports only bounded diagnostic categories and counts.
type JailSourceRefreshResult struct {
	Updated     bool
	Diagnostics map[string]int
}

func (r *JailSourceRefreshResult) addDiag(category string, n int) {
	if n <= 0 || category == "" {
		return
	}
	if r.Diagnostics == nil {
		r.Diagnostics = make(map[string]int)
	}
	r.Diagnostics[category] += n
}

func (r JailSourceRefreshResult) primaryDiagnostic() string {
	if len(r.Diagnostics) == 0 {
		return ""
	}
	keys := make([]string, 0, len(r.Diagnostics))
	for k := range r.Diagnostics {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys[0]
}

type jailRefreshHooks struct {
	beforeSnapshotReplace func() error
	afterSnapshotReplace  func() error
}

// privateLeafExposed reports whether any mount source exposes the host-private trace-sources
// directory or an ancestor of it.
func privateLeafExposed(traceSourcesDir string, mountSources []string) bool {
	priv := canonicalOrClean(traceSourcesDir)
	if priv == "" {
		return true
	}
	for _, m := range mountSources {
		if m == "" {
			continue
		}
		src := canonicalOrClean(m)
		if src == "" {
			return true
		}
		if src == priv || pathWithin(priv, src) || pathWithin(src, priv) {
			return true
		}
	}
	return false
}

func canonicalOrClean(p string) string {
	if !filepath.IsAbs(p) {
		return ""
	}
	clean := filepath.Clean(p)
	if resolved, err := filepath.EvalSymlinks(clean); err == nil {
		return filepath.Clean(resolved)
	}
	return clean
}

func pathWithin(target, parent string) bool {
	if parent == string(filepath.Separator) {
		return strings.HasPrefix(target, parent)
	}
	return target == parent || strings.HasPrefix(target, parent+string(filepath.Separator))
}

func validBackendName(backend string) bool {
	switch backend {
	case "podman", "container", "macos-user":
		return true
	default:
		return false
	}
}

func validSourceRel(rel string) bool {
	if rel == "" || strings.HasPrefix(rel, "/") || strings.Contains(rel, "\\") {
		return false
	}
	parts := strings.Split(rel, "/")
	for _, p := range parts {
		if p == "" || p == "." || p == ".." {
			return false
		}
	}
	return true
}

func jailTraceSourceRel(rt, homeRel, traceID string) string {
	file := ".yolo-trace-" + traceID + ".jsonl"
	switch rt {
	case "podman":
		return "local/state/yolo-jail-traces/" + file
	case "container":
		hr := filepath.ToSlash(filepath.Clean(homeRel))
		if hr == "." || hr == "" {
			hr = "home"
		}
		return hr + "/.local/state/yolo-jail-traces/" + file
	case "macos-user":
		hr := filepath.ToSlash(filepath.Clean(homeRel))
		if hr == "." || hr == "" {
			hr = "home"
		}
		return hr + "/local/state/yolo-jail-traces/" + file
	default:
		return ""
	}
}

func registerJailTraceSource(
	claim *perf.TraceClaim,
	traceID, ws, setupName, backend, homeRel string,
	sameClock bool,
	waitParentID string,
	mountSources []string,
) (*registeredJailSource, string) {
	if claim == nil || !tracefile.IsTraceID(traceID) {
		return nil, diagSourceUnavailable
	}
	if ws == "" || !filepath.IsAbs(ws) {
		return nil, diagSourceUnsafe
	}
	wsClean := filepath.Clean(ws)
	if paths.WorkspaceScopeBreach(wsClean) != nil {
		return nil, diagSourceUnsafe
	}
	if setupName != "" && !setup.ValidName(setupName) {
		return nil, diagSourceUnsafe
	}
	if !validBackendName(backend) {
		return nil, diagSourceUnavailable
	}
	sourceRel := jailTraceSourceRel(backend, homeRel, traceID)
	if !validSourceRel(sourceRel) {
		return nil, diagSourceUnsafe
	}
	if waitParentID != "" && !tracefile.IsSpanID(waitParentID) {
		waitParentID = ""
	}
	mounts := make([]string, 0, len(mountSources)+1)
	mounts = append(mounts, wsClean)
	mounts = append(mounts, mountSources...)
	if privateLeafExposed(paths.TraceSourcesDir(), mounts) {
		return nil, diagSourceConfinedDeclined
	}

	names, err := claim.ListPrivate(sourceEntryPrefix)
	if err != nil {
		return nil, diagSourceUnavailable
	}
	if len(names) >= maxJailSourceInstances {
		return nil, diagSourceRegistryFull
	}
	totalBytes := 0
	for _, name := range names {
		b, err := claim.ReadPrivate(name)
		if err != nil {
			return nil, diagSourceUnavailable
		}
		totalBytes += len(b)
	}

	instBytes, err := mintRandomBytes(16)
	if err != nil {
		return nil, diagSourceUnavailable
	}
	entry := registeredJailSource{
		Instance:  hex.EncodeToString(instBytes),
		Workspace: wsClean,
		Setup:     setupName,
		Backend:   backend,
		SourceRel: sourceRel,
		ParentID:  waitParentID,
		SameClock: sameClock,
	}
	newBytes, err := json.Marshal(entry)
	if err != nil {
		return nil, diagSourceUnavailable
	}
	if totalBytes+len(newBytes) > maxJailSourceRegistryBytes {
		return nil, diagSourceRegistryFull
	}
	if err := claim.ReplacePrivate(sourceEntryPrefix+entry.Instance+sourceEntrySuffix, newBytes); err != nil {
		return nil, diagSourceUnavailable
	}
	return &entry, ""
}

func mintRandomBytes(n int) ([]byte, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	return b, nil
}

func mintSpanID() (string, error) {
	for i := 0; i < 8; i++ {
		b, err := mintRandomBytes(8)
		if err != nil {
			return "", err
		}
		id := hex.EncodeToString(b)
		if tracefile.IsSpanID(id) {
			return id, nil
		}
	}
	return "", errors.New("failed to mint nonzero span id")
}

func refreshJailTraceSources(claim *perf.TraceClaim, traceID string, hostReadyNS int64) JailSourceRefreshResult {
	return refreshJailTraceSourcesWithHooks(claim, traceID, hostReadyNS, jailRefreshHooks{})
}

func refreshJailTraceSourcesWithHooks(claim *perf.TraceClaim, traceID string, hostReadyNS int64, hooks jailRefreshHooks) JailSourceRefreshResult {
	var out JailSourceRefreshResult
	if claim == nil || !tracefile.IsTraceID(traceID) {
		out.addDiag(diagSourceUnavailable, 1)
		return out
	}

	names, err := claim.ListPrivate(sourceEntryPrefix)
	if err != nil {
		out.addDiag(diagSourceUnavailable, 1)
		return out
	}
	if len(names) == 0 {
		return out
	}
	if len(names) > maxJailSourceInstances {
		out.addDiag(diagSourceRegistryFull, 1)
		return out
	}
	var reg jailSourceRegistry
	for _, name := range names {
		b, err := claim.ReadPrivate(name)
		if err != nil {
			out.addDiag(diagSourceUnavailable, 1)
			return out
		}
		var entry registeredJailSource
		if err := json.Unmarshal(b, &entry); err != nil {
			out.addDiag(diagSourceUnavailable, 1)
			return out
		}
		reg.Sources = append(reg.Sources, entry)
	}

	state, err := loadAndRecoverIngestionState(claim)
	if err != nil {
		out.addDiag(diagSourceUnavailable, 1)
		return out
	}
	if state.Sources == nil {
		state.Sources = make(map[string]*jailSourceIngestion)
	}
	if state.Streams == nil {
		state.Streams = make(map[string]*jailPairingStream)
	}

	budget := tracefile.NewJailSourceBudget()
	admittedSet := make(map[admittedSourceOccurrence]struct{}, len(state.AdmittedOccurrences))
	for _, occ := range state.AdmittedOccurrences {
		inst, ok := parseSourceInstanceHex(occ.Instance)
		if !ok {
			continue
		}
		if budget.Restore(inst, occ.Offset) {
			admittedSet[occ] = struct{}{}
		}
	}
	spanIndex := make(map[string]*ingestedJailSpan, len(state.Spans))
	for _, sp := range state.Spans {
		spanIndex[sp.SpanID] = sp
	}

	changed := false
	for _, src := range reg.Sources {
		srcState := state.Sources[src.Instance]
		if srcState == nil {
			srcState = &jailSourceIngestion{}
			state.Sources[src.Instance] = srcState
		}
		if srcState.Stale {
			out.addDiag(diagSourceStale, 1)
			continue
		}
		inst, ok := parseSourceInstanceHex(src.Instance)
		if !ok || !validSourceRel(src.SourceRel) || !filepath.IsAbs(src.Workspace) || paths.WorkspaceScopeBreach(src.Workspace) != nil {
			out.addDiag(diagSourceUnsafe, 1)
			continue
		}

		f, st, diag := openConfinedJailSource(src.Workspace, src.SourceRel, allowedSourceUIDs(src))
		if diag != "" {
			if diag != diagSourceUnavailable {
				out.addDiag(diag, 1)
			} else {
				out.addDiag(diagSourceUnavailable, 1)
			}
			continue
		}

		readRes, readDiag := readValidatedSourceRange(f, st, srcState)
		if readDiag != "" {
			_ = f.Close()
			if readDiag == diagSourceShortened || readDiag == diagSourceReplaced || readDiag == diagSourceStale {
				srcState.Stale = true
				out.addDiag(readDiag, 1)
				if readDiag != diagSourceStale {
					out.addDiag(diagSourceStale, 1)
				}
			} else {
				out.addDiag(readDiag, 1)
			}
			continue
		}

		if len(readRes.completeBytes) == 0 {
			_ = f.Close()
			continue
		}

		if readRes.gap {
			for k, stream := range state.Streams {
				if strings.HasPrefix(k, src.Instance+":") {
					stream.Gap = true
				}
			}
			out.addDiag(diagSourceContinuityGap, 1)
		}

		parsed := tracefile.ParseJailSource(tracefile.JailSourceInput{
			Bytes:            readRes.completeBytes,
			AbsoluteOffset:   readRes.startOff,
			FirstRowComplete: readRes.firstRowComplete,
			SourceInstance:   inst,
		}, budget)

		if parsed.MalformedRows > 0 {
			out.addDiag(diagSourceMalformed, parsed.MalformedRows)
		}
		if parsed.TruncatedBytes || parsed.TruncatedRows {
			out.addDiag(diagSourceTruncated, 1)
		}
		if parsed.BudgetExhausted {
			out.addDiag(diagSourceBudgetExhausted, 1)
		}
		if parsed.InvalidInput {
			_ = f.Close()
			out.addDiag(diagSourceUnsafe, 1)
			continue
		}

		if !srcState.Calibrated {
			if !calibrateSource(src, srcState, parsed.Observations, hostReadyNS) {
				_ = f.Close()
				out.addDiag(diagSourceCalibrationUnavailable, 1)
				continue
			}
			changed = true
		}

		for _, obs := range parsed.Observations {
			occKey := admittedSourceOccurrence{Instance: src.Instance, Offset: obs.Offset}
			if _, seen := admittedSet[occKey]; !seen {
				admittedSet[occKey] = struct{}{}
				state.AdmittedOccurrences = append(state.AdmittedOccurrences, occKey)
			}

			tCal := obs.Time + srcState.OffsetNS
			if tCal <= 0 {
				out.addDiag(diagSourceMalformed, 1)
				continue
			}

			matchName, eligible := obs.PrivateMatchingName()
			displayName := obs.Name
			if displayName == "" {
				displayName = "unnamed"
			}

			switch obs.Kind {
			case "start":
				spanID, err := mintSpanID()
				if err != nil {
					out.addDiag(diagSourceUnavailable, 1)
					continue
				}
				parentID := src.ParentID
				if parentID == "" {
					out.addDiag(diagSourceMissingParent, 1)
				}
				sp := &ingestedJailSpan{
					SpanID:        spanID,
					Instance:      src.Instance,
					StartOffset:   obs.Offset,
					PID:           obs.PID,
					Name:          displayName,
					Eligible:      eligible,
					StartNS:       tCal,
					ParentID:      parentID,
					CoarseSeconds: obs.CoarseSeconds,
				}
				if eligible {
					sp.MatchName = matchName
					sKey := pairingStreamKey(src.Instance, obs.PID, matchName)
					stream := state.Streams[sKey]
					if stream == nil {
						stream = &jailPairingStream{}
						state.Streams[sKey] = stream
					}
					stream.OpenStarts = append(stream.OpenStarts, spanID)
					if len(stream.OpenStarts) > 1 {
						stream.Ambiguous = true
						out.addDiag(diagSourceAmbiguousOverlap, 1)
					}
				}
				state.Spans = append(state.Spans, sp)
				spanIndex[spanID] = sp
				changed = true

			case "end":
				if !eligible {
					out.addDiag(diagSourceOrphanEnd, 1)
					continue
				}
				sKey := pairingStreamKey(src.Instance, obs.PID, matchName)
				stream := state.Streams[sKey]
				if stream == nil || len(stream.OpenStarts) == 0 {
					out.addDiag(diagSourceOrphanEnd, 1)
					continue
				}
				if stream.Ambiguous {
					out.addDiag(diagSourceAmbiguousOverlap, 1)
					continue
				}
				if stream.Gap {
					out.addDiag(diagSourceContinuityGap, 1)
					continue
				}
				if len(stream.OpenStarts) != 1 {
					stream.Ambiguous = true
					out.addDiag(diagSourceAmbiguousOverlap, 1)
					continue
				}
				openSpan := spanIndex[stream.OpenStarts[0]]
				if openSpan == nil || openSpan.Ended {
					out.addDiag(diagSourceOrphanEnd, 1)
					continue
				}
				if tCal < openSpan.StartNS {
					out.addDiag(diagSourceNegativeInterval, 1)
					continue
				}
				openSpan.Ended = true
				openSpan.EndNS = tCal
				openSpan.EndOffset = obs.Offset
				stream.OpenStarts = nil
				changed = true

			case "mark":
				state.Marks = append(state.Marks, ingestedJailMark{
					Instance:      src.Instance,
					Offset:        obs.Offset,
					TimeNS:        tCal,
					Name:          displayName,
					CoarseSeconds: obs.CoarseSeconds,
				})
				changed = true
			}
		}

		if err := updateContinuityAnchor(f, st, srcState, readRes.nextOffset); err != nil {
			_ = f.Close()
			out.addDiag(diagSourceUnavailable, 1)
			continue
		}
		_ = f.Close()
		changed = true
	}

	if !changed {
		return out
	}

	if err := commitJailRefresh(claim, traceID, reg.Sources, state, hooks); err != nil {
		out.addDiag(diagSourceUnavailable, 1)
		return out
	}
	out.Updated = true
	return out
}

func loadAndRecoverIngestionState(claim *perf.TraceClaim) (*jailIngestionState, error) {
	var committed jailIngestionState
	committedBytes, cErr := claim.ReadPrivate(ingestionStateFile)
	if cErr != nil && !errors.Is(cErr, fs.ErrNotExist) {
		return nil, cErr
	}
	if cErr == nil {
		if err := json.Unmarshal(committedBytes, &committed); err != nil {
			return nil, err
		}
	}

	stagedBytes, sErr := claim.ReadPrivate(ingestionStagedFile)
	if sErr != nil {
		if errors.Is(sErr, fs.ErrNotExist) {
			return &committed, nil
		}
		return nil, sErr
	}

	var staged jailIngestionState
	if err := json.Unmarshal(stagedBytes, &staged); err != nil {
		_ = claim.RemovePrivate(ingestionStagedFile)
		return &committed, nil
	}

	jailBytes, jErr := claim.Read(tracefile.JailFile)
	if jErr == nil && staged.JailSHA256 != "" && sha256Hex(jailBytes) == staged.JailSHA256 && staged.Generation >= committed.Generation {
		if err := claim.ReplacePrivate(ingestionStateFile, stagedBytes); err == nil {
			_ = claim.RemovePrivate(ingestionStagedFile)
		}
		return &staged, nil
	}

	_ = claim.RemovePrivate(ingestionStagedFile)
	return &committed, nil
}

func commitJailRefresh(claim *perf.TraceClaim, traceID string, sources []registeredJailSource, state *jailIngestionState, hooks jailRefreshHooks) error {
	jailBytes := renderJailJSONL(traceID, sources, state)
	state.Generation++
	state.JailSHA256 = sha256Hex(jailBytes)
	ingBytes, err := json.Marshal(state)
	if err != nil {
		return err
	}

	if err := claim.ReplacePrivate(ingestionStagedFile, ingBytes); err != nil {
		return err
	}
	if hooks.beforeSnapshotReplace != nil {
		if err := hooks.beforeSnapshotReplace(); err != nil {
			_ = claim.RemovePrivate(ingestionStagedFile)
			return err
		}
	}
	if err := claim.Replace(tracefile.JailFile, jailBytes); err != nil {
		_ = claim.RemovePrivate(ingestionStagedFile)
		return err
	}
	if hooks.afterSnapshotReplace != nil {
		if err := hooks.afterSnapshotReplace(); err != nil {
			return err
		}
	}
	if err := claim.ReplacePrivate(ingestionStateFile, ingBytes); err != nil {
		return err
	}
	_ = claim.RemovePrivate(ingestionStagedFile)
	return nil
}

func renderJailJSONL(traceID string, sources []registeredJailSource, state *jailIngestionState) []byte {
	var buf bytes.Buffer
	primaryParent := ""
	for _, s := range sources {
		if s.ParentID != "" {
			primaryParent = s.ParentID
			break
		}
	}
	lane := struct {
		K      string `json:"k"`
		Name   string `json:"name"`
		PID    int    `json:"pid"`
		Trace  string `json:"trace"`
		Parent string `json:"parent,omitempty"`
	}{
		K:      tracefile.KindLane,
		Name:   tracefile.JailLane,
		PID:    0,
		Trace:  traceID,
		Parent: primaryParent,
	}
	if b, err := json.Marshal(lane); err == nil {
		buf.Write(b)
		buf.WriteByte('\n')
	}

	type jailEventLine struct {
		T      int64             `json:"t"`
		K      string            `json:"k"`
		Name   string            `json:"name"`
		Span   string            `json:"span,omitempty"`
		Parent string            `json:"parent,omitempty"`
		Dur    *int64            `json:"dur,omitempty"`
		Attrs  map[string]string `json:"attrs,omitempty"`
	}

	type emitted struct {
		t    int64
		seq  int
		line jailEventLine
	}
	var events []emitted
	seq := 0

	// Emit alignment notes for calibrated sources with |offset| > 50 ms.
	for _, src := range sources {
		st := state.Sources[src.Instance]
		if st == nil || !st.Calibrated || st.OffsetNS == 0 {
			continue
		}
		noteTime := st.CalibratedAtNS
		if noteTime <= 0 {
			continue
		}
		events = append(events, emitted{
			t:   noteTime,
			seq: seq,
			line: jailEventLine{
				T:     noteTime,
				K:     tracefile.KindNote,
				Name:  "clock.calibrated",
				Attrs: map[string]string{"offset_ms": strconv.FormatInt(st.OffsetNS/int64(time.Millisecond), 10)},
			},
		})
		seq++
	}

	// Track whether a span is enclosed by an earlier open span in the same source+pid;
	// only top-level spans of a source with a different frozen parent need an explicit parent.
	for i, sp := range state.Spans {
		parent := ""
		if sp.ParentID != "" && sp.ParentID != primaryParent {
			enclosed := false
			for j := 0; j < i; j++ {
				prev := state.Spans[j]
				if prev.Instance == sp.Instance && prev.PID == sp.PID && prev.StartNS <= sp.StartNS && (!prev.Ended || prev.EndNS >= sp.StartNS) {
					enclosed = true
					break
				}
			}
			if !enclosed {
				parent = sp.ParentID
			}
		}
		var attrs map[string]string
		if sp.CoarseSeconds {
			attrs = map[string]string{"res": "s"}
		}
		events = append(events, emitted{
			t:   sp.StartNS,
			seq: seq,
			line: jailEventLine{
				T:      sp.StartNS,
				K:      tracefile.KindStart,
				Name:   sp.Name,
				Span:   sp.SpanID,
				Parent: parent,
				Attrs:  attrs,
			},
		})
		seq++
		if sp.Ended {
			dur := sp.EndNS - sp.StartNS
			events = append(events, emitted{
				t:   sp.EndNS,
				seq: seq,
				line: jailEventLine{
					T:    sp.EndNS,
					K:    tracefile.KindEnd,
					Name: sp.Name,
					Span: sp.SpanID,
					Dur:  &dur,
				},
			})
			seq++
		}
	}

	for _, m := range state.Marks {
		var attrs map[string]string
		if m.CoarseSeconds {
			attrs = map[string]string{"res": "s"}
		}
		events = append(events, emitted{
			t:   m.TimeNS,
			seq: seq,
			line: jailEventLine{
				T:     m.TimeNS,
				K:     tracefile.KindMark,
				Name:  m.Name,
				Attrs: attrs,
			},
		})
		seq++
	}

	sort.SliceStable(events, func(i, j int) bool {
		if events[i].t != events[j].t {
			return events[i].t < events[j].t
		}
		return events[i].seq < events[j].seq
	})

	for _, ev := range events {
		if b, err := json.Marshal(ev.line); err == nil {
			buf.Write(b)
			buf.WriteByte('\n')
		}
	}
	return buf.Bytes()
}

func openConfinedJailSource(workspace, sourceRel string, allowedUIDs []uint32) (*os.File, fs.FileInfo, string) {
	wsState := paths.WorkspaceStateDir(workspace)
	root, err := paths.OpenStateDirRoot(wsState)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil, diagSourceUnavailable
		}
		return nil, nil, diagSourceUnsafe
	}
	rootInfo, err := root.Stat(".")
	if err != nil || !uidOwned(rootInfo) {
		_ = root.Close()
		return nil, nil, diagSourceUnsafe
	}

	parts := strings.Split(sourceRel, "/")
	cur := root
	curPath := wsState
	for i := 0; i < len(parts)-1; i++ {
		nextPath := filepath.Join(curPath, parts[i])
		next, err := paths.OpenStateSubdirRoot(cur, parts[i], nextPath)
		_ = cur.Close()
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil, nil, diagSourceUnavailable
			}
			return nil, nil, diagSourceUnsafe
		}
		info, err := next.Stat(".")
		if err != nil || !uidIn(info, allowedUIDs) {
			_ = next.Close()
			return nil, nil, diagSourceUnsafe
		}
		cur = next
		curPath = nextPath
	}
	defer cur.Close()

	leaf := parts[len(parts)-1]
	f, err := paths.OpenRegularFileBeneath(cur, leaf)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil, diagSourceUnavailable
		}
		return nil, nil, diagSourceUnsafe
	}
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || !uidIn(st, allowedUIDs) {
		_ = f.Close()
		return nil, nil, diagSourceUnsafe
	}
	return f, st, ""
}

var sandboxAccountUID = macosuser.SandboxUID

func allowedSourceUIDs(src registeredJailSource) []uint32 {
	uids := []uint32{uint32(os.Geteuid())}
	if src.Backend == "macos-user" && src.Setup != "seatbelt-self" {
		if uid, err := sandboxAccountUID(); err == nil && uid != uids[0] {
			uids = append(uids, uid)
		}
	}
	return uids
}

func uidIn(info fs.FileInfo, allowed []uint32) bool {
	s, ok := info.Sys().(*syscall.Stat_t)
	if !ok || (s.Dev == 0 && s.Ino == 0) {
		return false
	}
	for _, u := range allowed {
		if s.Uid == u {
			return true
		}
	}
	return false
}

func uidOwned(info fs.FileInfo) bool {
	s, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return false
	}
	return s.Uid == uint32(os.Geteuid()) && (s.Dev != 0 || s.Ino != 0)
}

func statDevIno(info fs.FileInfo) [2]uint64 {
	s, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return [2]uint64{}
	}
	return [2]uint64{uint64(s.Dev), uint64(s.Ino)}
}

type sourceReadResult struct {
	completeBytes    []byte
	startOff         int64
	nextOffset       int64
	firstRowComplete bool
	gap              bool
}

func readValidatedSourceRange(f *os.File, st fs.FileInfo, srcState *jailSourceIngestion) (sourceReadResult, string) {
	var res sourceReadResult
	devIno := statDevIno(st)
	if srcState.Established {
		if devIno != [2]uint64{srcState.Dev, srcState.Ino} {
			return res, diagSourceReplaced
		}
		if st.Size() < srcState.ReadOffset {
			return res, diagSourceShortened
		}
		if srcState.ReadOffset > 0 {
			if srcState.HeadLen > 0 {
				buf := make([]byte, srcState.HeadLen)
				if _, err := io.ReadFull(io.NewSectionReader(f, 0, int64(srcState.HeadLen)), buf); err != nil || sha256Hex(buf) != srcState.HeadHash {
					return res, diagSourceStale
				}
			}
			if srcState.TailLen > 0 {
				buf := make([]byte, srcState.TailLen)
				if _, err := io.ReadFull(io.NewSectionReader(f, srcState.TailOffset, int64(srcState.TailLen)), buf); err != nil || sha256Hex(buf) != srcState.TailHash {
					return res, diagSourceStale
				}
			}
		}
	}

	size := st.Size()
	startOff := srcState.ReadOffset
	if size <= startOff {
		res.startOff = startOff
		res.nextOffset = startOff
		return res, ""
	}
	if size-startOff > tracefile.JailSourceMaxBytes {
		startOff = size - tracefile.JailSourceMaxBytes
		res.gap = true
	}
	toRead := int(size - startOff)
	buf := make([]byte, toRead)
	n, err := io.ReadFull(io.NewSectionReader(f, startOff, int64(toRead)), buf)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return res, diagSourceUnavailable
	}
	buf = buf[:n]
	lastNL := bytes.LastIndexByte(buf, '\n')
	if lastNL < 0 {
		res.startOff = startOff
		res.nextOffset = startOff
		return res, ""
	}
	res.completeBytes = buf[:lastNL+1]
	res.startOff = startOff
	res.nextOffset = startOff + int64(lastNL+1)
	res.firstRowComplete = !res.gap
	return res, ""
}

func updateContinuityAnchor(f *os.File, st fs.FileInfo, srcState *jailSourceIngestion, nextOffset int64) error {
	devIno := statDevIno(st)
	srcState.Established = true
	srcState.Dev = devIno[0]
	srcState.Ino = devIno[1]
	srcState.ReadOffset = nextOffset

	if nextOffset <= 0 {
		return nil
	}
	headLen := continuityDigestWindow
	if nextOffset < int64(headLen) {
		headLen = int(nextOffset)
	}
	headBuf := make([]byte, headLen)
	if _, err := io.ReadFull(io.NewSectionReader(f, 0, int64(headLen)), headBuf); err != nil {
		return err
	}
	srcState.HeadLen = headLen
	srcState.HeadHash = sha256Hex(headBuf)

	tailLen := continuityDigestWindow
	if nextOffset < int64(tailLen) {
		tailLen = int(nextOffset)
	}
	tailOff := nextOffset - int64(tailLen)
	tailBuf := make([]byte, tailLen)
	if _, err := io.ReadFull(io.NewSectionReader(f, tailOff, int64(tailLen)), tailBuf); err != nil {
		return err
	}
	srcState.TailOffset = tailOff
	srcState.TailLen = tailLen
	srcState.TailHash = sha256Hex(tailBuf)
	return nil
}

func calibrateSource(reg registeredJailSource, srcState *jailSourceIngestion, obs []tracefile.JailSourceObservation, hostReadyNS int64) bool {
	if srcState.Calibrated {
		return true
	}
	if reg.SameClock {
		srcState.Calibrated = true
		srcState.OffsetNS = 0
		return true
	}
	if hostReadyNS <= 0 {
		return false
	}
	var bootDoneTimes []int64
	for _, o := range obs {
		if (o.Kind == "end" && o.Name == "boot") || (o.Kind == "mark" && o.Name == "boot.done") {
			bootDoneTimes = append(bootDoneTimes, o.Time)
		}
	}
	if len(bootDoneTimes) != 1 {
		return false
	}
	diff := hostReadyNS - bootDoneTimes[0]
	if diff > clockCalibrationThresholdNS || diff < -clockCalibrationThresholdNS {
		srcState.OffsetNS = diff
		srcState.CalibratedAtNS = hostReadyNS
	} else {
		srcState.OffsetNS = 0
	}
	srcState.Calibrated = true
	return true
}

func cleanupConfinedJailSource(workspace, sourceRel string, expected *jailSourceIngestion) string {
	if expected == nil || !expected.Established {
		return diagSourceUnavailable
	}
	if workspace == "" || !filepath.IsAbs(workspace) || paths.WorkspaceScopeBreach(workspace) != nil || !validSourceRel(sourceRel) {
		return diagSourceUnsafe
	}
	wsState := paths.WorkspaceStateDir(workspace)
	root, err := paths.OpenStateDirRoot(wsState)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return ""
		}
		return diagSourceUnsafe
	}
	rootInfo, err := root.Stat(".")
	if err != nil || !uidOwned(rootInfo) {
		_ = root.Close()
		return diagSourceUnsafe
	}

	parts := strings.Split(sourceRel, "/")
	cur := root
	curPath := wsState
	for i := 0; i < len(parts)-1; i++ {
		nextPath := filepath.Join(curPath, parts[i])
		next, err := paths.OpenStateSubdirRoot(cur, parts[i], nextPath)
		_ = cur.Close()
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return ""
			}
			return diagSourceUnsafe
		}
		info, err := next.Stat(".")
		if err != nil || !uidOwned(info) {
			_ = next.Close()
			return diagSourceUnsafe
		}
		cur = next
		curPath = nextPath
	}
	defer cur.Close()

	leaf := parts[len(parts)-1]
	f, err := paths.OpenRegularFileBeneath(cur, leaf)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return ""
		}
		return diagSourceUnsafe
	}
	st, err := f.Stat()
	_ = f.Close()
	if err != nil || !st.Mode().IsRegular() || !uidOwned(st) {
		return diagSourceUnsafe
	}
	if statDevIno(st) != [2]uint64{expected.Dev, expected.Ino} {
		return diagSourceReplaced
	}
	if err := cur.Remove(leaf); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return diagSourceUnavailable
	}
	return ""
}

func parseSourceInstanceHex(s string) (tracefile.JailSourceInstance, bool) {
	var inst tracefile.JailSourceInstance
	b, err := hex.DecodeString(s)
	if err != nil || len(b) != len(inst) {
		return inst, false
	}
	copy(inst[:], b)
	return inst, true
}

func pairingStreamKey(instance string, pid int, matchName string) string {
	return fmt.Sprintf("%s:%d:%s", instance, pid, hex.EncodeToString([]byte(matchName)))
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
