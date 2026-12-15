package oauthbroker

import (
	"bytes"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/hostservice"
	"github.com/mschulkind-oss/yolo-jail/internal/testtmp"
)

func startAccessUnixServer(t *testing.T, handler hostservice.Handler) string {
	t.Helper()
	dir, err := os.MkdirTemp(testtmp.ShortDir(), "cauth-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := filepath.Join(dir, "access.sock")
	stop := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- hostservice.ServeUnix(handler, sock, stop)
	}()
	t.Cleanup(func() {
		close(stop)
		<-done
	})
	deadline := time.Now().Add(3 * time.Second)
	for {
		c, err := net.DialTimeout("unix", sock, 100*time.Millisecond)
		if err == nil {
			_ = c.Close()
			return sock
		}
		if time.Now().After(deadline) {
			t.Fatalf("access socket %s never came up: %v", sock, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestClaudeAccessHandlerRefusesPrivilegedActionsAndNeverExportsRefresh(t *testing.T) {
	dir := t.TempDir()
	creds := filepath.Join(dir, ".credentials.json")
	exp := time.Now().Add(time.Hour).UnixMilli()
	body, _ := json.Marshal(map[string]any{
		"claudeAiOauth": map[string]any{
			"accessToken":  "claude-access-secret",
			"refreshToken": "claude-refresh-forbidden",
			"expiresAt":    exp,
			"scopes":       []string{"user:inference"},
		},
	})
	if err := os.WriteFile(creds, body, 0o600); err != nil {
		t.Fatal(err)
	}

	sock := startAccessUnixServer(t, BuildAccessHandler(creds))

	// Valid token request succeeds and never leaks refreshToken.
	view, err := RequestAccessTokenUnix(sock, &bytes.Buffer{})
	if err != nil {
		t.Fatalf("RequestAccessTokenUnix: %v", err)
	}
	if view.Token != "claude-access-secret" {
		t.Fatalf("token = %q, want claude-access-secret", view.Token)
	}
	raw, err := requestAccessUnix(sock, map[string]any{"action": "token", "view": "access"}, &bytes.Buffer{})
	if err != nil {
		t.Fatalf("raw token: %v", err)
	}
	if strings.Contains(string(raw), "claude-refresh-forbidden") || strings.Contains(string(raw), "refresh_token") {
		t.Fatalf("access handler leaked refresh token: %s", raw)
	}

	// Privileged actions and non-access views are refused.
	for _, req := range []map[string]any{
		{"action": "refresh"},
		{"action": "cached"},
		{"action": "proxy", "method": "POST", "path": "/v1/oauth/token"},
		{"action": "token", "view": "full"},
		{"action": "bogus"},
	} {
		var stderr bytes.Buffer
		_, err := requestAccessUnix(sock, req, &stderr)
		if err == nil {
			t.Fatalf("expected refusal for %v", req)
		}
		if !strings.Contains(stderr.String(), "refuses") {
			t.Fatalf("unexpected stderr for %v: %q", req, stderr.String())
		}
	}
}

func TestClaudeAccessHandlerRenewsDueTokenUnderLock(t *testing.T) {
	var upstreamCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := upstreamCalls.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token":  "claude-renewed-" + string(rune('0'+n)),
			"refresh_token": "claude-new-refresh",
			"expires_in":    3600,
			"token_type":    "Bearer",
		})
	}))
	defer srv.Close()
	t.Setenv("YOLO_BROKER_UPSTREAM_URL", srv.URL)

	dir := t.TempDir()
	creds := filepath.Join(dir, ".credentials.json")
	oldExp := time.Now().Add(-time.Minute).UnixMilli()
	body, _ := json.Marshal(map[string]any{
		"claudeAiOauth": map[string]any{
			"accessToken":  "claude-expired",
			"refreshToken": "claude-old-refresh",
			"expiresAt":    oldExp,
			"scopes":       []string{"user:inference"},
		},
	})
	if err := os.WriteFile(creds, body, 0o600); err != nil {
		t.Fatal(err)
	}

	sock := startAccessUnixServer(t, BuildAccessHandler(creds))
	view, err := RequestAccessTokenUnix(sock, &bytes.Buffer{})
	if err != nil {
		t.Fatalf("RequestAccessTokenUnix: %v", err)
	}
	if view.Token != "claude-renewed-1" {
		t.Fatalf("renewed token = %q, want claude-renewed-1", view.Token)
	}
	if upstreamCalls.Load() != 1 {
		t.Fatalf("upstream calls = %d, want 1", upstreamCalls.Load())
	}

	// Second call within cache floor reuses the renewed token without another upstream hit.
	view2, err := RequestAccessTokenUnix(sock, &bytes.Buffer{})
	if err != nil {
		t.Fatalf("second RequestAccessTokenUnix: %v", err)
	}
	if view2.Token != "claude-renewed-1" || upstreamCalls.Load() != 1 {
		t.Fatalf("second call token=%q calls=%d", view2.Token, upstreamCalls.Load())
	}
}

func TestClaudeRunTokenRejectsBroaderCredentialsAndSecretDiagnostics(t *testing.T) {
	for _, tc := range []string{"refresh_token", "refreshToken", "expired", "error"} {
		t.Run(tc, func(t *testing.T) {
			sock := startAccessUnixServer(t, func(s *hostservice.Session) {
				result := map[string]any{
					"access_token": "access-secret",
					"token_type":   "Bearer",
					"expires_at":   time.Now().Add(time.Hour).UnixMilli(),
				}
				switch tc {
				case "expired":
					result["expires_at"] = int64(1)
				case "error":
					result["error"] = "no_refresh_token"
				default:
					result[tc] = "forbidden-secret"
				}
				s.Stderr("untrusted diagnostic access-secret forbidden-secret\n")
				_ = s.JSON(result)
			})
			var out, errs bytes.Buffer
			rc := RunToken(nil, func(string) string { return sock }, &out, &errs)
			if rc != 1 || out.Len() != 0 {
				t.Fatalf("rc=%d out=%s", rc, out.String())
			}
			for _, secret := range []string{"access-secret", "forbidden-secret"} {
				if strings.Contains(errs.String(), secret) {
					t.Fatal("diagnostic leaked secret")
				}
			}
		})
	}
}
