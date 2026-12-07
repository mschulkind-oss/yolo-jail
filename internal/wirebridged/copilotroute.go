package wirebridged

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/copilotauth"
	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/svcendpoint"
)

const (
	// DefaultViaListenAddr is the default loopback address wire-bridge's via listener
	// binds in jails when no profile's via_address has already selected one.
	DefaultViaListenAddr = "127.0.0.1:8216"

	// CopilotRoutePrefix is the provider-scoped path prefix on via_address for GitHub
	// Copilot inference (docs/reference/agent-credentials.md#CWB-D4).
	CopilotRoutePrefix = "/provider/github-copilot"

	// CopilotHostSocketEnv is the private AF_UNIX socket path handed to wire-bridge's
	// host half for contacting copilot-auth-broker.
	CopilotHostSocketEnv = "YOLO_COPILOT_AUTH_HOST_SOCKET"

	// CopilotBridgeURLEnv is the launch-injected URL pointing pi at wire-bridge's
	// /provider/github-copilot route.
	CopilotBridgeURLEnv = "YOLO_PI_COPILOT_BRIDGE_URL"

	copilotRefreshMargin        = copilotauth.DefaultRefreshLead
	copilotBrokerDialTimeout    = 5 * time.Second
	copilotBrokerRequestTimeout = 20 * time.Second
)

// CopilotBrokerEndpointEnv is the loopback-TLS endpoint file env var for
// copilot-auth-broker in jails (YOLO_SERVICE_COPILOT_AUTH_BROKER_ENDPOINT).
var CopilotBrokerEndpointEnv = paths.ServiceEnvVarPrefix + "COPILOT_AUTH_BROKER" + paths.ServiceEnvVarSuffix

// copilotPlan describes whether /provider/github-copilot/<subpath> is active on
// via_address and how wire-bridge contacts copilot-auth-broker.
type copilotPlan struct {
	Active     bool
	ListenAddr string
	Endpoint   string
	HostSocket string
}

type copilotBrokerSource struct {
	Endpoint   string
	HostSocket string
}

func (s copilotBrokerSource) wired() bool {
	return s.Endpoint != "" || s.HostSocket != ""
}

func copilotBrokerSourceFor(e *entrypoint.Env) copilotBrokerSource {
	if e == nil {
		return copilotBrokerSource{}
	}
	if hostHalf(e) {
		return copilotBrokerSource{HostSocket: e.Getenv(CopilotHostSocketEnv)}
	}
	return copilotBrokerSource{Endpoint: e.Getenv(CopilotBrokerEndpointEnv)}
}

// copilotOperationalHeaders are the caller-supplied headers preserved when
// forwarding /provider/github-copilot/<subpath> requests upstream.
var copilotOperationalHeaders = []string{
	"Content-Type",
	"Accept",
	"Anthropic-Version",
	"Anthropic-Beta",
	"X-GitHub-Api-Version",
	"Copilot-Vision-Request",
	"X-Initiator",
	"Openai-Intent",
}

// hopByHopHeaders are never copied from upstream responses.
var hopByHopHeaders = map[string]bool{
	"Connection":          true,
	"Keep-Alive":          true,
	"Proxy-Authenticate":  true,
	"Proxy-Authorization": true,
	"Te":                  true,
	"Trailers":            true,
	"Transfer-Encoding":   true,
	"Upgrade":             true,
}

type brokerLoginRequiredError struct {
	message string
}

func (e *brokerLoginRequiredError) Error() string { return e.message }

type brokerUnavailableError struct {
	status  int
	message string
}

func (e *brokerUnavailableError) Error() string { return e.message }

type tokenRefreshCall struct {
	done     chan struct{}
	force    bool
	staleGen uint64
	res      copilotauth.TokenResult
	err      error
}

// copilotTokenCache caches the short-lived Copilot API token in memory under a
// mutex/singleflight with a 5m proactive refresh margin.
type copilotTokenCache struct {
	mu       sync.Mutex
	cached   copilotauth.TokenResult
	inflight *tokenRefreshCall
	now      func() time.Time
	fetch    func(ctx context.Context, req copilotauth.TokenRequest) (copilotauth.TokenResult, error)
}

func newCopilotTokenCache(fetch func(ctx context.Context, req copilotauth.TokenRequest) (copilotauth.TokenResult, error)) *copilotTokenCache {
	return &copilotTokenCache{
		now:   time.Now,
		fetch: fetch,
	}
}

func (c *copilotTokenCache) isFreshLocked(now time.Time) bool {
	if c.cached.CopilotToken == "" || c.cached.APIBaseURL == "" || c.cached.ExpiresAt <= 0 {
		return false
	}
	return now.Add(copilotRefreshMargin).Before(time.Unix(c.cached.ExpiresAt, 0))
}

func (c *copilotTokenCache) getToken(ctx context.Context) (copilotauth.TokenResult, error) {
	for {
		c.mu.Lock()
		if c.isFreshLocked(c.now()) {
			res := c.cached
			c.mu.Unlock()
			return res, nil
		}
		if call := c.inflight; call != nil {
			c.mu.Unlock()
			select {
			case <-call.done:
				return call.res, call.err
			case <-ctx.Done():
				return copilotauth.TokenResult{}, ctx.Err()
			}
		}
		call := &tokenRefreshCall{done: make(chan struct{})}
		c.inflight = call
		c.mu.Unlock()

		// Use a detached context bounded by copilotBrokerRequestTimeout so one
		// caller cancelling does not abort an in-flight broker fetch shared by others.
		fetchCtx, cancel := context.WithTimeout(context.Background(), copilotBrokerRequestTimeout)
		res, err := c.fetch(fetchCtx, copilotauth.TokenRequest{})
		cancel()

		c.mu.Lock()
		if err == nil {
			c.cached = res
		}
		call.res = res
		call.err = err
		c.inflight = nil
		close(call.done)
		c.mu.Unlock()

		if ctx.Err() != nil {
			return copilotauth.TokenResult{}, ctx.Err()
		}
		return res, err
	}
}

func (c *copilotTokenCache) refreshToken(ctx context.Context, staleGen uint64) (copilotauth.TokenResult, error) {
	for {
		c.mu.Lock()
		if c.cached.CopilotToken != "" && c.cached.Generation > staleGen && c.isFreshLocked(c.now()) {
			res := c.cached
			c.mu.Unlock()
			return res, nil
		}
		if call := c.inflight; call != nil {
			if call.force && call.staleGen >= staleGen {
				c.mu.Unlock()
				select {
				case <-call.done:
					return call.res, call.err
				case <-ctx.Done():
					return copilotauth.TokenResult{}, ctx.Err()
				}
			}
			// Wait for the non-forced or older in-flight call to finish, then re-check.
			c.mu.Unlock()
			select {
			case <-call.done:
				continue
			case <-ctx.Done():
				return copilotauth.TokenResult{}, ctx.Err()
			}
		}
		call := &tokenRefreshCall{
			done:     make(chan struct{}),
			force:    true,
			staleGen: staleGen,
		}
		c.inflight = call
		c.mu.Unlock()

		fetchCtx, cancel := context.WithTimeout(context.Background(), copilotBrokerRequestTimeout)
		res, err := c.fetch(fetchCtx, copilotauth.TokenRequest{
			ForceRefresh:    true,
			StaleGeneration: staleGen,
		})
		cancel()

		c.mu.Lock()
		if err == nil {
			c.cached = res
		}
		call.res = res
		call.err = err
		c.inflight = nil
		close(call.done)
		c.mu.Unlock()

		if ctx.Err() != nil {
			return copilotauth.TokenResult{}, ctx.Err()
		}
		return res, err
	}
}

func newCopilotBrokerFetcher(dial func(ctx context.Context) (net.Conn, error)) func(context.Context, copilotauth.TokenRequest) (copilotauth.TokenResult, error) {
	client := &http.Client{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return dial(ctx)
			},
			DisableKeepAlives: true,
		},
	}
	return func(ctx context.Context, reqBody copilotauth.TokenRequest) (copilotauth.TokenResult, error) {
		payload, err := json.Marshal(reqBody)
		if err != nil {
			return copilotauth.TokenResult{}, &brokerUnavailableError{
				status:  http.StatusBadGateway,
				message: "wire-bridge: encode copilot-auth-broker request: " + err.Error(),
			}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://copilot-auth-broker/v1/token", bytes.NewReader(payload))
		if err != nil {
			return copilotauth.TokenResult{}, &brokerUnavailableError{
				status:  http.StatusBadGateway,
				message: "wire-bridge: build copilot-auth-broker request: " + err.Error(),
			}
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			return copilotauth.TokenResult{}, &brokerUnavailableError{
				status:  http.StatusBadGateway,
				message: "wire-bridge: copilot-auth-broker unreachable: " + err.Error(),
			}
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(io.LimitReader(resp.Body, copilotauth.MaxStateReadBytes))
		if err != nil {
			return copilotauth.TokenResult{}, &brokerUnavailableError{
				status:  http.StatusBadGateway,
				message: "wire-bridge: read copilot-auth-broker response: " + err.Error(),
			}
		}
		if resp.StatusCode == http.StatusUnauthorized {
			var errPayload struct {
				Error   string `json:"error"`
				Message string `json:"message"`
			}
			_ = json.Unmarshal(body, &errPayload)
			msg := errPayload.Message
			if msg == "" || (!strings.Contains(msg, "yolo copilot-auth login") && !strings.Contains(msg, "yolo copilot-auth import")) {
				msg = copilotauth.ErrLoginRequired.Error()
			}
			return copilotauth.TokenResult{}, &brokerLoginRequiredError{message: msg}
		}
		if resp.StatusCode != http.StatusOK {
			status := http.StatusBadGateway
			if resp.StatusCode == http.StatusServiceUnavailable {
				status = http.StatusServiceUnavailable
			}
			var errPayload struct {
				Message string `json:"message"`
			}
			_ = json.Unmarshal(body, &errPayload)
			msg := errPayload.Message
			if msg == "" {
				msg = fmt.Sprintf("copilot-auth-broker returned HTTP %d", resp.StatusCode)
			}
			return copilotauth.TokenResult{}, &brokerUnavailableError{
				status:  status,
				message: "wire-bridge: " + msg,
			}
		}
		var res copilotauth.TokenResult
		if err := json.Unmarshal(body, &res); err != nil {
			return copilotauth.TokenResult{}, &brokerUnavailableError{
				status:  http.StatusBadGateway,
				message: "wire-bridge: decode copilot-auth-broker response: " + err.Error(),
			}
		}
		if res.CopilotToken == "" || res.APIBaseURL == "" {
			return copilotauth.TokenResult{}, &brokerUnavailableError{
				status:  http.StatusBadGateway,
				message: "wire-bridge: copilot-auth-broker returned incomplete token response",
			}
		}
		return res, nil
	}
}

func newCopilotHandler(endpointPath string) *copilotRouteHandler {
	fetch := newCopilotBrokerFetcher(func(_ context.Context) (net.Conn, error) {
		return svcendpoint.Dial(endpointPath, copilotBrokerDialTimeout)
	})
	return newCopilotHandlerWithCache(newCopilotTokenCache(fetch))
}

func newCopilotHandlerUnix(socketPath string) *copilotRouteHandler {
	fetch := newCopilotBrokerFetcher(func(ctx context.Context) (net.Conn, error) {
		var d net.Dialer
		d.Timeout = copilotBrokerDialTimeout
		return d.DialContext(ctx, "unix", socketPath)
	})
	return newCopilotHandlerWithCache(newCopilotTokenCache(fetch))
}

func newCopilotHandlerWithCache(cache *copilotTokenCache) *copilotRouteHandler {
	return &copilotRouteHandler{
		cache:  cache,
		client: &http.Client{Transport: observedUpstream},
	}
}

type copilotRouteHandler struct {
	cache  *copilotTokenCache
	client *http.Client
}

func (h *copilotRouteHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	tail, ok := strings.CutPrefix(r.URL.Path, CopilotRoutePrefix)
	if !ok || !strings.HasPrefix(tail, "/") {
		writeOpenAIError(w, http.StatusNotFound, "invalid_request_error",
			fmt.Sprintf("wire-bridge: no route for %q", r.URL.Path))
		return
	}
	if !canonicalViaTail(tail) || strings.Contains(tail, "\\") {
		writeOpenAIError(w, http.StatusBadRequest, "invalid_request_error",
			fmt.Sprintf("wire-bridge: %q is not a valid path — it contains traversal or non-canonical segments", r.URL.Path))
		return
	}
	if !isAllowedCopilotRoute(r.Method, tail) {
		writeOpenAIError(w, http.StatusNotFound, "invalid_request_error",
			fmt.Sprintf("wire-bridge: %s %s is not an allowed GitHub Copilot route", r.Method, tail))
		return
	}

	body, err := io.ReadAll(io.LimitReader(r.Body, maxViaBody+1))
	if err != nil {
		writeOpenAIError(w, http.StatusBadRequest, "invalid_request_error", "wire-bridge: reading the request body: "+err.Error())
		return
	}
	if len(body) > maxViaBody {
		writeOpenAIError(w, http.StatusRequestEntityTooLarge, "invalid_request_error",
			fmt.Sprintf("wire-bridge: the request body exceeds %d bytes", maxViaBody))
		return
	}

	tok, err := h.cache.getToken(r.Context())
	if err != nil {
		h.writeBrokerError(w, err)
		return
	}

	resp, err := h.doUpstream(r, tail, body, tok)
	if err == nil && resp.StatusCode == http.StatusUnauthorized {
		_ = resp.Body.Close()
		tok, err = h.cache.refreshToken(r.Context(), tok.Generation)
		if err != nil {
			h.writeBrokerError(w, err)
			return
		}
		resp, err = h.doUpstream(r, tail, body, tok)
	}
	if err != nil {
		if errors.Is(err, errViaHeaderTimeout) {
			logf("github-copilot route: upstream %s %s", tok.APIBaseURL, err)
			writeOpenAIError(w, http.StatusGatewayTimeout, "api_error",
				"wire-bridge: the upstream "+tok.APIBaseURL+" "+err.Error())
			return
		}
		if errors.Is(err, context.Canceled) && r.Context().Err() != nil {
			return
		}
		logf("github-copilot route: upstream %s: %v", tok.APIBaseURL, err)
		writeOpenAIError(w, http.StatusBadGateway, "api_error",
			"wire-bridge: the upstream "+tok.APIBaseURL+" could not be reached: "+err.Error())
		return
	}
	defer resp.Body.Close()

	for k, vals := range resp.Header {
		if hopByHopHeaders[http.CanonicalHeaderKey(k)] {
			continue
		}
		for _, v := range vals {
			w.Header().Add(k, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	flusher, _ := w.(http.Flusher)
	buf := make([]byte, 32<<10)
	var copied int64
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			copied += int64(n)
			if _, werr := w.Write(buf[:n]); werr != nil {
				return
			}
			if flusher != nil {
				flusher.Flush()
			}
		}
		if rerr == nil {
			continue
		}
		if errors.Is(rerr, io.EOF) || r.Context().Err() != nil {
			return
		}
		logf("github-copilot route: upstream %s: the response stream ended early after %d bytes: %v — "+
			"aborting the agent's connection so it sees a failure, not a finished reply",
			tok.APIBaseURL, copied, rerr)
		if r.Context().Value(http.ServerContextKey) != nil {
			panic(http.ErrAbortHandler)
		}
		return
	}
}

func (h *copilotRouteHandler) doUpstream(r *http.Request, tail string, body []byte, tok copilotauth.TokenResult) (*http.Response, error) {
	base, err := url.Parse(tok.APIBaseURL)
	if err != nil {
		return nil, err
	}
	target := base.JoinPath(tail)
	target.RawQuery = r.URL.RawQuery
	return sendHeaderBounded(r.Context(), h.client, func(ctx context.Context) (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, r.Method, target.String(), bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		for _, k := range copilotOperationalHeaders {
			if v := r.Header.Get(k); v != "" {
				req.Header.Set(k, v)
			}
		}
		req.Header.Set("Authorization", "Bearer "+tok.CopilotToken)
		for k, v := range copilotauth.CopilotHeaders {
			req.Header.Set(k, v)
		}
		return req, nil
	})
}

func (h *copilotRouteHandler) writeBrokerError(w http.ResponseWriter, err error) {
	var loginErr *brokerLoginRequiredError
	if errors.As(err, &loginErr) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"error": map[string]any{
				"message": loginErr.message,
				"type":    "authentication_error",
				"code":    "login_required",
			},
		})
		return
	}
	var unavailErr *brokerUnavailableError
	if errors.As(err, &unavailErr) {
		writeOpenAIError(w, unavailErr.status, "api_error", unavailErr.message)
		return
	}
	writeOpenAIError(w, http.StatusBadGateway, "api_error", "wire-bridge: copilot-auth-broker error: "+err.Error())
}

func combineViaHandlers(agentMux, copilotHandler http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == CopilotRoutePrefix || strings.HasPrefix(r.URL.Path, CopilotRoutePrefix+"/") {
			copilotHandler.ServeHTTP(w, r)
			return
		}
		if agentMux != nil {
			agentMux.ServeHTTP(w, r)
			return
		}
		writeOpenAIError(w, http.StatusNotFound, "invalid_request_error",
			fmt.Sprintf("wire-bridge: no route for %q", r.URL.Path))
	})
}

func isAllowedCopilotRoute(method, tail string) bool {
	switch method {
	case http.MethodPost:
		switch tail {
		case "/chat/completions", "/responses", "/v1/messages", "/v1/decisions", "/v1/systemone":
			return true
		}
		if rest, ok := strings.CutPrefix(tail, "/models/"); ok {
			if id, ok := strings.CutSuffix(rest, "/policy"); ok {
				return id != "" && !strings.Contains(id, "/")
			}
		}
		return false
	case http.MethodGet:
		return tail == "/models"
	default:
		return false
	}
}
