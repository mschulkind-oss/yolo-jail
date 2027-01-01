package journald

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/hostservice"
	"github.com/mschulkind-oss/yolo-jail/internal/jailtrace"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/perf"
	"github.com/mschulkind-oss/yolo-jail/internal/testtmp"
)

// TestJournalBindClosesServiceStartupAtListenerBind pins that the journal daemon's service.startup
// span ends when its listener is bound, not only when the startup trace is cleaned up on exit.
// The daemon's cleanup is still deferred while the lane is read, so an open span at that point
// means MarkStartupTraceReady did not run on the bind path. Removing that call from
// serveUnixConns leaves the span open and fails this test.
func TestJournalBindClosesServiceStartupAtListenerBind(t *testing.T) {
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
	traceID := fmt.Sprintf("%032x", 0x53)
	claim, err := store.Mint(perf.TraceMetadata{
		Trace: traceID, Kind: "launch", Start: time.Now().UnixNano(),
		Workspace: "ab13", Version: "test", Commit: "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = claim.Close() })
	ctx, ok := perf.ParseContext(fmt.Sprintf("00-%s-%016x-01", traceID, 0x78))
	if !ok {
		t.Fatal("failed to construct parent trace context")
	}
	t.Setenv(jailtrace.Env, ctx.String())

	cleanup := hostservice.StartStartupTrace("journal")
	defer cleanup()

	sock := filepath.Join(testtmp.ShortDir(), "journal.sock")
	stop, done := make(chan struct{}), make(chan error, 1)
	go func() { done <- serveUnixConns(sock, stop, func(c net.Conn) { _ = c.Close() }) }()
	// serveUnixConns marks the startup trace ready right after its bind, before its accept loop
	// watches stop. Returning from it therefore means the bind has happened.
	close(stop)
	if err := <-done; err != nil {
		t.Fatal(err)
	}

	lane := readJournalLaneWithPrefix(t, filepath.Join(paths.TracesDir(), traceID), "host_service_journal-")
	if !strings.Contains(lane, `"k":"end","name":"service.startup"`) {
		t.Fatalf("service.startup was not closed at listener bind:\n%s", lane)
	}
}

func readJournalLaneWithPrefix(t *testing.T, dir, prefix string) string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), prefix) && strings.HasSuffix(e.Name(), ".jsonl") {
			b, err := os.ReadFile(filepath.Join(dir, e.Name()))
			if err != nil {
				t.Fatal(err)
			}
			return string(b)
		}
	}
	t.Fatalf("no %s lane in %s", prefix, dir)
	return ""
}
