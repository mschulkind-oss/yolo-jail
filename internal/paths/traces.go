package paths

import (
	"os"
	"path/filepath"
)

// TraceStoreDirEnv overrides the root directory for the host trace store when set.
// Traces live under $YOLO_TRACE_STORE_DIR/traces and host-private source bookkeeping
// under $YOLO_TRACE_STORE_DIR/trace-sources. Used by test harnesses to isolate traces
// from the machine's ~/.local/share/yolo-jail even when HOME or .local/share/yolo-jail
// is shared with or symlinked to the host.
const TraceStoreDirEnv = "YOLO_TRACE_STORE_DIR"

// TracesDir is the machine-wide host trace root, not a workspace's guest-writable logs.
// Naming it does not create storage or select a recording gate.
func TracesDir() string {
	if dir := os.Getenv(TraceStoreDirEnv); dir != "" {
		return filepath.Join(dir, "traces")
	}
	return filepath.Join(LogsDir(), "traces")
}

// TraceSourcesDir names host-private trace source bookkeeping outside logs and retired service state.
// Naming the root performs no I/O; recording code establishes it only when tracing is enabled.
func TraceSourcesDir() string {
	if dir := os.Getenv(TraceStoreDirEnv); dir != "" {
		return filepath.Join(dir, "trace-sources")
	}
	return filepath.Join(GlobalStorage(), "trace-sources")
}
