package cli

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/openaiauth"
	"github.com/mschulkind-oss/yolo-jail/internal/openaiauthdaemon"
	"github.com/mschulkind-oss/yolo-jail/internal/openauthclient"
	"github.com/mschulkind-oss/yolo-jail/internal/testtmp"
)

// Run the real daemon entry point and public CLI over the real restricted socket.
// Readiness is its listening event; deadlines only guard a broken child.
func accessTokenDaemon(t *testing.T, tokenURL string) (string, openaiauth.Broker, *bytes.Buffer) {
	t.Helper()
	dir, err := os.MkdirTemp(testtmp.ShortDir(), "access-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	front := filepath.Join(dir, "access.sock")
	socket := openaiauthdaemon.HostSocketPath(front)
	state := filepath.Join(dir, "credentials.json")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "internal", "daemon", "openai-auth-broker", "--socket", front, "--state-file", state, "--access-only", "--no-background-refresh", "--token-url", tokenURL)
	logs := &bytes.Buffer{}
	pipe, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stdout = io.Discard
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	ready := make(chan struct{})
	scanned := make(chan struct{})
	go func() {
		defer close(scanned)
		scanner := bufio.NewScanner(pipe)
		announced := false
		for scanner.Scan() {
			line := scanner.Text()
			fmt.Fprintln(logs, line)
			if !announced && strings.Contains(line, "listening on "+socket+" ") {
				close(ready)
				announced = true
			}
		}
	}()
	t.Cleanup(func() {
		_ = cmd.Process.Signal(syscall.SIGTERM)
		_ = cmd.Wait()
		<-scanned
		for _, secret := range []string{"initial-access-secret", "canonical-refresh-secret", "canonical-id-secret", "renewed-access-secret", "rotated-refresh-secret", "renewed-id-secret"} {
			if strings.Contains(logs.String(), secret) {
				t.Errorf("daemon log leaked %s", secret)
			}
		}
	})
	select {
	case <-ready:
	case <-scanned:
		t.Fatal("daemon exited before listening")
	case <-time.After(15 * time.Second):
		t.Fatal("daemon did not listen")
	}
	return socket, openaiauth.Broker{StatePath: state, LockPath: filepath.Join(dir, "refresh.lock")}, logs
}

func TestOpenAIAuthTokenPublicRenewalAndRestrictedAuthority(t *testing.T) {
	var refreshes atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		refreshes.Add(1)
		_ = r.ParseForm()
		if r.Form.Get("refresh_token") != "canonical-refresh-secret" {
			t.Error("wrong refresh credential")
		}
		fmt.Fprint(w, `{"access_token":"renewed-access-secret","refresh_token":"rotated-refresh-secret","id_token":"renewed-id-secret","expires_in":3600}`)
	}))
	defer upstream.Close()
	socket, broker, _ := accessTokenDaemon(t, upstream.URL)
	t.Setenv(openauthclient.AccessSocketEnv, socket)
	store := func(exp time.Time) {
		t.Helper()
		_, err := broker.Replace(openaiauth.Tokens{AccessToken: "initial-access-secret", RefreshToken: "canonical-refresh-secret", IDToken: "canonical-id-secret", ExpiresAt: exp, AccountID: "account-7"})
		if err != nil {
			t.Fatal(err)
		}
	}
	store(time.Now().Add(time.Hour))
	acquire := func() string {
		t.Helper()
		rc, out, errs := captureDispatchRC(t, []string{"openai-auth", "token"})
		if rc != 0 {
			t.Fatalf("rc=%d out=%q err=%s", rc, out, errs)
		}
		var result map[string]any
		if err := json.Unmarshal([]byte(out), &result); err != nil {
			t.Fatal(err)
		}
		if len(result) != 4 || result["token_type"] != "Bearer" || result["account_id"] != "account-7" || result["expires_at"].(float64) <= float64(time.Now().UnixMilli()) {
			t.Fatalf("bad JSON: %s", out)
		}
		for _, forbidden := range []string{"refresh_token", "id_token", "canonical-refresh-secret", "canonical-id-secret", "rotated-refresh-secret", "renewed-id-secret"} {
			if strings.Contains(out+errs, forbidden) {
				t.Fatalf("leaked %s", forbidden)
			}
		}
		return result["access_token"].(string)
	}
	if got := acquire(); got != "initial-access-secret" {
		t.Fatal(got)
	}
	if refreshes.Load() != 0 {
		t.Fatal("cached grant refreshed")
	}
	// Expire the canonical access token without sleeping; simultaneous clients must
	// serialize rotation through the same cross-process lock Pi uses.
	store(time.Now().Add(-time.Hour))
	var wg sync.WaitGroup
	// A second broker instance represents Pi's independent daemon, using the
	// canonical state and lock rather than a separate Codex auth.json.
	wg.Add(1)
	go func() {
		defer wg.Done()
		peer := broker
		peer.Refresher = openaiauthdaemon.Upstream{TokenURL: upstream.URL}
		if _, err := peer.Refresh(t.Context(), openaiauth.Request{Caller: "pi-peer"}); err != nil {
			t.Errorf("peer: %v", err)
		}
	}()
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var out, errs bytes.Buffer
			if rc := openauthclient.RunToken(nil, func(string) string { return socket }, &out, &errs); rc != 0 {
				t.Errorf("renew rc=%d err=%s", rc, errs.String())
			}
		}()
	}
	wg.Wait()
	if refreshes.Load() != 1 {
		t.Fatalf("rotations=%d, want one", refreshes.Load())
	}
	if got := acquire(); got != "renewed-access-secret" {
		t.Fatal(got)
	}
	for _, request := range []map[string]any{{"action": "import", "path": "/forbidden"}, {"action": "logout"}, {"action": "login"}, {"action": "status"}, {"action": "refresh", "refresh_token": "yolo-broker:1"}, {"action": "token", "view": "codex"}} {
		if _, err := openauthclient.RequestUnix(socket, request, io.Discard); err == nil {
			t.Fatalf("restricted socket allowed %v", request)
		}
	}
	if err := broker.Logout(); err != nil {
		t.Fatal(err)
	}
	rc, out, errs := captureDispatchRC(t, []string{"openai-auth", "token"})
	if rc != 1 || out != "" || !strings.Contains(errs, "through Pi") {
		t.Fatalf("missing login rc=%d out=%q err=%s", rc, out, errs)
	}
	rc, out, _ = captureDispatchRC(t, []string{"openai-auth", "token", "--bad"})
	if rc != 2 || out != "" {
		t.Fatalf("usage rc=%d out=%q", rc, out)
	}
}
