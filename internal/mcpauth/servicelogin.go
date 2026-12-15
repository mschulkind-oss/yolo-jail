package mcpauth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"html"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

// AuthDiscovery holds the resolved OAuth authorization and token endpoints for an
// [auth_services.<name>] registration (OQ-GS1, GS-D1).
type AuthDiscovery struct {
	Issuer                string
	AuthorizationEndpoint string
	TokenEndpoint         string
}

// DiscoverAuth resolves the authorization and token endpoints from explicit overrides and/or
// RFC 8414 / OIDC discovery at issuer.
func (c TokenClient) DiscoverAuth(ctx context.Context, issuer, explicitAuthEndpoint, explicitTokenEndpoint string) (AuthDiscovery, error) {
	if explicitAuthEndpoint != "" {
		if _, err := allowedURL(explicitAuthEndpoint); err != nil {
			return AuthDiscovery{}, fmt.Errorf("mcp-auth: invalid authorization_endpoint: %w", err)
		}
	}
	if explicitTokenEndpoint != "" {
		if _, err := allowedURL(explicitTokenEndpoint); err != nil {
			return AuthDiscovery{}, fmt.Errorf("mcp-auth: invalid token_endpoint: %w", err)
		}
	}
	if explicitAuthEndpoint != "" && explicitTokenEndpoint != "" {
		return AuthDiscovery{
			Issuer:                issuer,
			AuthorizationEndpoint: explicitAuthEndpoint,
			TokenEndpoint:         explicitTokenEndpoint,
		}, nil
	}
	if issuer == "" {
		return AuthDiscovery{}, errors.New("mcp-auth: issuer or explicit authorization_endpoint + token_endpoint are required")
	}
	issuerURL, err := allowedURL(issuer)
	if err != nil {
		return AuthDiscovery{}, err
	}
	metadata := []string{
		wellKnown(issuerURL, "oauth-authorization-server"),
		wellKnown(issuerURL, "openid-configuration"),
		strings.TrimSuffix(issuer, "/") + "/.well-known/openid-configuration",
	}
	for _, candidate := range metadata {
		var as struct {
			Issuer                string `json:"issuer"`
			AuthorizationEndpoint string `json:"authorization_endpoint"`
			TokenEndpoint         string `json:"token_endpoint"`
		}
		found, err := c.getJSON(ctx, candidate, &as)
		if err != nil {
			return AuthDiscovery{}, err
		}
		if !found {
			continue
		}
		if !sameIssuer(as.Issuer, issuer) {
			return AuthDiscovery{}, errors.New("mcp-auth: authorization server metadata names another issuer; sign-in refused")
		}
		authEP := explicitAuthEndpoint
		if authEP == "" {
			authEP = as.AuthorizationEndpoint
		}
		tokenEP := explicitTokenEndpoint
		if tokenEP == "" {
			tokenEP = as.TokenEndpoint
		}
		if authEP == "" || tokenEP == "" {
			continue
		}
		if _, err := allowedURL(authEP); err != nil {
			return AuthDiscovery{}, fmt.Errorf("mcp-auth: invalid discovered authorization_endpoint: %w", err)
		}
		if _, err := allowedURL(tokenEP); err != nil {
			return AuthDiscovery{}, fmt.Errorf("mcp-auth: invalid discovered token_endpoint: %w", err)
		}
		return AuthDiscovery{
			Issuer:                issuer,
			AuthorizationEndpoint: authEP,
			TokenEndpoint:         tokenEP,
		}, nil
	}
	return AuthDiscovery{}, fmt.Errorf("mcp-auth: no authorization server metadata found for %s", issuerURL.Redacted())
}

// CodeExchangeParams configures an OAuth authorization_code exchange on the host.
// ClientSecret is optional (empty for public clients) and is never included in errors.
type CodeExchangeParams struct {
	ClientID     string
	ClientSecret string
	Code         string
	RedirectURI  string
	CodeVerifier string
	Resource     string
	Audience     string
}

// ExchangeCode redeems an authorization code at d.TokenEndpoint using PKCE and optional
// host-only client_secret. Redirects are never followed and no secret or token appears in errors.
func (c TokenClient) ExchangeCode(ctx context.Context, d AuthDiscovery, p CodeExchangeParams) (Tokens, error) {
	if _, err := allowedURL(d.TokenEndpoint); err != nil {
		return Tokens{}, &RefreshError{Definitive: true, Reason: err.Error()}
	}
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {p.Code},
		"redirect_uri":  {p.RedirectURI},
		"client_id":     {p.ClientID},
		"code_verifier": {p.CodeVerifier},
	}
	if p.ClientSecret != "" {
		form.Set("client_secret", p.ClientSecret)
	}
	if p.Resource != "" {
		form.Set("resource", p.Resource)
	}
	if p.Audience != "" {
		form.Set("audience", p.Audience)
	}
	return c.postTokenForm(ctx, d.TokenEndpoint, form)
}

// GeneratePKCE creates a cryptographically random RFC 7636 S256 verifier and challenge pair.
func GeneratePKCE() (verifier, challenge string, err error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", "", err
	}
	verifier = base64.RawURLEncoding.EncodeToString(raw[:])
	sum := sha256.Sum256([]byte(verifier))
	challenge = base64.RawURLEncoding.EncodeToString(sum[:])
	return verifier, challenge, nil
}

// GenerateState creates a cryptographically random OAuth state parameter.
func GenerateState() (string, error) {
	var raw [24]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw[:]), nil
}

// BuildAuthURL constructs the OAuth authorization URL with PKCE S256, state, scopes,
// optional resource/audience, and generic extra_auth_params.
func BuildAuthURL(endpoint, clientID, redirectURI, state, codeChallenge string, scopes []string, extra map[string]string, resource, audience string) (string, error) {
	u, err := allowedURL(endpoint)
	if err != nil {
		return "", err
	}
	q := u.Query()
	q.Set("response_type", "code")
	q.Set("client_id", clientID)
	q.Set("redirect_uri", redirectURI)
	q.Set("state", state)
	q.Set("code_challenge", codeChallenge)
	q.Set("code_challenge_method", "S256")
	if len(scopes) > 0 {
		q.Set("scope", strings.Join(scopes, " "))
	}
	if resource != "" {
		q.Set("resource", resource)
	}
	if audience != "" {
		q.Set("audience", audience)
	}
	if len(extra) > 0 {
		keys := make([]string, 0, len(extra))
		for k := range extra {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			q.Set(k, extra[k])
		}
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// ServiceLoginSpec carries the host-side inputs for `yolo auth login <service>`.
type ServiceLoginSpec struct {
	Service               string
	Issuer                string
	AuthorizationEndpoint string
	TokenEndpoint         string
	ClientID              string
	SecretSource          ClientSecretSource
	Scopes                []string
	ExtraAuthParams       map[string]string
	CallbackPort          int
	Resource              string
	Audience              string
}

// SaveLogin persists a completed host-only service login in ServiceCustodyStore.
// client_secret is never written to disk.
func (s *ServiceCustodyStore) SaveLogin(service string, d AuthDiscovery, spec ServiceLoginSpec, tokens Tokens, now time.Time) (ServiceRecord, error) {
	if !ServiceNamePattern.MatchString(service) {
		return ServiceRecord{}, fmt.Errorf("mcp-auth: invalid service name %q", service)
	}
	lifetime := time.Duration(tokens.ExpiresIn) * time.Second
	if lifetime <= 0 {
		lifetime = defaultLifetime
	}
	expiresAtMS := now.Add(lifetime).UnixMilli()
	refreshedAt := now.UTC().Format(time.RFC3339)

	var saved ServiceRecord
	err := s.WithLock(func(file *ServiceCustodyFile) error {
		var gen uint64 = 1
		idx := -1
		for i := range file.Records {
			if file.Records[i].Service == service {
				gen = file.Records[i].Generation + 1
				idx = i
				break
			}
		}
		rec := ServiceRecord{
			Service:       service,
			Generation:    gen,
			State:         "live",
			Issuer:        d.Issuer,
			TokenEndpoint: d.TokenEndpoint,
			ClientID:      spec.ClientID,
			Resource:      spec.Resource,
			Audience:      spec.Audience,
			AccessToken:   tokens.AccessToken,
			RefreshToken:  tokens.RefreshToken,
			ExpiresAtMS:   expiresAtMS,
			LifetimeMS:    lifetime.Milliseconds(),
			RefreshedAt:   refreshedAt,
		}
		if idx >= 0 {
			file.Records[idx] = rec
		} else {
			file.Records = append(file.Records, rec)
		}
		saved = rec
		return nil
	})
	return saved, err
}

// RunServiceLogin executes the host-only PKCE + optional client_secret OAuth flow for spec,
// binding a loopback callback listener on 127.0.0.1 and persisting the resulting refresh and
// access tokens strictly in custody.
func RunServiceLogin(ctx context.Context, custody *ServiceCustodyStore, client TokenClient, spec ServiceLoginSpec, onAuthURL func(authURL string)) (ServiceRecord, error) {
	if custody == nil {
		return ServiceRecord{}, errors.New("mcp-auth: service custody store is not configured")
	}
	if !ServiceNamePattern.MatchString(spec.Service) {
		return ServiceRecord{}, fmt.Errorf("mcp-auth: invalid service name %q", spec.Service)
	}
	if ctx == nil {
		ctx = context.Background()
	}

	// Resolve host-only client_secret before opening the browser so broken secret
	// files or commands fail closed immediately.
	clientSecret, err := ResolveClientSecret(ctx, spec.SecretSource)
	if err != nil {
		return ServiceRecord{}, err
	}

	discovery, err := client.DiscoverAuth(ctx, spec.Issuer, spec.AuthorizationEndpoint, spec.TokenEndpoint)
	if err != nil {
		return ServiceRecord{}, err
	}

	verifier, challenge, err := GeneratePKCE()
	if err != nil {
		return ServiceRecord{}, err
	}
	state, err := GenerateState()
	if err != nil {
		return ServiceRecord{}, err
	}

	addr := fmt.Sprintf("127.0.0.1:%d", spec.CallbackPort)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return ServiceRecord{}, fmt.Errorf("mcp-auth: cannot listen on loopback callback %s: %w", addr, err)
	}
	defer ln.Close()

	tcpAddr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		return ServiceRecord{}, errors.New("mcp-auth: unexpected loopback listener address")
	}
	redirectURI := fmt.Sprintf("http://127.0.0.1:%d/callback", tcpAddr.Port)
	authURL, err := BuildAuthURL(discovery.AuthorizationEndpoint, spec.ClientID, redirectURI, state, challenge, spec.Scopes, spec.ExtraAuthParams, spec.Resource, spec.Audience)
	if err != nil {
		return ServiceRecord{}, err
	}

	type callbackResult struct {
		code string
		err  error
	}
	resCh := make(chan callbackResult, 1)
	var once sync.Once
	deliver := func(res callbackResult) {
		once.Do(func() { resCh <- res })
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/callback", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if errCode := q.Get("error"); errCode != "" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = fmt.Fprintf(w, "<html><body><h1>Sign-in failed</h1><p>%s</p><p>You may close this tab.</p></body></html>", html.EscapeString(errCode))
			deliver(callbackResult{err: fmt.Errorf("mcp-auth: authorization rejected (%s)", errCode)})
			return
		}
		gotState := q.Get("state")
		if subtle.ConstantTimeCompare([]byte(gotState), []byte(state)) != 1 {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = fmt.Fprint(w, "<html><body><h1>Sign-in failed</h1><p>State mismatch. You may close this tab.</p></body></html>")
			deliver(callbackResult{err: errors.New("mcp-auth: OAuth callback state mismatch")})
			return
		}
		code := q.Get("code")
		if code == "" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = fmt.Fprint(w, "<html><body><h1>Sign-in failed</h1><p>Missing authorization code. You may close this tab.</p></body></html>")
			deliver(callbackResult{err: errors.New("mcp-auth: OAuth callback missing code")})
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprintf(w, "<html><body><h1>Signed in to %s</h1><p>Credentials stored in host custody. You may close this tab.</p></body></html>", html.EscapeString(spec.Service))
		deliver(callbackResult{code: code})
	})

	srv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		_ = srv.Serve(ln)
	}()
	defer func() {
		shutCtx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
	}()

	if onAuthURL != nil {
		onAuthURL(authURL)
	}

	var code string
	select {
	case <-ctx.Done():
		return ServiceRecord{}, fmt.Errorf("mcp-auth: sign-in cancelled or timed out: %w", ctx.Err())
	case res := <-resCh:
		if res.err != nil {
			return ServiceRecord{}, res.err
		}
		code = res.code
	}

	tokens, err := client.ExchangeCode(ctx, discovery, CodeExchangeParams{
		ClientID:     spec.ClientID,
		ClientSecret: clientSecret,
		Code:         code,
		RedirectURI:  redirectURI,
		CodeVerifier: verifier,
		Resource:     spec.Resource,
		Audience:     spec.Audience,
	})
	if err != nil {
		return ServiceRecord{}, err
	}
	return custody.SaveLogin(spec.Service, discovery, spec, tokens, time.Now())
}
