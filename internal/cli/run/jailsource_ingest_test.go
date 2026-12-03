package run

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/perf"
	"github.com/mschulkind-oss/yolo-jail/internal/testtmp"
	"github.com/mschulkind-oss/yolo-jail/internal/tracefile"
)

func newTestTraceClaim(t *testing.T) (*perf.TraceStore, *perf.TraceClaim, string, string) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", base)
	t.Setenv("XDG_DATA_HOME", filepath.Join(base, ".local", "share"))
	tracesDir := filepath.Join(base, "logs", "traces")
	sourcesDir := paths.TraceSourcesDir()
	if err := os.MkdirAll(tracesDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(sourcesDir, 0o700); err != nil {
		t.Fatal(err)
	}
	store, err := perf.OpenTraceStore(tracesDir, sourcesDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	tr := perf.MintTrace()
	claim, err := store.MintPending(tr.ID.String(), 1700000000000000000)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = claim.Close() })
	return store, claim, tr.ID.String(), base
}

func makeTestWorkspace(t *testing.T, base, name string) string {
	t.Helper()
	ws := filepath.Join(base, name)
	if err := os.MkdirAll(filepath.Join(ws, ".yolo"), 0o755); err != nil {
		t.Fatal(err)
	}
	return ws
}

func writeWorkspaceJailSource(t *testing.T, ws, sourceRel, content string) string {
	t.Helper()
	p := filepath.Join(ws, ".yolo", filepath.FromSlash(sourceRel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func appendWorkspaceJailSource(t *testing.T, path, content string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(content); err != nil {
		t.Fatal(err)
	}
}

func TestJailSourceRegistrationLimitsAndConfinement(t *testing.T) {
	_, claim, traceID, base := newTestTraceClaim(t)
	ws := makeTestWorkspace(t, base, "ws")

	// Exposed private leaf or ancestor must be declined.
	if src, diag := registerJailTraceSource(claim, traceID, ws, "podman-self", "podman", "home", true, "1111111111111111", []string{paths.TraceSourcesDir()}); src != nil || diag != diagSourceConfinedDeclined {
		t.Fatalf("expected confined decline for private leaf mount, got src=%+v diag=%q", src, diag)
	}
	if src, diag := registerJailTraceSource(claim, traceID, ws, "podman-self", "podman", "home", true, "1111111111111111", []string{base}); src != nil || diag != diagSourceConfinedDeclined {
		t.Fatalf("expected confined decline for ancestor mount, got src=%+v diag=%q", src, diag)
	}

	// Register up to 16 instances; 17th must be declined.
	// Use a short workspace path so 16 entries fit within the 4,096-byte peak registry limit.
	shortBase, err := os.MkdirTemp(testtmp.ShortDir(), "u7b-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(shortBase) })
	shortBase, _ = filepath.EvalSymlinks(shortBase)
	shortWS := makeTestWorkspace(t, shortBase, "w")
	for i := 0; i < maxJailSourceInstances; i++ {
		src, diag := registerJailTraceSource(claim, traceID, shortWS, "p", "podman", "home", true, "1111111111111111", nil)
		if src == nil || diag != "" {
			t.Fatalf("registration %d failed: diag=%q", i, diag)
		}
		if src.Workspace != shortWS || src.Setup != "p" || src.Backend != "podman" {
			t.Fatalf("unexpected registered fields: %+v", src)
		}
		if !strings.HasPrefix(src.SourceRel, "local/state/yolo-jail-traces/.yolo-trace-"+traceID+".jsonl") {
			t.Fatalf("unexpected SourceRel: %q", src.SourceRel)
		}
	}
	if src, diag := registerJailTraceSource(claim, traceID, shortWS, "p", "podman", "home", true, "1111111111111111", nil); src != nil || diag != diagSourceRegistryFull {
		t.Fatalf("17th registration should fail with %q, got src=%+v diag=%q", diagSourceRegistryFull, src, diag)
	}

	// Peak 4,096-byte registry limit enforcement.
	_, claim2, traceID2, base2 := newTestTraceClaim(t)
	longWS := makeTestWorkspace(t, base2, strings.Repeat("w", 200))
	declined := false
	for i := 0; i < maxJailSourceInstances; i++ {
		src, diag := registerJailTraceSource(claim2, traceID2, longWS, "podman-self", "podman", "home", true, "1111111111111111", nil)
		if src == nil {
			if diag != diagSourceRegistryFull {
				t.Fatalf("expected %q, got %q", diagSourceRegistryFull, diag)
			}
			declined = true
			break
		}
	}
	if !declined {
		t.Fatal("expected peak 4096-byte registry limit to decline before 16 long-path instances")
	}

	// Registry lives outside log root; verify no locator in public trace dir.
	names, err := claim.ListPrivate(sourceEntryPrefix)
	if err != nil || len(names) != maxJailSourceInstances {
		t.Fatalf("expected %d private registry entries, got %d (err=%v)", maxJailSourceInstances, len(names), err)
	}
	if _, err := claim.Read(names[0]); err == nil {
		t.Fatal("private registry entry must not exist in public trace dir")
	}
}

func TestJailSourceRefreshIdenticalOffsetsAndMonotonicPairing(t *testing.T) {
	_, claim, traceID, base := newTestTraceClaim(t)
	ws := makeTestWorkspace(t, base, "ws")
	const parentID = "1111111111111111"

	src, diag := registerJailTraceSource(claim, traceID, ws, "podman-self", "podman", "home", true, parentID, nil)
	if src == nil || diag != "" {
		t.Fatalf("register failed: %q", diag)
	}

	// Two byte-identical mark rows at different offsets remain distinct, plus one open start.
	row := `{"t":1700000001000000000,"k":"mark","name":"ping","pid":7,"res":"s"}` + "\n"
	startRow := `{"t":1700000002000000000,"k":"start","name":"BootStep","pid":7}` + "\n"
	srcPath := writeWorkspaceJailSource(t, ws, src.SourceRel, row+row+startRow)

	res := refreshJailTraceSources(claim, traceID, 0)
	if !res.Updated || len(res.Diagnostics) != 0 {
		t.Fatalf("first refresh = %+v", res)
	}

	// Reread with no new bytes: no duplicate occurrences, no rewrite needed.
	res2 := refreshJailTraceSources(claim, traceID, 0)
	if res2.Updated {
		t.Fatalf("expected no update on identical reread: %+v", res2)
	}

	// Append the matching end row; monotonic refresh completes the existing span without renumbering.
	stateBefore, err := loadAndRecoverIngestionState(claim)
	if err != nil {
		t.Fatal(err)
	}
	origSpanID := stateBefore.Spans[0].SpanID

	endRow := `{"t":1700000003000000000,"k":"end","name":"BootStep","pid":7}` + "\n"
	appendWorkspaceJailSource(t, srcPath, endRow)

	res3 := refreshJailTraceSources(claim, traceID, 0)
	if !res3.Updated || len(res3.Diagnostics) != 0 {
		t.Fatalf("second refresh = %+v", res3)
	}

	stateAfter, err := loadAndRecoverIngestionState(claim)
	if err != nil {
		t.Fatal(err)
	}
	if len(stateAfter.Marks) != 2 {
		t.Fatalf("expected 2 distinct mark occurrences, got %d", len(stateAfter.Marks))
	}
	if len(stateAfter.Spans) != 1 || !stateAfter.Spans[0].Ended || stateAfter.Spans[0].SpanID != origSpanID {
		t.Fatalf("unexpected span state after monotonic refresh: %+v", stateAfter.Spans)
	}
	if stateAfter.Spans[0].ParentID != parentID {
		t.Fatalf("frozen parent = %q, want %q", stateAfter.Spans[0].ParentID, parentID)
	}
}

func TestJailSourceRefreshOverlapAndNormalizedCollision(t *testing.T) {
	_, claim, traceID, base := newTestTraceClaim(t)
	ws := makeTestWorkspace(t, base, "ws")
	src, _ := registerJailTraceSource(claim, traceID, ws, "podman-self", "podman", "home", true, "1111111111111111", nil)

	// Overlapping starts with the same exact matching name stay unfinished.
	// Different exact names ("Foo-Bar" vs "foo_bar") whose display names collide stay separate streams.
	lines := strings.Join([]string{
		`{"t":1700000001000000000,"k":"start","name":"dup","pid":9}`,
		`{"t":1700000002000000000,"k":"start","name":"dup","pid":9}`,
		`{"t":1700000003000000000,"k":"end","name":"dup","pid":9}`,
		`{"t":1700000004000000000,"k":"start","name":"Foo-Bar","pid":9}`,
		`{"t":1700000005000000000,"k":"start","name":"foo_bar","pid":9}`,
		`{"t":1700000006000000000,"k":"end","name":"Foo-Bar","pid":9}`,
		`{"t":1700000007000000000,"k":"end","name":"foo_bar","pid":9}`,
	}, "\n") + "\n"
	writeWorkspaceJailSource(t, ws, src.SourceRel, lines)

	res := refreshJailTraceSources(claim, traceID, 0)
	if !res.Updated {
		t.Fatalf("expected update, got %+v", res)
	}
	if res.Diagnostics[diagSourceAmbiguousOverlap] == 0 {
		t.Fatalf("expected %s diagnostic, got %+v", diagSourceAmbiguousOverlap, res.Diagnostics)
	}

	state, err := loadAndRecoverIngestionState(claim)
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Spans) != 4 {
		t.Fatalf("expected 4 spans, got %d", len(state.Spans))
	}
	if state.Spans[0].Ended || state.Spans[1].Ended {
		t.Fatalf("overlapping starts must remain unfinished: %+v %+v", state.Spans[0], state.Spans[1])
	}
	if !state.Spans[2].Ended || !state.Spans[3].Ended {
		t.Fatalf("distinct exact names must pair independently despite display collision: %+v %+v", state.Spans[2], state.Spans[3])
	}
}

func TestJailSourceRefreshStaleShortenedReplacedAndNoLeaks(t *testing.T) {
	_, claim, traceID, base := newTestTraceClaim(t)
	ws := makeTestWorkspace(t, base, "ws")
	src, _ := registerJailTraceSource(claim, traceID, ws, "podman-self", "podman", "home", true, "1111111111111111", nil)

	secret := "SECRET_TOKEN_PAYLOAD"
	badRow := fmt.Sprintf(`{"t":1700000001000000000,"k":"start","name":"Secret-Name","pid":5,"token":%q}`+"\n", secret)
	goodRow := `{"t":1700000002000000000,"k":"end","name":"Secret-Name","pid":5}` + "\n"
	malformed := `{not-json-` + secret + `}` + "\n"
	srcPath := writeWorkspaceJailSource(t, ws, src.SourceRel, badRow+goodRow+malformed)

	res := refreshJailTraceSources(claim, traceID, 0)
	if !res.Updated || res.Diagnostics[diagSourceMalformed] != 1 {
		t.Fatalf("unexpected first refresh result: %+v", res)
	}

	jailBefore, err := claim.Read(tracefile.JailFile)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(jailBefore), secret) || strings.Contains(string(jailBefore), "Secret-Name") || strings.Contains(string(jailBefore), ws) {
		t.Fatalf("jail.jsonl leaked raw spelling, payload, or workspace path:\n%s", jailBefore)
	}

	// Shorten the file: source becomes stale and last good snapshot is preserved.
	if err := os.Truncate(srcPath, 10); err != nil {
		t.Fatal(err)
	}
	resShort := refreshJailTraceSources(claim, traceID, 0)
	if resShort.Updated || resShort.Diagnostics[diagSourceShortened] == 0 || resShort.Diagnostics[diagSourceStale] == 0 {
		t.Fatalf("expected stale/shortened diagnostic and no update, got %+v", resShort)
	}
	jailAfter, err := claim.Read(tracefile.JailFile)
	if err != nil {
		t.Fatal(err)
	}
	if string(jailAfter) != string(jailBefore) {
		t.Fatal("last good snapshot was not preserved after shortening")
	}

	// Replacing the file with a new inode also stays stale. Write a sibling file
	// first and rename it over p2 while p2 still exists so POSIX guarantees a
	// distinct inode (removing p2 first can reuse the same inode on tmpfs/ext4).
	_, claim2, traceID2, base2 := newTestTraceClaim(t)
	ws2 := makeTestWorkspace(t, base2, "ws2")
	src2, _ := registerJailTraceSource(claim2, traceID2, ws2, "podman-self", "podman", "home", true, "1111111111111111", nil)
	p2 := writeWorkspaceJailSource(t, ws2, src2.SourceRel, goodRow)
	_ = refreshJailTraceSources(claim2, traceID2, 0)
	p2New := p2 + ".replacement"
	if err := os.WriteFile(p2New, []byte(goodRow+goodRow), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(p2New, p2); err != nil {
		t.Fatal(err)
	}
	resRep := refreshJailTraceSources(claim2, traceID2, 0)
	if resRep.Updated || resRep.Diagnostics[diagSourceReplaced] == 0 {
		t.Fatalf("expected replaced diagnostic, got %+v", resRep)
	}
}

func TestJailSourceRefreshTransactionalFailurePreservesCompleteState(t *testing.T) {
	_, claim, traceID, base := newTestTraceClaim(t)
	ws := makeTestWorkspace(t, base, "ws")
	src, _ := registerJailTraceSource(claim, traceID, ws, "podman-self", "podman", "home", true, "1111111111111111", nil)

	srcPath := writeWorkspaceJailSource(t, ws, src.SourceRel, `{"t":1700000001000000000,"k":"mark","name":"first","pid":1}`+"\n")
	if res := refreshJailTraceSources(claim, traceID, 0); !res.Updated {
		t.Fatalf("initial refresh failed: %+v", res)
	}
	oldJail, _ := claim.Read(tracefile.JailFile)

	// Failure before snapshot replace leaves old complete state.
	appendWorkspaceJailSource(t, srcPath, `{"t":1700000002000000000,"k":"mark","name":"second","pid":1}`+"\n")
	resFailBefore := refreshJailTraceSourcesWithHooks(claim, traceID, 0, jailRefreshHooks{
		beforeSnapshotReplace: func() error { return errors.New("injected before snapshot") },
	})
	if resFailBefore.Updated {
		t.Fatal("expected failure before snapshot replace")
	}
	gotJail, _ := claim.Read(tracefile.JailFile)
	if string(gotJail) != string(oldJail) {
		t.Fatal("old snapshot changed after failure before snapshot replace")
	}
	state, err := loadAndRecoverIngestionState(claim)
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Marks) != 1 {
		t.Fatalf("expected old state (1 mark), got %d", len(state.Marks))
	}

	// Failure AFTER snapshot replace (new jail.jsonl written, before ingestion.json updated)
	// recovers into the new complete state on next load.
	resFailAfter := refreshJailTraceSourcesWithHooks(claim, traceID, 0, jailRefreshHooks{
		afterSnapshotReplace: func() error { return errors.New("injected after snapshot") },
	})
	if resFailAfter.Updated {
		t.Fatal("expected reported failure on afterSnapshotReplace hook")
	}
	recovered, err := loadAndRecoverIngestionState(claim)
	if err != nil {
		t.Fatal(err)
	}
	if len(recovered.Marks) != 2 {
		t.Fatalf("expected recovery to promote staged state (2 marks), got %d", len(recovered.Marks))
	}
}

func TestJailSourceRefreshCalibrationAndFrozenParentSurviveReread(t *testing.T) {
	_, claim, traceID, base := newTestTraceClaim(t)
	ws := makeTestWorkspace(t, base, "ws")
	const parentID = "2222222222222222"
	// SameClock = false (e.g. VM backend).
	src, _ := registerJailTraceSource(claim, traceID, ws, "podman-self", "podman", "home", false, parentID, nil)

	// Jail clock is 200 ms behind host ready time.
	const jailBootDone int64 = 1700000005000000000
	hostReady := jailBootDone + int64(200*time.Millisecond)
	lines := fmt.Sprintf(
		`{"t":%d,"k":"start","name":"boot","pid":1}`+"\n"+
			`{"t":%d,"k":"end","name":"boot","pid":1}`+"\n",
		jailBootDone-int64(50*time.Millisecond), jailBootDone,
	)
	srcPath := writeWorkspaceJailSource(t, ws, src.SourceRel, lines)

	// Without hostReadyNS, calibration is unavailable and prior snapshot is preserved.
	resNoReady := refreshJailTraceSources(claim, traceID, 0)
	if resNoReady.Updated || resNoReady.Diagnostics[diagSourceCalibrationUnavailable] == 0 {
		t.Fatalf("expected calibration unavailable without host ready, got %+v", resNoReady)
	}

	// With hostReadyNS, calibration establishes +200ms offset and persists.
	res := refreshJailTraceSources(claim, traceID, hostReady)
	if !res.Updated {
		t.Fatalf("expected calibrated refresh, got %+v", res)
	}
	state1, _ := loadAndRecoverIngestionState(claim)
	if len(state1.Spans) != 1 || state1.Spans[0].EndNS != hostReady {
		t.Fatalf("expected calibrated EndNS=%d, got %+v", hostReady, state1.Spans)
	}

	// Subsequent reread with a different hostReadyNS does NOT recompute calibration.
	appendWorkspaceJailSource(t, srcPath, fmt.Sprintf(`{"t":%d,"k":"mark","name":"after","pid":1}`+"\n", jailBootDone+int64(10*time.Millisecond)))
	res2 := refreshJailTraceSources(claim, traceID, hostReady+int64(5*time.Second))
	if !res2.Updated {
		t.Fatalf("expected second calibrated refresh, got %+v", res2)
	}
	state2, _ := loadAndRecoverIngestionState(claim)
	wantMark := jailBootDone + int64(10*time.Millisecond) + int64(200*time.Millisecond)
	if len(state2.Marks) != 1 || state2.Marks[0].TimeNS != wantMark {
		t.Fatalf("calibration was recomputed: got %d, want %d", state2.Marks[0].TimeNS, wantMark)
	}

	// Verify jail.jsonl contains alignment note and parses via tracefile.
	jailBytes, err := claim.Read(tracefile.JailFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(jailBytes), `"clock.calibrated"`) {
		t.Fatalf("expected clock.calibrated note in jail.jsonl:\n%s", jailBytes)
	}
	var parsed map[string]any
	firstLine := strings.SplitN(string(jailBytes), "\n", 2)[0]
	if err := json.Unmarshal([]byte(firstLine), &parsed); err != nil || parsed["parent"] != parentID {
		t.Fatalf("expected frozen parent %q on lane line, got %s", parentID, firstLine)
	}
}

func TestJailSourceConfinedOpeningRejectsSymlinksAndNonRegularTargets(t *testing.T) {
	_, claim, traceID, base := newTestTraceClaim(t)
	ws := makeTestWorkspace(t, base, "ws")
	src, _ := registerJailTraceSource(claim, traceID, ws, "podman-self", "podman", "home", true, "1111111111111111", nil)

	// Leaf is a directory (non-regular).
	leafPath := filepath.Join(ws, ".yolo", filepath.FromSlash(src.SourceRel))
	if err := os.MkdirAll(leafPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if res := refreshJailTraceSources(claim, traceID, 0); res.Updated || res.Diagnostics[diagSourceUnsafe] == 0 {
		t.Fatalf("expected %s for directory leaf, got %+v", diagSourceUnsafe, res)
	}
	_ = os.RemoveAll(leafPath)

	// Symlink at leaf.
	target := filepath.Join(base, "host-secret")
	if err := os.WriteFile(target, []byte(`{"t":1700000001000000000,"k":"mark","name":"x","pid":1}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(leafPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, leafPath); err != nil {
		t.Fatal(err)
	}
	if res := refreshJailTraceSources(claim, traceID, 0); res.Updated || res.Diagnostics[diagSourceUnsafe] == 0 {
		t.Fatalf("expected %s for symlink leaf, got %+v", diagSourceUnsafe, res)
	}

	// Confined cleanup refuses to follow symlink or delete replacement target.
	if diag := cleanupConfinedJailSource(ws, src.SourceRel, &jailSourceIngestion{Established: true, Dev: 1, Ino: 1}); diag != diagSourceUnsafe {
		t.Fatalf("cleanup on symlink should return %q, got %q", diagSourceUnsafe, diag)
	}
	if _, err := os.Stat(target); err != nil {
		t.Fatalf("cleanup deleted symlink target: %v", err)
	}

	// Symlink at intermediate component (local/state).
	_ = os.Remove(leafPath)
	stateDir := filepath.Join(ws, ".yolo", "local", "state")
	_ = os.RemoveAll(stateDir)
	linkTargetDir := filepath.Join(base, "elsewhere")
	_ = os.MkdirAll(filepath.Join(linkTargetDir, "yolo-jail-traces"), 0o755)
	if err := os.Symlink(linkTargetDir, stateDir); err != nil {
		t.Fatal(err)
	}
	if res := refreshJailTraceSources(claim, traceID, 0); res.Updated || res.Diagnostics[diagSourceUnsafe] == 0 {
		t.Fatalf("expected %s for intermediate symlink, got %+v", diagSourceUnsafe, res)
	}
}
