package wirebridge

import (
	"encoding/json"
	"testing"
)

var chatTopKeys = map[string]bool{
	"model": true, "messages": true, "tools": true, "max_completion_tokens": true,
	"max_tokens": true, "temperature": true, "top_p": true, "stop": true,
	"stream": true, "stream_options": true,
}

var responsesTopKeys = map[string]bool{
	"model": true, "instructions": true, "input": true, "tools": true,
	"max_output_tokens": true, "temperature": true, "top_p": true, "stream": true,
	"store": true, "reasoning": true,
}

// checkTranslated asserts the translated request is a JSON object whose top-level keys are all
// mapped ones, and whose tools (and their function objects) never carry strict (WB-D6).
func checkTranslated(t *testing.T, name string, out []byte, allowed map[string]bool) {
	t.Helper()
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(out, &doc); err != nil {
		t.Fatalf("%s: output is not a JSON object: %v: %q", name, err, out)
	}
	for k := range doc {
		if !allowed[k] {
			t.Fatalf("%s: unmapped top-level field %q survived translation: %q", name, k, out)
		}
	}
	var tools []map[string]json.RawMessage
	if raw, ok := doc["tools"]; ok {
		if err := json.Unmarshal(raw, &tools); err != nil {
			t.Fatalf("%s: tools is not an array of objects: %v", name, err)
		}
	}
	for _, tool := range tools {
		if _, ok := tool["strict"]; ok {
			t.Fatalf("%s: a tool carries strict: %q", name, out)
		}
		if fn, ok := tool["function"]; ok {
			var f map[string]json.RawMessage
			if err := json.Unmarshal(fn, &f); err != nil {
				t.Fatalf("%s: tool function is not an object: %v", name, err)
			}
			if _, ok := f["strict"]; ok {
				t.Fatalf("%s: a tool function carries strict: %q", name, out)
			}
		}
	}
}

func FuzzWireBridgeTranslate(f *testing.F) {
	f.Add([]byte(`{"model":"m","max_tokens":5,"messages":[{"role":"user","content":"hi"}],"strict":true,"unknown":1}`))
	f.Add([]byte(`{"model":"m","tools":[{"name":"t","strict":true,"input_schema":{"type":"object"}}],"messages":[]}`))
	f.Add([]byte(`{"model":"m","stream":true,"thinking":{"type":"enabled","budget_tokens":2048},"messages":[{"role":"user","content":[{"type":"text","text":"x","cache_control":{"type":"ephemeral"}}]}]}`))
	f.Add([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"a\"}}]}"))
	f.Add([]byte(`{"type":"response.output_text.delta","delta":"a"}`))
	f.Fuzz(func(t *testing.T, body []byte) {
		for _, opts := range []ChatOptions{{}, {OmitStreamUsage: true, CapAsMaxTokens: true}} {
			if out, err := TranslateRequestWith(body, opts); err == nil {
				checkTranslated(t, "chat", out, chatTopKeys)
			}
		}
		if out, err := TranslateResponsesRequest(body); err == nil {
			checkTranslated(t, "responses", out, responsesTopKeys)
		}
		// SSE chunk translation must never panic, whatever the payload.
		st := NewStreamTranslator()
		_, _ = st.Chunk(body)
		_, _ = st.Chunk(body)
		rt := NewResponsesStreamTranslator()
		_, _ = rt.Chunk(body)
		_, _ = rt.Chunk(body)
	})
}
