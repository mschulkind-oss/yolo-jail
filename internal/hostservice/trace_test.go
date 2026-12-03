package hostservice

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/jailtrace"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/perf"
	"github.com/mschulkind-oss/yolo-jail/internal/testtmp"
)

func setupStartupTraceFixture(t *testing.T) (string, perf.Context) {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(home, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	for _, parent := range []string{filepath.Dir(paths.TracesDir()), filepath.Dir(paths.TraceSourcesDir())} {
		if err := os.MkdirAll(parent, 0o700); err != nil {
			t.Fatal(err)
		}
	}

	store, err := perf.OpenTraceStore(paths.TracesDir(), paths.TraceSourcesDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	traceID := fmt.Sprintf("%032x", 0x42)
	claim, err := store.Mint(perf.TraceMetadata{
		Trace:     traceID,
		Kind:      "launch",
		Start:     time.Now().UnixNano(),
		Workspace: "ab12",
		Version:   "test",
		Commit:    "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = claim.Close() })

	ctx, ok := perf.ParseContext(fmt.Sprintf("00-%s-%016x-01", traceID, 0x99))
	if !ok {
		t.Fatal("failed to construct parent trace context")
	}
	return filepath.Join(paths.TracesDir(), traceID), ctx
}

func readServiceLaneBytes(t *testing.T, traceDir, prefix string) string {
	t.Helper()
	entries, err := os.ReadDir(traceDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), prefix) && strings.HasSuffix(e.Name(), ".jsonl") {
			data, err := os.ReadFile(filepath.Join(traceDir, e.Name()))
			if err != nil {
				t.Fatal(err)
			}
			return string(data)
		}
	}
	return ""
}

func TestStartStartupTraceJoinsParentAndEndsAtServeUnixReadiness(t *testing.T) {
	traceDir, parentCtx := setupStartupTraceFixture(t)
	t.Setenv(jailtrace.Env, parentCtx.String())

	cleanup := StartStartupTrace("demo-svc")
	defer cleanup()

	sockDir, err := os.MkdirTemp(testtmp.ShortDir(), "hstrace-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
	sockPath := filepath.Join(sockDir, "demo.sock")
	stop := make(chan struct{})
	served := make(chan error, 1)
	go func() {
		served <- ServeUnix(func(s *Session) {}, sockPath, stop)
	}()

	// Event-driven readiness wait: dial the socket until ServeUnix binds and listens.
	deadline := time.Now().Add(5 * time.Second)
	for {
		conn, err := net.DialTimeout("unix", sockPath, 100*time.Millisecond)
		if err == nil {
			_ = conn.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("ServeUnix never accepted on %s", sockPath)
		}
		time.Sleep(5 * time.Millisecond)
	}
	close(stop)
	if err := <-served; err != nil {
		t.Fatalf("ServeUnix returned error: %v", err)
	}

	raw := readServiceLaneBytes(t, traceDir, "host_service_demo_svc-")
	if raw == "" {
		t.Fatalf("expected host_service_demo_svc lane file in %s", traceDir)
	}
	if !strings.Contains(raw, `"service.startup"`) || !strings.Contains(raw, `"demo-svc"`) {
		t.Fatalf("lane missing service.startup span or service attr:\n%s", raw)
	}
	if !strings.Contains(raw, `"end"`) {
		t.Fatalf("expected service.startup span to be ended on readiness:\n%s", raw)
	}
}

func TestStartStartupTraceEarlyFailureRecordsPartialSpan(t *testing.T) {
	traceDir, parentCtx := setupStartupTraceFixture(t)
	t.Setenv(jailtrace.Env, parentCtx.String())

	cleanup := StartStartupTrace("fail-svc")
	// Simulate daemon exiting before MarkStartupTraceReady is ever reached.
	cleanup()

	raw := readServiceLaneBytes(t, traceDir, "host_service_fail_svc-")
	if raw == "" {
		t.Fatalf("expected host_service_fail_svc lane file on failed startup in %s", traceDir)
	}
	if !strings.Contains(raw, `"service.startup"`) || !strings.Contains(raw, `"end"`) {
		t.Fatalf("expected closed service.startup span on early exit:\n%s", raw)
	}
}

func TestStartStartupTraceAbsentOrInvalidEnvWritesNothing(t *testing.T) {
	traceDir, _ := setupStartupTraceFixture(t)
	for _, val := range []string{"", "not-a-traceparent"} {
		t.Setenv(jailtrace.Env, val)
		cleanup := StartStartupTrace("noop-svc")
		cleanup()
	}
	if raw := readServiceLaneBytes(t, traceDir, "host_service_noop_svc-"); raw != "" {
		t.Fatalf("expected no lane when env absent/invalid, got:\n%s", raw)
	}
}
