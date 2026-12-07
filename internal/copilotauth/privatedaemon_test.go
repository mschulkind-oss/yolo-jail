package copilotauth

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/helperpin"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/testtmp"
)

func TestStartPrivateStartsCopilotBrokerAndStopsCleanly(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, "data"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("GO_TEST_COPILOT_DAEMON", "1")

	shortDir, err := os.MkdirTemp(testtmp.ShortDir(), "copilot-priv-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(shortDir) })
	origDir := paths.HostSingletonDir
	paths.HostSingletonDir = shortDir
	t.Cleanup(func() { paths.HostSingletonDir = origDir })

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	statePath := filepath.Join(t.TempDir(), "state", StateFileName)
	sock, stop, err := startPrivate(os.Stderr, func() (string, error) { return exe, nil }, "test-jail", statePath)
	if err != nil {
		t.Fatalf("startPrivate: %v", err)
	}
	defer stop()

	client := &http.Client{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, "unix", sock)
			},
		},
		Timeout: 2 * time.Second,
	}
	defer client.CloseIdleConnections()
	resp, err := client.Get("http://unix/v1/status")
	if err != nil {
		t.Fatalf("GET /v1/status on private socket: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /v1/status status = %d, want 200", resp.StatusCode)
	}
	var status StatusResponse
	if err := json.NewDecoder(resp.Body).Decode(&status); err != nil {
		t.Fatalf("decode status: %v", err)
	}
	if status.LoggedIn {
		t.Fatalf("expected unauthenticated status, got %+v", status)
	}
	stop()
	stop() // idempotent
}

func TestStartPrivateRequiresPinnedYolo(t *testing.T) {
	_, _, err := StartPrivate(os.Stderr, nil, "")
	if err == nil {
		t.Fatal("expected error when HelperPin is nil")
	}
	_, _, err = StartPrivate(os.Stderr, func() (*helperpin.Pin, error) { return nil, nil }, "")
	if err == nil {
		t.Fatal("expected error when HelperPin returns nil")
	}
}
