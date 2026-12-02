package agentcoremcp

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/sigv4"
)

const testGatewayURL = "https://gateway-abc123.gateway.bedrock-agentcore.us-east-1.amazonaws.com/mcp"

// roundTripFunc lets tests intercept HTTPS requests to the real AgentCore gateway hostname
// without opening a socket or relaxing ParseGatewayURL's host check.
type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestParseGatewayURL(t *testing.T) {
	u, region, err := ParseGatewayURL("https://gateway-1a2b.gateway.bedrock-agentcore.eu-west-1.amazonaws.com/mcp")
	if err != nil {
		t.Fatalf("ParseGatewayURL valid: %v", err)
	}
	if region != "eu-west-1" || u.Hostname() != "gateway-1a2b.gateway.bedrock-agentcore.eu-west-1.amazonaws.com" {
		t.Fatalf("got region=%q host=%q", region, u.Hostname())
	}

	bad := []string{
		"",
		"   ",
		"http://gateway-1a2b.gateway.bedrock-agentcore.us-east-1.amazonaws.com/mcp",
		"https://bedrock-runtime.us-east-1.amazonaws.com/mcp",
		"https://gateway-1a2b.gateway.bedrock-agentcore.us-east-1.amazonaws.com.evil.example/mcp",
		"https://GATEWAY.gateway.bedrock-agentcore.us-east-1.amazonaws.com/mcp",
		"not a url",
	}
	for _, raw := range bad {
		if _, _, err := ParseGatewayURL(raw); err == nil {
			t.Errorf("ParseGatewayURL(%q) succeeded, want error", raw)
		}
	}
}

func TestProxySignsWithSigV4AndForwardsJSONAndSSE(t *testing.T) {
	fixedTime := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	creds := sigv4.Credentials{
		AccessKeyID:     "AKIAIOSFODNN7EXAMPLE",
		SecretAccessKey: "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY",
		SessionToken:    "tok-123",
	}

	var calls int32
	var seenSessionID string
	client := &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			n := atomic.AddInt32(&calls, 1)
			body, err := io.ReadAll(req.Body)
			if err != nil {
				t.Fatalf("read body: %v", err)
			}
			// Recompute expected SigV4 signature over the exact request.
			checkReq, err := http.NewRequest(req.Method, req.URL.String(), bytes.NewReader(body))
			if err != nil {
				t.Fatalf("new check req: %v", err)
			}
			checkReq.Header.Set("Content-Type", req.Header.Get("Content-Type"))
			checkReq.Header.Set("Accept", req.Header.Get("Accept"))
			if sid := req.Header.Get("Mcp-Session-Id"); sid != "" {
				checkReq.Header.Set("Mcp-Session-Id", sid)
				seenSessionID = sid
			}
			if err := sigv4.Sign(checkReq, body, creds, sigv4.Options{
				Region:  "us-east-1",
				Service: sigv4.AgentCoreService,
				Time:    fixedTime,
			}); err != nil {
				t.Fatalf("sigv4.Sign check: %v", err)
			}
			if got, want := req.Header.Get("Authorization"), checkReq.Header.Get("Authorization"); got != want {
				t.Errorf("call %d Authorization mismatch:\n got: %s\nwant: %s", n, got, want)
			}
			if !strings.Contains(req.Header.Get("Authorization"), "/us-east-1/bedrock-agentcore/aws4_request") {
				t.Errorf("call %d scope does not target bedrock-agentcore: %s", n, req.Header.Get("Authorization"))
			}

			var env rpcEnvelope
			if err := json.Unmarshal(body, &env); err != nil {
				t.Fatalf("unmarshal req body: %v", err)
			}
			hdr := make(http.Header)
			switch env.Method {
			case "tools/list": // plain JSON + Mcp-Session-Id
				hdr.Set("Content-Type", "application/json")
				hdr.Set("Mcp-Session-Id", "sess-42")
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     hdr,
					Body:       io.NopCloser(strings.NewReader(`{"jsonrpc":"2.0","id":1,"result":{"tools":[{"name":"WebSearch"}]}}`)),
				}, nil
			case "tools/call": // SSE stream
				hdr.Set("Content-Type", "text/event-stream")
				sse := "event: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":2,\"result\":{\"content\":[{\"type\":\"text\",\"text\":\"ok\"}]}}\n\n"
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     hdr,
					Body:       io.NopCloser(strings.NewReader(sse)),
				}, nil
			default: // notification -> 202 Accepted
				return &http.Response{
					StatusCode: http.StatusAccepted,
					Header:     hdr,
					Body:       io.NopCloser(strings.NewReader("")),
				}, nil
			}
		}),
	}

	proxy, err := NewProxy(testGatewayURL, sigv4.Env{
		AccessKeyID:     creds.AccessKeyID,
		SecretAccessKey: creds.SecretAccessKey,
		SessionToken:    creds.SessionToken,
	})
	if err != nil {
		t.Fatalf("NewProxy: %v", err)
	}
	proxy.Client = client
	proxy.Now = func() time.Time { return fixedTime }

	// Run sequentially across two ServeStdio calls so session ID from call 1 is deterministic on call 2.
	var out1 bytes.Buffer
	if err := proxy.ServeStdio(context.Background(), strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`+"\n"), &out1); err != nil {
		t.Fatalf("ServeStdio 1: %v", err)
	}
	if !strings.Contains(out1.String(), `"WebSearch"`) {
		t.Fatalf("call 1 output = %q, want WebSearch", out1.String())
	}

	var out2 bytes.Buffer
	if err := proxy.ServeStdio(context.Background(), strings.NewReader(
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"WebSearch","arguments":{"query":"test"}}}`+"\n"+
			`{"jsonrpc":"2.0","method":"notifications/initialized"}`+"\n",
	), &out2); err != nil {
		t.Fatalf("ServeStdio 2: %v", err)
	}
	if seenSessionID != "sess-42" {
		t.Errorf("second call Mcp-Session-Id = %q, want sess-42", seenSessionID)
	}
	lines := strings.Split(strings.TrimSpace(out2.String()), "\n")
	if len(lines) != 1 || !strings.Contains(lines[0], `"text":"ok"`) {
		t.Fatalf("call 2 output = %q (want 1 SSE response line and no notification output)", out2.String())
	}
}

func TestProxyBearerOnlyNeverSendsBearerAndErrorsOnTools(t *testing.T) {
	var upstreamCalled int32
	proxy, err := NewProxy(testGatewayURL, sigv4.Env{
		Bearer: "bedrock-api-key-secret",
	})
	if err != nil {
		t.Fatalf("NewProxy: %v", err)
	}
	proxy.Client = &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			atomic.AddInt32(&upstreamCalled, 1)
			return nil, io.EOF
		}),
	}

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"WebSearch"}}`,
	}, "\n") + "\n"

	var out bytes.Buffer
	if err := proxy.ServeStdio(context.Background(), strings.NewReader(input), &out); err != nil {
		t.Fatalf("ServeStdio: %v", err)
	}
	if atomic.LoadInt32(&upstreamCalled) != 0 {
		t.Fatalf("upstream was called %d times under bearer-only credentials; bearer must never be sent", upstreamCalled)
	}

	byID := map[int]map[string]any{}
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		var doc map[string]any
		if err := json.Unmarshal([]byte(line), &doc); err != nil {
			t.Fatalf("unmarshal %q: %v", line, err)
		}
		byID[int(doc["id"].(float64))] = doc
	}
	if byID[1]["result"] == nil {
		t.Errorf("initialize should succeed locally so client reaches tools/list: %v", byID[1])
	}
	for _, id := range []int{2, 3} {
		errObj, ok := byID[id]["error"].(map[string]any)
		if !ok {
			t.Fatalf("id=%d expected JSON-RPC error, got %v", id, byID[id])
		}
		msg, _ := errObj["message"].(string)
		for _, want := range []string{"AWS_ACCESS_KEY_ID", "AWS_CONTAINER_CREDENTIALS_FULL_URI", "cannot sign"} {
			if !strings.Contains(msg, want) {
				t.Errorf("id=%d error %q missing %q", id, msg, want)
			}
		}
		if strings.Contains(msg, "bedrock-api-key-secret") {
			t.Errorf("id=%d error leaked bearer token!", id)
		}
	}
}

func TestProxyContainerCredentialsAndExpiredSignatureRetry(t *testing.T) {
	var fetches int32
	credSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "caller-tok" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		n := atomic.AddInt32(&fetches, 1)
		_ = json.NewEncoder(w).Encode(map[string]string{
			"AccessKeyId":     "AKIATEMP" + string(rune('0'+n)),
			"SecretAccessKey": "secret-" + string(rune('0'+n)),
			"Token":           "sess-" + string(rune('0'+n)),
			"Expiration":      time.Now().Add(time.Hour).UTC().Format(time.RFC3339),
		})
	}))
	defer credSrv.Close()

	var gwCalls int32
	proxy, err := NewProxy(testGatewayURL, sigv4.Env{
		ContainerURI:   credSrv.URL + "/credentials",
		ContainerToken: "caller-tok",
	})
	if err != nil {
		t.Fatalf("NewProxy: %v", err)
	}
	proxy.Client = &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			n := atomic.AddInt32(&gwCalls, 1)
			if n == 1 {
				hdr := make(http.Header)
				hdr.Set("X-Amzn-ErrorType", "ExpiredTokenException")
				return &http.Response{
					StatusCode: http.StatusForbidden,
					Header:     hdr,
					Body:       io.NopCloser(strings.NewReader(`{"message":"The security token included in the request is expired"}`)),
				}, nil
			}
			if !strings.Contains(req.Header.Get("Authorization"), "AKIATEMP2") {
				t.Errorf("retry did not use refreshed credential: %s", req.Header.Get("Authorization"))
			}
			hdr := make(http.Header)
			hdr.Set("Content-Type", "application/json")
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     hdr,
				Body:       io.NopCloser(strings.NewReader(`{"jsonrpc":"2.0","id":1,"result":{"tools":[]}}`)),
			}, nil
		}),
	}

	var out bytes.Buffer
	if err := proxy.ServeStdio(context.Background(), strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`+"\n"), &out); err != nil {
		t.Fatalf("ServeStdio: %v", err)
	}
	if atomic.LoadInt32(&fetches) != 2 || atomic.LoadInt32(&gwCalls) != 2 {
		t.Fatalf("fetches=%d gwCalls=%d, want 2 and 2", fetches, gwCalls)
	}
	if !strings.Contains(out.String(), `"tools":[]`) {
		t.Fatalf("unexpected output: %q", out.String())
	}
}

func TestProxyAccessDeniedAndJWTGatewayErrors(t *testing.T) {
	cases := []struct {
		name    string
		status  int
		headers map[string]string
		body    string
		want    string
	}{
		{
			name:   "AccessDenied names InvokeGateway",
			status: http.StatusForbidden,
			body:   `{"message":"User is not authorized to perform bedrock-agentcore:InvokeGateway"}`,
			want:   "bedrock-agentcore:InvokeGateway",
		},
		{
			name:    "JWT gateway 401 with WWW-Authenticate",
			status:  http.StatusUnauthorized,
			headers: map[string]string{"WWW-Authenticate": `Bearer realm="gateway"`},
			body:    `unauthorized`,
			want:    "not IAM-authorized",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			proxy, err := NewProxy(testGatewayURL, sigv4.Env{
				AccessKeyID:     "AKIA1",
				SecretAccessKey: "sec1",
			})
			if err != nil {
				t.Fatalf("NewProxy: %v", err)
			}
			proxy.Client = &http.Client{
				Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
					hdr := make(http.Header)
					for k, v := range tc.headers {
						hdr.Set(k, v)
					}
					return &http.Response{
						StatusCode: tc.status,
						Header:     hdr,
						Body:       io.NopCloser(strings.NewReader(tc.body)),
					}, nil
				}),
			}
			var out bytes.Buffer
			if err := proxy.ServeStdio(context.Background(), strings.NewReader(`{"jsonrpc":"2.0","id":7,"method":"tools/list"}`+"\n"), &out); err != nil {
				t.Fatalf("ServeStdio: %v", err)
			}
			if !strings.Contains(out.String(), tc.want) {
				t.Errorf("output %q missing %q", out.String(), tc.want)
			}
		})
	}
}

func TestMainRefusesMissingOrBadGatewayURL(t *testing.T) {
	var out, errBuf bytes.Buffer
	code := Main(nil, func(string) string { return "" }, strings.NewReader(""), &out, &errBuf)
	if code == 0 || !strings.Contains(errBuf.String(), GatewayEnvVar) {
		t.Errorf("missing URL: code=%d stderr=%q", code, errBuf.String())
	}

	errBuf.Reset()
	code = Main(nil, func(k string) string {
		if k == GatewayEnvVar {
			return "https://example.com/mcp"
		}
		return ""
	}, strings.NewReader(""), &out, &errBuf)
	if code == 0 || !strings.Contains(errBuf.String(), GatewayURLPattern) {
		t.Errorf("bad URL: code=%d stderr=%q", code, errBuf.String())
	}
}
