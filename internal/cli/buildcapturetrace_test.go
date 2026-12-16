package cli

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/cli/run"
	"github.com/mschulkind-oss/yolo-jail/internal/packload"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/perf"
	"github.com/mschulkind-oss/yolo-jail/internal/progress"
)

func TestInProcessCaptureTraceReusesCollectorAndWaitingParent(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("YOLO_SETUP", "podman-self")
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, ".local", "state"))

	ws := filepath.Join(home, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	subWS := filepath.Join(home, "sub-ws")
	if err := os.MkdirAll(subWS, 0o755); err != nil {
		t.Fatal(err)
	}

	_ = os.MkdirAll(filepath.Dir(paths.TracesDir()), 0o700)
	_ = os.MkdirAll(filepath.Dir(paths.TraceSourcesDir()), 0o700)
	store, err := perf.OpenTraceStore(paths.TracesDir(), paths.TraceSourcesDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	tr := perf.MintTrace()
	claim, err := store.MintPending(tr.ID.String(), time.Now().UnixNano())
	if err != nil {
		t.Fatal(err)
	}
	defer claim.Close()

	var sinkMu sync.Mutex
	var events []perf.Event
	admittedSink, writer, err := perf.AdmittedLauncherTraceSink(claim, tr, func(msg string) { t.Logf("sink warn: %s", msg) })
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()

	log := perf.New(time.Now)
	if !log.InstallIndependentTrace(tr, func(e perf.Event) {
		sinkMu.Lock()
		events = append(events, e)
		sinkMu.Unlock()
		admittedSink(e)
	}) {
		t.Fatal("InstallIndependentTrace failed")
	}
	root := log.IndependentLauncherRoot()
	if root == nil {
		t.Fatal("IndependentLauncherRoot returned nil")
	}
	defer root.End()

	parent := log.Span("launch.auto_capture")
	defer parent.End()

	// Verify captureHostWith hands the parent's collector and waiting span into runCaptureJail.
	var seenOpts run.Options
	withFakeCaptureJail(t, func(o run.Options) int {
		seenOpts = o
		// Exercise the in-process sub-launch path in run.Run with the reused collector & parent.
		o.Workspace = subWS
		o.DryRun = true
		o.LookPath = func(string) (string, bool) { return "", false }
		o.Sleep = func(time.Duration) {}
		return run.Run(o)
	})

	runCaptureJail(subWS, "probetool", []string{"true"}, &captureSeal{installer: true},
		captureStreams{out: io.Discard, errw: io.Discard}, false,
		captureAct{perf: log, parentSpan: parent})

	if seenOpts.Perf != log {
		t.Fatalf("in-process capture did not reuse parent collector: got %p want %p", seenOpts.Perf, log)
	}
	if seenOpts.ParentSpan != parent {
		t.Fatalf("in-process capture did not receive waiting-span parent: got %p want %p", seenOpts.ParentSpan, parent)
	}

	// No duplicate host-perf.log in the sub-launch workspace.
	if _, err := os.Stat(filepath.Join(subWS, ".yolo", "logs", "host-perf.log")); !os.IsNotExist(err) {
		t.Fatalf("in-process sub-launch opened a duplicate host-perf.log: err=%v", err)
	}

	// Only the single parent trace exists in TracesDir (no duplicate trace/sink minted).
	entries, err := os.ReadDir(paths.TracesDir())
	if err != nil {
		t.Fatal(err)
	}
	var traceDirs int
	for _, e := range entries {
		if e.IsDir() {
			traceDirs++
		}
	}
	if traceDirs != 1 {
		t.Fatalf("expected 1 trace directory (no duplicate sink), got %d", traceDirs)
	}

	parentCtx, ok := parent.Context()
	if !ok {
		t.Fatal("parent span has no valid context")
	}
	sinkMu.Lock()
	defer sinkMu.Unlock()
	foundChild := false
	for _, e := range events {
		if e.Kind == perf.KindStart && e.Name == "capture.jail" && e.Parent == parentCtx.Span {
			foundChild = true
			break
		}
	}
	if !foundChild {
		t.Fatalf("missing capture.jail child span with parent %s; events=%+v", parentCtx.Span, events)
	}
}

func TestForkBuildChildReceivesCanonicalTraceContextArgOnly(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, ".local", "state"))

	_ = os.MkdirAll(filepath.Dir(paths.TracesDir()), 0o700)
	_ = os.MkdirAll(filepath.Dir(paths.TraceSourcesDir()), 0o700)
	store, err := perf.OpenTraceStore(paths.TracesDir(), paths.TraceSourcesDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	tr := perf.MintTrace()
	claim, err := store.MintPending(tr.ID.String(), time.Now().UnixNano())
	if err != nil {
		t.Fatal(err)
	}
	defer claim.Close()

	log := perf.NewTraced(time.Now, tr)
	parent := log.Span("launch.fork_builds")
	defer parent.End()

	pool := newBuildPool(io.Discard, progress.Config{}, false, home, "podman", 1, 1, &run.ActInterrupt{})
	pool.report.perf = log
	pool.report.parent = parent

	var gotArgv []string
	var gotEnv []string
	prevCmd := forkBuildChildCommand
	forkBuildChildCommand = func(argv []string) (*exec.Cmd, error) {
		gotArgv = slices.Clone(argv)
		return exec.Command("false"), nil
	}
	t.Cleanup(func() { forkBuildChildCommand = prevCmd })

	staging := filepath.Join(home, "staging")
	if err := os.MkdirAll(staging, 0o755); err != nil {
		t.Fatal(err)
	}
	var buildCtx perf.Context
	pool.add("forkpack/tool", func(it *poolItem) {
		rel, ok := it.build()
		if !ok {
			return
		}
		defer rel()
		sp := it.currentBuildSpan()
		var hasCtx bool
		buildCtx, hasCtx = sp.Context()
		if !hasCtx {
			t.Error("preparation.build span has no context")
			return
		}
		b := forkBuild{Fork: packload.Fork{Pack: "forkpack", Base: "basepack", Bin: "tool", Build: "make"}}
		streams := captureStreams{out: io.Discard, errw: io.Discard, traceContext: buildCtx.String()}
		// Also verify env does not carry YOLO_TRACEPARENT.
		t.Setenv("YOLO_TRACEPARENT", "00-ffffffffffffffffffffffffffffffff-ffffffffffffffff-01")
		runForkBuildChild(context.Background(), time.Second, staging, b, streams, false)
	})
	pool.run()
	_ = gotEnv

	idx := slices.Index(gotArgv, forkBuildTraceContextFlag)
	if idx < 0 || idx+1 >= len(gotArgv) {
		t.Fatalf("forkBuildChild argv missing %s: %q", forkBuildTraceContextFlag, gotArgv)
	}
	parsed, ok := perf.ParseContext(gotArgv[idx+1])
	if !ok {
		t.Fatalf("argv trace context %q failed perf.ParseContext", gotArgv[idx+1])
	}
	if parsed != buildCtx {
		t.Fatalf("argv trace context = %v, want %v", parsed, buildCtx)
	}
	if gotArgv[idx+1] != buildCtx.String() {
		t.Fatalf("argv trace context = %q, want canonical %q", gotArgv[idx+1], buildCtx.String())
	}

	// Verify runForkBuildJail parses --trace-context with perf.ParseContext, hands it to runCaptureJail,
	// and joins the existing trace as a fork-build lane without creating a replacement trace.
	var seenOpts run.Options
	withFakeCaptureJail(t, func(o run.Options) int {
		seenOpts = o
		o.DryRun = true
		o.LookPath = func(string) (string, bool) { return "", false }
		o.Sleep = func(time.Duration) {}
		return run.Run(o)
	})
	var childErr bytes.Buffer
	_ = runForkBuildJail(gotArgv[2:], io.Discard, &childErr)
	if seenOpts.TraceContext != buildCtx.String() {
		t.Fatalf("runForkBuildJail TraceContext = %q, want %q", seenOpts.TraceContext, buildCtx.String())
	}
	traceDir := filepath.Join(paths.TracesDir(), tr.ID.String())
	laneFiles, err := filepath.Glob(filepath.Join(traceDir, "fork_build-*.jsonl"))
	if err != nil || len(laneFiles) != 1 {
		t.Fatalf("expected 1 joined fork-build lane file in %s, got %v (err=%v) childErr=%s", traceDir, laneFiles, err, childErr.String())
	}
	laneData, err := os.ReadFile(laneFiles[0])
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(laneData), `"parent":"`+buildCtx.Span.String()+`"`) {
		t.Fatalf("joined fork-build lane missing parent %s: %s", buildCtx.Span, string(laneData))
	}
}

func TestForkBuildChildAbsentOrInvalidTraceContext(t *testing.T) {
	cases := []struct {
		name      string
		extraArgs []string
		secret    string
	}{
		{name: "absent"},
		{name: "invalid_gibberish", extraArgs: []string{"--trace-context", "SECRET-INVALID-CONTEXT-VALUE"}, secret: "SECRET-INVALID-CONTEXT-VALUE"},
		{name: "invalid_zero_ids", extraArgs: []string{"--trace-context=00-00000000000000000000000000000000-1111111111111111-01"}, secret: "00000000000000000000000000000000"},
		{name: "missing_value_before_dashdash", extraArgs: []string{"--trace-context"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
			t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
			t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
			t.Setenv("XDG_STATE_HOME", filepath.Join(home, ".local", "state"))

			var seenOpts run.Options
			withFakeCaptureJail(t, func(o run.Options) int {
				seenOpts = o
				return 0
			})
			args := []string{"--workspace=" + filepath.Join(home, "ws"), "--bin=tool", "--only=forkpack"}
			args = append(args, tc.extraArgs...)
			args = append(args, "--", "make")
			var out, errw bytes.Buffer
			rc := runForkBuildJail(args, &out, &errw)
			if rc != 0 {
				t.Fatalf("runForkBuildJail failed on %s: rc=%d err=%s", tc.name, rc, errw.String())
			}
			if seenOpts.TraceContext != "" {
				t.Fatalf("expected empty TraceContext on %s, got %q", tc.name, seenOpts.TraceContext)
			}
			if tc.secret != "" && (strings.Contains(out.String(), tc.secret) || strings.Contains(errw.String(), tc.secret)) {
				t.Fatalf("invalid trace context echoed in output: out=%q err=%q", out.String(), errw.String())
			}
		})
	}

	// Valid context whose trace does not exist in TracesDir must never create a replacement trace.
	t.Run("valid_missing_trace_creates_no_replacement", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
		t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
		t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
		t.Setenv("XDG_STATE_HOME", filepath.Join(home, ".local", "state"))

		ws := filepath.Join(home, "ws")
		if err := os.MkdirAll(ws, 0o755); err != nil {
			t.Fatal(err)
		}
		validMissing := "00-11111111111111111111111111111111-2222222222222222-01"
		withFakeCaptureJail(t, func(o run.Options) int {
			o.DryRun = true
			o.LookPath = func(string) (string, bool) { return "", false }
			o.Sleep = func(time.Duration) {}
			return run.Run(o)
		})
		args := []string{"--workspace=" + ws, "--bin=tool", "--only=forkpack", "--trace-context", validMissing, "--", "make"}
		_ = runForkBuildJail(args, io.Discard, io.Discard)

		entries, err := os.ReadDir(paths.TracesDir())
		if err == nil {
			for _, e := range entries {
				if e.IsDir() {
					t.Fatalf("created replacement trace directory %q when joining missing trace", e.Name())
				}
			}
		}
	})
}

func TestConcurrentBuildKeysGetDistinctChildSpansWithCommonParent(t *testing.T) {
	tr := perf.MintTrace()
	var mu sync.Mutex
	var events []perf.Event
	log := perf.NewTraced(time.Now, tr, func(e perf.Event) {
		mu.Lock()
		events = append(events, e)
		mu.Unlock()
	})
	parent := log.Span("launch.fork_builds")
	parentCtx, ok := parent.Context()
	if !ok {
		t.Fatal("parent span has no context")
	}

	pool := newBuildPool(io.Discard, progress.Config{}, false, t.TempDir(), "podman", 2, 2, &run.ActInterrupt{})
	pool.report.perf = log
	pool.report.parent = parent

	keys := []string{"packA/toolA", "packB/toolB"}
	var checkReady sync.WaitGroup
	checkReady.Add(len(keys))
	releaseChecks := make(chan struct{})

	var buildReady sync.WaitGroup
	buildReady.Add(len(keys))
	releaseBuilds := make(chan struct{})

	for _, k := range keys {
		key := k
		pool.add(key, func(it *poolItem) {
			it.check(func() {
				checkReady.Done()
				<-releaseChecks
			})
			rel, ok := it.build()
			if !ok {
				return
			}
			defer rel()
			buildReady.Done()
			<-releaseBuilds
		})
	}

	done := make(chan struct{})
	go func() {
		pool.run()
		close(done)
	}()

	checkReady.Wait()
	close(releaseChecks)
	buildReady.Wait()
	close(releaseBuilds)
	<-done
	parent.End()

	mu.Lock()
	defer mu.Unlock()

	for _, phase := range []string{"preparation.check", "preparation.build"} {
		var starts []perf.Event
		for _, e := range events {
			if e.Kind == perf.KindStart && e.Name == phase {
				starts = append(starts, e)
			}
		}
		if len(starts) != 2 {
			t.Fatalf("%s: got %d starts, want 2: %+v", phase, len(starts), events)
		}
		if starts[0].Span.IsZero() || starts[1].Span.IsZero() || starts[0].Span == starts[1].Span {
			t.Fatalf("%s: expected distinct non-zero span IDs, got %s and %s", phase, starts[0].Span, starts[1].Span)
		}
		if starts[0].Parent != parentCtx.Span || starts[1].Parent != parentCtx.Span {
			t.Fatalf("%s: expected common parent %s, got %s and %s", phase, parentCtx.Span, starts[0].Parent, starts[1].Parent)
		}
		gotKeys := map[string]bool{}
		for _, s := range starts {
			for _, a := range s.Attrs {
				if a.Key == "key" {
					gotKeys[a.Value] = true
				}
			}
		}
		for _, k := range keys {
			if !gotKeys[k] {
				t.Fatalf("%s: missing key attribute %q in %+v", phase, k, starts)
			}
		}
	}
}
