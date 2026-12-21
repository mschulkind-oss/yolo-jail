package httpauthproxy

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"unicode"

	"github.com/mschulkind-oss/yolo-jail/internal/loopholedecl"
	"github.com/mschulkind-oss/yolo-jail/internal/loopholegrant"
)

type preambleContextKey struct{}

// ConnectionIdentity carries host-asserted identity from the svcendpoint connection
// preamble (and is populated only on connections that arrived behind svcendpoint's front).
type ConnectionIdentity struct {
	JailID  string
	Service string
}

// WithConnectionIdentity attaches host-asserted connection identity to ctx.
func WithConnectionIdentity(ctx context.Context, id ConnectionIdentity) context.Context {
	return WithConnectionIdentityProvider(ctx, func() ConnectionIdentity { return id })
}

// WithConnectionIdentityProvider attaches a lazy host-asserted connection identity
// provider to ctx (evaluated when handling a request, after the preamble has been read).
func WithConnectionIdentityProvider(ctx context.Context, fn func() ConnectionIdentity) context.Context {
	return context.WithValue(ctx, preambleContextKey{}, fn)
}

// ConnectionIdentityFromContext returns the host-asserted connection identity from ctx.
func ConnectionIdentityFromContext(ctx context.Context) (ConnectionIdentity, bool) {
	fn, ok := ctx.Value(preambleContextKey{}).(func() ConnectionIdentity)
	if !ok || fn == nil {
		return ConnectionIdentity{}, false
	}
	return fn(), true
}

// Policy configures the HTTP and SSE reverse proxy handler.
type Policy struct {
	UpstreamURL          *url.URL
	TokenFile            string
	AuthService          string
	ServiceTokenProvider func(ctx context.Context, service string) (string, error)
	GrantedAuthServices  []string
	// LiveAuthServiceGrant re-resolves the workspace's grant per request (host config plus the
	// approval record). Nil denies every auth_service request: the grant fails closed.
	LiveAuthServiceGrant func(workspace, service string) error
	AllowedRoutes        []string
	AllowedRoutesSet     bool
	AllowedMethods       []string
	AllowedMethodsSet    bool
	StripHeaders         []string
	InjectHeaders        []loopholedecl.HTTPProxyInjectHeader
	Actor                string
	Workspace            string
	Grants               *loopholegrant.Block
	Transport            http.RoundTripper
}

// Proxy is a host-side HTTP and SSE reverse proxy that enforces route/method ceilings,
// reads token_file strictly on the host per request, strips jail-supplied auth/identity
// headers, injects host-derived headers, disables redirects, and streams SSE chunks.
type Proxy struct {
	policy Policy
	client *http.Client
	strip  map[string]bool
}

// NewProxy constructs a Proxy from policy. Redirects are always disabled via
// http.ErrUseLastResponse.
func NewProxy(policy Policy) *Proxy {
	transport := policy.Transport
	if transport == nil {
		transport = http.DefaultTransport
	}
	client := &http.Client{
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	strip := make(map[string]bool, len(policy.StripHeaders)+len(policy.InjectHeaders)+1)
	strip["authorization"] = true
	for _, h := range policy.StripHeaders {
		strip[strings.ToLower(h)] = true
	}
	for _, h := range policy.InjectHeaders {
		strip[strings.ToLower(h.Name)] = true
	}
	return &Proxy{
		policy: policy,
		client: client,
		strip:  strip,
	}
}

// ServeHTTP handles one incoming HTTP or SSE request from the jail.
func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if p.policy.Grants != nil && len(p.policy.Grants.Kinds) > 0 && !hasAnyGrant(p.policy.Grants) {
		http.Error(w, "http-auth-proxy: access to this service has not been granted for this workspace", http.StatusForbidden)
		return
	}

	if p.policy.AllowedMethodsSet && !MethodWithinCeiling(r.Method, p.policy.AllowedMethods) {
		http.Error(w, "http-auth-proxy: HTTP method is not allowed by the configured ceiling", http.StatusForbidden)
		return
	}

	if p.policy.AllowedRoutesSet {
		reqPath, ok := cleanRequestPath(r.URL.Path, r.URL.RawPath)
		if !ok || !RouteWithinCeiling(reqPath, p.policy.AllowedRoutes) {
			http.Error(w, "http-auth-proxy: request route is not allowed by the configured ceiling", http.StatusForbidden)
			return
		}
	}

	var token string
	if p.policy.AuthService != "" {
		if !p.authServiceGranted() {
			http.Error(w, fmt.Sprintf("http-auth-proxy: auth_service %q is not granted for this workspace (default-off); request it with `yolo request auth_services %s` and allow it with `yolo allow auth_services on_request %s`",
				p.policy.AuthService, p.policy.AuthService, p.policy.AuthService), http.StatusForbidden)
			return
		}
		if p.policy.ServiceTokenProvider == nil {
			http.Error(w, "http-auth-proxy: auth_service token provider is not configured on the host", http.StatusBadGateway)
			return
		}
		var err error
		token, err = p.policy.ServiceTokenProvider(r.Context(), p.policy.AuthService)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
	} else {
		var err error
		token, err = ReadFencedTokenFile(p.policy.TokenFile)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
	}

	target := joinUpstreamURL(p.policy.UpstreamURL, r.URL)
	outReq, err := http.NewRequestWithContext(r.Context(), r.Method, target.String(), r.Body)
	if err != nil {
		http.Error(w, "http-auth-proxy: could not construct upstream request", http.StatusBadGateway)
		return
	}
	outReq.ContentLength = r.ContentLength
	outReq.Host = p.policy.UpstreamURL.Host

	copyAllowedRequestHeaders(outReq.Header, r.Header, p.strip)
	outReq.Header.Set("Authorization", "Bearer "+token)

	connID, _ := ConnectionIdentityFromContext(r.Context())
	for _, h := range p.policy.InjectHeaders {
		val := expandInjectHeaderValue(h.Value, p.policy, connID)
		val = sanitizeHeaderValue(val)
		if val != "" {
			outReq.Header.Set(h.Name, val)
		}
	}

	resp, err := p.client.Do(outReq)
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		http.Error(w, "http-auth-proxy: upstream request failed", http.StatusBadGateway)
		return
	}
	defer func() { _ = resp.Body.Close() }()

	copyAllowedResponseHeaders(w.Header(), resp.Header)
	w.WriteHeader(resp.StatusCode)

	if isEventStream(resp.Header.Get("Content-Type")) {
		streamEventResponse(w, resp.Body)
		return
	}
	_, _ = io.Copy(w, resp.Body)
}

// authServiceGranted re-resolves the grant on every live request (GS-D5): a revoked
// approval or a withdrawn ceiling refuses the next request, with no reuse of loopholegrant.
// The launch-frozen set must also hold; it can only narrow, never widen, the live answer.
func (p *Proxy) authServiceGranted() bool {
	if p.policy.GrantedAuthServices != nil && !slices.Contains(p.policy.GrantedAuthServices, p.policy.AuthService) {
		return false
	}
	if p.policy.LiveAuthServiceGrant == nil {
		return false
	}
	return p.policy.LiveAuthServiceGrant(p.policy.Workspace, p.policy.AuthService) == nil
}

func hasAnyGrant(b *loopholegrant.Block) bool {
	if b == nil {
		return false
	}
	for _, k := range b.Kinds {
		if k.Standing == loopholegrant.Granted {
			return true
		}
	}
	return false
}

func cleanRequestPath(p, rawPath string) (string, bool) {
	if hasDotDotSegment(p) || (rawPath != "" && hasDotDotSegment(rawPath)) {
		return "", false
	}
	if p == "" {
		return "/", true
	}
	cleaned := path.Clean("/" + p)
	if strings.HasSuffix(p, "/") && cleaned != "/" {
		cleaned += "/"
	}
	return cleaned, true
}

func hasDotDotSegment(p string) bool {
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." || strings.EqualFold(seg, "%2e%2e") || strings.EqualFold(seg, "%2e.") || strings.EqualFold(seg, ".%2e") {
			return true
		}
	}
	return false
}

func joinUpstreamURL(base, req *url.URL) *url.URL {
	out := *base
	out.Path = singleJoiningSlash(base.Path, req.Path)
	out.RawPath = ""
	out.RawQuery = req.RawQuery
	return &out
}

func singleJoiningSlash(a, b string) string {
	if a == "" {
		if b == "" {
			return "/"
		}
		if strings.HasPrefix(b, "/") {
			return b
		}
		return "/" + b
	}
	if b == "" {
		return a
	}
	aslash := strings.HasSuffix(a, "/")
	bslash := strings.HasPrefix(b, "/")
	switch {
	case aslash && bslash:
		return a + b[1:]
	case !aslash && !bslash:
		return a + "/" + b
	default:
		return a + b
	}
}

func copyAllowedRequestHeaders(dst, src http.Header, strip map[string]bool) {
	connTokens := connectionHeaderTokens(src)
	for name, values := range src {
		folded := strings.ToLower(name)
		if isHopByHopHeader(folded) || connTokens[folded] {
			continue
		}
		if strings.HasPrefix(folded, "proxy-") || strings.HasPrefix(folded, "yolo-") {
			continue
		}
		if strip[folded] {
			continue
		}
		for _, v := range values {
			dst.Add(name, v)
		}
	}
}

func copyAllowedResponseHeaders(dst, src http.Header) {
	connTokens := connectionHeaderTokens(src)
	for name, values := range src {
		folded := strings.ToLower(name)
		if isHopByHopHeader(folded) || connTokens[folded] {
			continue
		}
		for _, v := range values {
			dst.Add(name, v)
		}
	}
}

func connectionHeaderTokens(h http.Header) map[string]bool {
	tokens := map[string]bool{}
	for _, v := range h.Values("Connection") {
		for _, part := range strings.Split(v, ",") {
			if tok := strings.ToLower(strings.TrimSpace(part)); tok != "" {
				tokens[tok] = true
			}
		}
	}
	return tokens
}

func isHopByHopHeader(folded string) bool {
	switch folded {
	case "connection", "proxy-connection", "keep-alive", "proxy-authenticate",
		"proxy-authorization", "te", "trailer", "transfer-encoding", "upgrade":
		return true
	default:
		return false
	}
}

func expandInjectHeaderValue(tmpl string, policy Policy, connID ConnectionIdentity) string {
	if !strings.Contains(tmpl, "{") {
		return tmpl
	}
	workspace := policy.Workspace
	if workspace == "" && policy.Grants != nil {
		workspace = policy.Grants.Workspace
	}
	workspaceName := ""
	if workspace != "" {
		workspaceName = filepath.Base(workspace)
	}
	container := ""
	launchID := ""
	pack := ""
	if policy.Grants != nil {
		container = policy.Grants.Container
		launchID = policy.Grants.LaunchID
		pack = policy.Grants.Pack
	}

	replacements := []string{
		"{actor}", policy.Actor,
		"{workspace_name}", workspaceName,
		"{workspace}", workspace,
		"{jail_id}", connID.JailID,
		"{service}", connID.Service,
		"{container}", container,
		"{launch_id}", launchID,
		"{pack}", pack,
		"{grants}", grantedKindsCSV(policy.Grants),
	}
	out := strings.NewReplacer(replacements...).Replace(tmpl)

	if strings.Contains(out, "{grant.") && policy.Grants != nil {
		for kind, info := range policy.Grants.Kinds {
			token := "{grant." + kind + "}"
			if !strings.Contains(out, token) {
				continue
			}
			val := ""
			if info.Standing == loopholegrant.Granted {
				if len(info.Values) > 0 {
					val = strings.Join(info.Values, ",")
				} else {
					val = "true"
				}
			}
			out = strings.ReplaceAll(out, token, val)
		}
	}
	return out
}

func grantedKindsCSV(b *loopholegrant.Block) string {
	if b == nil || len(b.Kinds) == 0 {
		return ""
	}
	var granted []string
	for k, info := range b.Kinds {
		if info.Standing == loopholegrant.Granted {
			granted = append(granted, k)
		}
	}
	sort.Strings(granted)
	return strings.Join(granted, ",")
}

func sanitizeHeaderValue(v string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, v)
}
