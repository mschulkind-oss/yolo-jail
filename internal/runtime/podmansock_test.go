package runtime

import (
	"context"
	"net"
	"net/http"
	"os"
	"path/filepath"
	goruntime "runtime"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/testtmp"
)

func TestDefaultPodmanSocketPath(t *testing.T) {
	if goruntime.GOOS != "linux" {
		t.Skip("Linux-only default socket path")
	}
	env := func(m map[string]string) func(string) string {
		return func(k string) string { return m[k] }
	}
	if got := DefaultPodmanSocketPath(env(map[string]string{})); got != "" {
		t.Fatalf("empty XDG_RUNTIME_DIR: got %q, want empty", got)
	}
	if got := DefaultPodmanSocketPath(env(map[string]string{
		"XDG_RUNTIME_DIR": "/run/user/1000",
		"CONTAINER_HOST":  "unix:///custom.sock",
	})); got != "" {
		t.Fatalf("CONTAINER_HOST set: got %q, want empty", got)
	}
	if got := DefaultPodmanSocketPath(env(map[string]string{
		"XDG_RUNTIME_DIR":      "/run/user/1000",
		"CONTAINER_CONNECTION": "remote",
	})); got != "" {
		t.Fatalf("CONTAINER_CONNECTION set: got %q, want empty", got)
	}
	want := filepath.Join("/run/user/1000", "podman", "podman.sock")
	if got := DefaultPodmanSocketPath(env(map[string]string{
		"XDG_RUNTIME_DIR": "/run/user/1000",
	})); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func startTestPodmanSocket(t *testing.T, handler http.Handler) string {
	t.Helper()
	dir, err := os.MkdirTemp(testtmp.ShortDir(), "psock-*")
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

func TestPodmanSocketClientPingAndInfo(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/_ping", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("OK"))
	})
	mux.HandleFunc("/v5.0.0/libpod/info", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"host":{"cgroupManager":"systemd"}}`))
	})
	sock := startTestPodmanSocket(t, mux)
	client := NewPodmanSocketClient(sock)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	if err := client.Ping(ctx); err != nil {
		t.Fatalf("Ping failed: %v", err)
	}
	info, err := client.InfoJSON(ctx)
	if err != nil {
		t.Fatalf("InfoJSON failed: %v", err)
	}
	if info != `{"host":{"cgroupManager":"systemd"}}` {
		t.Fatalf("unexpected InfoJSON: %q", info)
	}

	missDir, err := os.MkdirTemp(testtmp.ShortDir(), "miss-*")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(missDir) })
	missing := NewPodmanSocketClient(filepath.Join(missDir, "nope.sock"))
	if err := missing.Ping(ctx); err == nil {
		t.Fatal("expected Ping on missing socket to fail")
	}
}

func TestPodmanSocketClientInspectAndRunningID(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/v5.0.0/libpod/containers/running-jail/json", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{
			"Id":"abc123def",
			"State":{"Running":true},
			"Config":{"Env":["PATH=/bin","YOLO_JAIL=1"]},
			"Mounts":[{"Source":"/host/a","Destination":"/ctx/a"}]
		}`))
	})
	mux.HandleFunc("/v5.0.0/libpod/containers/stopped-jail/json", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"Id":"deadbeef","State":{"Running":false},"Config":{"Env":[]},"Mounts":[]}`))
	})
	mux.HandleFunc("/v5.0.0/libpod/containers/bad-jail/json", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"Id":"bad"}`))
	})
	mux.HandleFunc("/v5.0.0/libpod/containers/missing-jail/json", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"cause":"no such container","message":"no container with name or ID \"missing-jail\" found: no such container","response":404}`))
	})
	mux.HandleFunc("/v5.0.0/libpod/containers/route-404/json", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte("404 page not found\n"))
	})
	sock := startTestPodmanSocket(t, mux)
	client := NewPodmanSocketClient(sock)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	ins, err := client.InspectContainer(ctx, "running-jail")
	if err != nil {
		t.Fatalf("InspectContainer(running-jail): %v", err)
	}
	if !ins.Exists || !ins.Running || ins.ID != "abc123def" || !ins.EnvKnown || len(ins.EnvLines) != 2 || !ins.MountsKnown {
		t.Fatalf("unexpected running inspect: %+v", ins)
	}

	cid, err := client.RunningContainerID(ctx, "running-jail")
	if err != nil || cid != "abc123def" {
		t.Fatalf("RunningContainerID(running-jail) = %q, %v", cid, err)
	}
	cid, err = client.RunningContainerID(ctx, "stopped-jail")
	if err != nil || cid != "" {
		t.Fatalf("RunningContainerID(stopped-jail) = %q, %v", cid, err)
	}
	cid, err = client.RunningContainerID(ctx, "missing-jail")
	if err != nil || cid != "" {
		t.Fatalf("RunningContainerID(missing-jail) = %q, %v", cid, err)
	}
	if _, err := client.InspectContainer(ctx, "bad-jail"); err == nil {
		t.Fatal("expected error for malformed inspect without State.Running")
	}
	if _, err := client.InspectContainer(ctx, "route-404"); err == nil {
		t.Fatal("expected error for plain-text 404 page not found")
	}
	if _, err := client.RunningContainerID(ctx, "route-404"); err == nil {
		t.Fatal("expected RunningContainerID error for plain-text 404 page not found")
	}
}
