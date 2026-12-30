package run

import (
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/testtmp"
)

func startRunTestPodmanSocket(t *testing.T, handler http.Handler) string {
	t.Helper()
	dir, err := os.MkdirTemp(testtmp.ShortDir(), "runpsock-*")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sockPath := filepath.Join(dir, "podman.sock")
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("listen unix %s: %v", sockPath, err)
	}
	srv := &http.Server{Handler: handler}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() {
		_ = srv.Close()
		_ = ln.Close()
	})
	return sockPath
}

func TestPodmanSocketFastPathInRunHelpers(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/libpod/containers/yolo-live/json", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{
			"Id":"cid-live-123",
			"State":{"Running":true},
			"Config":{"Env":["YOLO_JAIL=1","FOO=bar"]},
			"Mounts":[{"Source":"/host/a","Destination":"/ctx/a"}]
		}`))
	})
	mux.HandleFunc("/libpod/containers/yolo-absent/json", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	})
	sock := startRunTestPodmanSocket(t, mux)

	execCalls := 0
	opts := Options{
		PodmanSocket: sock,
		Getenv:       func(string) string { return "" },
		Exec: func(argv []string, dir string, env []string, timeout time.Duration) ExecResult {
			execCalls++
			return ExecResult{Ran: true, RC: 1}
		},
	}

	running, envLines, answered := opts.inspectPodmanForApply("yolo-live")
	if !answered || !running || len(envLines) != 2 {
		t.Fatalf("inspectPodmanForApply(live) = (%v, %v, %v), want running+answered", running, envLines, answered)
	}
	running, _, answered = opts.inspectPodmanForApply("yolo-absent")
	if !answered || running {
		t.Fatalf("inspectPodmanForApply(absent) = (%v, %v), want not running + answered", running, answered)
	}

	cid, known := opts.probeRunningContainer("yolo-live", "podman", 2*time.Second)
	if !known || cid != "cid-live-123" {
		t.Fatalf("probeRunningContainer(live) = (%q, %v)", cid, known)
	}
	cid, known = opts.probeRunningContainer("yolo-absent", "podman", 2*time.Second)
	if !known || cid != "" {
		t.Fatalf("probeRunningContainer(absent) = (%q, %v)", cid, known)
	}

	env, mountsJSON, mountsKnown, envKnown := opts.inspectContainerEnvAndMounts("podman", "yolo-live")
	if !envKnown || len(env) != 2 || !mountsKnown || mountsJSON == "" {
		t.Fatalf("inspectContainerEnvAndMounts = (envKnown=%v len=%d mountsKnown=%v)", envKnown, len(env), mountsKnown)
	}
	if execCalls != 0 {
		t.Fatalf("expected 0 CLI Exec calls when podman.socket answered, got %d", execCalls)
	}

	// Missing socket falls back cleanly to o.Exec.
	missDir, err := os.MkdirTemp(testtmp.ShortDir(), "miss-*")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(missDir) })
	opts.PodmanSocket = filepath.Join(missDir, "nope.sock")
	opts.Exec = func(argv []string, dir string, env []string, timeout time.Duration) ExecResult {
		execCalls++
		return ExecResult{Ran: true, RC: 0, Stdout: "fallback-cid\n"}
	}
	cid, known = opts.probeRunningContainer("yolo-live", "podman", 2*time.Second)
	if !known || cid != "fallback-cid" || execCalls != 1 {
		t.Fatalf("fallback probeRunningContainer = (%q, %v, execCalls=%d)", cid, known, execCalls)
	}
}
