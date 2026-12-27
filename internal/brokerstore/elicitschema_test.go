package brokerstore

import (
	"os"
	"strings"
	"testing"
)

const goodSchema = `{"type":"object","required":["name","n"],"properties":{
 "name":{"type":"string","title":"Name","minLength":1,"maxLength":20,"default":"x"},
 "n":{"type":"integer","minimum":1,"maximum":9},
 "ratio":{"type":"number","minimum":0},
 "ok":{"type":"boolean","default":false},
 "color":{"type":"string","enum":["red","blue"],"enumNames":["Red","Blue"]},
 "size":{"type":"string","oneOf":[{"const":"s","title":"Small"},{"const":"l","title":"Large"}]},
 "tags":{"type":"array","items":{"type":"string","enum":["a","b","c"]},"minItems":1,"maxItems":2},
 "when":{"type":"string","format":"date"}}}`

func TestValidateFormSchemaAccepts(t *testing.T) {
	canon, err := ValidateFormSchema([]byte(goodSchema))
	if err != nil {
		t.Fatal(err)
	}
	fs, _, err := ParseFormSchema(canon)
	if err != nil || len(fs.Fields) != 8 {
		t.Fatalf("canonical form reparse: %v %d", err, len(fs.Fields))
	}
}

func TestValidateFormSchemaRejectsFailClosed(t *testing.T) {
	prop := func(p string) string {
		return `{"type":"object","properties":{"f":` + p + `}}`
	}
	bad := map[string]string{
		"nested object":      prop(`{"type":"object","properties":{"a":{"type":"string"}}}`),
		"ref":                prop(`{"$ref":"#/$defs/x"}`),
		"top ref":            `{"type":"object","$ref":"#/x","properties":{"f":{"type":"string"}}}`,
		"defs":               `{"type":"object","$defs":{},"properties":{"f":{"type":"string"}}}`,
		"allOf":              `{"type":"object","allOf":[],"properties":{"f":{"type":"string"}}}`,
		"password format":    prop(`{"type":"string","format":"password"}`),
		"writeOnly":          prop(`{"type":"string","writeOnly":true}`),
		"x-sensitive":        prop(`{"type":"string","x-sensitive":true}`),
		"sensitive in items": prop(`{"type":"array","items":{"type":"string","enum":["a"],"writeOnly":true}}`),
		"free array":         prop(`{"type":"array","items":{"type":"number"}}`),
		"array of objects":   prop(`{"type":"array","items":{"type":"object"}}`),
		"additional true":    `{"type":"object","additionalProperties":true,"properties":{"f":{"type":"string"}}}`,
		"empty properties":   `{"type":"object","properties":{}}`,
		"not object":         `{"type":"string"}`,
		"required missing":   `{"type":"object","required":["z"],"properties":{"f":{"type":"string"}}}`,
		"min>max length":     prop(`{"type":"string","minLength":5,"maxLength":2}`),
		"min>max":            prop(`{"type":"number","minimum":5,"maximum":2}`),
		"bad default":        prop(`{"type":"integer","maximum":3,"default":4}`),
		"fractional integer": prop(`{"type":"integer","default":1.5}`),
		"enumNames len":      prop(`{"type":"string","enum":["a","b"],"enumNames":["A"]}`),
		"enum dup":           prop(`{"type":"string","enum":["a","a"]}`),
		"enum empty string":  prop(`{"type":"string","enum":[""]}`),
		"enum empty":         prop(`{"type":"string","enum":[]}`),
		"enum and oneOf":     prop(`{"type":"string","enum":["a"],"oneOf":[{"const":"a","title":"A"}]}`),
		"oneOf extra":        prop(`{"type":"string","oneOf":[{"const":"a","title":"A","x":1}]}`),
		"unknown format":     prop(`{"type":"string","format":"hostname"}`),
		"unknown type":       prop(`{"type":"null"}`),
		"unknown keyword":    prop(`{"type":"string","pattern":".*"}`),
		"bad key":            `{"type":"object","properties":{"a b":{"type":"string"}}}`,
		"not json":           `nope`,
		"two documents":      `{"type":"object","properties":{"f":{"type":"string"}}} {}`,
	}
	for name, schema := range bad {
		if _, err := ValidateFormSchema([]byte(schema)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	for _, name := range []string{"password format", "writeOnly", "x-sensitive"} {
		_, err := ValidateFormSchema([]byte(bad[name]))
		if err == nil || !strings.Contains(err.Error(), "URL mode") {
			t.Errorf("%s: error %v does not name the replacement", name, err)
		}
	}
}

func TestValidateFormSchemaBounds(t *testing.T) {
	var props []string
	for i := 0; i < 33; i++ {
		props = append(props, `"f`+string(rune('a'+i%26))+string(rune('a'+i/26))+`":{"type":"string"}`)
	}
	if _, err := ValidateFormSchema([]byte(`{"type":"object","properties":{` + strings.Join(props[:32], ",") + `}}`)); err != nil {
		t.Errorf("32 fields refused: %v", err)
	}
	if _, err := ValidateFormSchema([]byte(`{"type":"object","properties":{` + strings.Join(props, ",") + `}}`)); err == nil {
		t.Error("33 fields accepted")
	}
	huge := `{"type":"object","description":"` + strings.Repeat("x", 65<<10) + `","properties":{"f":{"type":"string"}}}`
	if _, err := ValidateFormSchema([]byte(huge)); err == nil {
		t.Error("oversized schema accepted")
	}
	opts := make([]string, 65)
	for i := range opts {
		opts[i] = `"o` + strings.Repeat("x", i) + `"`
	}
	if _, err := ValidateFormSchema([]byte(`{"type":"object","properties":{"f":{"type":"string","enum":[` + strings.Join(opts, ",") + `]}}}`)); err == nil {
		t.Error("65 options accepted")
	}
}

func TestValidateElicitationURL(t *testing.T) {
	for _, ok := range []string{"https://example.com/a?b=c#d", "https://example.com:8443/"} {
		if err := ValidateElicitationURL(ok); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "http://example.com", "javascript:alert(1)", "data:text/html,x", "file:///etc/passwd", "blob:https://a/b",
		"/relative", "//example.com", "https://", "https://u:p@example.com/", "https://u@example.com/", "https://exa mple.com", "https://example.com/\n", "https://example.com/\x00", "https://example.com\u00a0.evil/", "https://example.com/\u2028x", "https://example.com/\u200bx", "https://example.com/\u202ex",
		"https://example.com/" + strings.Repeat("a", 2048)} {
		if err := ValidateElicitationURL(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestValidateFormContent(t *testing.T) {
	ok := map[string]any{"name": "bob", "n": 3.0, "color": "red", "tags": []any{"a"}, "when": "2026-12-01"}
	if err := ValidateFormContent([]byte(goodSchema), ok); err != nil {
		t.Fatal(err)
	}
	cases := map[string]func(m map[string]any){
		"missing required": func(m map[string]any) { delete(m, "name") },
		"unknown key":      func(m map[string]any) { m["extra"] = 1 },
		"wrong type":       func(m map[string]any) { m["n"] = "3" },
		"fractional int":   func(m map[string]any) { m["n"] = 2.5 },
		"out of range":     func(m map[string]any) { m["n"] = 10.0 },
		"bad enum":         func(m map[string]any) { m["color"] = "green" },
		"bad multi":        func(m map[string]any) { m["tags"] = []any{"a", "a"} },
		"too many":         func(m map[string]any) { m["tags"] = []any{"a", "b", "c"} },
		"too long":         func(m map[string]any) { m["name"] = strings.Repeat("x", 21) },
		"huge string":      func(m map[string]any) { m["name"] = strings.Repeat("x", 5000) },
		"bad date":         func(m map[string]any) { m["when"] = "tomorrow" },
	}
	for name, mutate := range cases {
		m := map[string]any{}
		for k, v := range ok {
			m[k] = v
		}
		mutate(m)
		if err := ValidateFormContent([]byte(goodSchema), m); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if err := ValidateFormContent([]byte(goodSchema), nil); err == nil {
		t.Error("nil content accepted")
	}
}

// vendorNames is the zero-vendor rule for the elicitation schema source: core names no
// service.
var vendorNames = []string{"github", "gitlab", "slack", "jira", "atlassian", "linear", "notion", "google", "openai", "anthropic", "claude", "stripe", "salesforce", "figma", "sentry"}

func TestElicitSchemaNamesNoVendor(t *testing.T) {
	for _, file := range []string{"elicitschema.go", "elicit.go"} {
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		low := strings.ToLower(withoutImports(string(b)))
		for _, v := range vendorNames {
			if strings.Contains(low, v) {
				t.Errorf("%s names %q", file, v)
			}
		}
	}
}

// withoutImports drops quoted import paths, which name this module's host, not a service.
func withoutImports(src string) string {
	var keep []string
	for _, l := range strings.Split(src, "\n") {
		if !strings.HasPrefix(strings.TrimSpace(l), `"github.com/`) {
			keep = append(keep, l)
		}
	}
	return strings.Join(keep, "\n")
}

func TestValidateElicitationID(t *testing.T) {
	for _, ok := range []string{"", "abc-123", strings.Repeat("a", MaxElicitIDBytes)} {
		if err := ValidateElicitationID(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{strings.Repeat("a", MaxElicitIDBytes+1), "a b", "a\n", "a\x00", "a\x7f", "é"} {
		if err := ValidateElicitationID(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestValidateElicitMessage(t *testing.T) {
	for _, ok := range []string{"Please confirm", strings.Repeat("a", MaxElicitMessage)} {
		if err := ValidateElicitMessage(ok); err != nil {
			t.Errorf("%d bytes: %v", len(ok), err)
		}
	}
	for _, bad := range []string{"", "   \n\t", strings.Repeat("a", MaxElicitMessage+1), "\xff\xfe"} {
		if err := ValidateElicitMessage(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestValidateFormSchemaAcceptsMultiSelectAnyOf(t *testing.T) {
	schema := `{"type":"object","properties":{"f":{"type":"array","items":{"type":"string","anyOf":[{"const":"a","title":"Alpha"},{"const":"b","title":"Beta"}]},"minItems":1,"maxItems":2}}}`
	if _, err := ValidateFormSchema([]byte(schema)); err != nil {
		t.Fatalf("items.anyOf multi-select refused: %v", err)
	}
	if err := ValidateFormContent([]byte(schema), map[string]any{"f": []any{"a", "b"}}); err != nil {
		t.Errorf("valid multi-select answer refused: %v", err)
	}
	if err := ValidateFormContent([]byte(schema), map[string]any{"f": []any{"c"}}); err == nil {
		t.Error("answer outside anyOf accepted")
	}
}

func TestValidateFormContentAcceptsStringFormats(t *testing.T) {
	schema := `{"type":"object","required":["e","u","t"],"properties":{
 "e":{"type":"string","format":"email"},
 "u":{"type":"string","format":"uri"},
 "t":{"type":"string","format":"date-time"}}}`
	if _, err := ValidateFormSchema([]byte(schema)); err != nil {
		t.Fatalf("formats refused: %v", err)
	}
	ok := map[string]any{"e": "bob@example.com", "u": "https://example.com/a", "t": "2026-12-31T09:00:00Z"}
	if err := ValidateFormContent([]byte(schema), ok); err != nil {
		t.Fatalf("valid formats refused: %v", err)
	}
	for k, bad := range map[string]string{"e": "not-an-email", "u": "no-scheme", "t": "tomorrow"} {
		m := map[string]any{"e": ok["e"], "u": ok["u"], "t": ok["t"]}
		m[k] = bad
		if err := ValidateFormContent([]byte(schema), m); err == nil {
			t.Errorf("%s=%q accepted", k, bad)
		}
	}
}

func TestValidateFormContentAggregateOverflow(t *testing.T) {
	var props, keys []string
	for i := 0; i < 32; i++ {
		k := "f" + string(rune('a'+i%26)) + string(rune('a'+i/26))
		keys = append(keys, k)
		props = append(props, `"`+k+`":{"type":"string","maxLength":4096}`)
	}
	schema := []byte(`{"type":"object","properties":{` + strings.Join(props, ",") + `}}`)
	if _, err := ValidateFormSchema(schema); err != nil {
		t.Fatalf("schema refused: %v", err)
	}
	big := strings.Repeat("x", 4000)
	fill := func(n int) map[string]any {
		m := map[string]any{}
		for _, k := range keys[:n] {
			m[k] = big
		}
		return m
	}
	// 15 fields of 4000 bytes is under 64 KiB; 17 is over it. Each field alone is in bounds.
	if err := ValidateFormContent(schema, fill(15)); err != nil {
		t.Fatalf("content under the aggregate bound refused: %v", err)
	}
	if err := ValidateFormContent(schema, fill(17)); err == nil {
		t.Error("content over MaxFormContentBytes accepted")
	}
}
