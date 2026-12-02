package callbroker

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
	"github.com/mschulkind-oss/yolo-jail/internal/hostservice"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/svcendpoint"
	"github.com/mschulkind-oss/yolo-jail/internal/testtmp"
)

func TestCLIHandlerStatusReadout(t *testing.T) {
	h, _, _, store := testCallHandler(t)
	if _, err := store.File(brokerstore.Request{
		Workspace:   h.workspace,
		Jail:        "launch",
		Start:       "start-1",
		Set:         h.input.Source,
		Repo:        h.input.Source,
		Argv:        []string{"tasks", "update", "a1"},
		StdinDigest: fmt.Sprintf("%x", sha256.Sum256(nil)),
		Policy:      oncePolicy,
	}); err != nil {
		t.Fatal(err)
	}
	endpoint := startTestFront(t, h.Handle, "tasks.endpoint")
	env := func(k string) string {
		if k == paths.ServiceEnvVarPrefix+paths.ServiceEnvSlug("tasks")+paths.ServiceEnvVarSuffix {
			return endpoint
		}
		return ""
	}
	var errOut bytes.Buffer
	out, code := ForwardAccess("tasks", "status", nil, nil, env, &errOut)
	if code != 0 {
		t.Fatalf("status exit=%d stderr=%q", code, errOut.String())
	}
	var status AccessStatus
	if err := json.Unmarshal(out, &status); err != nil {
		t.Fatalf("decode status %q: %v", out, err)
	}
	if status.Schema != "yolo.access/1" || status.Source != "local-tasks" || status.State != "running" || status.Read != "granted" {
		t.Fatalf("unexpected status: %+v", status)
	}
	if len(status.Repositories) != 2 || status.Repositories[0] != "team:alpha" || status.Repositories[1] != "team:beta" {
		t.Fatalf("repositories=%v, want [team:alpha team:beta]", status.Repositories)
	}
	if status.Limits.Pending != 1 || status.Limits.PendingCap != 3 || len(status.Requests) != 1 {
		t.Fatalf("limits=%+v requests=%+v", status.Limits, status.Requests)
	}

	if rc := ForwardCLI("tasks", "status", []string{"read"}, nil, &errOut, &errOut, env); rc != 64 {
		t.Fatalf("status with invalid ForwardCLI op exit=%d, want 64", rc)
	}
}

func startTestFront(t *testing.T, handler hostservice.Handler, endpointName string) string {
	t.Helper()
	sockDir, err := os.MkdirTemp(testtmp.ShortDir(), "cb-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
	socket := filepath.Join(sockDir, "u.sock")
	stop := make(chan struct{})
	server := make(chan error, 1)
	go func() { server <- hostservice.ServeFrontedUnix(handler, socket, stop) }()
	t.Cleanup(func() {
		close(stop)
		select {
		case <-server:
		case <-time.After(5 * time.Second):
			t.Error("upstream server did not stop")
		}
	})
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(socket); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("upstream socket %q did not appear", socket)
		}
		time.Sleep(time.Millisecond)
	}
	endpointDir := filepath.Join(t.TempDir(), "launch")
	if err := os.Mkdir(endpointDir, 0700); err != nil {
		t.Fatal(err)
	}
	endpoint := filepath.Join(endpointDir, endpointName)
	frontStop := make(chan struct{})
	frontDone := make(chan error, 1)
	go func() {
		frontDone <- svcendpoint.ServeFront(endpoint, "127.0.0.1", socket, frontStop)
	}()
	t.Cleanup(func() {
		close(frontStop)
		select {
		case <-frontDone:
		case <-time.After(5 * time.Second):
			t.Error("front server did not stop")
		}
	})
	for !svcendpoint.Probe(endpoint) {
		if time.Now().After(deadline) {
			t.Fatal("front not ready")
		}
		time.Sleep(time.Millisecond)
	}
	return endpoint
}

func TestHTTPHandlerStatusReadout(t *testing.T) {
	h, _ := selectedHTTPReadFixture(t, "https://api.example.test", httpExecutor{})
	endpoint := startTestFront(t, h.Handle, "tasks.endpoint")
	env := func(k string) string {
		if k == paths.ServiceEnvVarPrefix+paths.ServiceEnvSlug("tasks")+paths.ServiceEnvVarSuffix {
			return endpoint
		}
		return ""
	}
	var errOut bytes.Buffer
	out, code := ForwardAccess("tasks", "status", nil, nil, env, &errOut)
	if code != 0 {
		t.Fatalf("HTTP status exit=%d stderr=%q", code, errOut.String())
	}
	var status AccessStatus
	if err := json.Unmarshal(out, &status); err != nil {
		t.Fatalf("decode HTTP status %q: %v", out, err)
	}
	if status.Schema != "yolo.access/1" || status.Source != h.input.Source || status.State != "running" || status.Read != "granted" {
		t.Fatalf("unexpected HTTP status: %+v", status)
	}
	if len(status.Repositories) != 2 || status.Repositories[0] != "team:alpha" || status.Repositories[1] != "team:beta" {
		t.Fatalf("HTTP repositories=%v, want [team:alpha team:beta]", status.Repositories)
	}
}

func TestForwardAccessStatusAndEvaluate(t *testing.T) {
	h, _, _, _ := testCallHandler(t)
	endpoint := startTestFront(t, h.Handle, "tasks.endpoint")

	env := func(k string) string {
		if k == paths.ServiceEnvVarPrefix+paths.ServiceEnvSlug("tasks")+paths.ServiceEnvVarSuffix {
			return endpoint
		}
		return ""
	}
	var errOut bytes.Buffer
	body, code := ForwardAccess("tasks", "status", nil, nil, env, &errOut)
	if code != 0 {
		t.Fatalf("ForwardAccess status exit=%d stderr=%q", code, errOut.String())
	}
	var status AccessStatus
	if err := json.Unmarshal(body, &status); err != nil || status.Schema != "yolo.access/1" || status.Source != "local-tasks" {
		t.Fatalf("status=%+v err=%v", status, err)
	}

	errOut.Reset()
	evalBody, code := ForwardAccess("tasks", "evaluate", []string{"read", "team:alpha"}, nil, env, &errOut)
	if code != 0 {
		t.Fatalf("ForwardAccess evaluate exit=%d stderr=%q", code, errOut.String())
	}
	var v Verdict
	if err := json.Unmarshal(evalBody, &v); err != nil || v.Verdict != "runs" {
		t.Fatalf("verdict=%+v err=%v", v, err)
	}
}
