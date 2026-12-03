package hostservice

import (
	"os"
	"sync"

	"github.com/mschulkind-oss/yolo-jail/internal/jailtrace"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/perf"
)

var (
	startupTraceMu     sync.Mutex
	startupTraceFinish func(ready bool)
)

// StartStartupTrace joins the parent launch's trace when the launcher handed a
// valid W3C traceparent in YOLO_TRACEPARENT (u8b, startup-tracing.md §5.6). It
// records one `service.startup` span in the service's own lane, ending when
// MarkStartupTraceReady is called at listener bind or when the returned cleanup
// runs on early exit/failure. When YOLO_TRACEPARENT is absent or invalid, or
// trace store admission declines, it returns a no-op cleanup without minting a
// trace or affecting service behavior.
func StartStartupTrace(serviceName string) func() {
	raw := os.Getenv(jailtrace.Env)
	if raw == "" {
		return func() {}
	}
	ctx, ok := perf.ParseContext(raw)
	if !ok {
		return func() {}
	}
	store, err := perf.OpenTraceStore(paths.TracesDir(), paths.TraceSourcesDir())
	if err != nil {
		return func() {}
	}
	claim, err := store.Join(ctx.Trace.String())
	if err != nil {
		_ = store.Close()
		return func() {}
	}
	role := "host-service-" + serviceName
	tr := ctx.Join()
	sink, writer, err := perf.AdmittedTraceSink(claim, role, tr, nil)
	if err != nil {
		_ = claim.Close()
		_ = store.Close()
		return func() {}
	}
	var sinkMu sync.Mutex
	safeSink := func(e perf.Event) {
		sinkMu.Lock()
		defer sinkMu.Unlock()
		sink(e)
	}
	col := perf.NewTraced(nil, tr, safeSink)
	sp := col.SpanWith("service.startup", perf.Attr{Key: "service", Value: serviceName})

	var once sync.Once
	finish := func(ready bool) {
		once.Do(func() {
			sp.End()
			_ = writer.Close()
			_ = claim.Close()
			_ = store.Close()
		})
	}

	startupTraceMu.Lock()
	startupTraceFinish = finish
	startupTraceMu.Unlock()

	return func() {
		startupTraceMu.Lock()
		startupTraceFinish = nil
		startupTraceMu.Unlock()
		finish(false)
	}
}

// MarkStartupTraceReady ends the active service.startup span at the moment the
// daemon's listener is bound and ready to accept connections. Safe to call when
// no startup trace is active.
func MarkStartupTraceReady() {
	startupTraceMu.Lock()
	fn := startupTraceFinish
	startupTraceFinish = nil
	startupTraceMu.Unlock()
	if fn != nil {
		fn(true)
	}
}
