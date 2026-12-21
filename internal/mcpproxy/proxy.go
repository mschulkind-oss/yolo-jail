// Package mcpproxy mediates MCP Streamable HTTP and SSE traffic on the host. It advertises the
// form (and optionally url) elicitation capability on initialize, intercepts server-initiated
// elicitation/create requests so they never reach the in-jail client, files them in
// brokerstore with provenance mcp_proxy, and POSTs the human's answer straight back upstream.
package mcpproxy

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
	"github.com/mschulkind-oss/yolo-jail/internal/mcpproxy/proto"
)

// MaxPendingPerSession caps concurrent in-flight elicitations per MCP session.
const MaxPendingPerSession = 8

// CodeInternal is the JSON-RPC internal error code for a failed store filing.
const codeInternal = -32603

const (
	maxPostBody  = 8 << 20
	maxSSELine   = 4 << 20
	upstreamWait = 30 * time.Second
)

// Vars so tests can shorten the wait without sleeping in the test body.
var (
	retryBackoff = []time.Duration{250 * time.Millisecond, 750 * time.Millisecond}
	pollInterval = 100 * time.Millisecond
)

// Identity is the host-asserted jail, launch and workspace a request belongs to. It is
// supplied by host code from the connection, never read from a jail-sent header.
type Identity struct {
	Jail, Start, Workspace, Launch string
}

// Options configures a Proxy. Everything here is host configuration.
type Options struct {
	// Upstream is the MCP endpoint every jail request is forwarded to.
	Upstream *url.URL
	// ServerName is the host-configured label filed as the prompt's origin.
	ServerName string
	// Store files and decides elicitations.
	Store *brokerstore.Store
	// Identity resolves the host-asserted identity for a request. A false result refuses it.
	Identity func(*http.Request) (Identity, bool)
	// InjectAuth sets host-held auth headers on every upstream request.
	InjectAuth func(http.Header)
	// URLMode advertises and accepts url elicitation for this server.
	URLMode bool
	// TTL is the wait for a person; zero means the store default.
	TTL time.Duration
	// Client is the upstream HTTP client; nil means http.DefaultClient.
	Client *http.Client
	// OnFiled, when set, observes each filed elicitation's store ID.
	OnFiled func(storeID string)
	// Diag, when set, receives diagnostic lines.
	Diag func(string)
}

// Proxy is an http.Handler for one upstream MCP endpoint.
type Proxy struct {
	opts Options

	mu         sync.Mutex
	pending    map[string]*pendingElicit // by canonical JSON-RPC id
	perSession map[string]int
}

type pendingElicit struct {
	key     string
	id      json.RawMessage
	session string
	storeID string
	schema  []byte // form mode: validated requestedSchema
	once    sync.Once
	done    chan struct{}
}

// New validates opts and returns a Proxy.
func New(opts Options) (*Proxy, error) {
	switch {
	case opts.Upstream == nil:
		return nil, errors.New("mcpproxy: no upstream endpoint")
	case opts.Store == nil:
		return nil, errors.New("mcpproxy: no elicitation store")
	case opts.Identity == nil:
		return nil, errors.New("mcpproxy: no host identity source")
	case opts.ServerName == "":
		return nil, errors.New("mcpproxy: no server name")
	}
	if opts.Client == nil {
		opts.Client = http.DefaultClient
	}
	if opts.Diag == nil {
		opts.Diag = func(string) {}
	}
	return &Proxy{opts: opts, pending: map[string]*pendingElicit{}, perSession: map[string]int{}}, nil
}

// ServeHTTP forwards one MCP request upstream and mediates its responses.
func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	ident, ok := p.opts.Identity(r)
	if !ok {
		http.Error(w, "host identity is unavailable for this connection", http.StatusForbidden)
		return
	}
	switch r.Method {
	case http.MethodPost:
		p.servePost(w, r, ident)
	case http.MethodGet:
		resp, err := p.roundTrip(r, nil)
		if err != nil {
			http.Error(w, "upstream MCP request failed", http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		copyHeaders(w.Header(), resp.Header)
		if isEventStream(resp.Header.Get("Content-Type")) {
			w.WriteHeader(resp.StatusCode)
			p.streamSSE(r.Context(), w, resp.Body, sessionOf(r, resp), ident)
			return
		}
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, io.LimitReader(resp.Body, maxPostBody))
	case http.MethodDelete:
		resp, err := p.roundTrip(r, nil)
		if err != nil {
			http.Error(w, "upstream MCP request failed", http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		copyHeaders(w.Header(), resp.Header)
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, io.LimitReader(resp.Body, maxPostBody))
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (p *Proxy) servePost(w http.ResponseWriter, r *http.Request, ident Identity) {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxPostBody+1))
	if err != nil {
		http.Error(w, "could not read request", http.StatusBadRequest)
		return
	}
	if len(body) > maxPostBody {
		http.Error(w, "request too large", http.StatusRequestEntityTooLarge)
		return
	}
	items, batch, err := splitBatch(body)
	if err != nil {
		http.Error(w, "request is not JSON-RPC", http.StatusBadRequest)
		return
	}
	for _, raw := range items {
		msg, err := proto.Parse(raw)
		if err != nil {
			http.Error(w, "request is not JSON-RPC", http.StatusBadRequest)
			return
		}
		if msg.Response && p.lookup(idKey(msg.ID)) != nil {
			// A jail-originated response to an intercepted server request is spoofing.
			http.Error(w, "response matches a host-intercepted elicitation id", http.StatusForbidden)
			return
		}
	}
	// Advertise elicitation capability on the host's behalf, whatever the client sent.
	for i, raw := range items {
		msg, _ := proto.Parse(raw)
		if msg.Method != "initialize" {
			continue
		}
		params, err := proto.InjectElicitationCapability(msg.Params, p.opts.URLMode)
		if err != nil {
			http.Error(w, "initialize params could not be rewritten", http.StatusBadRequest)
			return
		}
		if items[i], err = withParams(raw, params); err != nil {
			http.Error(w, "initialize params could not be rewritten", http.StatusBadRequest)
			return
		}
	}
	out := items[0]
	if batch {
		out = joinBatch(items)
	}
	resp, err := p.roundTrip(r, out)
	if err != nil {
		http.Error(w, "upstream MCP request failed", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	session := sessionOf(r, resp)
	if isEventStream(resp.Header.Get("Content-Type")) {
		copyHeaders(w.Header(), resp.Header)
		w.WriteHeader(resp.StatusCode)
		p.streamSSE(r.Context(), w, resp.Body, session, ident)
		return
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxPostBody))
	if err != nil {
		http.Error(w, "upstream MCP response failed", http.StatusBadGateway)
		return
	}
	data = p.filterJSON(r.Context(), data, session, ident)
	copyHeaders(w.Header(), resp.Header)
	w.Header().Del("Content-Length")
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(data)
}

// filterJSON removes intercepted elicitation requests from a JSON response body.
func (p *Proxy) filterJSON(ctx context.Context, data []byte, session string, ident Identity) []byte {
	items, batch, err := splitBatch(data)
	if err != nil || len(items) == 0 {
		return data
	}
	changed := false
	var kept []json.RawMessage
	for _, raw := range items {
		msg, err := proto.Parse(raw)
		if err == nil && msg.IsElicitationRequest() {
			p.intercept(ctx, msg, session, ident)
			changed = true
			continue
		}
		if err == nil {
			if rid, ok := msg.CancelledRequestID(); ok {
				if pe := p.lookup(idKey(rid)); pe != nil {
					p.cancelPending(pe)
					changed = true
					continue
				}
			}
		}
		kept = append(kept, raw)
	}
	if !changed {
		return data
	}
	if len(kept) == 0 {
		return nil
	}
	if batch {
		return joinBatch(kept)
	}
	return kept[0]
}

// streamSSE copies an upstream event stream to w. An elicitation/create event is removed and
// never written. When the stream ends, elicitations it filed are cancelled.
func (p *Proxy) streamSSE(ctx context.Context, w http.ResponseWriter, body io.Reader, session string, ident Identity) {
	flusher, _ := w.(http.Flusher)
	if flusher != nil {
		// Send the headers now: the first upstream event may be one the proxy drops.
		flusher.Flush()
	}
	sc := bufio.NewScanner(body)
	sc.Buffer(make([]byte, 64<<10), maxSSELine)
	var own []*pendingElicit
	defer func() {
		for _, pe := range own {
			p.cancelPending(pe)
		}
	}()
	var block []string
	for sc.Scan() {
		line := sc.Text()
		if line != "" {
			block = append(block, line)
			continue
		}
		if len(block) == 0 {
			continue
		}
		drop := false
		if data := sseData(block); data != nil {
			if msg, err := proto.Parse(data); err == nil {
				switch {
				case msg.IsElicitationRequest():
					drop = true
					if pe := p.intercept(ctx, msg, session, ident); pe != nil {
						own = append(own, pe)
					}
				default:
					if rid, ok := msg.CancelledRequestID(); ok {
						if pe := p.lookup(idKey(rid)); pe != nil {
							p.cancelPending(pe)
							drop = true
						}
					}
				}
			}
		}
		if !drop {
			for _, l := range block {
				if _, err := io.WriteString(w, l+"\n"); err != nil {
					return
				}
			}
			if _, err := io.WriteString(w, "\n"); err != nil {
				return
			}
			if flusher != nil {
				flusher.Flush()
			}
		}
		block = block[:0]
	}
	if err := sc.Err(); err != nil {
		p.opts.Diag("upstream event stream ended: " + err.Error())
	}
}

// intercept validates one server-initiated elicitation/create, files it, and starts waiting for
// the human's answer. Refusals are answered upstream with a JSON-RPC error, never forwarded.
// It returns the pending entry, or nil when nothing was filed.
func (p *Proxy) intercept(ctx context.Context, msg proto.Message, session string, ident Identity) *pendingElicit {
	key := idKey(msg.ID)
	pe := &pendingElicit{key: key, id: msg.ID, session: session, done: make(chan struct{})}

	p.mu.Lock()
	if _, dup := p.pending[key]; dup {
		p.mu.Unlock()
		p.refuse(session, msg.ID, proto.CodeInvalidParams, "elicitation id is already pending")
		return nil
	}
	if p.perSession[session] >= MaxPendingPerSession {
		p.mu.Unlock()
		p.refuse(session, msg.ID, proto.CodeTooMany, "Too many pending elicitations")
		return nil
	}
	p.pending[key] = pe
	p.perSession[session]++
	p.mu.Unlock()

	ep, rerr := proto.ValidateElicit(msg.Params, p.opts.URLMode)
	if rerr != nil {
		p.release(pe)
		p.refuse(session, msg.ID, rerr.Code, rerr.Message)
		return nil
	}
	f := brokerstore.ElicitationFiling{
		Provenance:  brokerstore.ProvenanceMCPProxy,
		OriginLabel: p.opts.ServerName,
		Jail:        ident.Jail, Start: ident.Start, Workspace: ident.Workspace, Launch: ident.Launch,
		Message: ep.Message,
		TTL:     p.opts.TTL,
	}
	if brokerstore.ValidateElicitationID(key) == nil {
		f.ElicitID = key
	}
	if ep.Mode == "url" {
		f.Kind, f.URL = brokerstore.KindElicitationURL, ep.URL
	} else {
		f.Kind, f.FormSchema = brokerstore.KindElicitationForm, ep.Schema
		pe.schema = ep.Schema
	}
	q, err := p.opts.Store.FileElicitation(ctx, f)
	if err != nil {
		p.release(pe)
		p.refuse(session, msg.ID, codeInternal, "could not file the elicitation")
		p.opts.Diag("mcp proxy could not file elicitation: " + err.Error())
		return nil
	}
	pe.storeID = q.ID
	if p.opts.OnFiled != nil {
		p.opts.OnFiled(q.ID)
	}
	go p.wait(pe)
	return pe
}

// wait polls the store until the elicitation is answered, cancelled, or expired, then answers
// upstream. A release by cancellation ends the wait without an answer.
func (p *Proxy) wait(pe *pendingElicit) {
	t := time.NewTicker(pollInterval)
	defer t.Stop()
	for {
		select {
		case <-pe.done:
			return
		case <-t.C:
		}
		res, ok, err := p.opts.Store.ElicitationOutcome(pe.storeID)
		if err != nil {
			p.opts.Diag("mcp proxy could not read elicitation outcome: " + err.Error())
			continue
		}
		if !ok {
			continue
		}
		if !p.release(pe) {
			return
		}
		p.answer(pe, *res)
		return
	}
}

// answer re-validates the decision and POSTs it upstream. An invalid accepted form is refused
// upstream as -32602 rather than forwarded.
func (p *Proxy) answer(pe *pendingElicit, res brokerstore.ElicitResult) {
	out := map[string]any{"action": res.Action}
	if res.Content != nil {
		if pe.schema == nil {
			p.post(pe.session, pe.id, nil, errResult(proto.CodeInvalidParams, "content is not allowed here"))
			return
		}
		if err := brokerstore.ValidateFormContent(pe.schema, res.Content); err != nil {
			p.post(pe.session, pe.id, nil, errResult(proto.CodeInvalidParams, "content does not fit requestedSchema"))
			return
		}
		out["content"] = res.Content
	}
	p.post(pe.session, pe.id, out, nil)
}

type rpcErr struct {
	code int
	msg  string
}

func errResult(code int, msg string) *rpcErr { return &rpcErr{code, msg} }

// post sends the answer (result or error) to the upstream endpoint, retrying transport and 5xx
// failures. If every attempt fails it reports to Diag and gives up: the jail is never sent a
// fabricated answer.
func (p *Proxy) post(session string, id json.RawMessage, result any, rerr *rpcErr) {
	var body []byte
	var err error
	if rerr != nil {
		body, err = proto.ErrorResponse(id, rerr.code, rerr.msg)
	} else {
		body, err = proto.ResultResponse(id, result)
	}
	if err != nil {
		p.opts.Diag("mcp proxy could not encode answer: " + err.Error())
		return
	}
	var last error
	for attempt := 0; attempt <= len(retryBackoff); attempt++ {
		if attempt > 0 {
			time.Sleep(retryBackoff[attempt-1])
		}
		last = p.postOnce(session, body)
		if last == nil {
			return
		}
		var se *statusErr
		if errors.As(last, &se) && se.code < 500 {
			break
		}
	}
	p.opts.Diag("mcp proxy could not deliver elicitation answer upstream: " + last.Error())
}

type statusErr struct{ code int }

func (e *statusErr) Error() string { return fmt.Sprintf("upstream answered status %d", e.code) }

func (p *Proxy) postOnce(session string, body []byte) error {
	ctx, cancel := context.WithTimeout(context.Background(), upstreamWait)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.opts.Upstream.String(), bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if session != "" {
		req.Header.Set("Mcp-Session-Id", session)
	}
	if p.opts.InjectAuth != nil {
		p.opts.InjectAuth(req.Header)
	}
	resp, err := p.opts.Client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 300 {
		return &statusErr{code: resp.StatusCode}
	}
	return nil
}

// refuse answers an intercepted request upstream with a JSON-RPC error, off the stream path.
func (p *Proxy) refuse(session string, id json.RawMessage, code int, msg string) {
	go p.post(session, id, nil, errResult(code, msg))
}

// release unregisters pe. It reports true for the single caller that wins the release.
func (p *Proxy) release(pe *pendingElicit) bool {
	won := false
	pe.once.Do(func() {
		won = true
		close(pe.done)
		p.mu.Lock()
		delete(p.pending, pe.key)
		p.perSession[pe.session]--
		if p.perSession[pe.session] <= 0 {
			delete(p.perSession, pe.session)
		}
		p.mu.Unlock()
	})
	return won
}

// cancelPending withdraws a still-pending elicitation from the store, as the caller went away.
func (p *Proxy) cancelPending(pe *pendingElicit) {
	if !p.release(pe) || pe.storeID == "" {
		return
	}
	if _, err := p.opts.Store.CancelElicitation(pe.storeID, brokerstore.ReasonCallerCancelled); err != nil {
		p.opts.Diag("mcp proxy could not cancel elicitation: " + err.Error())
	}
}

func (p *Proxy) lookup(key string) *pendingElicit {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.pending[key]
}

// roundTrip forwards r to the upstream endpoint with host-injected auth. body nil forwards
// the request's own body.
func (p *Proxy) roundTrip(r *http.Request, body []byte) (*http.Response, error) {
	var rd io.Reader = r.Body
	if body != nil {
		rd = bytes.NewReader(body)
	} else if r.Method != http.MethodPost {
		rd = nil
	}
	req, err := http.NewRequestWithContext(r.Context(), r.Method, p.opts.Upstream.String(), rd)
	if err != nil {
		return nil, err
	}
	copyRequestHeaders(req.Header, r.Header)
	if p.opts.InjectAuth != nil {
		p.opts.InjectAuth(req.Header)
	}
	return p.opts.Client.Do(req)
}

func sessionOf(r *http.Request, resp *http.Response) string {
	if s := resp.Header.Get("Mcp-Session-Id"); s != "" {
		return s
	}
	return r.Header.Get("Mcp-Session-Id")
}

// idKey is the canonical form of a JSON-RPC id, so equal ids compare equal across whitespace.
func idKey(id json.RawMessage) string {
	var b bytes.Buffer
	if err := json.Compact(&b, id); err != nil {
		return string(id)
	}
	return b.String()
}

func splitBatch(body []byte) ([]json.RawMessage, bool, error) {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) > 0 && trimmed[0] == '[' {
		var arr []json.RawMessage
		if err := json.Unmarshal(trimmed, &arr); err != nil {
			return nil, false, err
		}
		return arr, true, nil
	}
	if len(trimmed) == 0 {
		return nil, false, errors.New("empty body")
	}
	return []json.RawMessage{trimmed}, false, nil
}

func joinBatch(items []json.RawMessage) []byte {
	var b bytes.Buffer
	b.WriteByte('[')
	for i, it := range items {
		if i > 0 {
			b.WriteByte(',')
		}
		b.Write(it)
	}
	b.WriteByte(']')
	return b.Bytes()
}

func withParams(raw, params json.RawMessage) (json.RawMessage, error) {
	top := map[string]json.RawMessage{}
	if err := json.Unmarshal(raw, &top); err != nil {
		return nil, err
	}
	top["params"] = params
	return json.Marshal(top)
}

// sseData joins the data lines of one event, or returns nil when it has none.
func sseData(block []string) []byte {
	var parts []string
	for _, l := range block {
		if strings.HasPrefix(l, "data:") {
			parts = append(parts, strings.TrimPrefix(strings.TrimPrefix(l, "data:"), " "))
		}
	}
	if len(parts) == 0 {
		return nil
	}
	return []byte(strings.Join(parts, "\n"))
}

func isEventStream(contentType string) bool {
	if contentType == "" {
		return false
	}
	mt, _, err := mime.ParseMediaType(contentType)
	return err == nil && strings.EqualFold(mt, "text/event-stream")
}

var hopByHop = map[string]bool{
	"connection": true, "keep-alive": true, "proxy-connection": true, "transfer-encoding": true,
	"upgrade": true, "te": true, "trailer": true, "proxy-authenticate": true, "proxy-authorization": true,
}

// copyRequestHeaders forwards client headers except hop-by-hop ones, Host, Content-Length,
// and credentials: the jail never supplies upstream auth, the host injects it.
func copyRequestHeaders(dst, src http.Header) {
	for k, vs := range src {
		lk := strings.ToLower(k)
		if hopByHop[lk] || lk == "host" || lk == "content-length" || lk == "authorization" || lk == "cookie" {
			continue
		}
		for _, v := range vs {
			dst.Add(k, v)
		}
	}
}

func copyHeaders(dst, src http.Header) {
	for k, vs := range src {
		lk := strings.ToLower(k)
		if hopByHop[lk] || lk == "content-length" {
			continue
		}
		for _, v := range vs {
			dst.Add(k, v)
		}
	}
}
