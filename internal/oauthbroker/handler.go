package oauthbroker

import (
	"encoding/base64"
	"encoding/json"
	"net/url"
	"os"
	"sort"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/hostservice"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/oauthterminator"
	"github.com/mschulkind-oss/yolo-jail/internal/pytext"
)

// InferenceScopes is the set of OAuth scopes recognized by Anthropic for model inference
// and Claude Code operations. A token lacking all of these cannot perform inference.
var InferenceScopes = map[string]struct{}{
	"user:inference":            {},
	"workspace:inference":       {},
	"user:developer":            {},
	"workspace:developer":       {},
	"workspace:messages_create": {},
	"user:ccr_inference":        {},
	"org:service_key_inference": {},
	"user:voice":                {},
}

// HasInferenceScope reports whether a whitespace-separated scope string contains
// at least one scope that grants model inference / developer access.
func HasInferenceScope(scopeStr string) bool {
	for _, s := range strings.Fields(scopeStr) {
		if _, ok := InferenceScopes[s]; ok {
			return true
		}
	}
	return false
}

// isClaudeCodeClientID reports whether the proxy request is targeted at the primary
// Claude Code OAuth application (ClientID) rather than an auxiliary/secondary tool.
func isClaudeCodeClientID(decoded proxyRequest) bool {
	// Check query string on path
	if strings.Contains(decoded.path, "?") {
		if u, err := url.Parse(decoded.path); err == nil {
			if cid := u.Query().Get("client_id"); cid != "" && cid != ClientID {
				return false
			}
		}
	}
	// Check request body
	if len(decoded.body) > 0 {
		var jsonMap map[string]any
		if err := json.Unmarshal(decoded.body, &jsonMap); err == nil {
			if v, ok := jsonMap["client_id"]; ok {
				if cid, ok := v.(string); ok && cid != "" && cid != ClientID {
					return false
				}
			}
		} else if vals, err := url.ParseQuery(string(decoded.body)); err == nil {
			if cid := vals.Get("client_id"); cid != "" && cid != ClientID {
				return false
			}
		}
	}
	return true
}

// redeemedRefreshToken is the refresh token a proxied token request redeems: its refresh_token
// when its grant_type is refresh_token, and "" for anything else, a /login's authorization-code
// exchange above all. The body is read as isClaudeCodeClientID reads it, JSON first and then
// form-encoded. The mirror needs it to tell a refresh within the machine's login, which keeps
// that login's refresh-token deadline, from a different login, which must not (NormalizeOAuth).
func redeemedRefreshToken(decoded proxyRequest) string {
	if len(decoded.body) == 0 {
		return ""
	}
	var grant, token string
	var jsonMap map[string]any
	if err := json.Unmarshal(decoded.body, &jsonMap); err == nil {
		grant, _ = jsonMap["grant_type"].(string)
		token, _ = jsonMap["refresh_token"].(string)
	} else if vals, err := url.ParseQuery(string(decoded.body)); err == nil {
		grant, token = vals.Get("grant_type"), vals.Get("refresh_token")
	}
	if grant != "refresh_token" {
		return ""
	}
	return token
}

// PresentedRefreshTokenKey is the refresh frame's field carrying the refresh token the
// terminator's caller presented (DoRefreshAsCaller). One spelling for both binaries.
const PresentedRefreshTokenKey = oauthterminator.PresentedRefreshTokenKey

// BuildHandler returns the hostservice.Handler for the broker, dispatching on
// the request "action" field.
//
//	refresh (default) -> DoRefresh
//	cached -> CachedTokens or {error: no_cached_token}
//	proxy -> DoProxy + maybe-propagate + response
//	usage -> {status, headers, body_b64} (machine-wide cached subscription usage)
//	ping -> {pong: true, pid}
//	<unknown> -> stderr "unknown action: <a>\n" + exit(2)
func BuildHandler(credsPath string) hostservice.Handler {
	return buildHandlerWithUsage(credsPath, newUsageCache(BrokerDir()))
}

func buildHandlerWithUsage(credsPath string, usage *usageCache) hostservice.Handler {
	return func(s *hostservice.Session) {
		action := "refresh"
		if v, ok := s.Get("action"); ok {
			if str, ok := v.(string); ok && str != "" {
				action = str
			}
		}
		// Per-request line: which action, and the proxy method/path (the
		// 2026-05-12 logout-loop triage keys off this — one line per jail
		// request so `is_refresh`/proxy activity is greppable).
		logInfo("action=%s method=%s path=%s", action, sessionField(s, "method"), sessionField(s, "path"))
		switch action {
		case "refresh":
			// A terminator this build shipped always sends the refresh token its Claude
			// presented, and that caller is authenticated by it (DoRefreshAsCaller). A frame
			// WITHOUT the field is a terminator from before caller authentication, in a jail
			// still running on the binaries it booted with: served as before, and logged,
			// because refusing it would log out every such jail's Claude on the day the host
			// upgrades. A stranger cannot choose that arm — it reaches the broker only
			// through a terminator, and this build's always sends the field.
			if v, present := s.Get(PresentedRefreshTokenKey); present {
				presented, _ := v.(string)
				_ = s.JSON(DoRefreshAsCaller(credsPath, presented))
				return
			}
			logWarn("action=refresh from a terminator that presents no refresh token (older than " +
				"caller authentication): served unauthenticated until that jail restarts")
			_ = s.JSON(DoRefresh(credsPath))
		case "usage":
			_ = s.JSON(usage.get(credsPath))
		case "cached":
			cached := CachedTokens(credsPath)
			if cached == nil {
				logInfo("action=cached: no_cached_token")
				_ = s.JSON(errResult("error", "no_cached_token"))
			} else {
				logInfo("action=cached: hit at=%s rt=%s exp=%s",
					fpOf(cached, "accessToken"), fpOf(cached, "refreshToken"), expiresAtStr(cached))
				_ = s.JSON(AsOAuthResponse(cached))
			}
		case "proxy":
			decoded, errMsg := decodeProxyRequest(s.Request)
			if errMsg != "" {
				logWarn("action=proxy bad_request: %s", errMsg)
				_ = s.JSON(errResult("error", "bad_request", "message", errMsg))
				return
			}
			resp := DoProxy(decoded.method, decoded.path, decoded.headers, decoded.body)
			maybePropagateTokenResponse(credsPath, decoded, resp)
			_ = s.JSON(resp)
		case "ping":
			out := jsonx.NewOrderedMap()
			out.Set("pong", true)
			out.Set("pid", jsonx.IntValue(int64(os.Getpid())))
			_ = s.JSON(out)
		default:
			logWarn("unknown action: %s (req keys: %s)", pytext.Repr(action), sortedKeys(s.Request))
			s.Stderr("unknown action: " + pytext.Repr(action) + "\n")
			s.Exit(2)
		}
	}
}

// BuildAccessHandler grants only renewable access tokens. Unlike the jail-facing
// handler, it cannot proxy, return cached full credentials, or return refresh tokens.
func BuildAccessHandler(credsPath string) hostservice.Handler {
	return func(s *hostservice.Session) {
		action, _ := stringField(s.Request, "action")
		view, _ := stringField(s.Request, "view")
		if (action != "ping" && action != "token") || (view != "" && view != "access") {
			s.Stderr("Claude access-only capability refuses this operation; use token with view access.\n")
			s.Exit(2)
			return
		}
		logInfo("action=%s access-only", action)
		switch action {
		case "ping":
			out := jsonx.NewOrderedMap()
			out.Set("pong", true)
			out.Set("pid", jsonx.IntValue(int64(os.Getpid())))
			_ = s.JSON(out)
		case "token":
			_ = s.JSON(DoAccessToken(credsPath))
		}
	}
}

// proxyRequest is the validated form of a proxy action.
type proxyRequest struct {
	method  string
	path    string
	headers map[string]string
	body    []byte
}

// decodeProxyRequest validates a proxy request, returning it or an error
// message string.
func decodeProxyRequest(req *jsonx.OrderedMap) (proxyRequest, string) {
	method, _ := stringField(req, "method")
	if method == "" {
		return proxyRequest{}, "proxy: missing/invalid 'method'"
	}
	path, _ := stringField(req, "path")
	if path == "" {
		return proxyRequest{}, "proxy: missing/invalid 'path'"
	}
	headers := map[string]string{}
	if v, ok := req.Get("headers"); ok {
		hm, ok := v.(*jsonx.OrderedMap)
		if !ok {
			return proxyRequest{}, "proxy: 'headers' must be an object"
		}
		for _, k := range hm.Keys() {
			hv, _ := hm.Get(k)
			headers[k] = stringOf(hv)
		}
	}
	bodyB64 := ""
	if v, ok := req.Get("body_b64"); ok {
		s, ok := v.(string)
		if !ok {
			return proxyRequest{}, "proxy: 'body_b64' must be a string"
		}
		bodyB64 = s
	}
	var body []byte
	if bodyB64 != "" {
		b, err := base64.StdEncoding.DecodeString(bodyB64)
		if err != nil {
			return proxyRequest{}, "proxy: invalid base64 body: " + err.Error()
		}
		body = b
	}
	return proxyRequest{method: method, path: path, headers: headers, body: body}, ""
}

// successful POST /v1/oauth/token proxy round-trip, mirror the new tokens into
// the shared creds file (breaking the invalid_grant cascade after /login).
// Side-effect-free on every non-success path.
func maybePropagateTokenResponse(credsPath string, decoded proxyRequest, response *jsonx.OrderedMap) {
	if decoded.method != "POST" {
		return
	}
	if !hasPrefix(decoded.path, "/v1/oauth/token") {
		return
	}
	if _, isErr := response.Get("error"); isErr {
		return
	}
	status := int64(-1)
	if v, ok := response.Get("status"); ok {
		status, _ = asInt64(v)
	}
	if status != 200 {
		return
	}
	if !isClaudeCodeClientID(decoded) {
		logInfo("proxy mirror: request client_id does not match Claude Code (%s) — skipping shared creds update", ClientID)
		return
	}
	// From here every early return is WARN-level (not silent / DEBUG): each
	// means the shared creds file falls behind and the next refresh will fail
	// with invalid_grant. These skips were invisible for ~10 days (2026-05-12
	// logout loop); never again.
	bodyB64, ok := stringField(response, "body_b64")
	if !ok || bodyB64 == "" {
		logWarn("proxy mirror: token-endpoint 200 with empty/invalid body_b64 — " +
			"shared creds not updated; next refresh will likely 401")
		return
	}
	// base64 + JSON decode share a single "not parseable JSON" warning; the
	// same message covers both failures.
	body, err := base64.StdEncoding.DecodeString(bodyB64)
	if err == nil {
		var decodedBody any
		decodedBody, err = jsonx.Decode(body)
		if err == nil {
			upstreamResp, ok := decodedBody.(*jsonx.OrderedMap)
			if !ok {
				logWarn("proxy mirror: token-endpoint 200 body decoded to non-dict %s — "+
					"shared creds NOT updated", pyTypeName(decodedBody))
				return
			}
			if v, ok := upstreamResp.Get("scope"); ok {
				if scopeStr, ok := v.(string); ok && scopeStr != "" {
					if !HasInferenceScope(scopeStr) {
						logInfo("proxy mirror: token response scopes %s lack inference permissions — skipping shared creds update",
							pytext.Repr(scopeStr))
						return
					}
				}
			}
			propagate(credsPath, upstreamResp, redeemedRefreshToken(decoded))
			return
		}
	}
	logWarn("proxy mirror: token-endpoint 200 body not parseable JSON "+
		"(content-encoding=%s): %s — shared creds NOT updated",
		contentEncodingRepr(response), err)
}

// propagate is the write-under-flock tail of maybePropagateTokenResponse, split
// out so the parse-failure returns above read linearly. redeemed is the refresh
// token the proxied request redeemed, "" for a /login (NormalizeOAuth).
func propagate(credsPath string, upstreamResp *jsonx.OrderedMap, redeemed string) {
	_, hasAT := upstreamResp.Get("access_token")
	_, hasRT := upstreamResp.Get("refresh_token")
	if !hasAT || !hasRT {
		logWarn("proxy mirror: token-endpoint 200 body missing access_token/refresh_token "+
			"(keys=%s) — shared creds NOT updated", sortedKeys(upstreamResp))
		return
	}
	withRefreshLock(func() RefreshResult {
		s := storeFor(credsPath)
		previous, err := s.loadCanonicalLocked()
		if err != nil {
			previous = jsonx.NewOrderedMap()
		}
		newOAuth := NormalizeOAuth(upstreamResp, previous, redeemed)
		if werr := s.saveLocked(newOAuth); werr != nil {
			logWarn("proxy mirror: could not write %s: %s", credsPath, werr)
			return nil
		}
		logInfo("proxy mirror: wrote shared creds (rt %s -> %s, at -> %s)",
			fpOf(previous, "refreshToken"), fpOf(newOAuth, "refreshToken"), fpOf(newOAuth, "accessToken"))
		return nil
	})
}

func stringOf(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	// Stringify non-strings; headers are always strings in practice.
	s, _ := jsonx.DumpsCompact(v)
	return s
}

// contentEncoding returns the response's Content-Encoding header (canonical or
// lowercase), used in the proxy-mirror parse-failure warning. Returns "" when
// absent (the caller renders that as None — see the call site).
func contentEncoding(response *jsonx.OrderedMap) string {
	hv, ok := response.Get("headers")
	if !ok {
		return ""
	}
	hm, ok := hv.(*jsonx.OrderedMap)
	if !ok {
		return ""
	}
	if v, ok := hm.Get("Content-Encoding"); ok {
		if s := stringOf(v); s != "" {
			return s
		}
	}
	if v, ok := hm.Get("content-encoding"); ok {
		return stringOf(v)
	}
	return ""
}

// contentEncodingRepr renders contentEncoding for the warning message: a
// present value as repr('gzip'), and "None" when both header lookups miss or
// are empty.
func contentEncodingRepr(response *jsonx.OrderedMap) string {
	ce := contentEncoding(response)
	if ce == "" {
		return "None"
	}
	return pytext.Repr(ce)
}

// pyTypeName renders a decoded JSON value's Python-style type name for the
// "decoded to non-dict %s" warning.
func pyTypeName(v any) string {
	switch v.(type) {
	case nil:
		return "NoneType"
	case bool:
		return "bool"
	case string:
		return "str"
	case float64:
		return "float"
	case []any:
		return "list"
	case *jsonx.OrderedMap:
		return "dict"
	default:
		// jsonx integer literal.
		return "int"
	}
}

// sessionField returns req[key] as a string for the per-request log line,
// defaulting to "-" when absent.
func sessionField(s *hostservice.Session, key string) string {
	v, ok := s.Get(key)
	if !ok {
		return "-"
	}
	return stringOf(v)
}

// sortedKeys renders a request's sorted keys as a Python-repr list, e.g.
// "['action', 'method']".
func sortedKeys(req *jsonx.OrderedMap) string {
	keys := append([]string(nil), req.Keys()...)
	sort.Strings(keys)
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = pytext.Repr(k)
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

func hasPrefix(s, prefix string) bool {
	return len(s) >= len(prefix) && s[:len(prefix)] == prefix
}
