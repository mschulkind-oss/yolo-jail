// Package jsonx is a canonical JSON encoder/decoder byte-compatible with
// Python's json module for the forms yolo-jail relies on:
//
//   - DumpsSnapshot: json.dumps(obj, indent=2, sort_keys=True,
//     ensure_ascii=True) — the config-snapshot format. A single byte of drift
//     here fires a spurious config-approval prompt on every Python<->Go switch
//     (the most user-visible regression the port can cause), so it is pinned
//     by a large cross-language corpus.
//   - DumpsCompact: json.dumps(obj) with Python's DEFAULT separators
//     (", " and ": ") — used for YOLO_EXTRA_PACKAGES / YOLO_JAIL_DAEMONS env
//     values that feed --impure nix eval and the entrypoint.
//   - Order-preserving Decode: Python dicts are insertion-ordered; Go maps are
//     not. Decoding into an OrderedMap preserves key order so re-encoding
//     round-trips byte-identically.
//
// Go's encoding/json differs from Python in ways that matter here: it HTML-
// escapes <, >, & by default; it emits "\u00XX" lowercase-hex where Python
// uses the same but there are float-repr and separator differences. This
// package implements the encoder directly to match Python exactly.
//
// Source of truth: Python's json.dumps observed behavior.
package jsonx

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

// OrderedMap is an insertion-ordered string-keyed map, the Go analog of a
// Python dict. Decode produces these so re-encoding preserves key order.
type OrderedMap struct {
	keys   []string
	values map[string]any
}

// NewOrderedMap returns an empty OrderedMap.
func NewOrderedMap() *OrderedMap {
	return &OrderedMap{values: map[string]any{}}
}

// Set inserts or updates key. A new key is appended to the order; updating an
// existing key keeps its position (Python dict semantics).
func (m *OrderedMap) Set(key string, value any) {
	if _, ok := m.values[key]; !ok {
		m.keys = append(m.keys, key)
	}
	m.values[key] = value
}

// Get returns the value for key and whether it is present.
func (m *OrderedMap) Get(key string) (any, bool) {
	v, ok := m.values[key]
	return v, ok
}

// Delete removes key if present, preserving the order of the remaining keys.
// A missing key is a no-op. Mirrors Python's dict.pop(key, None) as used by the
// MCP-server reconcile logic (drop-stale-then-update).
func (m *OrderedMap) Delete(key string) {
	if _, ok := m.values[key]; !ok {
		return
	}
	delete(m.values, key)
	for i, k := range m.keys {
		if k == key {
			m.keys = append(m.keys[:i], m.keys[i+1:]...)
			break
		}
	}
}

// Keys returns the keys in insertion order (do not mutate). It is the map's own slice, and
// Delete shifts it in place, so a loop that deletes while it ranges must range over a copy
// (slices.Clone) or it steps over every other key.
func (m *OrderedMap) Keys() []string { return m.keys }

// Len returns the number of entries.
func (m *OrderedMap) Len() int { return len(m.keys) }

// encoder holds the mode flags for one Dumps call.
type encoder struct {
	sb       strings.Builder
	sortKeys bool
	indent   int    // >0 => pretty; 0 => compact
	itemSep  string // between items
	keySep   string // between key and value
}

// DumpsSnapshot renders v as json.dumps(v, indent=2, sort_keys=True,
// ensure_ascii=True). No trailing newline (Python's json.dumps adds none).
func DumpsSnapshot(v any) (string, error) {
	e := &encoder{sortKeys: true, indent: 2, itemSep: ",", keySep: ": "}
	if err := e.encode(v, 0); err != nil {
		return "", err
	}
	return e.sb.String(), nil
}

// DumpsCompact renders v as json.dumps(v) with Python's default separators
// (", " between items, ": " between key and value), sort_keys=False,
// ensure_ascii=True.
func DumpsCompact(v any) (string, error) {
	e := &encoder{sortKeys: false, indent: 0, itemSep: ", ", keySep: ": "}
	if err := e.encode(v, 0); err != nil {
		return "", err
	}
	return e.sb.String(), nil
}

// MarshalJSON implements json.Marshaler so encoding/json preserves OrderedMap keys and insertion
// order instead of serializing an empty object for its unexported fields.
func (m *OrderedMap) MarshalJSON() ([]byte, error) {
	if m == nil {
		return []byte("null"), nil
	}
	e := &encoder{sortKeys: false, indent: 0, itemSep: ",", keySep: ":"}
	if err := e.encode(m, 0); err != nil {
		return nil, err
	}
	return []byte(e.sb.String()), nil
}

// MustDumpsCompact is DumpsCompact for a value built in code from types jsonx encodes —
// the env wires a launch hands a jail — where an encode error is a programming error
// with no caller able to act on it. It panics rather than return "": an empty wire
// value reads in the jail as "nothing configured", which is a silent failure.
func MustDumpsCompact(v any) string {
	s, err := DumpsCompact(v)
	if err != nil {
		panic("jsonx.MustDumpsCompact: " + err.Error())
	}
	return s
}

// DumpsIndent renders v as json.dumps(v, indent=n) — pretty-printed but
// WITHOUT sort_keys (insertion order preserved), ensure_ascii=True. This is the
// form src/oauth_broker.py:_write_tokens uses (indent=2, no sort_keys), where
// key order must follow the oauth object's insertion order, not sorted order.
func DumpsIndent(v any, n int) (string, error) {
	e := &encoder{sortKeys: false, indent: n, itemSep: ",", keySep: ": "}
	if err := e.encode(v, 0); err != nil {
		return "", err
	}
	return e.sb.String(), nil
}

// IntValue constructs a JSON integer value (re-encodes with no ".0", matching
// Python's int). Use this to inject computed integers (timestamps, expires_in)
// into an OrderedMap so they serialize like Python ints, not floats.
func IntValue(n int64) any {
	return jsonInt(strconv.FormatInt(n, 10))
}

// IntLiteral wraps an arbitrary-precision decimal integer literal (e.g. from a
// big hex conversion) as a JSON integer value that re-encodes verbatim —
// matching Python's arbitrary-precision int. The literal must be a valid
// integer string (optional leading '-', then digits); returns (nil,false)
// otherwise.
func IntLiteral(decimal string) (any, bool) {
	if !looksNumeric(decimal) {
		return nil, false
	}
	return jsonInt(decimal), true
}

// IsInt reports whether v is a decoded JSON integer (a Python int) — an integer
// literal preserved by Decode. A Python bool decodes to Go bool, NOT jsonInt,
// so IsInt is false for bools; callers mirroring Python's "bool is a subclass
// of int" semantics test bool explicitly.
func IsInt(v any) bool {
	_, ok := v.(jsonInt)
	return ok
}

// AsInt returns the int64 value of a decoded JSON integer and true, or
// (0, false) when v is not an integer literal or does not fit in int64.
func AsInt(v any) (int64, bool) {
	ji, ok := v.(jsonInt)
	if !ok {
		return 0, false
	}
	n, err := strconv.ParseInt(string(ji), 10, 64)
	if err != nil {
		return 0, false
	}
	return n, true
}

// AsIntLiteral returns the verbatim decimal string of a decoded JSON integer
// (Python's arbitrary-precision int repr) and true, or ("", false) when v is
// not an integer literal. Use this to render {x!r} for integer config values
// that may exceed int64 (e.g. a hex literal from JSON5).
func AsIntLiteral(v any) (string, bool) {
	ji, ok := v.(jsonInt)
	if !ok {
		return "", false
	}
	return string(ji), true
}

// FormatFloatRepr renders f as Python's repr(float) — the shortest
// round-tripping decimal, matching json.dumps's float rendering. Exported so
// internal/config can reproduce Python's {x!r} for non-string config values
// (validation error strings embed them).
func FormatFloatRepr(f float64) string { return formatFloat(f) }

func (e *encoder) newlineIndent(depth int) {
	if e.indent == 0 {
		return
	}
	e.sb.WriteByte('\n')
	e.sb.WriteString(strings.Repeat(" ", e.indent*depth))
}

func (e *encoder) encode(v any, depth int) error {
	switch t := v.(type) {
	case nil:
		e.sb.WriteString("null")
	case bool:
		if t {
			e.sb.WriteString("true")
		} else {
			e.sb.WriteString("false")
		}
	case string:
		e.encodeString(t)
	case int:
		e.sb.WriteString(strconv.Itoa(t))
	case int64:
		e.sb.WriteString(strconv.FormatInt(t, 10))
	case float64:
		e.sb.WriteString(formatFloat(t))
	case jsonInt:
		e.sb.WriteString(string(t))
	case []any:
		return e.encodeArray(t, depth)
	case []string:
		arr := make([]any, len(t))
		for i, s := range t {
			arr[i] = s
		}
		return e.encodeArray(arr, depth)
	case *OrderedMap:
		return e.encodeOrderedMap(t, depth)
	case map[string]any:
		// Unordered map: Python would preserve insertion order, but a Go map
		// has none. sort_keys=True makes this deterministic; sort_keys=False
		// on a plain map is inherently unordered, so we sort as the only
		// stable choice (callers needing order use OrderedMap).
		return e.encodeStringMap(t, depth, true)
	default:
		return fmt.Errorf("jsonx: unsupported type %T", v)
	}
	return nil
}

// encodeArray, encodeOrderedMap, encodeStringMap and emitObject return the first
// error a nested value raises, prefixed with where it sits (`[1]`, `.devices`).
// Dropping it would leave the container's punctuation around a value that was
// never written — `{"devices": }` — behind a nil error; the public Dumps*
// functions discard the builder on any error, so a caller never sees partial output.
func (e *encoder) encodeArray(arr []any, depth int) error {
	if len(arr) == 0 {
		e.sb.WriteString("[]")
		return nil
	}
	e.sb.WriteByte('[')
	for i, item := range arr {
		if i > 0 {
			e.sb.WriteString(e.itemSep)
		}
		e.newlineIndent(depth + 1)
		if err := e.encode(item, depth+1); err != nil {
			return nestedErr(fmt.Sprintf("[%d]", i), err)
		}
	}
	e.newlineIndent(depth)
	e.sb.WriteByte(']')
	return nil
}

func (e *encoder) encodeOrderedMap(m *OrderedMap, depth int) error {
	keys := m.keys
	if e.sortKeys {
		keys = append([]string(nil), m.keys...)
		sort.Strings(keys)
	}
	return e.emitObject(keys, func(k string) any { return m.values[k] }, depth)
}

func (e *encoder) encodeStringMap(m map[string]any, depth int, forceSort bool) error {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	if e.sortKeys || forceSort {
		sort.Strings(keys)
	}
	return e.emitObject(keys, func(k string) any { return m[k] }, depth)
}

func (e *encoder) emitObject(keys []string, get func(string) any, depth int) error {
	if len(keys) == 0 {
		e.sb.WriteString("{}")
		return nil
	}
	e.sb.WriteByte('{')
	for i, k := range keys {
		if i > 0 {
			e.sb.WriteString(e.itemSep)
		}
		e.newlineIndent(depth + 1)
		e.encodeString(k)
		e.sb.WriteString(e.keySep)
		if err := e.encode(get(k), depth+1); err != nil {
			return nestedErr("."+k, err)
		}
	}
	e.newlineIndent(depth)
	e.sb.WriteByte('}')
	return nil
}

// pathError is an encode error carrying the path from the root to the value
// that failed, built innermost-first as the error unwinds.
type pathError struct {
	path string
	err  error
}

func (p *pathError) Error() string { return fmt.Sprintf("%v (at %s)", p.err, p.path) }
func (p *pathError) Unwrap() error { return p.err }

func nestedErr(step string, err error) error {
	if pe, ok := err.(*pathError); ok {
		return &pathError{path: step + pe.path, err: pe.err}
	}
	return &pathError{path: step, err: err}
}

// encodeString writes s as a Python json.dumps string literal with
// ensure_ascii=True: ASCII control and non-ASCII code points become \uXXXX
// (lowercase hex), with the short escapes Python uses for the common ones.
// Notably Python does NOT escape <, >, & (unlike Go's default encoder).
func (e *encoder) encodeString(s string) {
	e.sb.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			e.sb.WriteString(`\"`)
		case '\\':
			e.sb.WriteString(`\\`)
		case '\n':
			e.sb.WriteString(`\n`)
		case '\r':
			e.sb.WriteString(`\r`)
		case '\t':
			e.sb.WriteString(`\t`)
		case '\b':
			e.sb.WriteString(`\b`)
		case '\f':
			e.sb.WriteString(`\f`)
		default:
			switch {
			case r < 0x20:
				fmt.Fprintf(&e.sb, `\u%04x`, r)
			case r < 0x7f:
				e.sb.WriteRune(r)
			case r <= 0xffff:
				fmt.Fprintf(&e.sb, `\u%04x`, r)
			default:
				// Python emits a UTF-16 surrogate pair for astral code points.
				r1, r2 := utf16Surrogates(r)
				fmt.Fprintf(&e.sb, `\u%04x\u%04x`, r1, r2)
			}
		}
	}
	e.sb.WriteByte('"')
}

// jsonInt is a raw integer literal preserved through decode so a value that
// was an int in the source re-encodes as an int (no ".0"). Python distinguishes
// int from float; Go's default JSON decode collapses both to float64.
type jsonInt string

// formatFloat matches Python's repr(float) as embedded in json.dumps —
// json.encoder uses float.__repr__. Python's repr yields the shortest
// round-tripping decimal and chooses fixed vs exponential notation by the
// decimal point position: exponential iff decpt <= -4 || decpt > 16
// (CPython pystrtod.c format_float_short, 'r' mode). Go's strconv 'g' format
// uses a different threshold (exp at decpt > 21) and drops the trailing ".0",
// so we can't use it directly — this is the int-vs-float repr hazard the port
// plan calls out.
func formatFloat(f float64) string {
	if math.IsInf(f, 1) {
		return "Infinity"
	}
	if math.IsInf(f, -1) {
		return "-Infinity"
	}
	if math.IsNaN(f) {
		return "NaN"
	}

	// Shortest round-tripping decimal in canonical exponential form:
	// "[-]D[.DDDD]e±DD". Parse out the significant digits and decimal exponent.
	neg := math.Signbit(f)
	s := strconv.FormatFloat(math.Abs(f), 'e', -1, 64)
	ei := strings.IndexByte(s, 'e')
	mant := s[:ei]
	expVal, _ := strconv.Atoi(s[ei+1:])
	digits := strings.Replace(mant, ".", "", 1) // all significant digits
	// decpt = number of digits to the left of the decimal point in fixed form.
	// value = digits[0].digits[1:] × 10^expVal, so decpt = expVal + 1.
	decpt := expVal + 1

	var out string
	if decpt <= -4 || decpt > 16 {
		out = formatExp(digits, decpt)
	} else {
		out = formatFixed(digits, decpt)
	}
	if neg {
		out = "-" + out
	}
	return out
}

// formatExp renders digits with decimal exponent decpt in Python repr exp form:
// mantissa (D or D.DDD) + "e" + sign + ≥2-digit exponent, where the printed
// exponent is decpt-1.
func formatExp(digits string, decpt int) string {
	var mant string
	if len(digits) == 1 {
		mant = digits
	} else {
		mant = digits[:1] + "." + digits[1:]
	}
	exp := decpt - 1
	sign := "+"
	if exp < 0 {
		sign = "-"
		exp = -exp
	}
	es := strconv.Itoa(exp)
	if len(es) < 2 {
		es = "0" + es
	}
	return mant + "e" + sign + es
}

// formatFixed renders digits with decimal exponent decpt in Python repr fixed
// form, always including a decimal point (integral floats show ".0").
func formatFixed(digits string, decpt int) string {
	switch {
	case decpt <= 0:
		return "0." + strings.Repeat("0", -decpt) + digits
	case decpt >= len(digits):
		return digits + strings.Repeat("0", decpt-len(digits)) + ".0"
	default:
		return digits[:decpt] + "." + digits[decpt:]
	}
}

func utf16Surrogates(r rune) (rune, rune) {
	r -= 0x10000
	hi := 0xd800 + (r >> 10)
	lo := 0xdc00 + (r & 0x3ff)
	return hi, lo
}
