package copilotauth

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"
)

// TestAccessHandlerServesCredentialsReplacedAfterStart pins the copilot-auth --access-only
// path: the handler is built once over the broker, the credentials are replaced on disk by a
// later login (Broker.Replace, the operator path) while it is live, and the next token request
// serves the replacement account's Copilot token and generation, not the startup snapshot.
func TestAccessHandlerServesCredentialsReplacedAfterStart(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	now := time.Unix(1_800_000_000, 0)
	b := Broker{
		StatePath: filepath.Join(dir, StateFileName),
		LockPath:  filepath.Join(dir, LockFileName),
		Now:       func() time.Time { return now },
		Exchanger: fakeExchanger{fn: func(ctx context.Context, gh, ent string) (ExchangedToken, error) {
			t.Errorf("exchanger must not run: the replaced token is still fresh")
			return ExchangedToken{}, nil
		}},
	}
	h := NewAccessHandler(b)
	exp := now.Add(30 * time.Minute).Unix()

	if _, err := b.Replace("ghu_account_a", "", ExchangedToken{CopilotToken: "copilot-account-a", ExpiresAt: exp}); err != nil {
		t.Fatal(err)
	}
	if got := accessTokenFrom(t, h); got.CopilotToken != "copilot-account-a" || got.Generation != 1 {
		t.Fatalf("startup token = %+v, want copilot-account-a generation 1", got)
	}

	if _, err := b.Replace("ghu_account_b", "", ExchangedToken{CopilotToken: "copilot-account-b", ExpiresAt: exp}); err != nil {
		t.Fatal(err)
	}
	if got := accessTokenFrom(t, h); got.CopilotToken != "copilot-account-b" || got.Generation != 2 {
		t.Fatalf("after re-login token = %+v, want copilot-account-b generation 2 (stale startup snapshot)", got)
	}
}

func accessTokenFrom(t *testing.T, h http.Handler) TokenResult {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/token", bytes.NewBufferString(`{}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /v1/token code = %d, body=%s", rec.Code, rec.Body.String())
	}
	var res TokenResult
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	return res
}
