package wirebridged

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"path"
	"strings"
	"testing"
)

func FuzzViaRoutingAndAllowlist(f *testing.F) {
	for _, s := range []string{"/x/../chat/completions", "/a//b", "/a/./b", "/a%3Fb", "/a#b", "/chat/completions", "/", "/a/"} {
		f.Add(s, `{"model":"a","Model":"b"}`, "nobody")
	}
	f.Add("/v1/x", `{"model":"a"}`, "pi")
	f.Fuzz(func(t *testing.T, tail, body, agent string) {
		ok := canonicalViaTail(tail)
		if strings.ContainsAny(tail, "?#") && ok {
			t.Fatalf("canonicalViaTail(%q) accepted a '?' or '#'", tail)
		}
		trimmed := tail
		if len(trimmed) > 1 {
			trimmed = strings.TrimSuffix(trimmed, "/")
		}
		if path.Clean(trimmed) != trimmed && ok {
			t.Fatalf("canonicalViaTail(%q) accepted a path path.Clean changes", tail)
		}

		model, dup, named := requestModel([]byte(body))
		if dup && !named {
			t.Fatalf("requestModel(%q): dup without named", body)
		}
		// Two keys equal to "model" under case folding are always a duplicate.
		twice := `{"model":"a","MODEL":"b"}`
		if _, d, n := requestModel([]byte(twice)); !d || !n {
			t.Fatalf("requestModel(%q) dup=%v named=%v, want both", twice, d, n)
		}
		_ = model

		// An agent with no route gets 404, whatever the rest of the path.
		reached := false
		mux := &viaMux{routes: map[string]http.Handler{"pi": http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true })}}
		if agent == "pi" || strings.Contains(agent, "/") {
			return
		}
		u := &url.URL{Path: "/agent/" + agent + "/" + tail}
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
		req.URL = u
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound || reached {
			t.Fatalf("agent %q tail %q: status %d reached=%v, want 404 unreached", agent, tail, rec.Code, reached)
		}
	})
}
