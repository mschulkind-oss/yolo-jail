package telemetryd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/frameproto"
	"github.com/mschulkind-oss/yolo-jail/internal/hostservice"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholegrant"
	"github.com/mschulkind-oss/yolo-jail/internal/testtmp"
)

func writeGrantFile(t *testing.T, standing string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "settings.json")
	body := map[string]any{
		loopholegrant.ReservedKey: map[string]any{
			"pack":   LoopholeName,
			"access": AccessLine,
			"kinds": map[string]any{
				GrantSelf: map[string]any{
					"standing": standing,
				},
			},
		},
	}
	data, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func writeLaunchInputFile(t *testing.T, container, runtime string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "launch-input.json")
	data, err := json.Marshal(LaunchInput{
		Version:   LaunchInputVersion,
		Container: container,
		Runtime:   runtime,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func invokeHandler(t *testing.T, h hostservice.Handler, req map[string]any) (int, string, string) {
	t.Helper()
	dir, err := os.MkdirTemp(testtmp.ShortDir(), "td-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sockPath := filepath.Join(dir, "s.sock")

	stop := make(chan struct{})
	served := make(chan error, 1)
	go func() {
		served <- hostservice.ServeUnix(h, sockPath, stop)
	}()
	t.Cleanup(func() {
		close(stop)
		<-served
	})

	var conn net.Conn
	deadline := time.Now().Add(5 * time.Second)
	for {
		conn, err = net.Dial("unix", sockPath)
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			break
		}
		select {
		case serr := <-served:
			t.Fatalf("ServeUnix exited early: %v", serr)
		case <-time.After(5 * time.Millisecond):
		}
	}
	if err != nil {
		t.Fatalf("dial %s: %v", sockPath, err)
	}
	defer conn.Close()

	body, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	if err := frameproto.WriteRequest(conn, body); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	exitCode := -1
	for {
		f, err := frameproto.ReadFrame(conn)
		if err != nil {
			break
		}
		switch f.StreamID {
		case frameproto.StreamStdout:
			stdout.Write(f.Payload)
		case frameproto.StreamStderr:
			stderr.Write(f.Payload)
		case frameproto.StreamExit:
			rc, err := frameproto.ExitCode(f.Payload)
			if err != nil {
				t.Fatalf("bad exit frame: %v", err)
			}
			exitCode = rc
			return exitCode, stdout.String(), stderr.String()
		}
	}
	return exitCode, stdout.String(), stderr.String()
}

func TestStrictCgroupIsolationMetricsNDJSON(t *testing.T) {
	callerID := CallerIdentity{
		ContainerName: "yolo-ws-self",
		CgroupRelPath: "/user.slice/libpod-1.scope",
		CgroupID:      1001,
	}

	ndjsonPath := filepath.Join(t.TempDir(), "metrics.ndjson")
	lines := []string{
		`{"ts":"2026-12-15T05:00:00Z","cgroup_id":1001,"cgroup_path":"/user.slice/libpod-1.scope","container":"yolo-ws-self","vfs_unlink":12}`,
		`{"ts":"2026-12-15T05:00:10Z","cgroup_id":2002,"cgroup_path":"/user.slice/libpod-2.scope","container":"yolo-ws-other","vfs_unlink":999}`,
		// Prefix-similar cgroup path must NOT match:
		`{"ts":"2026-12-15T05:00:10Z","cgroup_id":10010,"cgroup_path":"/user.slice/libpod-10.scope","container":"yolo-ws-self-10","vfs_unlink":888}`,
		// Spoofed container name with another cgroup_id must NOT match (fail-closed):
		`{"ts":"2026-12-15T05:00:10Z","cgroup_id":9999,"container":"yolo-ws-self","vfs_unlink":777}`,
		// Row with no identity fields at all must NOT match:
		`{"ts":"2026-12-15T05:00:10Z","vfs_unlink":666}`,
		// Valid second snapshot matching by cgroup_path + container:
		`{"ts":"2026-12-15T05:00:20Z","cgroup_path":"/sys/fs/cgroup/user.slice/libpod-1.scope","container_name":"yolo-ws-self","vfs_rename":4}`,
	}
	if err := os.WriteFile(ndjsonPath, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	settings := writeGrantFile(t, string(loopholegrant.Granted))
	launchInput := writeLaunchInputFile(t, "yolo-ws-self", "podman")

	h := BuildHandler(Config{
		SettingsPath:    settings,
		LaunchInputPath: launchInput,
		MetricsPath:     ndjsonPath,
		Resolver: func(li LaunchInput) (CallerIdentity, error) {
			if li.Container != "yolo-ws-self" {
				t.Fatalf("resolver got unexpected container %q", li.Container)
			}
			return callerID, nil
		},
	})

	rc, out, errOut := invokeHandler(t, h, map[string]any{"op": "metrics"})
	if rc != 0 {
		t.Fatalf("metrics rc = %d, stderr = %s", rc, errOut)
	}
	var resp struct {
		Protocol   string            `json:"protocol"`
		Container  string            `json:"container"`
		CgroupPath string            `json:"cgroup_path"`
		CgroupID   uint64            `json:"cgroup_id"`
		Snapshots  []json.RawMessage `json:"snapshots"`
	}
	if err := json.Unmarshal([]byte(out), &resp); err != nil {
		t.Fatalf("unmarshal response: %v\nout=%s", err, out)
	}
	if resp.Protocol != ProtocolMetrics {
		t.Errorf("protocol = %q, want %q", resp.Protocol, ProtocolMetrics)
	}
	if len(resp.Snapshots) != 2 {
		t.Fatalf("got %d snapshots, want 2; out=%s", len(resp.Snapshots), out)
	}
	if strings.Contains(out, "yolo-ws-other") || strings.Contains(out, "999") || strings.Contains(out, "888") || strings.Contains(out, "777") || strings.Contains(out, "666") {
		t.Fatalf("response leaked non-caller cgroup rows: %s", out)
	}
}

func TestForgedCgroupArgumentsAreRejected(t *testing.T) {
	settings := writeGrantFile(t, string(loopholegrant.Granted))
	launchInput := writeLaunchInputFile(t, "yolo-ws-self", "podman")
	ndjsonPath := filepath.Join(t.TempDir(), "metrics.ndjson")
	_ = os.WriteFile(ndjsonPath, []byte(`{"cgroup_id":2002,"container":"other"}`+"\n"), 0o600)

	probeCalled := false
	h := BuildHandler(Config{
		SettingsPath:    settings,
		LaunchInputPath: launchInput,
		MetricsPath:     ndjsonPath,
		Resolver: func(LaunchInput) (CallerIdentity, error) {
			return CallerIdentity{ContainerName: "yolo-ws-self", CgroupRelPath: "/user.slice/libpod-1.scope", CgroupID: 1001}, nil
		},
		ProbeRunner: func(context.Context, string, ProbeRequest) ([]byte, error) {
			probeCalled = true
			return []byte(`{}`), nil
		},
	})

	for _, key := range []string{"cgroup", "cgroup_path", "cgroup_id", "container", "container_name", "pid"} {
		rc, out, errOut := invokeHandler(t, h, map[string]any{
			"op": "metrics",
			key:  "/user.slice/other.scope",
		})
		if rc != exitUsage {
			t.Errorf("forged key %q: rc = %d, want %d (out=%q err=%q)", key, rc, exitUsage, out, errOut)
		}
		if !strings.Contains(errOut, "forbidden") {
			t.Errorf("forged key %q: stderr = %q, want 'forbidden'", key, errOut)
		}
	}
	if probeCalled {
		t.Fatal("probe runner was called on forged request")
	}
}

func TestBoundedDeepProbeCapsAndHostCgroupBinding(t *testing.T) {
	settings := writeGrantFile(t, string(loopholegrant.Granted))
	launchInput := writeLaunchInputFile(t, "yolo-ws-self", "podman")

	fakeBinDir := t.TempDir()
	yeetPath := filepath.Join(fakeBinDir, "yeet")
	if err := os.WriteFile(yeetPath, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	scriptPath := filepath.Join(t.TempDir(), "deep_probe.js")
	if err := os.WriteFile(scriptPath, []byte("// deep probe\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	var gotReq ProbeRequest
	probeCalls := 0
	h := BuildHandler(Config{
		SettingsPath:    settings,
		LaunchInputPath: launchInput,
		YeetBin:         yeetPath,
		DeepProbeScript: scriptPath,
		Resolver: func(LaunchInput) (CallerIdentity, error) {
			return CallerIdentity{
				ContainerName: "yolo-ws-self",
				CgroupRelPath: "/user.slice/libpod-self.scope",
				CgroupID:      1001,
			}, nil
		},
		ProbeRunner: func(_ context.Context, script string, req ProbeRequest) ([]byte, error) {
			probeCalls++
			gotReq = req
			if script != scriptPath {
				t.Errorf("script = %q, want %q", script, scriptPath)
			}
			return []byte(`{"stacks":[{"sym":"vfs_unlink","count":42}]}`), nil
		},
	})

	// Exceeding caps must be refused with exit 2 and never invoke ProbeRunner.
	for _, tc := range []struct {
		name string
		req  map[string]any
	}{
		{"duration_ms too high", map[string]any{"op": "probe", "duration_ms": 10001}},
		{"duration_ms negative", map[string]any{"op": "probe", "duration_ms": -1}},
		{"freq too high", map[string]any{"op": "probe", "freq": 500}},
		{"freq negative", map[string]any{"op": "probe", "freq": -5}},
		{"top too high", map[string]any{"op": "probe", "top": 16}},
		{"top negative", map[string]any{"op": "probe", "top": -1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rc, _, errOut := invokeHandler(t, h, tc.req)
			if rc != exitUsage {
				t.Errorf("%s: rc = %d, want %d (stderr=%s)", tc.name, rc, exitUsage, errOut)
			}
			if !strings.Contains(errOut, "out of bounds") {
				t.Errorf("%s: stderr = %q, want 'out of bounds'", tc.name, errOut)
			}
		})
	}
	if probeCalls != 0 {
		t.Fatalf("probeCalls = %d after out-of-bounds tests, want 0", probeCalls)
	}

	// Valid bounded request runs with host-resolved CgroupRelPath.
	rc, out, errOut := invokeHandler(t, h, map[string]any{
		"op":          "probe",
		"duration_ms": 10000,
		"freq":        499,
		"top":         15,
	})
	if rc != 0 {
		t.Fatalf("valid probe rc = %d, stderr = %s", rc, errOut)
	}
	if probeCalls != 1 {
		t.Fatalf("probeCalls = %d, want 1", probeCalls)
	}
	if gotReq.CgroupRelPath != "/user.slice/libpod-self.scope" || gotReq.DurationMS != 10000 || gotReq.Freq != 499 || gotReq.Top != 15 {
		t.Fatalf("unexpected ProbeRequest: %+v", gotReq)
	}
	if !strings.Contains(out, `"protocol":"hurld-deep-probe/v1"`) || !strings.Contains(out, `"vfs_unlink"`) {
		t.Fatalf("unexpected probe output: %s", out)
	}
}

func TestCleanDegradedRefusalWhenHurldAbsent(t *testing.T) {
	settings := writeGrantFile(t, string(loopholegrant.Granted))
	launchInput := writeLaunchInputFile(t, "yolo-ws-self", "podman")

	h := BuildHandler(Config{
		SettingsPath:    settings,
		LaunchInputPath: launchInput,
		MetricsPath:     filepath.Join(t.TempDir(), "missing", "metrics.ndjson"),
		DeepProbeScript: filepath.Join(t.TempDir(), "missing", "deep_probe.js"),
		YeetBin:         "nonexistent-yeet-binary-yolo-test",
		Resolver: func(LaunchInput) (CallerIdentity, error) {
			return CallerIdentity{ContainerName: "yolo-ws-self", CgroupRelPath: "/user.slice/libpod-self.scope", CgroupID: 1001}, nil
		},
	})

	rc, _, errOut := invokeHandler(t, h, map[string]any{"op": "metrics"})
	if rc != exitUnavailable {
		t.Errorf("missing metrics.ndjson rc = %d, want %d", rc, exitUnavailable)
	}
	if !strings.Contains(errOut, "hurld/v1") {
		t.Errorf("missing metrics.ndjson stderr = %q, want mention of hurld/v1", errOut)
	}

	rc, _, errOut = invokeHandler(t, h, map[string]any{"op": "probe"})
	if rc != exitUnavailable {
		t.Errorf("missing yeet rc = %d, want %d", rc, exitUnavailable)
	}
	if !strings.Contains(errOut, "hurld-deep-probe/v1") {
		t.Errorf("missing yeet stderr = %q, want mention of hurld-deep-probe/v1", errOut)
	}
}

func TestGrantEnforcementAndFailClosedIdentity(t *testing.T) {
	launchInput := writeLaunchInputFile(t, "yolo-ws-self", "podman")
	deniedSettings := writeGrantFile(t, string(loopholegrant.NotAllowed))

	h := BuildHandler(Config{
		SettingsPath:    deniedSettings,
		LaunchInputPath: launchInput,
		Resolver: func(LaunchInput) (CallerIdentity, error) {
			t.Fatal("resolver should not run when grant is denied")
			return CallerIdentity{}, nil
		},
	})

	rc, _, errOut := invokeHandler(t, h, map[string]any{"op": "metrics"})
	if rc != exitNoGrant {
		t.Fatalf("denied grant rc = %d, want %d (stderr=%s)", rc, exitNoGrant, errOut)
	}

	// Granted, but resolver fails -> fail closed.
	grantedSettings := writeGrantFile(t, string(loopholegrant.Granted))
	hFail := BuildHandler(Config{
		SettingsPath:    grantedSettings,
		LaunchInputPath: launchInput,
		Resolver: func(LaunchInput) (CallerIdentity, error) {
			return CallerIdentity{}, errors.New("container not found")
		},
	})
	rc, _, errOut = invokeHandler(t, hFail, map[string]any{"op": "metrics"})
	if rc != exitDaemonFailed {
		t.Fatalf("failed resolver rc = %d, want %d (stderr=%s)", rc, exitDaemonFailed, errOut)
	}
}
