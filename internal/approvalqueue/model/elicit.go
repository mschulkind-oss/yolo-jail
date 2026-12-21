package model

import (
	"bytes"
	"encoding/json"
	"net/url"
	"sort"
	"strconv"
)

// elicit.go projects a typed-form or URL elicitation (docs/design/generic-mcp-elicitation.md
// §3.4) into the strings and numbers the page draws. Everything the caller wrote (origin
// label, message, schema titles, descriptions, enum labels, defaults, the URL) passes through
// Visible here; the page never sees the raw schema.

// Kinds and provenances the page has a card for. Anything else is published as Visible text
// and drawn as an unrecognized prompt, never as a host grant.
const (
	KindHostGrant       = "host_grant"
	KindElicitationForm = "elicitation_form"
	KindElicitationURL  = "elicitation_url"

	ProvenanceMCPProxy   = "mcp_proxy"
	ProvenanceJailClient = "jail_client"
)

// Bounds on what a page is asked to draw. A schema the store accepted is far inside them; a
// hand-made or hostile one is cut here, with Truncated set so the card says so.
const (
	maxFieldsShown  = 64
	maxOptionsShown = 64
)

// ElicitationOut is one elicitation prompt, safe to render.
type ElicitationOut struct {
	Kind        string `json:"kind"`
	Provenance  string `json:"provenance"`
	OriginLabel string `json:"origin_label"`
	Message     string `json:"message"`
	ElicitID    string `json:"elicit_id,omitempty"`
	// Form is set for a form prompt whose schema parsed; FormError says why it did not.
	Form      *FormOut `json:"form,omitempty"`
	FormError string   `json:"form_error,omitempty"`
	// URL and URLOrigin are set for a URL prompt. URLOrigin is empty when the URL did not
	// parse as https with a host, and the card then shows the URL as unverified.
	URL       string `json:"url,omitempty"`
	URLOrigin string `json:"url_origin,omitempty"`
	// Result is the action a decided prompt ended with ("accept", "decline", "cancel").
	Result string `json:"result,omitempty"`
}

// FormOut is a form schema reduced to what a disabled preview needs.
type FormOut struct {
	Title       string     `json:"title,omitempty"`
	Description string     `json:"description,omitempty"`
	Fields      []FieldOut `json:"fields"`
	Truncated   bool       `json:"truncated,omitempty"`
}

// FieldOut is one form property. Type is one of "string", "number", "integer", "boolean",
// "multiselect", or "unsupported" (shown as text, never as a typed control).
type FieldOut struct {
	Key         string      `json:"key"`
	Type        string      `json:"type"`
	Title       string      `json:"title,omitempty"`
	Description string      `json:"description,omitempty"`
	Required    bool        `json:"required"`
	Format      string      `json:"format,omitempty"`
	Default     string      `json:"default,omitempty"`
	DefaultBool bool        `json:"default_bool,omitempty"`
	Min         string      `json:"min,omitempty"`
	Max         string      `json:"max,omitempty"`
	Options     []OptionOut `json:"options,omitempty"`
	Truncated   bool        `json:"truncated,omitempty"`
	// Selected is the multiselect default: option values pre-ticked.
	Selected []string `json:"selected,omitempty"`
}

// OptionOut is one enum choice.
type OptionOut struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

func isElicitationKind(kind string) bool { return kind != "" && kind != KindHostGrant }

func elicitationOut(r RequestView) *ElicitationOut {
	if !isElicitationKind(r.Kind) {
		return nil
	}
	e := &ElicitationOut{
		Kind: Visible(r.Kind), Provenance: Visible(r.Provenance), OriginLabel: Visible(r.OriginLabel),
		Message: Visible(r.ElicitMessage), ElicitID: Visible(r.ElicitID),
	}
	if r.ElicitResult != nil {
		e.Result = Visible(r.ElicitResult.Action)
	}
	switch r.Kind {
	case KindElicitationForm:
		e.Form, e.FormError = formOut(r.FormSchema)
	case KindElicitationURL:
		e.URL = Visible(r.ElicitURL)
		e.URLOrigin = urlOrigin(r.ElicitURL)
	}
	return e
}

// urlOrigin is "https://host[:port]" for an https URL with a host and no userinfo, else "".
func urlOrigin(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Hostname() == "" {
		return ""
	}
	return Visible("https://" + u.Host)
}

type rawField struct {
	Type        string          `json:"type"`
	Title       string          `json:"title"`
	Description string          `json:"description"`
	Format      string          `json:"format"`
	Default     json.RawMessage `json:"default"`
	Minimum     *json.Number    `json:"minimum"`
	Maximum     *json.Number    `json:"maximum"`
	MinLength   *json.Number    `json:"minLength"`
	MaxLength   *json.Number    `json:"maxLength"`
	MinItems    *json.Number    `json:"minItems"`
	MaxItems    *json.Number    `json:"maxItems"`
	Enum        []string        `json:"enum"`
	EnumNames   []string        `json:"enumNames"`
	OneOf       []rawConstTitle `json:"oneOf"`
	Items       *rawItems       `json:"items"`
}

type rawConstTitle struct {
	Const string `json:"const"`
	Title string `json:"title"`
}

type rawItems struct {
	Enum  []string        `json:"enum"`
	AnyOf []rawConstTitle `json:"anyOf"`
}

func formOut(schema json.RawMessage) (*FormOut, string) {
	if len(bytes.TrimSpace(schema)) == 0 {
		return nil, "yolo sent no form schema for this prompt"
	}
	var top struct {
		Title       string                     `json:"title"`
		Description string                     `json:"description"`
		Required    []string                   `json:"required"`
		Properties  map[string]json.RawMessage `json:"properties"`
	}
	if err := json.Unmarshal(schema, &top); err != nil {
		return nil, "the form schema could not be read: " + Visible(err.Error())
	}
	f := &FormOut{Title: Visible(top.Title), Description: Visible(top.Description), Fields: []FieldOut{}}
	required := map[string]bool{}
	for _, k := range top.Required {
		required[k] = true
	}
	keys := make([]string, 0, len(top.Properties))
	for k := range top.Properties {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if len(f.Fields) >= maxFieldsShown {
			f.Truncated = true
			break
		}
		f.Fields = append(f.Fields, fieldOut(k, top.Properties[k], required[k]))
	}
	return f, ""
}

func number(n *json.Number) string {
	if n == nil {
		return ""
	}
	return Visible(n.String())
}

func fieldOut(key string, raw json.RawMessage, required bool) FieldOut {
	out := FieldOut{Key: Visible(key), Type: "unsupported", Required: required}
	var f rawField
	if err := json.Unmarshal(raw, &f); err != nil {
		return out
	}
	out.Title, out.Description, out.Format = Visible(f.Title), Visible(f.Description), Visible(f.Format)
	switch f.Type {
	case "string":
		out.Type = "string"
		out.Options = options(f.Enum, f.EnumNames, f.OneOf, &out)
		out.Default = scalarDefault(f.Default)
		out.Min, out.Max = number(f.MinLength), number(f.MaxLength)
	case "number", "integer":
		out.Type = f.Type
		out.Default = scalarDefault(f.Default)
		out.Min, out.Max = number(f.Minimum), number(f.Maximum)
	case "boolean":
		out.Type = "boolean"
		var b bool
		if json.Unmarshal(f.Default, &b) == nil {
			out.DefaultBool = b
		}
	case "array":
		if f.Items == nil {
			return out
		}
		out.Type = "multiselect"
		out.Options = options(f.Items.Enum, nil, f.Items.AnyOf, &out)
		var sel []string
		if json.Unmarshal(f.Default, &sel) == nil {
			out.Selected = visAll(sel)
		}
		out.Min, out.Max = number(f.MinItems), number(f.MaxItems)
	}
	return out
}

// scalarDefault renders a JSON string or number default as text; any other default is dropped.
func scalarDefault(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return Visible(s)
	}
	var n json.Number
	if d := json.NewDecoder(bytes.NewReader(raw)); len(raw) > 0 && d.Decode(&n) == nil {
		if _, err := strconv.ParseFloat(n.String(), 64); err == nil {
			return Visible(n.String())
		}
	}
	return ""
}

// options builds the choice list from enum (with optional parallel enumNames) or from
// const/title entries, cut at maxOptionsShown.
func options(enum, names []string, titled []rawConstTitle, out *FieldOut) []OptionOut {
	var opts []OptionOut
	if len(titled) > 0 {
		for _, t := range titled {
			opts = append(opts, OptionOut{Value: Visible(t.Const), Label: Visible(t.Title)})
		}
	} else {
		for i, v := range enum {
			label := v
			if len(names) == len(enum) {
				label = names[i]
			}
			opts = append(opts, OptionOut{Value: Visible(v), Label: Visible(label)})
		}
	}
	if len(opts) > maxOptionsShown {
		opts = opts[:maxOptionsShown]
		out.Truncated = true
	}
	return opts
}
