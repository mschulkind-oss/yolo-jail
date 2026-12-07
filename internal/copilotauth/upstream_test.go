package copilotauth

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestUpstreamExchangeURLAndHeaders(t *testing.T) {
	u := Upstream{}
	if got := u.ExchangeURL(""); got != "https://api.github.com/copilot_internal/v2/token" {
		t.Errorf("ExchangeURL(\"\") = %q", got)
	}
	if got := u.ExchangeURL("ghe.example.com"); got != "https://api.ghe.example.com/copilot_internal/v2/token" {
		t.Errorf("ExchangeURL(ghe) = %q", got)
	}

	var gotMethod, gotAuth string
	gotHeaders := map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotAuth = r.Header.Get("Authorization")
		for k := range CopilotHeaders {
			gotHeaders[k] = r.Header.Get(k)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"token":"tid=ok;proxy-ep=proxy.individual.githubcopilot.com","expires_at":1800001800}`))
	}))
	defer srv.Close()

	u.TokenURL = srv.URL
	tok, err := u.Exchange(context.Background(), "ghu_abc", "")
	if err != nil {
		t.Fatalf("Exchange: %v", err)
	}
	if gotMethod != http.MethodGet || gotAuth != "Bearer ghu_abc" {
		t.Errorf("method=%q auth=%q", gotMethod, gotAuth)
	}
	for k, want := range CopilotHeaders {
		if gotHeaders[k] != want {
			t.Errorf("header %s = %q, want %q", k, gotHeaders[k], want)
		}
	}
	if tok.ExpiresAt != 1800001800 {
		t.Errorf("ExpiresAt = %d, want 1800001800", tok.ExpiresAt)
	}
}

func TestUpstreamStatusMapping(t *testing.T) {
	for _, code := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(code)
		}))
		_, err := (Upstream{TokenURL: srv.URL}).Exchange(context.Background(), "ghu_abc", "")
		srv.Close()
		if !errors.Is(err, ErrLoginRequired) {
			t.Errorf("HTTP %d -> %v, want ErrLoginRequired", code, err)
		}
	}

	for _, code := range []int{http.StatusTooManyRequests, http.StatusInternalServerError, http.StatusBadGateway} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(code)
		}))
		_, err := (Upstream{TokenURL: srv.URL}).Exchange(context.Background(), "ghu_abc", "")
		srv.Close()
		var upErr *UpstreamError
		if !errors.As(err, &upErr) || upErr.StatusCode != code {
			t.Errorf("HTTP %d -> %v, want *UpstreamError", code, err)
		}
	}
}
