package server

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/approvalqueue/hub"
	"github.com/mschulkind-oss/yolo-jail/internal/approvalqueue/model"
	"github.com/mschulkind-oss/yolo-jail/internal/approvalqueue/web"
)

// FuzzApprovalHTTPHandler drives the full handler in process. Whatever Host, Origin,
// Sec-Fetch-Site, Authorization, method and path the fuzzer picks, a 200 from /api/state or
// /api/stream needs the exact loopback Host, no foreign Origin, a same-origin (or absent)
// Sec-Fetch-Site and the live Bearer token. An exchange code is accepted at most once, and a
// fuzzed code is accepted only if it IS the live code.
func FuzzApprovalHTTPHandler(f *testing.F) {
	f.Add("127.0.0.1:8123", "", "", "Bearer LIVE", "/api/state", "GET", "x")
	f.Add("127.0.0.1:8123", "", "cross-site", "Bearer LIVE", "/api/stream", "GET", "x")
	f.Add("evil.example:8123", "", "", "Bearer LIVE", "/api/state", "GET", "x")
	f.Add("127.0.0.1:8123", "", "", "", "/api/state", "GET", "x")
	f.Add("127.0.0.1:8123", "http://evil.example", "same-origin", "bearer LIVE", "/api/stream", "GET", "")
	f.Add("localhost:8123", "", "same-site", "Bearer ", "/api/state/", "POST", "LIVE")
	// The decision route: with the live bearer and good Host/Origin it still refuses, because
	// the fuzz server has no Decider (503) and an empty body is no decision (400/401/403).
	f.Add("127.0.0.1:8123", "http://127.0.0.1:8123", "same-origin", "Bearer LIVE", "/api/decision", "POST", "LIVE")
	f.Add("127.0.0.1:8123", "http://evil.example", "cross-site", "Bearer LIVE", "/api/decision", "POST", "LIVE")
	f.Add("127.0.0.1:8123", "", "", "", "/api/decision", "POST", "")
	f.Add("evil.example:8123", "http://evil.example:8123", "same-origin", "Bearer LIVE", "/api/decision", "GET", "x")
	f.Fuzz(func(t *testing.T, host, origin, sfs, authz, path, method, code string) {
		const port = 8123
		goodHost := fmt.Sprintf("127.0.0.1:%d", port)
		auth := NewAuth(nil)
		srv := New(Config{Hub: hub.New(model.Options{}, time.Now), Auth: auth, Assets: web.FS(), StreamInterval: time.Hour})
		defer srv.Close()
		h := srv.Handler(port)

		live := auth.NewCode()
		do := func(r *http.Request) int {
			ctx, cancel := context.WithCancel(r.Context())
			cancel() // an accepted /api/stream sends once and returns
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, r.WithContext(ctx))
			return rec.Code
		}
		session := func(c string) int {
			r := httptest.NewRequest(http.MethodPost, "/api/session", strings.NewReader(`{"code":`+jsonString(c)+`}`))
			r.Host = goodHost
			r.Header.Set("Origin", "http://"+goodHost)
			r.Header.Set("Content-Type", "application/json")
			return do(r)
		}

		// A fuzzed code is accepted only when it is the live one.
		if c := session(code); c == http.StatusOK && code != live {
			t.Fatalf("exchange accepted a code that is not the live one")
		}
		// The live code trades once; the replay never succeeds.
		first := session(live)
		if second := session(live); second == http.StatusOK {
			t.Fatalf("exchange code accepted twice (first %d)", first)
		}
		// A token is live only if some exchange succeeded; mint one the way a person would.
		tok, ok := auth.Exchange(auth.NewCode())
		if !ok {
			t.Fatalf("a fresh code did not exchange")
		}
		authz = strings.ReplaceAll(authz, "LIVE", tok)

		hdr := http.Header{}
		if origin != "" {
			hdr.Set("Origin", origin)
		}
		if sfs != "" {
			hdr.Set("Sec-Fetch-Site", sfs)
		}
		if authz != "" {
			hdr.Set("Authorization", authz)
		}
		r := &http.Request{Method: method, URL: &url.URL{Path: path}, Header: hdr, Host: host, Body: http.NoBody}
		status := do(r)
		// The decision route never runs without a Decider: a fuzzed request must not be able to
		// reach an executing decision (the fuzz server is wired with none).
		if path == "/api/decision" && status == http.StatusOK {
			t.Fatalf("/api/decision answered 200 with no decider wired")
		}
		if (path == "/api/state" || path == "/api/stream") && status == http.StatusOK {
			switch {
			case host != goodHost:
				t.Fatalf("%s reached with Host %q", path, host)
			case origin != "" && origin != "http://"+goodHost:
				t.Fatalf("%s reached with Origin %q", path, origin)
			case sfs != "" && sfs != "same-origin":
				t.Fatalf("%s reached with Sec-Fetch-Site %q", path, sfs)
			case authz != "Bearer "+tok:
				t.Fatalf("%s reached with Authorization %q", path, authz)
			}
		}
	})
}

func jsonString(s string) string {
	b := EncodeJSON(s)
	return string(b)
}
