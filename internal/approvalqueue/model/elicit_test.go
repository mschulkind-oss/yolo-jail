package model

import (
	"encoding/json"
	"strings"
	"testing"
)

const hostileForm = `{"type":"object","title":"T\u202e<b>","description":"D\u001b[31m","required":["name","zeta"],
"properties":{
"name":{"type":"string","title":"N\u200b<script>","description":"desc\u202e","default":"d\u0000","minLength":1,"maxLength":9,"format":"email"},
"zeta":{"type":"string","enum":["a","b\u202e"],"enumNames":["A<i>","B\u200b"],"default":"a"},
"pick":{"type":"string","oneOf":[{"const":"x","title":"X\u001b"},{"const":"y","title":"Y"}]},
"n":{"type":"integer","minimum":1,"maximum":5,"default":3},
"f":{"type":"number","default":1.5},
"on":{"type":"boolean","default":true},
"multi":{"type":"array","items":{"type":"string","enum":["p","q"]},"minItems":1,"default":["q"]},
"weird":{"type":"object"}
}}`

func elicitReq(kind string) RequestView {
	r := req("r-e1", "pending")
	r.Kind, r.Provenance = kind, "mcp_proxy"
	r.OriginLabel = "srv\u202e<x>"
	r.ElicitMessage = "<script>alert(1)</script>\x1b[31m\u200b"
	r.ElicitID = "id\u202e"
	return r
}

func publishOne(t *testing.T, r RequestView) PendingOut {
	t.Helper()
	m := snap(Model{}, at(0), []RequestView{r}, nil)
	p := Publish(m, at(1), Options{})
	if len(p.Pending) != 1 {
		t.Fatalf("pending: %+v", p.Pending)
	}
	return p.Pending[0]
}

func TestHostGrantPublishesNoElicitation(t *testing.T) {
	for _, kind := range []string{"", KindHostGrant} {
		r := req("r-1", "pending")
		r.Kind = kind
		if p := publishOne(t, r); p.Elicitation != nil {
			t.Fatalf("kind %q: host grant published an elicitation: %+v", kind, p.Elicitation)
		}
	}
}

func TestFormElicitationProjectionSanitizesEverythingCallerSupplied(t *testing.T) {
	r := elicitReq(KindElicitationForm)
	r.FormSchema = json.RawMessage(hostileForm)
	p := publishOne(t, r)
	e := p.Elicitation
	if e == nil || e.Form == nil || e.FormError != "" {
		t.Fatalf("no form: %+v", e)
	}
	if e.Provenance != ProvenanceMCPProxy || e.Kind != KindElicitationForm {
		t.Fatalf("kind/provenance: %+v", e)
	}
	b, _ := json.Marshal(p)
	for _, raw := range []string{"\u202e", "\u200b", "\x1b", "\\u0000", "\\u001b"} {
		if strings.Contains(string(b), raw) {
			t.Fatalf("raw %q survived projection: %s", raw, b)
		}
	}
	if !strings.Contains(e.OriginLabel, "⟨U+202E⟩") || !strings.Contains(e.Message, "<script>alert(1)</script>") || !strings.Contains(e.Message, "⟨U+001B⟩") {
		t.Fatalf("origin/message not shown as marked text: %q %q", e.OriginLabel, e.Message)
	}
	if !strings.Contains(e.Form.Title, "⟨U+202E⟩") || !strings.Contains(e.Form.Description, "⟨U+001B⟩") {
		t.Fatalf("form title/description: %+v", e.Form)
	}
	by := map[string]FieldOut{}
	var order []string
	for _, f := range e.Form.Fields {
		by[f.Key] = f
		order = append(order, f.Key)
	}
	if strings.Join(order, ",") != "f,multi,n,name,on,pick,weird,zeta" {
		t.Fatalf("fields are not in sorted key order: %v", order)
	}
	name := by["name"]
	if name.Type != "string" || !name.Required || name.Format != "email" || name.Min != "1" || name.Max != "9" ||
		!strings.Contains(name.Title, "⟨U+200B⟩") || !strings.Contains(name.Description, "⟨U+202E⟩") || !strings.Contains(name.Default, "⟨U+0000⟩") {
		t.Fatalf("name: %+v", name)
	}
	z := by["zeta"]
	if len(z.Options) != 2 || z.Options[1].Value != "b⟨U+202E⟩" || z.Options[0].Label != "A<i>" || z.Options[1].Label != "B⟨U+200B⟩" || z.Default != "a" || !z.Required {
		t.Fatalf("zeta: %+v", z)
	}
	if o := by["pick"].Options; len(o) != 2 || o[0].Value != "x" || !strings.Contains(o[0].Label, "⟨U+001B⟩") {
		t.Fatalf("pick: %+v", by["pick"])
	}
	if n := by["n"]; n.Type != "integer" || n.Min != "1" || n.Max != "5" || n.Default != "3" {
		t.Fatalf("n: %+v", n)
	}
	if f := by["f"]; f.Type != "number" || f.Default != "1.5" {
		t.Fatalf("f: %+v", f)
	}
	if on := by["on"]; on.Type != "boolean" || !on.DefaultBool {
		t.Fatalf("on: %+v", on)
	}
	if m := by["multi"]; m.Type != "multiselect" || len(m.Options) != 2 || len(m.Selected) != 1 || m.Selected[0] != "q" || m.Min != "1" {
		t.Fatalf("multi: %+v", m)
	}
	if w := by["weird"]; w.Type != "unsupported" {
		t.Fatalf("an unknown type must be unsupported, got %+v", w)
	}
}

func TestFormElicitationWithAnUnreadableOrMissingSchemaSaysSo(t *testing.T) {
	for name, raw := range map[string]string{"missing": "", "garbage": `{"properties":`, "array": `[1]`} {
		r := elicitReq(KindElicitationForm)
		r.FormSchema = json.RawMessage(raw)
		e := publishOne(t, r).Elicitation
		if e == nil || e.Form != nil || e.FormError == "" {
			t.Fatalf("%s: want a form error and no form, got %+v", name, e)
		}
	}
}

func TestFormElicitationCutsAHugeSchema(t *testing.T) {
	var props []string
	for i := 0; i < 200; i++ {
		props = append(props, `"k`+strings.Repeat("0", 3)+string(rune('a'+i%26))+string(rune('a'+i/26))+`":{"type":"string"}`)
	}
	enum := make([]string, 200)
	for i := range enum {
		enum[i] = `"v` + strings.Repeat("x", i%7) + string(rune('A'+i%26)) + string(rune('a'+i/26)) + `"`
	}
	props = append(props, `"zz":{"type":"string","enum":[`+strings.Join(enum, ",")+`]}`)
	r := elicitReq(KindElicitationForm)
	r.FormSchema = json.RawMessage(`{"type":"object","properties":{` + strings.Join(props, ",") + `}}`)
	f := publishOne(t, r).Elicitation.Form
	if f == nil || len(f.Fields) != maxFieldsShown || !f.Truncated {
		t.Fatalf("fields not cut: %d truncated=%v", len(f.Fields), f.Truncated)
	}
}

func TestURLElicitationProjectionAndOrigin(t *testing.T) {
	cases := []struct{ url, origin string }{
		{"https://example.com/auth?x=1", "https://example.com"},
		{"https://example.com:8443/p", "https://example.com:8443"},
		{"http://example.com/", ""},
		{"javascript:alert(1)", ""},
		{"https://user:pw@example.com/", ""},
		{"//example.com/x", ""},
		{"https:///nohost", ""},
		{"https://exa\u202emple.com/", "https://exa⟨U+202E⟩mple.com"},
	}
	for _, c := range cases {
		r := elicitReq(KindElicitationURL)
		r.Provenance = ProvenanceJailClient
		r.ElicitURL = c.url
		e := publishOne(t, r).Elicitation
		if e == nil || e.Form != nil || e.FormError != "" {
			t.Fatalf("%q: %+v", c.url, e)
		}
		if e.URLOrigin != c.origin {
			t.Errorf("%q: origin %q, want %q", c.url, e.URLOrigin, c.origin)
		}
		if e.URL != Visible(c.url) {
			t.Errorf("%q: url %q", c.url, e.URL)
		}
		if strings.ContainsAny(e.URL+e.URLOrigin, "\u202e\u200b\x1b") {
			t.Errorf("%q: raw control in %q", c.url, e.URL)
		}
	}
}

func TestElicitationResultShowsTheActionOnly(t *testing.T) {
	r := elicitReq(KindElicitationForm)
	r.FormSchema = json.RawMessage(`{"type":"object","properties":{"a":{"type":"string"}}}`)
	r.State = "answered"
	r.ElicitResult = &ElicitResult{Action: "accept"}
	if e := publishOne(t, r).Elicitation; e.Result != "accept" {
		t.Fatalf("result %q", e.Result)
	}
	// The content went back to the requester; the view does not even decode it.
	var got RequestView
	if err := json.Unmarshal([]byte(`{"schema":1,"id":"r","kind":"elicitation_form","elicit_result":{"action":"accept","content":{"secret":"hunter2"}}}`), &got); err != nil {
		t.Fatal(err)
	}
	if b, _ := json.Marshal(Publish(snap(Model{}, at(0), []RequestView{got}, nil), at(1), Options{})); strings.Contains(string(b), "hunter2") {
		t.Fatalf("elicit_result content reached the published model: %s", b)
	}
}

func TestUnknownKindIsNeverPublishedAsAHostGrant(t *testing.T) {
	r := elicitReq("elicitation_hologram\u202e")
	e := publishOne(t, r).Elicitation
	if e == nil || e.Form != nil || e.URL != "" || !strings.Contains(e.Kind, "⟨U+202E⟩") {
		t.Fatalf("unknown kind: %+v", e)
	}
}

// A request in history carries the same projection as a pending one, and a schema-1 reply
// from an older yolo (no elicitation keys at all) still parses as a host grant.
func TestHistoryRequestCarriesTheElicitationAndOldSchema1StillParses(t *testing.T) {
	r := elicitReq(KindElicitationURL)
	r.ElicitURL = "https://example.com/a"
	m := snap(Model{}, at(0), []RequestView{r}, nil)
	m = snap(m, at(5), nil, nil)
	p := Publish(m, at(6), Options{})
	var found bool
	for _, h := range p.History.Entries {
		if h.Key == "r-e1" && h.Request != nil && h.Request.Elicitation != nil && h.Request.Elicitation.URLOrigin == "https://example.com" {
			found = true
		}
	}
	if !found {
		t.Fatalf("history lost the elicitation: %+v", p.History.Entries)
	}
	st, err := ParseState([]byte(`{"schema":1,"requests":[{"schema":1,"id":"r-old","state":"pending","headline":"h","description":"d"}],"grants":[],"working":[]}`))
	if err != nil {
		t.Fatal(err)
	}
	if st.Requests[0].Kind != "" || publishOne(t, st.Requests[0]).Elicitation != nil {
		t.Fatalf("an old request must stay a host grant")
	}
}
