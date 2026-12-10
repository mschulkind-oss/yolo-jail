package httpauthproxy

import (
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

var tailscaleCGNATPrefix = netip.MustParsePrefix("100.64.0.0/10")

// IsLoopbackHost reports whether host is one of the allowed host loopback addresses for
// plain http:// upstreams (OQ-HP1: 127.0.0.1, ::1, or localhost).
func IsLoopbackHost(host string) bool {
	return host == "127.0.0.1" || host == "::1" || strings.EqualFold(host, "localhost")
}

// IsTailscaleCGNATIP reports whether host is a literal IPv4 address in the
// RFC 6598 / Tailscale CGNAT range 100.64.0.0/10.
func IsTailscaleCGNATIP(host string) bool {
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	return addr.Is4() && tailscaleCGNATPrefix.Contains(addr)
}

// ValidateUpstreamURL validates an HTTP/SSE auth-proxy upstream URL according to OQ-HP1:
// plain http:// is permitted only on host loopback (127.0.0.1, [::1], localhost) or
// RFC 6598 / Tailscale CGNAT (100.64.0.0/10); every other url requires https://.
func ValidateUpstreamURL(raw string) (*url.URL, error) {
	if raw == "" {
		return nil, errors.New("url must be a non-empty http:// or https:// URL")
	}
	if strings.IndexFunc(raw, unicode.IsControl) >= 0 {
		return nil, errors.New("url must not contain control characters")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("invalid url: %w", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil, fmt.Errorf("url scheme %q is not allowed; use https:// (or http:// on 127.0.0.1, [::1], localhost, or 100.64.0.0/10)", u.Scheme)
	}
	if u.User != nil {
		return nil, errors.New("url must not include embedded userinfo or credentials; use token_file instead")
	}
	host := u.Hostname()
	if u.Host == "" || host == "" {
		return nil, errors.New("url must include a host")
	}
	if u.Fragment != "" {
		return nil, errors.New("url must not include a fragment")
	}
	if p := u.Port(); p != "" {
		portNum, portErr := strconv.Atoi(p)
		if portErr != nil || portNum < 1 || portNum > 65535 {
			return nil, fmt.Errorf("url port %q is not valid", p)
		}
	}
	if scheme == "http" && !IsLoopbackHost(host) && !IsTailscaleCGNATIP(host) {
		return nil, fmt.Errorf("plain http:// url is permitted only on host loopback (127.0.0.1, [::1], localhost) or RFC 6598 / Tailscale CGNAT (100.64.0.0/10); target %q requires https://", host)
	}
	return u, nil
}

// ValidateRoutePatterns validates a list of route ceiling/request patterns. Each entry
// must be "*" or a slash-prefixed path pattern without control chars, whitespace, query
// strings, fragments, or ".." traversal segments.
func ValidateRoutePatterns(patterns []string) error {
	for _, p := range patterns {
		if p == "" {
			return errors.New("route pattern must not be empty")
		}
		if strings.IndexFunc(p, unicode.IsControl) >= 0 || strings.ContainsAny(p, " \t\r\n") {
			return fmt.Errorf("route pattern %q must not contain whitespace or control characters", p)
		}
		if strings.ContainsAny(p, "?#") {
			return fmt.Errorf("route pattern %q must not contain query or fragment delimiters", p)
		}
		if p == "*" {
			continue
		}
		if !strings.HasPrefix(p, "/") {
			return fmt.Errorf("route pattern %q must be \"*\" or start with '/'", p)
		}
		for _, seg := range strings.Split(p, "/") {
			if seg == ".." {
				return fmt.Errorf("route pattern %q must not contain '..' segments", p)
			}
		}
	}
	return nil
}

// ValidateHTTPMethods validates and normalizes a list of HTTP method ceiling/request
// entries. Each entry must be "*" or a valid HTTP method token (normalized uppercase).
func ValidateHTTPMethods(methods []string) ([]string, error) {
	out := make([]string, 0, len(methods))
	for _, raw := range methods {
		if raw == "" {
			return nil, errors.New("HTTP method must not be empty")
		}
		if strings.IndexFunc(raw, unicode.IsControl) >= 0 {
			return nil, fmt.Errorf("HTTP method %q must not contain control characters", raw)
		}
		upper := strings.ToUpper(raw)
		if upper == "*" {
			out = append(out, upper)
			continue
		}
		if !isHTTPToken(upper) {
			return nil, fmt.Errorf("HTTP method %q is not a valid HTTP method token", raw)
		}
		out = append(out, upper)
	}
	return out, nil
}

func isHTTPToken(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') {
			continue
		}
		switch c {
		case '!', '#', '$', '%', '&', '\'', '*', '+', '-', '.', '^', '_', '`', '|', '~':
			continue
		default:
			return false
		}
	}
	return true
}

// RoutePatternCovers reports whether ceilingPattern covers requestedPattern.
func RoutePatternCovers(ceilingPattern, requestedPattern string) bool {
	if ceilingPattern == "*" {
		return true
	}
	if requestedPattern == "*" {
		return false
	}
	if ceilingPattern == requestedPattern {
		return true
	}
	if strings.HasSuffix(ceilingPattern, "/*") {
		prefix := strings.TrimSuffix(ceilingPattern, "*")
		return strings.HasPrefix(requestedPattern, prefix)
	}
	if strings.Contains(ceilingPattern, "*") {
		matched, err := path.Match(ceilingPattern, requestedPattern)
		return err == nil && matched
	}
	return false
}

// RouteWithinCeiling reports whether a single route pattern or path is covered by ceiling.
func RouteWithinCeiling(requested string, ceiling []string) bool {
	if len(ceiling) == 0 {
		return false
	}
	if slices.Contains(ceiling, "*") {
		return true
	}
	for _, c := range ceiling {
		if RoutePatternCovers(c, requested) {
			return true
		}
	}
	return false
}

// RoutesWithinCeiling checks that every requested route pattern is bounded within the user
// ceiling. When ceilingSet is false, the user ceiling is unrestricted (coarse).
func RoutesWithinCeiling(requested, ceiling []string, ceilingSet bool) error {
	if !ceilingSet {
		return nil
	}
	for _, r := range requested {
		if !RouteWithinCeiling(r, ceiling) {
			return fmt.Errorf("requested route %q exceeds the user-scope allowed_routes ceiling (%v)", r, ceiling)
		}
	}
	return nil
}

// MethodWithinCeiling reports whether a single HTTP method (or "*") is covered by ceiling.
func MethodWithinCeiling(requested string, ceiling []string) bool {
	if len(ceiling) == 0 {
		return false
	}
	req := strings.ToUpper(requested)
	for _, c := range ceiling {
		cu := strings.ToUpper(c)
		if cu == "*" {
			return true
		}
		if req != "*" && cu == req {
			return true
		}
	}
	return false
}

// MethodsWithinCeiling checks that every requested HTTP method is bounded within the user
// ceiling. When ceilingSet is false, the user ceiling is unrestricted (coarse).
func MethodsWithinCeiling(requested, ceiling []string, ceilingSet bool) error {
	if !ceilingSet {
		return nil
	}
	for _, m := range requested {
		if !MethodWithinCeiling(m, ceiling) {
			return fmt.Errorf("requested HTTP method %q exceeds the user-scope allowed_methods ceiling (%v)", m, ceiling)
		}
	}
	return nil
}
