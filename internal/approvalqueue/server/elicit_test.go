package server

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/approvalqueue/model"
)

func elicitationState() model.StateView {
	form := model.RequestView{
		Schema: 1, ID: "r-" + strings.Repeat("a", 32), Source: "broker", State: "pending", Headline: "External prompt (srv)",
		Kind: "elicitation_form", Provenance: "mcp_proxy", OriginLabel: "srv\u202e<img src=x onerror=alert(1)>",
		ElicitMessage: "</script><script>alert(1)</script>\x1b]0;pwn\a\u200b",
		FormSchema: json.RawMessage(`{"type":"object","title":"</title>\u202e","required":["a"],"properties":{
			"a":{"type":"string","title":"<b>A</b>\u200b","description":"\u001b[31m","enum":["x\u202e","y"],"enumNames":["<i>X","Y"]},
			"p":{"type":"string","format":"password","title":"pw"}}}`),
		Expires: base.Add(time.Hour),
	}
	link := model.RequestView{
		Schema: 1, ID: "r-" + strings.Repeat("b", 32), Source: "broker", State: "pending", Headline: "In-jail prompt (w)",
		Kind: "elicitation_url", Provenance: "jail_client", OriginLabel: "in-jail client",
		ElicitURL: "https://exa\u202emple.com/\"><a href=//evil>", Expires: base.Add(time.Hour),
	}
	return model.StateView{Schema: 1, Requests: []model.RequestView{form, link}}
}

func TestElicitationsReachTheBrowserSafelyOverHTTP(t *testing.T) {
	e, _ := newEnv(t, time.Hour)
	h := e.hub
	st := elicitationState()
	h.Apply(model.SnapshotOK{State: st, FetchStart: base})
	h.Apply(model.WatchStarted{At: base})
	h.Apply(model.SnapshotOK{State: st, FetchStart: base, FromWatch: true})
	tok := e.exchange()
	body := slurp(e.do("GET", "/api/state", bearer(tok), ""))
	if !isASCII(body) {
		t.Fatal("state is not pure ASCII: a control or bidi character was emitted raw")
	}
	for _, raw := range []string{"<", ">", "\x1b", "\u202e", "\u200b"} {
		if strings.Contains(body, raw) {
			t.Fatalf("raw %q in the body", raw)
		}
	}
	var p model.Published
	if err := json.Unmarshal([]byte(body), &p); err != nil {
		t.Fatal(err)
	}
	if len(p.Pending) != 2 {
		t.Fatalf("pending: %d", len(p.Pending))
	}
	byKind := map[string]*model.ElicitationOut{}
	for _, q := range p.Pending {
		if q.Elicitation == nil {
			t.Fatalf("%s lost its elicitation", q.ID)
		}
		byKind[q.Elicitation.Kind] = q.Elicitation
	}
	f, u := byKind["elicitation_form"], byKind["elicitation_url"]
	if f == nil || u == nil || f.Form == nil {
		t.Fatalf("missing kinds: %+v", byKind)
	}
	if !strings.Contains(f.OriginLabel, "<img src=x onerror=alert(1)>") || !strings.Contains(f.OriginLabel, "\u27e8U+202E\u27e9") {
		t.Fatalf("origin label: %q", f.OriginLabel)
	}
	if f.Provenance != "mcp_proxy" || u.Provenance != "jail_client" {
		t.Fatalf("provenance: %q %q", f.Provenance, u.Provenance)
	}
	if u.URLOrigin != "https://exa\u27e8U+202E\u27e9mple.com" || !strings.Contains(u.URL, "<a href=//evil>") {
		t.Fatalf("url: %q origin %q", u.URL, u.URLOrigin)
	}
}

// The queue stays read-only: an elicitation adds no route that answers it or opens its URL
// (docs/design/generic-mcp-elicitation.md §3.4, GME-D11). TestNoMutationRouteExistsAndNoCookieIsEverSet
// pins the older routes; this pins the two the design names for the later mutation slice.
func TestNoElicitationMutationRouteExists(t *testing.T) {
	e, _ := newEnv(t, time.Hour)
	tok := e.exchange()
	for _, m := range []string{"POST", "PUT", "PATCH", "DELETE", "GET"} {
		for _, p := range []string{"/api/elicit", "/api/elicit-open", "/api/elicit/r-" + strings.Repeat("a", 32)} {
			resp := e.do(m, p, map[string]string{"Origin": e.origin(), "Authorization": "Bearer " + tok, "Content-Type": "application/json"}, `{"id":"x","view_digest":"y"}`)
			slurp(resp)
			if resp.StatusCode != 404 && resp.StatusCode != 405 {
				t.Errorf("%s %s: %d, want 404 or 405", m, p, resp.StatusCode)
			}
		}
	}
	e.assertNoCORSOrCookies()
}
