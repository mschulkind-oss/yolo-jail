package copilotauth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const DefaultUpstreamTimeout = 15 * time.Second

// CopilotHeaders are the standard headers required by GitHub Copilot endpoints.
var CopilotHeaders = map[string]string{
	"User-Agent":             "GitHubCopilotChat/0.35.0",
	"Editor-Version":         "vscode/1.107.0",
	"Editor-Plugin-Version":  "copilot-chat/0.35.0",
	"Copilot-Integration-Id": "vscode-chat",
}

// UpstreamError indicates a transient upstream failure (429/5xx/network/malformed response).
type UpstreamError struct {
	StatusCode int
	Err        error
}

func (e *UpstreamError) Error() string {
	if e.Err != nil {
		return e.Err.Error()
	}
	return fmt.Sprintf("GitHub Copilot upstream error (HTTP %d)", e.StatusCode)
}

func (e *UpstreamError) Unwrap() error { return e.Err }

// Upstream exchanges a GitHub OAuth token for a short-lived Copilot API token.
type Upstream struct {
	// TokenURL overrides the exchange URL (for tests). When empty, Exchange
	// targets https://api.<domain>/copilot_internal/v2/token.
	TokenURL string
	Client   *http.Client
}

func (u Upstream) client() *http.Client {
	if u.Client != nil {
		return u.Client
	}
	return &http.Client{Timeout: DefaultUpstreamTimeout}
}

// ExchangeURL returns the Copilot token exchange URL for enterpriseDomain
// (empty means github.com).
func (u Upstream) ExchangeURL(enterpriseDomain string) string {
	if u.TokenURL != "" {
		return u.TokenURL
	}
	domain := "github.com"
	if enterpriseDomain != "" {
		domain = enterpriseDomain
	}
	return "https://api." + domain + "/copilot_internal/v2/token"
}

type copilotTokenResponse struct {
	Token     string `json:"token"`
	ExpiresAt int64  `json:"expires_at"`
}

func (u Upstream) Exchange(ctx context.Context, githubToken, enterpriseDomain string) (ExchangedToken, error) {
	if githubToken == "" {
		return ExchangedToken{}, ErrLoginRequired
	}
	reqCtx, cancel := context.WithTimeout(ctx, DefaultUpstreamTimeout)
	defer cancel()

	endpoint := u.ExchangeURL(enterpriseDomain)
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return ExchangedToken{}, &UpstreamError{Err: err}
	}
	req.Header.Set("Authorization", "Bearer "+githubToken)
	req.Header.Set("Accept", "application/json")
	for k, v := range CopilotHeaders {
		req.Header.Set(k, v)
	}

	resp, err := u.client().Do(req)
	if err != nil {
		return ExchangedToken{}, &UpstreamError{Err: fmt.Errorf("request Copilot token: %w", err)}
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxStateReadBytes))
	if err != nil {
		return ExchangedToken{}, &UpstreamError{Err: fmt.Errorf("read Copilot token response: %w", err)}
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return ExchangedToken{}, fmt.Errorf("%w (GitHub returned HTTP %d)", ErrLoginRequired, resp.StatusCode)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return ExchangedToken{}, &UpstreamError{
			StatusCode: resp.StatusCode,
			Err:        fmt.Errorf("GitHub Copilot token endpoint returned HTTP %d", resp.StatusCode),
		}
	}

	var decoded copilotTokenResponse
	if err := json.Unmarshal(body, &decoded); err != nil {
		return ExchangedToken{}, &UpstreamError{
			StatusCode: resp.StatusCode,
			Err:        errors.New("GitHub Copilot token endpoint returned invalid JSON"),
		}
	}
	if decoded.Token == "" {
		return ExchangedToken{}, &UpstreamError{
			StatusCode: resp.StatusCode,
			Err:        errors.New("GitHub Copilot token response omitted token"),
		}
	}
	expiresAt := decoded.ExpiresAt
	if expiresAt <= 0 {
		expiresAt = parseTokenExpiry(decoded.Token)
	}
	if expiresAt <= 0 {
		return ExchangedToken{}, &UpstreamError{
			StatusCode: resp.StatusCode,
			Err:        errors.New("GitHub Copilot token response omitted expires_at"),
		}
	}
	return ExchangedToken{
		CopilotToken: decoded.Token,
		ExpiresAt:    expiresAt,
	}, nil
}

func parseTokenExpiry(copilotToken string) int64 {
	for _, part := range strings.Split(copilotToken, ";") {
		part = strings.TrimSpace(part)
		if !strings.HasPrefix(part, "exp=") {
			continue
		}
		v, err := strconv.ParseInt(strings.TrimSpace(strings.TrimPrefix(part, "exp=")), 10, 64)
		if err == nil && v > 0 {
			return v
		}
	}
	return 0
}
