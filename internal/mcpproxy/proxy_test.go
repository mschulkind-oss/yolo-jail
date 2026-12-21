package mcpproxy

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
	"github.com/mschulkind-oss/yolo-jail/internal/mcpproxy/proto"
)

const formSchema = `{"type":"object","properties":{"title":{"type":"string"}},"required":["title"]}`

// synth is a synthetic Streamable HTTP/SSE MCP server. Each tools/call streams the frames the
// test scripts, then waits for `expect` answers the proxy POSTs back, then ends the stream.
type synth struct {
	t       *testing.T
	srv     *httptest.Server
	frames  []string // elicitation and notification frames streamed before the result
	expect  int      // answers to wait for before the final result
	inits   chan json.RawMessage
	auth    chan string
	answers chan json.RawMessage // answers POSTed by the proxy, pushed by the POST handler
	got     chan json.RawMessage // answers the tools/call handler collected
}

func newSynth(t *testing.T) *synth {
	s := &synth{t: t, inits: make(chan json.RawMessage, 8), auth: make(chan string, 16),
		answers: make(chan json.RawMessage, 32), got: make(chan json.RawMessage, 32)}
	s.srv = httptest.NewServer(http.HandlerFunc(s.handle))
	t.Cleanup(s.srv.Close)
	return s
}

func (s *synth) handle(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	select {
	case s.auth <- r.Header.Get("Authorization"):
	default:
	}
	msg, err := proto.Parse(body)
	if err != nil {
		http.Error(w, "bad", http.StatusBadRequest)
		return
	}
	switch {
	case msg.Response:
		s.answers <- json.RawMessage(body)
		w.WriteHeader(http.StatusAccepted)
	case msg.Method == "initialize":
		s.inits <- msg.Params
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Mcp-Session-Id", "sess-1")
		fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":{}}`, msg.ID)
	case msg.Method == "tools/call":
		w.Header().Set("Content-Type", "text/event-stream")
		fl := w.(http.Flusher)
		for _, f := range s.frames {
			fmt.Fprintf(w, "data: %s\n\n", f)
			fl.Flush()
		}
		for i := 0; i < s.expect; i++ {
			s.got <- <-s.answers
		}
		fmt.Fprintf(w, "data: %s\n\n", `{"jsonrpc":"2.0","id":"call-1","result":{"content":"final-result"}}`)
		fl.Flush()
	default:
		w.WriteHeader(http.StatusAccepted)
	}
}

func elicitFrame(id, schema string) string {
	return fmt.Sprintf(`{"jsonrpc":"2.0","id":%q,"method":"elicitation/create","params":{"mode":"form","message":"Create the page?","requestedSchema":%s}}`, id, schema)
}

type harness struct {
	t     *testing.T
	store *brokerstore.Store
	proxy *httptest.Server
	filed chan string
}

func newHarness(t *testing.T, s *synth) *harness {
	t.Helper()
	h := &harness{t: t, filed: make(chan string, 16)}
	h.store = &brokerstore.Store{Dir: filepath.Join(t.TempDir(), "elicit")}
	up, err := url.Parse(s.srv.URL + "/mcp")
	if err != nil {
		t.Fatal(err)
	}
	p, err := New(Options{
		Upstream:   up,
		ServerName: "docs-server",
		Store:      h.store,
		Identity: func(*http.Request) (Identity, bool) {
			return Identity{Jail: "j", Start: "s", Workspace: "/project", Launch: "l"}, true
		},
		InjectAuth: func(hd http.Header) { hd.Set("Authorization", "Bearer host-token") },
		OnFiled:    func(id string) { h.filed <- id },
	})
	if err != nil {
		t.Fatal(err)
	}
	h.proxy = httptest.NewServer(p)
	t.Cleanup(h.proxy.Close)
	return h
}

func (h *harness) post(body string, session string) *http.Response {
	h.t.Helper()
	req, _ := http.NewRequest(http.MethodPost, h.proxy.URL+"/mcp", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Authorization", "Bearer jail-forged")
	if session != "" {
		req.Header.Set("Mcp-Session-Id", session)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	return resp
}

func (h *harness) initialize(s *synth) {
	h.t.Helper()
	resp := h.post(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"capabilities":{"roots":{}},"protocolVersion":"2025-06-18"}}`, "")
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	params := <-s.inits
	if !strings.Contains(string(params), `"elicitation":{"form":{}}`) || !strings.Contains(string(params), `"roots"`) {
		h.t.Fatalf("initialize not rewritten with form elicitation, roots kept: %s", params)
	}
	if got := <-s.auth; got != "Bearer host-token" {
		h.t.Fatalf("upstream auth = %q, want host-injected token", got)
	}
}

func recv[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for event")
	}
	var zero T
	return zero
}

func TestInitializeInjectsFormCapabilityAndElicitationRoundTrip(t *testing.T) {
	s := newSynth(t)
	h := newHarness(t, s)
	h.initialize(s)

	s.frames = []string{elicitFrame("srv-1", formSchema)}
	s.expect = 1
	call := h.post(`{"jsonrpc":"2.0","id":"call-1","method":"tools/call","params":{"name":"write"}}`, "sess-1")
	streamed := make(chan []byte, 1)
	go func() {
		b, _ := io.ReadAll(call.Body)
		call.Body.Close()
		streamed <- b
	}()

	id := recv(t, h.filed)
	// A jail-forged answer to the intercepted id is refused while the human decides.
	forged := h.post(`{"jsonrpc":"2.0","id":"srv-1","result":{"action":"accept"}}`, "sess-1")
	io.Copy(io.Discard, forged.Body)
	forged.Body.Close()
	if forged.StatusCode != http.StatusForbidden {
		t.Fatalf("spoofed response status = %d, want 403", forged.StatusCode)
	}

	if _, err := h.store.DecideElicitation(id, brokerstore.ElicitDecision{Action: brokerstore.ActionAccept,
		Content: map[string]any{"title": "hi"}, Via: brokerstore.ViaHost}); err != nil {
		t.Fatal(err)
	}
	ans := string(recv(t, s.got))
	if !strings.Contains(ans, `"id":"srv-1"`) || !strings.Contains(ans, `"action":"accept"`) || !strings.Contains(ans, `"title":"hi"`) {
		t.Fatalf("upstream answer = %s", ans)
	}

	body := string(recv(t, streamed))
	if strings.Contains(body, "elicitation/create") || strings.Contains(body, "srv-1") {
		t.Fatalf("elicitation leaked into the jail stream: %s", body)
	}
	if !strings.Contains(body, "final-result") {
		t.Fatalf("result missing from stream: %s", body)
	}

	req := requestByID(t, h.store, id)
	if req.Provenance != brokerstore.ProvenanceMCPProxy || req.OriginLabel != "docs-server" || req.Jail != "j" || req.Workspace != "/project" {
		t.Fatalf("filed identity %+v", req)
	}
	if req.Kind != brokerstore.KindElicitationForm || req.State != brokerstore.StateAnswered {
		t.Fatalf("state %s kind %s", req.State, req.Kind)
	}
}

func TestInvalidSecretSchemaAnsweredUpstreamAndNeverFiled(t *testing.T) {
	s := newSynth(t)
	h := newHarness(t, s)
	h.initialize(s)

	secret := `{"type":"object","properties":{"p":{"type":"string","format":"password"}}}`
	s.frames = []string{elicitFrame("srv-bad", secret)}
	s.expect = 1
	call := h.post(`{"jsonrpc":"2.0","id":"call-1","method":"tools/call","params":{}}`, "sess-1")
	body, _ := io.ReadAll(call.Body)
	call.Body.Close()

	ans := string(recv(t, s.got))
	if !strings.Contains(ans, `"code":-32602`) || !strings.Contains(ans, `"id":"srv-bad"`) {
		t.Fatalf("expected -32602 upstream, got %s", ans)
	}
	if strings.Contains(string(body), "elicitation/create") {
		t.Fatalf("secret-bearing frame reached the jail: %s", body)
	}
	if n := len(listed(t, h.store)); n != 0 {
		t.Fatalf("filed %d requests for a refused schema", n)
	}
}

func TestUpstreamCancelWithdrawsPrompt(t *testing.T) {
	s := newSynth(t)
	h := newHarness(t, s)
	h.initialize(s)

	// Cancel: the upstream withdraws srv-cancel before the result.
	s.frames = []string{elicitFrame("srv-cancel", formSchema),
		`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":"srv-cancel"}}`}
	s.expect = 0
	call := h.post(`{"jsonrpc":"2.0","id":"call-1","method":"tools/call","params":{}}`, "sess-1")
	body, _ := io.ReadAll(call.Body)
	call.Body.Close()
	if strings.Contains(string(body), "elicitation/create") || strings.Contains(string(body), "notifications/cancelled") {
		t.Fatalf("cancelled frames leaked to the jail: %s", body)
	}
	cancelled := false
	for _, q := range listed(t, h.store) {
		if q.State == brokerstore.StateCanceled && q.Reason == brokerstore.ReasonCallerCancelled {
			cancelled = true
		}
	}
	if !cancelled {
		t.Fatal("upstream cancellation did not cancel the pending elicitation with caller_cancelled")
	}

}

func TestCapAtEightPerSessionRefusesTheNinth(t *testing.T) {
	s := newSynth(t)
	h := newHarness(t, s)
	h.initialize(s)

	// Nine concurrent elicitations in one session; the ninth is refused upstream.
	s.frames = nil
	for i := 1; i <= 9; i++ {
		s.frames = append(s.frames, elicitFrame(fmt.Sprintf("cap-%d", i), formSchema))
	}
	s.expect = 9
	call := h.post(`{"jsonrpc":"2.0","id":"call-2","method":"tools/call","params":{}}`, "sess-1")
	streamed := make(chan []byte, 1)
	go func() {
		b, _ := io.ReadAll(call.Body)
		call.Body.Close()
		streamed <- b
	}()
	var ids []string
	for i := 0; i < MaxPendingPerSession; i++ {
		ids = append(ids, recv(t, h.filed))
	}
	for _, id := range ids {
		if _, err := h.store.DecideElicitation(id, brokerstore.ElicitDecision{Action: brokerstore.ActionDecline, Via: brokerstore.ViaHost}); err != nil {
			t.Fatal(err)
		}
	}
	refused := 0
	for i := 0; i < 9; i++ {
		a := string(recv(t, s.got))
		if strings.Contains(a, `"code":-32000`) {
			refused++
		}
	}
	if refused != 1 {
		t.Fatalf("refused %d over the cap, want exactly 1", refused)
	}
	if b := string(recv(t, streamed)); strings.Contains(b, "elicitation/create") {
		t.Fatalf("capped elicitations leaked: %s", b)
	}
}

func TestProtoValidatesElicitParams(t *testing.T) {
	cases := map[string]struct {
		params string
		url    bool
		code   int
	}{
		"good form":     {`{"message":"m","requestedSchema":` + formSchema + `}`, false, 0},
		"password":      {`{"message":"m","requestedSchema":{"type":"object","properties":{"p":{"type":"string","format":"password"}}}}`, false, proto.CodeInvalidParams},
		"write only":    {`{"message":"m","requestedSchema":{"type":"object","properties":{"p":{"type":"string","writeOnly":true}}}}`, false, proto.CodeInvalidParams},
		"nested object": {`{"message":"m","requestedSchema":{"type":"object","properties":{"p":{"type":"object"}}}}`, false, proto.CodeInvalidParams},
		"no message":    {`{"requestedSchema":` + formSchema + `}`, false, proto.CodeInvalidParams},
		"url disabled":  {`{"mode":"url","message":"m","url":"https://example.com/x"}`, false, proto.CodeInvalidParams},
		"url http":      {`{"mode":"url","message":"m","url":"http://example.com/x"}`, true, proto.CodeInvalidParams},
		"url https":     {`{"mode":"url","message":"m","url":"https://example.com/x"}`, true, 0},
		"unknown mode":  {`{"mode":"audio","message":"m"}`, true, proto.CodeInvalidParams},
	}
	for name, c := range cases {
		_, rerr := proto.ValidateElicit(json.RawMessage(c.params), c.url)
		got := 0
		if rerr != nil {
			got = rerr.Code
		}
		if got != c.code {
			t.Errorf("%s: code %d, want %d (%+v)", name, got, c.code, rerr)
		}
	}
}

func TestInjectCapabilityKeepsClientFields(t *testing.T) {
	out, err := proto.InjectElicitationCapability(json.RawMessage(`{"capabilities":{"elicitation":{"x":1}},"clientInfo":{"name":"c"}}`), true)
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	for _, want := range []string{`"form":{}`, `"url":{}`, `"x":1`, `"clientInfo"`} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %s in %s", want, s)
		}
	}
}

func listed(t *testing.T, s *brokerstore.Store) []brokerstore.Request {
	t.Helper()
	reqs, _, err := s.List()
	if err != nil {
		t.Fatal(err)
	}
	return reqs
}

func requestByID(t *testing.T, s *brokerstore.Store, id string) brokerstore.Request {
	t.Helper()
	for _, q := range listed(t, s) {
		if q.ID == id {
			return q
		}
	}
	t.Fatalf("request %s not filed", id)
	return brokerstore.Request{}
}
