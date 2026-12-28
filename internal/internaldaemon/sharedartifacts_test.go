package internaldaemon

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/sharedartifacts"
	"github.com/mschulkind-oss/yolo-jail/internal/testtmp"
)

func TestTheSharedArtifactsMemberIsDispatched(t *testing.T) {
	// A usage error, so no socket is bound: only a routed name reaches the member's own flags.
	for _, args := range [][]string{{}, {"--socket=s", "--workspace=relative", "--cname=c"}, {"--jail=x"},
		{"--socket=s", "--workspace=/w", "--cname=c", "extra"}} {
		if rc := Run(append([]string{sharedartifacts.BrokerName}, args...)); rc != 2 {
			t.Errorf("shared-artifacts %v = %d, want 2", args, rc)
		}
	}
}

// artifactsDaemon serves a real daemon over a workspace whose config the test edits.
type artifactsDaemon struct {
	workspace string
	client    *http.Client
	payload   []byte
	digest    string
	url       string
}

func startArtifactsDaemon(t *testing.T) *artifactsDaemon {
	t.Helper()
	t.Setenv("YOLO_VERSION", "")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", "")
	d := &artifactsDaemon{workspace: t.TempDir(), payload: []byte("artifact bytes")}
	sum := sha256.Sum256(d.payload)
	d.digest = hex.EncodeToString(sum[:])
	files := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(d.payload) }))
	t.Cleanup(files.Close)
	d.url = files.URL + "/data.bin"

	socket := filepath.Join(testtmp.ShortDir(), filepath.Base(t.TempDir())+"-sa.sock")
	broker, err := newSharedArtifactsBroker(d.workspace, "yolo-test-jail")
	if err != nil {
		t.Fatalf("newSharedArtifactsBroker: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() {
		served <- serveSharedArtifacts(ctx, socket, broker)
	}()
	t.Cleanup(func() {
		cancel()
		if err := <-served; err != nil {
			t.Errorf("the daemon ended with %v", err)
		}
	})
	d.client = &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		for {
			conn, err := (&net.Dialer{}).DialContext(ctx, "unix", socket)
			if err == nil || ctx.Err() != nil {
				return conn, err
			}
			select {
			case err := <-served:
				served <- err
				return nil, err
			default:
			}
		}
	}}}
	t.Cleanup(d.client.CloseIdleConnections)
	return d
}

func (d *artifactsDaemon) declare(t *testing.T, config string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(d.workspace, "yolo-jail.jsonc"), []byte(config), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (d *artifactsDaemon) artifact(ref, extra string) string {
	return `{"artifacts":[{"ref":"` + ref + `","url":"` + d.url + `","sha256":"` + d.digest + `"` + extra + `}]}`
}

func (d *artifactsDaemon) ask(t *testing.T, method, route, body string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(method, "http://broker"+route, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := d.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(raw)
}

func TestTheArtifactDaemonReadsTheConfigOnEveryRequest(t *testing.T) {
	d := startArtifactsDaemon(t)
	d.declare(t, d.artifact("one", ""))
	if code, body := d.ask(t, "GET", "/v1/list", ""); code != 200 || !strings.Contains(body, `"one"`) {
		t.Fatalf("list = %d %s", code, body)
	}
	d.declare(t, d.artifact("two", ""))
	if code, body := d.ask(t, "GET", "/v1/list", ""); code != 200 || !strings.Contains(body, `"two"`) || strings.Contains(body, `"one"`) {
		t.Errorf("list after the edit = %d %s", code, body)
	}
	if code, body := d.ask(t, "POST", "/v1/ensure", `{"ref":"one"}`); code != 404 {
		t.Errorf("an undeclared ref = %d %s, want 404", code, body)
	}
	code, body := d.ask(t, "POST", "/v1/ensure", `{"ref":"two","jail_id":"other","consumer_id":"/other"}`)
	var got sharedartifacts.BrokerEnsureResponse
	if err := json.Unmarshal([]byte(body), &got); code != 200 || err != nil || got.Digest != d.digest {
		t.Fatalf("ensure = %d %s (%v)", code, body, err)
	}
	status, err := sharedartifacts.NewStore(sharedartifacts.TierConfig{DefaultRoot: paths.SharedArtifactsDir()}).Status()
	if err != nil || len(status.PinnedDigests[d.digest]) != 1 || status.PinnedDigests[d.digest][0] != "yolo-test-jail" {
		t.Errorf("pins = %v, %v; want the daemon's own jail", status.PinnedDigests, err)
	}

	// Neither a file that does not parse nor one that does not validate is served stale.
	for _, bad := range []string{`{"artifacts":[`, d.artifact("two", `,"mode":"sideways"`), d.artifact("two", `,"unknown":1`)} {
		d.declare(t, bad)
		if code, body := d.ask(t, "GET", "/v1/list", ""); code != 500 {
			t.Errorf("list over %s = %d %s, want 500", bad, code, body)
		}
		if code, body := d.ask(t, "POST", "/v1/ensure", `{"ref":"two"}`); code != 500 {
			t.Errorf("ensure over %s = %d %s, want 500", bad, code, body)
		}
	}
}

func TestTheArtifactDaemonWritesAtNoPathAJailNames(t *testing.T) {
	d := startArtifactsDaemon(t)
	target := filepath.Join(t.TempDir(), "placed")
	d.declare(t, d.artifact("one", ""))
	code, body := d.ask(t, "POST", "/v1/ensure", `{"ref":"one","target_path":"`+target+`"}`)
	if code != 403 || !strings.Contains(body, "on the host") {
		t.Errorf("an absolute target = %d %s, want 403", code, body)
	}
	d.declare(t, d.artifact("one", `,"requires_auth":true`))
	if code, body := d.ask(t, "POST", "/v1/ensure", `{"ref":"one"}`); code != 403 {
		t.Errorf("a private artifact = %d %s, want 403", code, body)
	}
	if _, err := os.Lstat(target); !os.IsNotExist(err) {
		t.Errorf("the target was written: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(paths.SharedArtifactsDir(), "sha256", d.digest)); !os.IsNotExist(err) {
		t.Errorf("a refused request fetched the artifact: %v", err)
	}
}
