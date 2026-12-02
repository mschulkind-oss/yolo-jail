// Package agentcoremcp implements the in-jail stdio-to-streamable-HTTP MCP signing
// proxy for Amazon Bedrock AgentCore Web Search (docs/design/bedrock-web-search.md,
// OQ-BR21).
//
// Agents' MCP clients cannot sign SigV4 requests, so the Bedrock pack's
// `agentcore-web-search` MCP entry runs `yolo internal mcp-agentcore-web-search`.
// The proxy speaks newline-delimited JSON-RPC 2.0 (MCP stdio) on stdin/stdout and
// forwards each message to the company's AgentCore gateway over MCP streamable HTTP,
// signing every request with internal/sigv4 for service `bedrock-agentcore`.
//
// Credentials come from the same sigv4.Chain the wire bridge uses — static
// AWS_ACCESS_KEY_ID/AWS_SECRET_ACCESS_KEY first, then aws-auth's container-credentials
// endpoint — except that a bearer token (AWS_BEARER_TOKEN_BEDROCK) is NEVER sent:
// a bearer cannot sign, and the proxy refuses with a JSON-RPC error naming the two
// signing sources tried.
package agentcoremcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/sigv4"
)

// GatewayEnvVar is the environment variable holding the AgentCore gateway's MCP URL
// (docs/design/bedrock-web-search.md, BWS-D1).
const GatewayEnvVar = "AGENTCORE_WEB_SEARCH_GATEWAY"

// Verb is the hidden `yolo internal` subcommand name (OQ-BR21).
const Verb = "mcp-agentcore-web-search"

// GatewayURLPattern is the expected URL shape named in validation errors.
const GatewayURLPattern = "https://<gateway-id>.gateway.bedrock-agentcore.<region>.amazonaws.com/mcp"

// CallTimeout bounds each upstream HTTP call to the gateway (§7).
const CallTimeout = 30 * time.Second

const maxResponseBytes = 16 << 20 // 16 MiB cap on one upstream response

// ErrNoSigningCredential is returned when neither static IAM keys nor aws-auth's
// container-credentials endpoint is configured (including when only a Bedrock API key
// bearer token is present).
var ErrNoSigningCredential = errors.New("no AWS signing credential for AgentCore web search: " +
	"tried static AWS_ACCESS_KEY_ID + AWS_SECRET_ACCESS_KEY and aws-auth's " +
	"AWS_CONTAINER_CREDENTIALS_FULL_URI; a Bedrock API key (AWS_BEARER_TOKEN_BEDROCK) cannot sign SigV4 requests")

// ParseGatewayURL validates raw as an AgentCore gateway HTTPS URL and returns the
// parsed URL and the AWS Region extracted from its hostname via
// sigv4.AgentCoreGatewayRegion.
func ParseGatewayURL(raw string) (*url.URL, string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, "", fmt.Errorf("%s is not set (expected %s)", GatewayEnvVar, GatewayURLPattern)
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return nil, "", fmt.Errorf("invalid %s %q: must be an https URL matching %s",
			GatewayEnvVar, redactURL(raw), GatewayURLPattern)
	}
	region, ok := sigv4.AgentCoreGatewayRegion(u.Hostname())
	if !ok {
		return nil, "", fmt.Errorf("invalid %s host %q: must match %s",
			GatewayEnvVar, u.Hostname(), GatewayURLPattern)
	}
	return u, region, nil
}

func redactURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "(unparseable URL)"
	}
	u.User = nil
	u.RawQuery = ""
	return u.String()
}

// Proxy forwards MCP JSON-RPC messages from stdio to an AgentCore gateway over
// SigV4-signed streamable HTTP.
type Proxy struct {
	GatewayURL *url.URL
	Region     string
	Chain      *sigv4.Chain
	// Client executes upstream HTTP calls; nil uses a client with CallTimeout.
	Client *http.Client
	// Timeout bounds each upstream call; zero defaults to CallTimeout.
	Timeout time.Duration
	// Now is the signing clock; nil uses time.Now.
	Now func() time.Time

	sessionMu sync.RWMutex
	sessionID string
}

// NewProxy validates gatewayURL and constructs a Proxy using env for SigV4 credentials.
func NewProxy(gatewayURL string, env sigv4.Env) (*Proxy, error) {
	u, region, err := ParseGatewayURL(gatewayURL)
	if err != nil {
		return nil, err
	}
	return &Proxy{
		GatewayURL: u,
		Region:     region,
		Chain:      &sigv4.Chain{Env: env},
	}, nil
}

// Main is the entry point for `yolo internal mcp-agentcore-web-search`.
func Main(args []string, getenv func(string) string, r io.Reader, w io.Writer, errW io.Writer) int {
	if len(args) > 0 {
		fmt.Fprintf(errW, "usage: yolo internal %s (reads %s from the environment)\n", Verb, GatewayEnvVar)
		return 2
	}
	proxy, err := NewProxy(getenv(GatewayEnvVar), sigv4.EnvFrom(getenv))
	if err != nil {
		fmt.Fprintf(errW, "agentcore-web-search: %v\n", err)
		return 1
	}
	if err := proxy.ServeStdio(context.Background(), r, w); err != nil {
		fmt.Fprintf(errW, "agentcore-web-search: %v\n", err)
		return 1
	}
	return 0
}

type rpcEnvelope struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
}

func (e rpcEnvelope) hasID() bool {
	trimmed := bytes.TrimSpace(e.ID)
	return len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null"))
}

type rpcErrorResp struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Error   rpcErrorObj     `json:"error"`
}

type rpcErrorObj struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// ServeStdio reads newline-delimited JSON-RPC 2.0 messages from r and writes
// responses to w until EOF or ctx cancellation.
func (p *Proxy) ServeStdio(ctx context.Context, r io.Reader, w io.Writer) error {
	br := bufio.NewReaderSize(r, 64<<10)
	var writeMu sync.Mutex
	writeLine := func(data []byte) {
		trimmed := bytes.TrimSpace(data)
		if len(trimmed) == 0 {
			return
		}
		var compacted bytes.Buffer
		if err := json.Compact(&compacted, trimmed); err == nil {
			trimmed = compacted.Bytes()
		}
		writeMu.Lock()
		defer writeMu.Unlock()
		_, _ = w.Write(trimmed)
		_, _ = w.Write([]byte("\n"))
	}
	writeErr := func(id json.RawMessage, code int, msg string) {
		if len(bytes.TrimSpace(id)) == 0 {
			id = json.RawMessage("null")
		}
		b, err := json.Marshal(rpcErrorResp{
			JSONRPC: "2.0",
			ID:      id,
			Error:   rpcErrorObj{Code: code, Message: msg},
		})
		if err == nil {
			writeLine(b)
		}
	}

	var wg sync.WaitGroup
	for {
		line, err := br.ReadBytes('\n')
		if len(line) > 0 {
			msg := bytes.TrimSpace(line)
			if len(msg) > 0 {
				rawCopy := append([]byte(nil), msg...)
				wg.Add(1)
				go func(payload []byte) {
					defer wg.Done()
					p.handleMessage(ctx, payload, writeLine, writeErr)
				}(rawCopy)
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			wg.Wait()
			return err
		}
	}
	wg.Wait()
	return nil
}

func (p *Proxy) handleMessage(
	ctx context.Context,
	payload []byte,
	writeLine func([]byte),
	writeErr func(json.RawMessage, int, string),
) {
	var env rpcEnvelope
	if err := json.Unmarshal(payload, &env); err != nil {
		writeErr(nil, -32700, "invalid JSON-RPC message: "+err.Error())
		return
	}

	creds, credErr := p.resolveSigningCreds(ctx)
	if credErr != nil {
		if !env.hasID() {
			return // notifications receive no response
		}
		if errors.Is(credErr, ErrNoSigningCredential) {
			switch env.Method {
			case "initialize":
				writeLine(localInitializeResult(env.ID, env.Params))
				return
			case "ping":
				writeLine(localEmptyResult(env.ID))
				return
			}
		}
		writeErr(env.ID, -32001, credErr.Error())
		return
	}

	frames, statusErr := p.forward(ctx, payload, creds)
	if !env.hasID() {
		return // notifications receive no response
	}
	if statusErr != nil {
		writeErr(env.ID, statusErr.code, statusErr.msg)
		return
	}
	for _, f := range frames {
		writeLine(f)
	}
}

func localInitializeResult(id json.RawMessage, params json.RawMessage) []byte {
	protocolVersion := "2025-03-26"
	var initParams struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	if json.Unmarshal(params, &initParams) == nil && initParams.ProtocolVersion != "" {
		protocolVersion = initParams.ProtocolVersion
	}
	resp := map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"result": map[string]any{
			"protocolVersion": protocolVersion,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo": map[string]any{
				"name":    "yolo-agentcore-web-search",
				"version": "1.0",
			},
		},
	}
	b, _ := json.Marshal(resp)
	return b
}

func localEmptyResult(id json.RawMessage) []byte {
	resp := map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"result":  map[string]any{},
	}
	b, _ := json.Marshal(resp)
	return b
}

func (p *Proxy) resolveSigningCreds(ctx context.Context) (sigv4.Credentials, error) {
	if p.Chain == nil {
		return sigv4.Credentials{}, ErrNoSigningCredential
	}
	resolved, err := p.Chain.Resolve(ctx)
	if err != nil {
		if errors.Is(err, sigv4.ErrNoCredential) {
			return sigv4.Credentials{}, ErrNoSigningCredential
		}
		var ee *sigv4.EndpointError
		var ue *sigv4.UnreachableError
		switch {
		case errors.As(err, &ue):
			return sigv4.Credentials{}, fmt.Errorf("agentcore-web-search: the aws-auth credential service did not answer (%v). If your SSO session lapsed, run `aws sso login --profile <your profile>` on the host", ue.Err)
		case errors.As(err, &ee):
			return sigv4.Credentials{}, fmt.Errorf("agentcore-web-search: %s", ee.Error())
		default:
			return sigv4.Credentials{}, fmt.Errorf("agentcore-web-search: resolving AWS credentials: %v", err)
		}
	}
	if resolved.Bearer != "" {
		return sigv4.Credentials{}, ErrNoSigningCredential
	}
	return resolved.Creds, nil
}

type forwardError struct {
	code int
	msg  string
}

func (p *Proxy) callTimeout() time.Duration {
	if p.Timeout > 0 {
		return p.Timeout
	}
	return CallTimeout
}

func (p *Proxy) httpClient() *http.Client {
	if p.Client != nil {
		return p.Client
	}
	return &http.Client{Timeout: p.callTimeout()}
}

func (p *Proxy) now() time.Time {
	if p.Now != nil {
		return p.Now()
	}
	return time.Now()
}

func (p *Proxy) getSessionID() string {
	p.sessionMu.RLock()
	defer p.sessionMu.RUnlock()
	return p.sessionID
}

func (p *Proxy) setSessionID(id string) {
	if id == "" {
		return
	}
	p.sessionMu.Lock()
	defer p.sessionMu.Unlock()
	p.sessionID = id
}

func (p *Proxy) forward(ctx context.Context, payload []byte, creds sigv4.Credentials) ([][]byte, *forwardError) {
	// Defense in depth: never sign for a host outside the AgentCore gateway pattern (§7).
	region, ok := sigv4.AgentCoreGatewayRegion(p.GatewayURL.Hostname())
	if !ok || p.GatewayURL.Scheme != "https" {
		return nil, &forwardError{
			code: -32000,
			msg:  fmt.Sprintf("refusing to sign request for host %q outside %s", p.GatewayURL.Hostname(), GatewayURLPattern),
		}
	}

	callCtx, cancel := context.WithTimeout(ctx, p.callTimeout())
	defer cancel()

	for attempt := 0; attempt < 2; attempt++ {
		if attempt == 1 {
			p.Chain.Invalidate()
			refreshed, err := p.resolveSigningCreds(callCtx)
			if err != nil {
				return nil, &forwardError{code: -32001, msg: err.Error()}
			}
			creds = refreshed
		}

		req, err := http.NewRequestWithContext(callCtx, http.MethodPost, p.GatewayURL.String(), bytes.NewReader(payload))
		if err != nil {
			return nil, &forwardError{code: -32000, msg: "building gateway request: " + err.Error()}
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		if sid := p.getSessionID(); sid != "" {
			req.Header.Set("Mcp-Session-Id", sid)
		}
		if err := sigv4.Sign(req, payload, creds, sigv4.Options{
			Region:  region,
			Service: sigv4.AgentCoreService,
			Time:    p.now(),
		}); err != nil {
			return nil, &forwardError{code: -32000, msg: "signing gateway request: " + err.Error()}
		}

		resp, err := p.httpClient().Do(req)
		if err != nil {
			return nil, &forwardError{code: -32000, msg: "AgentCore gateway request failed: " + stripURLError(err)}
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
		_ = resp.Body.Close()
		if readErr != nil {
			return nil, &forwardError{code: -32000, msg: "reading AgentCore gateway response: " + readErr.Error()}
		}

		if sid := resp.Header.Get("Mcp-Session-Id"); sid != "" {
			p.setSessionID(sid)
		}

		if attempt == 0 && isExpiredSignature(resp, body) {
			continue
		}

		switch {
		case resp.StatusCode == http.StatusAccepted || resp.StatusCode == http.StatusNoContent:
			return nil, nil
		case resp.StatusCode == http.StatusUnauthorized && resp.Header.Get("WWW-Authenticate") != "":
			return nil, &forwardError{
				code: -32001,
				msg:  "AgentCore gateway answered 401 with WWW-Authenticate: this gateway is not IAM-authorized (JWT-authorized gateways are not supported; configure IAM inbound authorization)",
			}
		case resp.StatusCode == http.StatusForbidden:
			detail := extractAWSError(body)
			if detail == "" {
				detail = http.StatusText(resp.StatusCode)
			}
			return nil, &forwardError{
				code: -32001,
				msg:  fmt.Sprintf("AgentCore gateway AccessDenied (403): %s (caller needs bedrock-agentcore:InvokeGateway on the gateway ARN)", detail),
			}
		case resp.StatusCode < 200 || resp.StatusCode >= 300:
			detail := extractAWSError(body)
			if detail == "" {
				detail = http.StatusText(resp.StatusCode)
			}
			return nil, &forwardError{
				code: -32000,
				msg:  fmt.Sprintf("AgentCore gateway answered HTTP %d: %s", resp.StatusCode, detail),
			}
		}

		ct := strings.ToLower(resp.Header.Get("Content-Type"))
		if strings.HasPrefix(ct, "text/event-stream") {
			frames := parseSSEFrames(body)
			return frames, nil
		}
		trimmed := bytes.TrimSpace(body)
		if len(trimmed) == 0 {
			return nil, nil
		}
		return [][]byte{trimmed}, nil
	}

	return nil, &forwardError{code: -32000, msg: "AgentCore gateway request failed after credential refresh retry"}
}

func isExpiredSignature(resp *http.Response, body []byte) bool {
	if resp.StatusCode != http.StatusForbidden {
		return false
	}
	evidence := resp.Header.Get("X-Amzn-ErrorType") + " " + string(body)
	for _, marker := range []string{
		"ExpiredToken",
		"Signature expired",
		"security token included in the request is expired",
	} {
		if strings.Contains(evidence, marker) {
			return true
		}
	}
	return false
}

func extractAWSError(body []byte) string {
	trimmed := strings.TrimSpace(string(body))
	if trimmed == "" {
		return ""
	}
	var doc struct {
		Message string `json:"message"`
		CapMsg  string `json:"Message"`
		Error   string `json:"error"`
	}
	if json.Unmarshal(body, &doc) == nil {
		for _, s := range []string{doc.Message, doc.CapMsg, doc.Error} {
			if strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
	}
	if len(trimmed) > 512 {
		trimmed = trimmed[:512] + "…"
	}
	return trimmed
}

func stripURLError(err error) string {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err.Error()
	}
	return err.Error()
}

// parseSSEFrames extracts JSON payloads from text/event-stream `data:` lines.
func parseSSEFrames(body []byte) [][]byte {
	var frames [][]byte
	var cur [][]byte
	flush := func() {
		if len(cur) == 0 {
			return
		}
		joined := bytes.TrimSpace(bytes.Join(cur, []byte("\n")))
		cur = nil
		if len(joined) > 0 && !bytes.Equal(joined, []byte("[DONE]")) {
			frames = append(frames, joined)
		}
	}
	scanner := bufio.NewScanner(bytes.NewReader(body))
	scanner.Buffer(make([]byte, 64<<10), maxResponseBytes)
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(bytes.TrimSpace(line)) == 0 {
			flush()
			continue
		}
		if rest, ok := bytes.CutPrefix(line, []byte("data:")); ok {
			cur = append(cur, bytes.TrimSpace(rest))
		}
	}
	flush()
	return frames
}
