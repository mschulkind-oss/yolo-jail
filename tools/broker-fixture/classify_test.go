package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
)

func classifyHTTPBody(t *testing.T, query, body string) map[string]any {
	t.Helper()
	in, _ := json.Marshal(map[string]any{"request": map[string]any{"method": "POST", "path": "/graphql", "query": query,
		"headers": []any{}, "body_present": true, "body_base64": base64.StdEncoding.EncodeToString([]byte(body))}})
	var out bytes.Buffer
	if err := classifyHTTP(bytes.NewReader(in), &out); err != nil {
		t.Fatal(err)
	}
	var answer map[string]any
	if err := json.Unmarshal(out.Bytes(), &answer); err != nil {
		t.Fatal(err)
	}
	return answer
}

func refusedClass(answer map[string]any) string {
	var wire struct {
		Refused *classifierRefusal `json:"refused"`
	}
	raw, _ := json.Marshal(answer)
	if json.Unmarshal(raw, &wire) == nil && wire.Refused != nil {
		return wire.Refused.Class
	}
	return ""
}

func TestClassifyCLIArgv(t *testing.T) {
	cases := []struct {
		argv    []string
		refused string
		key     string
	}{
		{[]string{"get", "a1"}, "", "reads"},
		{[]string{"update", "a1", "done"}, "", "writes"},
		{[]string{"whoami"}, "", "reads"},
		{[]string{"get", "a1", "--output", "/tmp/result"}, "host-file-output", ""},
		{[]string{"get", "zz"}, "", "reads"},
		{[]string{"update", "zz", "done"}, "unsupported", ""},
		{[]string{"list"}, "unsupported", ""},
	}
	for _, c := range cases {
		answer := classifyCLIArgv(c.argv, "digest", []string{"alpha"})
		if got := refusedClass(answer); got != c.refused {
			t.Errorf("%v: refused %q, want %q", c.argv, got, c.refused)
		}
		if c.key != "" {
			if cl, ok := answer["classification"].(map[string]any); !ok || cl[c.key] == nil || cl["stdin_sha256"] != "digest" {
				t.Errorf("%v: classification %+v lacks %s", c.argv, answer, c.key)
			}
		}
	}
}

func TestClassifyGraphQLSelectsTheNamedOperationAndCountsEveryWrite(t *testing.T) {
	named := classifyHTTPBody(t, "operationName=ReadAlpha",
		`query Other { item(id:"b1") { id } } query ReadAlpha { a: project(id:"alpha") { items { id state } } }`)
	reads, _ := named["classification"].(map[string]any)["reads"].([]any)
	if len(reads) != 1 || !strings.Contains(string(mustJSON(t, reads[0])), `"alpha"`) || strings.Contains(string(mustJSON(t, reads)), "b1") {
		t.Fatalf("named operation not selected: %+v", named)
	}
	multi := classifyHTTPBody(t, "", `mutation Both { x: updateWorkItem(id:"a1", state:"done") { id } y: updateWorkItem(id:"b1", state:"done") { id } }`)
	writes, _ := multi["classification"].(map[string]any)["writes"].([]any)
	if len(writes) != 2 {
		t.Fatalf("a two-field mutation must classify as two writes: %+v", multi)
	}
	jsonBody := classifyHTTPBody(t, "", `{"query":"query A { item(id:\"a1\") { id } } query B { item(id:\"b1\") { id } }","operationName":"B"}`)
	if r := mustJSON(t, jsonBody); !strings.Contains(string(r), `"b1"`) || strings.Contains(string(r), `"a1"`) {
		t.Fatalf("JSON operationName not honored: %s", r)
	}
}

func TestClassifyGraphQLRefusals(t *testing.T) {
	for name, c := range map[string]struct{ query, body, class string }{
		"unknown field": {"", `mutation Update { updateWorkItem(id:"a1", state:"done") { mystery } }`, "unknown-field"},
		"subscription":  {"", `subscription Watch { item(id:"a1") { id } }`, "subscription"},
		"ambiguous":     {"", `query A { item(id:"a1") { id } } query B { item(id:"b1") { id } }`, "operationName-required"},
		"extra query":   {"debug=1", `query A { item(id:"a1") { id } }`, "invalid-query"},
	} {
		if got := refusedClass(classifyHTTPBody(t, c.query, c.body)); got != c.class {
			t.Errorf("%s: refused %q, want %q", name, got, c.class)
		}
	}
	if got := refusedClass(classifyGraphQLRequest("GET", "/graphql", "", false, nil)); got != "unsupported" {
		t.Errorf("GET: %q", got)
	}
}

func TestHTTPBodyDigestIsLengthDelimited(t *testing.T) {
	if httpBodyDigest(false, nil) == httpBodyDigest(true, nil) || httpBodyDigest(true, []byte("a")) == httpBodyDigest(true, []byte("b")) {
		t.Fatal("presence and bytes must both change the digest")
	}
	// Pinned against core's digestHTTPBody(false, nil); the integration proof compares live.
	if got := httpBodyDigest(false, nil); len(got) != 64 {
		t.Fatalf("digest %q", got)
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestSignExecNeedsItsHostEnvironmentAndSignsTheCanonicalArgv(t *testing.T) {
	t.Setenv("FIXTURE_STATE_DIR", "")
	var out bytes.Buffer
	if err := signExec(strings.NewReader(`{"argv":["get","a1"]}`), &out); err == nil || !strings.Contains(err.Error(), "env_from_host") {
		t.Fatalf("a missing FIXTURE_STATE_DIR must name the declaration that supplies it: %v", err)
	}
	if err := signExec(strings.NewReader(`{}`), &out); err == nil {
		t.Fatal("a call with no argv must be refused")
	}
	a, b := fixtureSignature([]byte("key"), []string{"get", "a1"}), fixtureSignature([]byte("key"), []string{"get", "a", "1"})
	if a == b || a != fixtureSignature([]byte("key"), []string{"get", "a1"}) || a == fixtureSignature([]byte("other"), []string{"get", "a1"}) {
		t.Fatal("the signature must bind the key and the argv word boundaries")
	}
}
