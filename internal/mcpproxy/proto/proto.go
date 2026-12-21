// Package proto is the pure JSON-RPC layer of the host MCP proxy. It parses envelopes,
// rewrites initialize capabilities, validates elicitation/create params, and builds
// responses. It performs no I/O.
package proto

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/mschulkind-oss/yolo-jail/internal/brokerstore"
)

// JSON-RPC and MCP error codes the proxy speaks.
const (
	CodeInvalidParams = -32602
	CodeTooMany       = -32000
)

// MethodElicitationCreate is the server-initiated request the proxy intercepts.
const MethodElicitationCreate = "elicitation/create"

// Message is one parsed JSON-RPC 2.0 object.
type Message struct {
	ID     json.RawMessage // nil when absent (notifications)
	Method string
	Params json.RawMessage
	// Response is true for an object carrying id and result or error and no method.
	Response bool
}

// Parse parses one JSON-RPC object.
func Parse(b []byte) (Message, error) {
	var raw struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Method  string          `json:"method"`
		Params  json.RawMessage `json:"params"`
		Result  json.RawMessage `json:"result"`
		Error   json.RawMessage `json:"error"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return Message{}, fmt.Errorf("not a JSON-RPC object: %w", err)
	}
	if raw.JSONRPC != "2.0" {
		return Message{}, errors.New("not a JSON-RPC 2.0 object")
	}
	id := raw.ID
	if len(id) == 0 || string(id) == "null" {
		id = nil
	}
	m := Message{ID: id, Method: raw.Method, Params: raw.Params}
	m.Response = raw.Method == "" && id != nil && (len(raw.Result) > 0 || len(raw.Error) > 0)
	return m, nil
}

// IsElicitationRequest reports a server-initiated elicitation/create request, which needs an id.
func (m Message) IsElicitationRequest() bool {
	return m.Method == MethodElicitationCreate && m.ID != nil
}

// CancelledRequestID returns the requestId of a notifications/cancelled notification.
func (m Message) CancelledRequestID() (json.RawMessage, bool) {
	if m.Method != "notifications/cancelled" {
		return nil, false
	}
	var p struct {
		RequestID json.RawMessage `json:"requestId"`
	}
	if json.Unmarshal(m.Params, &p) != nil || len(p.RequestID) == 0 {
		return nil, false
	}
	return p.RequestID, true
}

// InjectElicitationCapability merges capabilities.elicitation.form (and .url when url is set)
// into an initialize request's params, keeping every other field the client sent.
func InjectElicitationCapability(params json.RawMessage, url bool) (json.RawMessage, error) {
	top := map[string]json.RawMessage{}
	if len(params) > 0 {
		if err := json.Unmarshal(params, &top); err != nil {
			return nil, fmt.Errorf("initialize params are not an object: %w", err)
		}
	}
	caps := map[string]json.RawMessage{}
	if raw, ok := top["capabilities"]; ok && len(raw) > 0 && string(raw) != "null" {
		if err := json.Unmarshal(raw, &caps); err != nil {
			return nil, fmt.Errorf("initialize capabilities are not an object: %w", err)
		}
	}
	elic := map[string]json.RawMessage{}
	if raw, ok := caps["elicitation"]; ok && len(raw) > 0 && string(raw) != "null" {
		if err := json.Unmarshal(raw, &elic); err != nil {
			return nil, fmt.Errorf("elicitation capability is not an object: %w", err)
		}
	}
	elic["form"] = json.RawMessage(`{}`)
	if url {
		elic["url"] = json.RawMessage(`{}`)
	}
	eb, err := json.Marshal(elic)
	if err != nil {
		return nil, err
	}
	caps["elicitation"] = eb
	cb, err := json.Marshal(caps)
	if err != nil {
		return nil, err
	}
	top["capabilities"] = cb
	return json.Marshal(top)
}

// ElicitParams is a validated elicitation/create request.
type ElicitParams struct {
	Mode    string // "form" or "url"
	Message string
	Schema  []byte // form mode: canonical requestedSchema
	URL     string // url mode
}

// RPCError is a JSON-RPC error the proxy answers with.
type RPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// ValidateElicit validates elicitation/create params. A url-mode request is refused unless
// urlAllowed. Every refusal is -32602, and a secret-bearing schema is refused by the same rules
// brokerstore uses to file it.
func ValidateElicit(params json.RawMessage, urlAllowed bool) (ElicitParams, *RPCError) {
	var p struct {
		Mode            string          `json:"mode"`
		Message         string          `json:"message"`
		RequestedSchema json.RawMessage `json:"requestedSchema"`
		URL             string          `json:"url"`
	}
	bad := func(msg string) (ElicitParams, *RPCError) {
		return ElicitParams{}, &RPCError{Code: CodeInvalidParams, Message: msg}
	}
	if len(params) == 0 || json.Unmarshal(params, &p) != nil {
		return bad("elicitation/create params must be an object")
	}
	if err := brokerstore.ValidateElicitMessage(p.Message); err != nil {
		return bad("invalid message: " + err.Error())
	}
	mode := p.Mode
	if mode == "" {
		mode = "form"
	}
	switch mode {
	case "form":
		if len(p.RequestedSchema) == 0 || bytes.Equal(p.RequestedSchema, []byte("null")) {
			return bad("form elicitation needs requestedSchema")
		}
		if p.URL != "" {
			return bad("form elicitation carries no url")
		}
		schema, err := brokerstore.ValidateFormSchema(p.RequestedSchema)
		if err != nil {
			return bad("invalid requestedSchema: " + err.Error())
		}
		return ElicitParams{Mode: "form", Message: p.Message, Schema: schema}, nil
	case "url":
		if !urlAllowed {
			return bad("url elicitation is not enabled for this server")
		}
		if err := brokerstore.ValidateElicitationURL(p.URL); err != nil {
			return bad("invalid url: " + err.Error())
		}
		return ElicitParams{Mode: "url", Message: p.Message, URL: p.URL}, nil
	default:
		return bad(fmt.Sprintf("unknown elicitation mode %q", mode))
	}
}

// ErrorResponse builds a JSON-RPC error response for id.
func ErrorResponse(id json.RawMessage, code int, msg string) ([]byte, error) {
	return json.Marshal(struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Error   RPCError        `json:"error"`
	}{"2.0", id, RPCError{Code: code, Message: msg}})
}

// ResultResponse builds a JSON-RPC result response for id.
func ResultResponse(id json.RawMessage, result any) ([]byte, error) {
	return json.Marshal(struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Result  any             `json:"result"`
	}{"2.0", id, result})
}
