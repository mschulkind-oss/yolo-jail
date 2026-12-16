package httpauthproxy

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
	"github.com/mschulkind-oss/yolo-jail/internal/svcendpoint"
	"github.com/mschulkind-oss/yolo-jail/internal/testtmp"
)

// This fake hub models the agreed, not-yet-implemented Flapboard v1 contract, not
// current Flapboard server behavior. No real hub or credential is used.
func TestFlapboardOrdinaryBearerThroughAuthenticatedAdapter(t *testing.T) {
	for _, jailHeader := range []string{"X-Flapboard-Jail-ID", "X-Yolo-Jail-ID"} {
		t.Run(jailHeader, func(t *testing.T) { testFlapboardOrdinaryBearerThroughAuthenticatedAdapter(t, jailHeader) })
	}
}

func testFlapboardOrdinaryBearerThroughAuthenticatedAdapter(t *testing.T, jailHeader string) {
	const upstreamToken = "synthetic-host-integration-token"
	callerToken, err := svcendpoint.NewToken()
	if err != nil {
		t.Fatal(err)
	}
	var accepted atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		identity, status := fakeFlapboardV1Identity(r)
		if status != http.StatusOK {
			http.Error(w, "fake Flapboard v1 refused request", status)
			return
		}
		if r.Header.Get("Authorization") == "Bearer "+upstreamToken {
			if identity["jail_id"] != "jail-offline" || identity["host_id"] != "host-integration" {
				http.Error(w, "missing verified host/jail identity", http.StatusForbidden)
				return
			}
			for _, key := range []string{"X-Flapboard-Jail-ID", "X-Yolo-Jail-ID", "X-Yolo-Workspace-Name", "X-Yolo-Workspace", "X-Flapboard-Workspace-Name", "Yolo-Forged", "Proxy-Forged"} {
				if key == jailHeader {
					continue
				}
				if r.Header.Get(key) != "" {
					http.Error(w, "unstripped claim: "+key, http.StatusForbidden)
					return
				}
			}
			if r.Header.Get("X-Actor") != "jail-forged" {
				http.Error(w, "claimed actor was rewritten as host identity", http.StatusForbidden)
				return
			}
		} else if identity != nil {
			http.Error(w, "ordinary token gained trusted metadata", http.StatusForbidden)
			return
		}
		accepted.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"projects":[]}`)
	}))
	defer upstream.Close()
	target, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	headers := []loopholedecl.HTTPProxyInjectHeader{{Name: jailHeader, Value: "{jail_id}"}}
	stripHeaders := []string{"X-Yolo-Workspace-Name", "X-Yolo-Workspace", "X-Flapboard-Workspace-Name"}
	if jailHeader == "X-Flapboard-Jail-ID" {
		stripHeaders = append(stripHeaders, "X-Yolo-Jail-ID")
	} else {
		stripHeaders = append(stripHeaders, "X-Flapboard-Jail-ID")
	}
	sockDir := shortSocketDir(t)
	socket := filepath.Join(sockDir, "host.sock")
	listener, err := bindUnixSocket(socket)
	if err != nil {
		t.Fatal(err)
	}
	// Standard token files end with a newline; the proxy must trim it before injecting
	// the Authorization header, matching the direct Flapboard CLI.
	tokenFile := writeTestTokenFile(t, realTempDir(t), upstreamToken+"\n")
	stopHost, hostDone := make(chan struct{}), make(chan error, 1)
	go func() {
		hostDone <- ServeListener(listener, Policy{
			UpstreamURL: target, TokenFile: tokenFile,
			InjectHeaders: headers, StripHeaders: stripHeaders,
		}, stopHost)
	}()
	t.Cleanup(func() {
		close(stopHost)
		if err := <-hostDone; err != nil {
			t.Error(err)
		}
	})
	endpoint := filepath.Join(sockDir, "jail-offline", "flapboard.endpoint")
	if err := os.MkdirAll(filepath.Dir(endpoint), 0700); err != nil {
		t.Fatal(err)
	}
	stopFront, frontDone := make(chan struct{}), make(chan error, 1)
	go func() { frontDone <- svcendpoint.ServeFront(endpoint, "127.0.0.1", socket, stopFront) }()
	t.Cleanup(func() {
		close(stopFront)
		if err := <-frontDone; err != nil {
			t.Error(err)
		}
	})
	waitForFile(t, endpoint)
	adapter := httptest.NewServer(NewAdapterHandler(AdapterOptions{
		Endpoint: endpoint, RequireCallerToken: true, CallerToken: callerToken,
	}))
	defer adapter.Close()

	request := func(t *testing.T, base, token string, status int) {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, base+"/v1/projects", nil)
		if err != nil {
			t.Fatal(err)
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		for _, h := range headers {
			req.Header.Set(h.Name, "jail-forged")
		}
		// Conflicting aliases must be removed, not allowed to turn valid canonical
		// injection into a receiver-side 400. Full host workspace paths are never sent.
		for _, name := range stripHeaders {
			req.Header.Set(name, "conflicting-jail-claim")
		}
		req.Header.Set("X-Actor", "jail-forged")
		req.Header.Set("Yolo-Forged", "jail-forged")
		req.Header.Set("Proxy-Forged", "jail-forged")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != status {
			t.Fatalf("status=%d want=%d body=%s", resp.StatusCode, status, body)
		}
	}
	t.Run("missing caller capability", func(t *testing.T) { request(t, adapter.URL, "", 401) })
	t.Run("wrong caller capability", func(t *testing.T) { request(t, adapter.URL, "wrong", 401) })
	if accepted.Load() != 0 {
		t.Fatal("unauthenticated caller reached hub")
	}
	t.Run("ordinary bearer and overwritten identity", func(t *testing.T) { request(t, adapter.URL, callerToken, 200) })
	if accepted.Load() != 1 {
		t.Fatal("authenticated adapter did not reach hub")
	}
	t.Run("direct client cannot assert proxy identity", func(t *testing.T) { request(t, upstream.URL, "synthetic-direct-client-token", 200) })

	// Opt-in offline compatibility measurement: CI need not have this external CLI.
	// Use an absolute binary path, never its installing launcher or an inherited login.
	t.Run("installed ordinary CLI", func(t *testing.T) {
		binary := os.Getenv("YOLO_TEST_FLAPBOARD_BINARY")
		if binary == "" {
			t.Skip("set YOLO_TEST_FLAPBOARD_BINARY to an installed executable for offline compatibility proof")
		}
		if !filepath.IsAbs(binary) {
			t.Fatal("YOLO_TEST_FLAPBOARD_BINARY must be absolute")
		}
		home := t.TempDir()
		run := func(mode, token string, wantOK bool) {
			t.Helper()
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			cmd := exec.CommandContext(ctx, binary, "projects", "--json")
			cmd.Dir = home
			cmd.Env = testtmp.ChildEnv([]string{
				"HOME=" + home, "XDG_CONFIG_HOME=" + filepath.Join(home, "config"),
				"PATH=/nonexistent", "FLAPBOARD_URL=" + adapter.URL,
				"FLAPBOARD_TOKEN=" + token, "FLAPBOARD_AUTH=" + mode,
				"FLAPBOARD_ACTOR=jail-forged", "FLAPBOARD_TOKEN_FILE=" + filepath.Join(home, "absent"),
			})
			before := accepted.Load()
			out, err := cmd.CombinedOutput()
			if wantOK {
				if err != nil {
					t.Fatalf("ordinary CLI: %v: %s", err, out)
				}
				if accepted.Load() != before+1 {
					t.Fatal("CLI did not reach authenticated upstream")
				}
			} else {
				if err == nil || !strings.Contains(string(out), "401") {
					t.Fatalf("CLI should be refused 401: %v: %s", err, out)
				}
				if accepted.Load() != before {
					t.Fatal("refused CLI reached upstream")
				}
			}
		}
		run("", callerToken, true)
		run("token", callerToken, true)
		run("", "wrong", false)
		run("proxy", callerToken, false)
	})
}
