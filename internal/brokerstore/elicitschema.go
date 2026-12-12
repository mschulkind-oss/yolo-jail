package brokerstore

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/mail"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// elicitschema.go holds the pure validators for typed-form and URL elicitation
// (docs/design/generic-mcp-elicitation.md §3.1, §3.2). They do no I/O and fail closed: any
// construct the grammar does not name is refused, so a schema feature added upstream never
// reaches a person's screen by accident.

// The hard bounds of the grammar. They are not user-tunable.
const (
	MaxFormSchemaBytes   = 64 << 10
	MaxFormProperties    = 32
	MaxPropertyKeyBytes  = 64
	MaxElicitMessage     = 4096
	MaxEnumOptions       = 64
	MaxFormStringBytes   = 4096
	MaxFormContentBytes  = 64 << 10
	MaxElicitURLBytes    = 2048
	MaxElicitIDBytes     = 128
	secretReplacementTip = "use URL mode or host-side authentication for secrets"
)

var propertyKey = regexp.MustCompile(`^[a-zA-Z0-9_.-]+$`)

// fieldKind is a property's primitive.
type fieldKind int

const (
	kindString fieldKind = iota
	kindNumber
	kindInteger
	kindBoolean
	kindMulti
)

// FormField is one validated property of a form schema.
type FormField struct {
	Key         string
	Kind        string // "string", "number", "integer", "boolean", "array"
	Title       string
	Description string
	Required    bool
	Default     any
	// Options is a single or multi select's allowed values, with Labels (same length) as shown.
	Options []string
	Labels  []string
	Format  string

	kind                     fieldKind
	minLen, maxLen           *int
	minimum, maximum         *float64
	minItems, maxItems       *int
	hasDefault, selectSingle bool
}

// FormSchema is a validated flat form schema, fields in sorted key order.
type FormSchema struct {
	Fields []FormField
}

// ParseFormSchema validates raw and returns its fields, or an error naming the first thing the
// grammar refuses.
func ParseFormSchema(raw []byte) (FormSchema, json.RawMessage, error) {
	if len(raw) > MaxFormSchemaBytes {
		return FormSchema{}, nil, fmt.Errorf("form_schema is %d bytes; the limit is %d", len(raw), MaxFormSchemaBytes)
	}
	if !utf8.Valid(raw) {
		return FormSchema{}, nil, errors.New("form_schema is not valid UTF-8")
	}
	var top map[string]any
	dec := json.NewDecoder(bytes.NewReader(raw))
	if err := dec.Decode(&top); err != nil || top == nil {
		return FormSchema{}, nil, errors.New("form_schema must be one JSON object")
	}
	if dec.More() {
		return FormSchema{}, nil, errors.New("form_schema must be one JSON object")
	}
	if err := onlyKeys("form_schema", top, "type", "properties", "required", "additionalProperties", "title", "description"); err != nil {
		return FormSchema{}, nil, err
	}
	if top["type"] != "object" {
		return FormSchema{}, nil, errors.New(`form_schema must have type "object"`)
	}
	if ap, ok := top["additionalProperties"]; ok && ap != false {
		return FormSchema{}, nil, errors.New("form_schema additionalProperties must be absent or false")
	}
	props, ok := top["properties"].(map[string]any)
	if !ok || len(props) == 0 {
		return FormSchema{}, nil, errors.New("form_schema needs at least one property")
	}
	if len(props) > MaxFormProperties {
		return FormSchema{}, nil, fmt.Errorf("form_schema has %d properties; the limit is %d", len(props), MaxFormProperties)
	}
	required := map[string]bool{}
	if rv, ok := top["required"]; ok {
		list, ok := rv.([]any)
		if !ok {
			return FormSchema{}, nil, errors.New("form_schema required must be an array of property names")
		}
		for _, n := range list {
			name, ok := n.(string)
			if !ok {
				return FormSchema{}, nil, errors.New("form_schema required must be an array of property names")
			}
			if _, in := props[name]; !in {
				return FormSchema{}, nil, fmt.Errorf("form_schema requires %q, which is not a property", name)
			}
			required[name] = true
		}
	}
	keys := make([]string, 0, len(props))
	for k := range props {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var fs FormSchema
	for _, k := range keys {
		if len(k) > MaxPropertyKeyBytes || !propertyKey.MatchString(k) {
			return FormSchema{}, nil, fmt.Errorf("property name %q must be 1-%d characters of letters, digits, '_', '.' or '-'", k, MaxPropertyKeyBytes)
		}
		pm, ok := props[k].(map[string]any)
		if !ok {
			return FormSchema{}, nil, fmt.Errorf("property %q must be an object", k)
		}
		f, err := parseField(k, pm)
		if err != nil {
			return FormSchema{}, nil, err
		}
		f.Required = required[k]
		fs.Fields = append(fs.Fields, f)
	}
	canonical, err := json.Marshal(top)
	if err != nil {
		return FormSchema{}, nil, err
	}
	return fs, canonical, nil
}

// ValidateFormSchema validates raw and returns its canonical JSON.
func ValidateFormSchema(raw []byte) (json.RawMessage, error) {
	_, canonical, err := ParseFormSchema(raw)
	return canonical, err
}

func onlyKeys(what string, m map[string]any, allowed ...string) error {
	for k := range m {
		if !slices.Contains(allowed, k) {
			switch k {
			case "$ref", "$defs", "patternProperties", "allOf", "not", "if", "then", "else", "anyOf", "oneOf":
				return fmt.Errorf("%s uses %q, which flat forms do not allow", what, k)
			}
			return fmt.Errorf("%s has %q, which flat forms do not allow", what, k)
		}
	}
	return nil
}

func secretField(key string, m map[string]any) error {
	if f, _ := m["format"].(string); f == "password" || m["writeOnly"] == true || m["x-sensitive"] == true {
		return fmt.Errorf("property %q asks for a secret (format password, writeOnly or x-sensitive); %s", key, secretReplacementTip)
	}
	return nil
}

func intBound(what string, v any) (*int, error) {
	f, ok := v.(float64)
	if !ok || f != math.Trunc(f) || f < 0 || f > MaxFormContentBytes {
		return nil, fmt.Errorf("%s must be a whole number from 0 to %d", what, MaxFormContentBytes)
	}
	n := int(f)
	return &n, nil
}

func numBound(what string, v any) (*float64, error) {
	f, ok := v.(float64)
	if !ok || math.IsNaN(f) || math.IsInf(f, 0) {
		return nil, fmt.Errorf("%s must be a finite number", what)
	}
	return &f, nil
}

func text(what string, m map[string]any, key string) (string, error) {
	v, ok := m[key]
	if !ok {
		return "", nil
	}
	s, ok := v.(string)
	if !ok || !utf8.ValidString(s) || len(s) > MaxElicitMessage {
		return "", fmt.Errorf("%s %s must be text of at most %d bytes", what, key, MaxElicitMessage)
	}
	return s, nil
}

func parseField(key string, m map[string]any) (FormField, error) {
	if err := secretField(key, m); err != nil {
		return FormField{}, err
	}
	what := fmt.Sprintf("property %q", key)
	f := FormField{Key: key}
	typ, _ := m["type"].(string)
	var err error
	if f.Title, err = text(what, m, "title"); err != nil {
		return f, err
	}
	if f.Description, err = text(what, m, "description"); err != nil {
		return f, err
	}
	def, hasDef := m["default"]
	switch typ {
	case "string":
		f.Kind, f.kind = "string", kindString
		if err := onlyKeys(what, m, "type", "title", "description", "default", "minLength", "maxLength", "format", "enum", "enumNames", "oneOf"); err != nil {
			return f, err
		}
		_, hasEnum := m["enum"]
		_, hasOne := m["oneOf"]
		switch {
		case hasEnum && hasOne:
			return f, fmt.Errorf("%s has both enum and oneOf; give one", what)
		case hasEnum:
			list, ok := m["enum"].([]any)
			if !ok {
				return f, fmt.Errorf("%s enum must be an array", what)
			}
			f.Options = []string{}
			for _, o := range list {
				s, ok := o.(string)
				if !ok {
					return f, fmt.Errorf("%s enum must hold only strings", what)
				}
				f.Options = append(f.Options, s)
			}
			f.Labels = slices.Clone(f.Options)
			if names, ok := m["enumNames"]; ok {
				nl, ok := names.([]any)
				if !ok || len(nl) != len(f.Options) {
					return f, fmt.Errorf("%s enumNames must have one name per enum value", what)
				}
				for i, n := range nl {
					s, ok := n.(string)
					if !ok || !utf8.ValidString(s) || len(s) > MaxElicitMessage {
						return f, fmt.Errorf("%s enumNames must be text", what)
					}
					f.Labels[i] = s
				}
			}
		case hasOne:
			f.Options, f.Labels, err = constTitles(what+" oneOf", m["oneOf"])
			if err != nil {
				return f, err
			}
		}
		if _, hasNames := m["enumNames"]; hasNames && !hasEnum {
			return f, fmt.Errorf("%s enumNames needs enum", what)
		}
		if f.Options != nil {
			f.selectSingle = true
			if err := checkOptions(what, f.Options); err != nil {
				return f, err
			}
			for _, k := range []string{"minLength", "maxLength", "format"} {
				if _, ok := m[k]; ok {
					return f, fmt.Errorf("%s is a choice, so it cannot set %s", what, k)
				}
			}
		}
		if v, ok := m["minLength"]; ok {
			if f.minLen, err = intBound(what+" minLength", v); err != nil {
				return f, err
			}
		}
		if v, ok := m["maxLength"]; ok {
			if f.maxLen, err = intBound(what+" maxLength", v); err != nil {
				return f, err
			}
		}
		if f.minLen != nil && f.maxLen != nil && *f.minLen > *f.maxLen {
			return f, fmt.Errorf("%s minLength is greater than maxLength", what)
		}
		if v, ok := m["format"]; ok {
			s, _ := v.(string)
			if !slices.Contains([]string{"email", "uri", "date", "date-time"}, s) {
				return f, fmt.Errorf("%s format must be one of email, uri, date, date-time", what)
			}
			f.Format = s
		}
	case "number", "integer":
		f.Kind, f.kind = typ, kindNumber
		if typ == "integer" {
			f.kind = kindInteger
		}
		if err := onlyKeys(what, m, "type", "title", "description", "default", "minimum", "maximum"); err != nil {
			return f, err
		}
		if v, ok := m["minimum"]; ok {
			if f.minimum, err = numBound(what+" minimum", v); err != nil {
				return f, err
			}
		}
		if v, ok := m["maximum"]; ok {
			if f.maximum, err = numBound(what+" maximum", v); err != nil {
				return f, err
			}
		}
		if f.minimum != nil && f.maximum != nil && *f.minimum > *f.maximum {
			return f, fmt.Errorf("%s minimum is greater than maximum", what)
		}
	case "boolean":
		f.Kind, f.kind = "boolean", kindBoolean
		if err := onlyKeys(what, m, "type", "title", "description", "default"); err != nil {
			return f, err
		}
	case "array":
		f.Kind, f.kind = "array", kindMulti
		if err := onlyKeys(what, m, "type", "title", "description", "default", "items", "minItems", "maxItems"); err != nil {
			return f, err
		}
		items, ok := m["items"].(map[string]any)
		if !ok {
			return f, fmt.Errorf("%s array needs items that are a string enum", what)
		}
		if err := secretField(key, items); err != nil {
			return f, err
		}
		if err := onlyKeys(what+" items", items, "type", "enum", "anyOf"); err != nil {
			return f, err
		}
		if items["type"] != "string" {
			return f, fmt.Errorf(`%s items must have type "string"`, what)
		}
		_, hasEnum := items["enum"]
		_, hasAny := items["anyOf"]
		switch {
		case hasEnum == hasAny:
			return f, fmt.Errorf("%s items must have exactly one of enum or anyOf", what)
		case hasEnum:
			list, ok := items["enum"].([]any)
			if !ok {
				return f, fmt.Errorf("%s items enum must be an array", what)
			}
			f.Options = []string{}
			for _, o := range list {
				s, ok := o.(string)
				if !ok {
					return f, fmt.Errorf("%s items enum must hold only strings", what)
				}
				f.Options = append(f.Options, s)
			}
			f.Labels = slices.Clone(f.Options)
		default:
			if f.Options, f.Labels, err = constTitles(what+" items anyOf", items["anyOf"]); err != nil {
				return f, err
			}
		}
		if err := checkOptions(what, f.Options); err != nil {
			return f, err
		}
		if v, ok := m["minItems"]; ok {
			if f.minItems, err = intBound(what+" minItems", v); err != nil {
				return f, err
			}
		}
		if v, ok := m["maxItems"]; ok {
			if f.maxItems, err = intBound(what+" maxItems", v); err != nil {
				return f, err
			}
		}
		if f.minItems != nil && f.maxItems != nil && *f.minItems > *f.maxItems {
			return f, fmt.Errorf("%s minItems is greater than maxItems", what)
		}
	case "object":
		return f, fmt.Errorf("%s is a nested object, which flat forms do not allow", what)
	default:
		return f, fmt.Errorf("%s has an unsupported type", what)
	}
	if hasDef {
		f.hasDefault = true
		if err := f.check(def); err != nil {
			return f, fmt.Errorf("%s default is invalid: %w", what, err)
		}
		f.Default = def
	}
	return f, nil
}

func constTitles(what string, v any) (values, labels []string, err error) {
	list, ok := v.([]any)
	if !ok {
		return nil, nil, fmt.Errorf("%s must be an array", what)
	}
	for _, e := range list {
		em, ok := e.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf("%s entries must be {const, title} objects", what)
		}
		if err := onlyKeys(what+" entry", em, "const", "title"); err != nil {
			return nil, nil, err
		}
		c, ok1 := em["const"].(string)
		t, ok2 := em["title"].(string)
		if !ok1 || !ok2 || !utf8.ValidString(t) || len(t) > MaxElicitMessage {
			return nil, nil, fmt.Errorf("%s entries must be {const, title} strings", what)
		}
		values, labels = append(values, c), append(labels, t)
	}
	return values, labels, nil
}

func checkOptions(what string, opts []string) error {
	if len(opts) < 1 || len(opts) > MaxEnumOptions {
		return fmt.Errorf("%s must offer 1-%d options", what, MaxEnumOptions)
	}
	seen := map[string]bool{}
	for _, o := range opts {
		if o == "" || !utf8.ValidString(o) || len(o) > MaxFormStringBytes || seen[o] {
			return fmt.Errorf("%s options must be unique, non-empty text", what)
		}
		seen[o] = true
	}
	return nil
}

// check reports why v is not a value of f.
func (f FormField) check(v any) error {
	switch f.kind {
	case kindString:
		s, ok := v.(string)
		if !ok {
			return errors.New("must be text")
		}
		if len(s) > MaxFormStringBytes || !utf8.ValidString(s) {
			return fmt.Errorf("must be valid text of at most %d bytes", MaxFormStringBytes)
		}
		if f.Options != nil {
			if !slices.Contains(f.Options, s) {
				return errors.New("must be one of the offered choices")
			}
			return nil
		}
		n := utf8.RuneCountInString(s)
		if f.minLen != nil && n < *f.minLen {
			return fmt.Errorf("must be at least %d characters", *f.minLen)
		}
		if f.maxLen != nil && n > *f.maxLen {
			return fmt.Errorf("must be at most %d characters", *f.maxLen)
		}
		return checkFormat(f.Format, s)
	case kindNumber, kindInteger:
		n, ok := number(v)
		if !ok {
			return errors.New("must be a number")
		}
		if f.kind == kindInteger && n != math.Trunc(n) {
			return errors.New("must be a whole number")
		}
		if f.minimum != nil && n < *f.minimum {
			return fmt.Errorf("must be at least %v", *f.minimum)
		}
		if f.maximum != nil && n > *f.maximum {
			return fmt.Errorf("must be at most %v", *f.maximum)
		}
	case kindBoolean:
		if _, ok := v.(bool); !ok {
			return errors.New("must be true or false")
		}
	case kindMulti:
		var list []string
		switch l := v.(type) {
		case []string:
			list = l
		case []any:
			for _, e := range l {
				s, ok := e.(string)
				if !ok {
					return errors.New("must be a list of choices")
				}
				list = append(list, s)
			}
		default:
			return errors.New("must be a list of choices")
		}
		seen := map[string]bool{}
		for _, s := range list {
			if !slices.Contains(f.Options, s) || seen[s] {
				return errors.New("must be distinct offered choices")
			}
			seen[s] = true
		}
		if f.minItems != nil && len(list) < *f.minItems {
			return fmt.Errorf("must choose at least %d", *f.minItems)
		}
		if f.maxItems != nil && len(list) > *f.maxItems {
			return fmt.Errorf("must choose at most %d", *f.maxItems)
		}
	}
	return nil
}

// Check reports why v is not an acceptable value for the field, "" when it is. A front end
// uses it to re-prompt one field.
func (f FormField) Check(v any) error { return f.check(v) }

func number(v any) (float64, bool) {
	var n float64
	switch x := v.(type) {
	case float64:
		n = x
	case int:
		n = float64(x)
	case int64:
		n = float64(x)
	case json.Number:
		f, err := x.Float64()
		if err != nil {
			return 0, false
		}
		n = f
	default:
		return 0, false
	}
	return n, !math.IsNaN(n) && !math.IsInf(n, 0)
}

func checkFormat(format, s string) error {
	switch format {
	case "email":
		a, err := mail.ParseAddress(s)
		if err != nil || a.Address != s {
			return errors.New("must be an email address")
		}
	case "uri":
		u, err := url.Parse(s)
		if err != nil || u.Scheme == "" {
			return errors.New("must be a URI with a scheme")
		}
	case "date":
		if _, err := time.Parse("2006-01-02", s); err != nil {
			return errors.New("must be a date like 2026-12-31")
		}
	case "date-time":
		if _, err := time.Parse(time.RFC3339, s); err != nil {
			return errors.New("must be a date-time like 2026-12-31T09:00:00Z")
		}
	}
	return nil
}

// ValidateFormContent checks a submitted answer against a schema: exact types, every required
// field present, no unknown keys, and the bounds.
func ValidateFormContent(schema []byte, content map[string]any) error {
	fs, _, err := ParseFormSchema(schema)
	if err != nil {
		return fmt.Errorf("the stored schema is invalid: %w", err)
	}
	return fs.CheckContent(content)
}

// CheckContent is ValidateFormContent against an already parsed schema.
func (fs FormSchema) CheckContent(content map[string]any) error {
	if content == nil {
		return errors.New("an accepted form needs content")
	}
	b, err := json.Marshal(content)
	if err != nil || len(b) > MaxFormContentBytes {
		return fmt.Errorf("the answer must be JSON of at most %d bytes", MaxFormContentBytes)
	}
	known := map[string]bool{}
	for _, f := range fs.Fields {
		known[f.Key] = true
		v, ok := content[f.Key]
		if !ok {
			if f.Required {
				return fmt.Errorf("%q is required", f.Key)
			}
			continue
		}
		if err := f.check(v); err != nil {
			return fmt.Errorf("%q %w", f.Key, err)
		}
	}
	for k := range content {
		if !known[k] {
			return fmt.Errorf("%q is not a field of this form", k)
		}
	}
	return nil
}

// ValidateElicitationURL accepts only a plain https URL a person can read in full.
func ValidateElicitationURL(raw string) error {
	if raw == "" || len(raw) > MaxElicitURLBytes {
		return fmt.Errorf("url must be 1-%d bytes", MaxElicitURLBytes)
	}
	if !utf8.ValidString(raw) {
		return errors.New("url is not valid UTF-8")
	}
	for _, r := range raw {
		if r <= ' ' || unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r) {
			return errors.New("url has a control, space, or invisible format character")
		}
	}
	u, err := url.Parse(raw)
	if err != nil {
		return errors.New("url does not parse")
	}
	if u.Scheme != "https" {
		return errors.New("url must start with https://")
	}
	if u.User != nil {
		return errors.New("url must not carry a user name or password")
	}
	if u.Hostname() == "" {
		return errors.New("url needs a host")
	}
	return nil
}

// ValidateElicitationID checks the caller's optional correlation id.
func ValidateElicitationID(id string) error {
	if len(id) > MaxElicitIDBytes {
		return fmt.Errorf("elicitation id is longer than %d bytes", MaxElicitIDBytes)
	}
	for i := 0; i < len(id); i++ {
		if id[i] < 0x21 || id[i] > 0x7e {
			return errors.New("elicitation id must be printable ASCII")
		}
	}
	return nil
}

// ValidateElicitMessage checks the prompt text a caller supplies.
func ValidateElicitMessage(m string) error {
	if m == "" || len(m) > MaxElicitMessage || !utf8.ValidString(m) || strings.TrimSpace(m) == "" {
		return fmt.Errorf("message must be non-empty text of at most %d bytes", MaxElicitMessage)
	}
	return nil
}
