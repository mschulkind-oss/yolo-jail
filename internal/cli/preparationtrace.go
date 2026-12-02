package cli

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/config"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/perf"
	"github.com/mschulkind-oss/yolo-jail/internal/version"
)

// preparationTimingRecording reports whether background preparation acts record traces.
// Recording stays off by default and follows the existing user-scope `perf_logging` and
// invocation timing env gates.
var preparationTimingRecording = func() bool {
	return config.PerfLoggingEnabled() || os.Getenv(paths.TimingEnv) != "" || os.Getenv(paths.VerboseEnv) != ""
}

// startPreparationTrace mints an independent `preparation` trace for an act that this process
// owns (never a child of any launch, even if YOLO_TRACEPARENT is set in the environment).
// When recording is off or trace-store admission declines, it returns a no-op finisher.
func startPreparationTrace(key, lane string, warn func(string)) (*perf.Log, func()) {
	if !preparationTimingRecording() {
		return nil, func() {}
	}
	var warned atomic.Bool
	warnOnce := func(msg string) {
		if warn == nil || !warned.CompareAndSwap(false, true) {
			return
		}
		warn(msg)
	}
	log := perf.New(time.Now)
	_ = os.MkdirAll(filepath.Dir(paths.TracesDir()), 0o700)
	_ = os.MkdirAll(filepath.Dir(paths.TraceSourcesDir()), 0o700)
	store, err := perf.OpenTraceStore(paths.TracesDir(), paths.TraceSourcesDir())
	if err != nil {
		warnOnce(err.Error())
		return log, func() {}
	}
	tr := perf.MintTrace()
	claim, err := store.Mint(perf.TraceMetadata{
		Trace:   tr.ID.String(),
		Kind:    "preparation",
		Start:   log.StartTime().UnixNano(),
		Version: validPreparationMetaToken(version.Baked()),
		Commit:  validPreparationMetaToken(version.GitCommit),
	})
	if err != nil {
		_ = store.Close()
		warnOnce(err.Error())
		return log, func() {}
	}
	sink, writer, err := perf.AdmittedTraceSink(claim, lane, tr, warnOnce)
	if err != nil {
		_ = claim.Close()
		_ = store.Close()
		warnOnce(err.Error())
		return log, func() {}
	}
	if !log.InstallIndependentTrace(tr, serializedPreparationSink(sink)) {
		_ = writer.Close()
		_ = claim.Close()
		_ = store.Close()
		return log, func() {}
	}
	root := log.IndependentRoot("preparation")
	if root == nil {
		_ = writer.Close()
		_ = claim.Close()
		_ = store.Close()
		return log, func() {}
	}
	var act *perf.Span
	if key != "" {
		act = root.Child("preparation.act", perf.Attr{Key: "key", Value: key})
	}
	var once sync.Once
	finish := func() {
		once.Do(func() {
			if act != nil {
				act.End()
			}
			root.End()
			closePreparationTraceResources(writer, claim, store)
		})
	}
	return log, finish
}

func serializedPreparationSink(sink perf.Sink) perf.Sink {
	var mu sync.Mutex
	return func(e perf.Event) {
		mu.Lock()
		defer mu.Unlock()
		sink(e)
	}
}

func closePreparationTraceResources(writer io.Closer, claim *perf.TraceClaim, store *perf.TraceStore) {
	if writer != nil {
		_ = writer.Close()
	}
	if claim != nil {
		_ = claim.Close()
	}
	if store != nil {
		_ = store.Close()
	}
}

func validPreparationMetaToken(v string) string {
	if len(v) > 64 || strings.IndexFunc(v, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("._-+", r))
	}) >= 0 {
		return ""
	}
	return v
}
