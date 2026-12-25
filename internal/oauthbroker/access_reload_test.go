package oauthbroker

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// writeAccessOnlyCreds writes a Claude credentials file whose access token has far more
// than RefreshCacheFloorMS of life, so every access request is answered from disk with no
// upstream redemption. That makes the served token a pure function of the bytes on disk.
func writeAccessOnlyCreds(t *testing.T, path, accessToken string) {
	t.Helper()
	body, err := json.Marshal(map[string]any{
		"claudeAiOauth": map[string]any{
			"accessToken":  accessToken,
			"refreshToken": "refresh-for-" + accessToken,
			"expiresAt":    time.Now().Add(time.Hour).UnixMilli(),
			"scopes":       []string{"user:inference"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
}

// failOnUpstream makes any upstream redemption a test failure: a live reload must be served
// from the rewritten file, not by spending the refresh token.
func failOnUpstream(t *testing.T) *atomic.Int32 {
	t.Helper()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		http.Error(w, "upstream must not be called", http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)
	t.Setenv("YOLO_BROKER_UPSTREAM_URL", srv.URL)
	return &calls
}

func requestAccessToken(t *testing.T, sock string) string {
	t.Helper()
	view, err := RequestAccessTokenUnix(sock, &bytes.Buffer{})
	if err != nil {
		t.Fatalf("RequestAccessTokenUnix: %v", err)
	}
	return view.Token
}

// TestClaudeAccessOnlyServesCredentialsRewrittenAfterStart pins the single-file store: the
// handler is built once against the credentials path, the file is replaced on disk while
// the handler is live, and the next request serves the new account, not the startup snapshot.
func TestClaudeAccessOnlyServesCredentialsRewrittenAfterStart(t *testing.T) {
	upstreamCalls := failOnUpstream(t)
	t.Setenv("HOME", t.TempDir())
	saved := []string{RefreshLockPath, CanonicalPath, ViewRegistryDir, RelaySourcePath}
	t.Cleanup(func() {
		RefreshLockPath, CanonicalPath, ViewRegistryDir, RelaySourcePath = saved[0], saved[1], saved[2], saved[3]
	})
	RefreshLockPath, CanonicalPath, ViewRegistryDir, RelaySourcePath = "", "", "", ""

	creds := filepath.Join(t.TempDir(), ".credentials.json")
	writeAccessOnlyCreds(t, creds, "account-a-access")
	sock := startAccessUnixServer(t, BuildAccessHandler(creds))
	if got := requestAccessToken(t, sock); got != "account-a-access" {
		t.Fatalf("startup token = %q, want account-a-access", got)
	}

	writeAccessOnlyCreds(t, creds, "account-b-access")
	if got := requestAccessToken(t, sock); got != "account-b-access" {
		t.Fatalf("after host re-login token = %q, want account-b-access (stale startup snapshot)", got)
	}
	if upstreamCalls.Load() != 0 {
		t.Fatalf("upstream calls = %d, want 0", upstreamCalls.Load())
	}
}

// TestClaudeAccessOnlyFailsClosedOnCorruptRewrittenCredentials pins that a live rewrite to
// unreadable bytes does not keep serving the previous account's token.
func TestClaudeAccessOnlyFailsClosedOnCorruptRewrittenCredentials(t *testing.T) {
	failOnUpstream(t)
	t.Setenv("HOME", t.TempDir())
	saved := []string{RefreshLockPath, CanonicalPath, ViewRegistryDir, RelaySourcePath}
	t.Cleanup(func() {
		RefreshLockPath, CanonicalPath, ViewRegistryDir, RelaySourcePath = saved[0], saved[1], saved[2], saved[3]
	})
	RefreshLockPath, CanonicalPath, ViewRegistryDir, RelaySourcePath = "", "", "", ""

	creds := filepath.Join(t.TempDir(), ".credentials.json")
	writeAccessOnlyCreds(t, creds, "account-a-access")
	sock := startAccessUnixServer(t, BuildAccessHandler(creds))
	if got := requestAccessToken(t, sock); got != "account-a-access" {
		t.Fatalf("startup token = %q, want account-a-access", got)
	}

	if err := os.WriteFile(creds, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if view, err := RequestAccessTokenUnix(sock, &bytes.Buffer{}); err == nil {
		t.Fatalf("corrupt rewritten credentials served token %q, want failure", view.Token)
	}
}

// TestClaudeAccessOnlyServesCanonicalReplacementAfterStart pins the split store: the
// canonical login is replaced on disk (as a re-login does) while the handler is live, and
// the next request serves the replacement rather than the canonical login read at startup.
func TestClaudeAccessOnlyServesCanonicalReplacementAfterStart(t *testing.T) {
	failOnUpstream(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("YOLO_BROKER_STATE_DIR", filepath.Join(home, "broker-state"))
	saved := []string{RefreshLockPath, CanonicalPath, ViewRegistryDir, RelaySourcePath}
	t.Cleanup(func() {
		RefreshLockPath, CanonicalPath, ViewRegistryDir, RelaySourcePath = saved[0], saved[1], saved[2], saved[3]
	})
	ConfigureStore()

	legacy := LegacyCredsPath()
	writeAccessOnlyCreds(t, legacy, "account-a-access")
	writeAccessOnlyCreds(t, CanonicalPath, "account-a-access")
	sock := startAccessUnixServer(t, BuildAccessHandler(legacy))
	if got := requestAccessToken(t, sock); got != "account-a-access" {
		t.Fatalf("startup token = %q, want account-a-access", got)
	}

	writeAccessOnlyCreds(t, CanonicalPath, "account-b-access")
	if got := requestAccessToken(t, sock); got != "account-b-access" {
		t.Fatalf("after canonical replacement token = %q, want account-b-access (stale startup snapshot)", got)
	}
}

// TestClaudeAccessOnlyAdoptsNewerLegacyLoginAfterStart pins the split store's other writer: a
// newer login in the legacy shared file (an interception jail's enrollment) is adopted into the
// canonical by the next request (syncLocked, CL-D9) while the handler is live.
func TestClaudeAccessOnlyAdoptsNewerLegacyLoginAfterStart(t *testing.T) {
	upstreamCalls := failOnUpstream(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("YOLO_BROKER_STATE_DIR", filepath.Join(home, "broker-state"))
	saved := []string{RefreshLockPath, CanonicalPath, ViewRegistryDir, RelaySourcePath}
	t.Cleanup(func() {
		RefreshLockPath, CanonicalPath, ViewRegistryDir, RelaySourcePath = saved[0], saved[1], saved[2], saved[3]
	})
	ConfigureStore()

	legacy := LegacyCredsPath()
	writeAccessOnlyCreds(t, legacy, "account-a-access")
	writeAccessOnlyCreds(t, CanonicalPath, "account-a-access")
	sock := startAccessUnixServer(t, BuildAccessHandler(legacy))
	if got := requestAccessToken(t, sock); got != "account-a-access" {
		t.Fatalf("startup token = %q, want account-a-access", got)
	}

	writeAccessOnlyCreds(t, legacy, "account-b-access")
	// Set the order explicitly: two writes in quick succession can share a modification time,
	// and syncLocked adopts the legacy file only when it is strictly newer.
	canonicalInfo, err := os.Stat(CanonicalPath)
	if err != nil {
		t.Fatal(err)
	}
	newer := canonicalInfo.ModTime().Add(time.Second)
	if err := os.Chtimes(legacy, newer, newer); err != nil {
		t.Fatal(err)
	}
	if got := requestAccessToken(t, sock); got != "account-b-access" {
		t.Fatalf("after newer legacy login token = %q, want account-b-access (legacy login not adopted)", got)
	}
	canonical, err := oauthFromCreds(CanonicalPath)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := stringField(canonical, "accessToken"); got != "account-b-access" {
		t.Fatalf("canonical token = %q, want account-b-access (served without adoption)", got)
	}
	if upstreamCalls.Load() != 0 {
		t.Fatalf("upstream calls = %d, want 0", upstreamCalls.Load())
	}
}
