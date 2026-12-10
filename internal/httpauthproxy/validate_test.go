package httpauthproxy

import (
	"strings"
	"testing"
)

func TestValidateUpstreamURL(t *testing.T) {
	valid := []string{
		"http://127.0.0.1:8310",
		"http://127.0.0.1",
		"http://[::1]:8310",
		"http://[::1]",
		"http://localhost:8310",
		"http://localhost/api",
		"http://LOCALHOST:9000",
		"http://100.64.0.0",
		"http://100.64.0.6:8311",
		"http://100.127.255.255:8080/v1",
		"https://127.0.0.1:8310",
		"https://api.linear.app",
		"https://api.example.com:8443/v1",
	}
	for _, raw := range valid {
		if _, err := ValidateUpstreamURL(raw); err != nil {
			t.Errorf("ValidateUpstreamURL(%q) unexpected error: %v", raw, err)
		}
	}

	invalid := []struct {
		raw  string
		want string
	}{
		{"", "non-empty"},
		{"http://api.linear.app", "https://"},
		{"http://peer.ts.net:8311", "https://"},
		{"http://100.63.255.255:8311", "https://"},
		{"http://100.128.0.0:8311", "https://"},
		{"http://8.8.8.8:8080", "https://"},
		{"http://192.168.1.10:8080", "https://"},
		{"http://0.0.0.0:8080", "https://"},
		{"http://127.0.0.2:8080", "https://"},
		{"http://[::ffff:100.64.0.6]:8311", "https://"},
		{"http://localhost.evil.com", "https://"},
		{"ftp://127.0.0.1:8310", "scheme"},
		{"https://user:pass@api.linear.app", "userinfo"},
		{"https://api.linear.app#frag", "fragment"},
		{"https://api.linear.app\n", "control"},
		{"https:///path-only", "host"},
		{"https://api.linear.app:99999", "port"},
	}
	for _, tc := range invalid {
		_, err := ValidateUpstreamURL(tc.raw)
		if err == nil {
			t.Errorf("ValidateUpstreamURL(%q) succeeded, want error containing %q", tc.raw, tc.want)
			continue
		}
		if !strings.Contains(err.Error(), tc.want) {
			t.Errorf("ValidateUpstreamURL(%q) error = %q, want substring %q", tc.raw, err.Error(), tc.want)
		}
	}
}

func TestValidateRoutePatternsAndCeiling(t *testing.T) {
	if err := ValidateRoutePatterns([]string{"*", "/v1/*", "/health"}); err != nil {
		t.Fatalf("ValidateRoutePatterns valid failed: %v", err)
	}
	for _, bad := range [][]string{{""}, {"relative"}, {"/v1?x=1"}, {"/v1#frag"}, {"/v1/../admin"}, {"/v1 /a"}, {"/v1\n"}} {
		if err := ValidateRoutePatterns(bad); err == nil {
			t.Errorf("ValidateRoutePatterns(%v) succeeded, want error", bad)
		}
	}

	// Coarse ceiling "*" allows any valid route
	if err := RoutesWithinCeiling([]string{"/v1/items", "/health"}, []string{"*"}, true); err != nil {
		t.Errorf("coarse * ceiling rejected routes: %v", err)
	}
	// Unset ceiling allows any valid route
	if err := RoutesWithinCeiling([]string{"/v1/items"}, nil, false); err != nil {
		t.Errorf("unset ceiling rejected routes: %v", err)
	}
	// Narrowed ceiling allows subset and rejects widening
	if err := RoutesWithinCeiling([]string{"/v1/items", "/v1/users/*"}, []string{"/v1/*", "/health"}, true); err != nil {
		t.Errorf("narrowed ceiling rejected subset: %v", err)
	}
	if err := RoutesWithinCeiling([]string{"/v2/items"}, []string{"/v1/*", "/health"}, true); err == nil {
		t.Error("narrowed ceiling accepted /v2/items")
	}
	if err := RoutesWithinCeiling([]string{"*"}, []string{"/v1/*"}, true); err == nil {
		t.Error("narrowed ceiling accepted *")
	}
	if err := RoutesWithinCeiling([]string{"/v1/items"}, []string{}, true); err == nil {
		t.Error("empty ceiling accepted /v1/items")
	}
}

func TestValidateHTTPMethodsAndCeiling(t *testing.T) {
	norm, err := ValidateHTTPMethods([]string{"get", "POST", "*"})
	if err != nil {
		t.Fatalf("ValidateHTTPMethods failed: %v", err)
	}
	if len(norm) != 3 || norm[0] != "GET" || norm[1] != "POST" || norm[2] != "*" {
		t.Fatalf("normalized methods = %v", norm)
	}
	for _, bad := range [][]string{{""}, {"GET POST"}, {"GET\n"}, {"BAD/METHOD"}} {
		if _, err := ValidateHTTPMethods(bad); err == nil {
			t.Errorf("ValidateHTTPMethods(%v) succeeded, want error", bad)
		}
	}

	if err := MethodsWithinCeiling([]string{"GET", "POST"}, []string{"*"}, true); err != nil {
		t.Errorf("coarse * method ceiling failed: %v", err)
	}
	if err := MethodsWithinCeiling([]string{"DELETE"}, nil, false); err != nil {
		t.Errorf("unset method ceiling failed: %v", err)
	}
	if err := MethodsWithinCeiling([]string{"get"}, []string{"GET", "POST"}, true); err != nil {
		t.Errorf("narrowed method ceiling rejected get: %v", err)
	}
	if err := MethodsWithinCeiling([]string{"DELETE"}, []string{"GET", "POST"}, true); err == nil {
		t.Error("narrowed method ceiling accepted DELETE")
	}
	if err := MethodsWithinCeiling([]string{"*"}, []string{"GET"}, true); err == nil {
		t.Error("narrowed method ceiling accepted *")
	}
	if err := MethodsWithinCeiling([]string{"GET"}, []string{}, true); err == nil {
		t.Error("empty method ceiling accepted GET")
	}
}
