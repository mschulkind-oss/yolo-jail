package configdoc

import (
	"fmt"
	"math"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
	"github.com/mschulkind-oss/yolo-jail/internal/tomlx"
)

// canonValue renders a decoded TOML value so a plain map and an ordered map holding the same
// data compare equal: keys sorted, every scalar tagged with its Go type, NaN spelled out
// (reflect.DeepEqual never equates two NaNs).
func canonValue(v any) string {
	switch x := v.(type) {
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var b strings.Builder
		b.WriteString("{")
		for _, k := range keys {
			fmt.Fprintf(&b, "%q:%s,", k, canonValue(x[k]))
		}
		return b.String() + "}"
	case *jsonx.OrderedMap:
		plain := make(map[string]any, x.Len())
		for _, k := range x.Keys() {
			val, _ := x.Get(k)
			plain[k] = val
		}
		return canonValue(plain)
	case []any:
		var b strings.Builder
		b.WriteString("[")
		for _, e := range x {
			b.WriteString(canonValue(e))
			b.WriteString(",")
		}
		return b.String() + "]"
	case float64:
		if math.IsNaN(x) {
			return "float64:NaN"
		}
	}
	// The plain decoder types an array of tables as []map[string]any; the ordered one as []any.
	if rv := reflect.ValueOf(v); rv.Kind() == reflect.Slice {
		elems := make([]any, rv.Len())
		for i := range elems {
			elems[i] = rv.Index(i).Interface()
		}
		return canonValue(elems)
	}
	return fmt.Sprintf("%T:%v", v, v)
}

// FuzzTOMLParse asserts the two TOML decoders agree on whether bytes parse and on what they
// decode to, and that every span the TOML index records lies inside the document with
// Start <= End (the spans drive in-place edits, so an outside span is a write out of range).
func FuzzTOMLParse(f *testing.F) {
	for _, s := range []string{
		``, "a = 1\n", "[t]\nk = \"v\"\n", "[[a]]\nx = 1\n[[a]]\nx = 2\n",
		"a.b.c = [1, 2, {x = 3}]\n", "[t]\n[t.u]\nk = 'x' # c\n", "a = 1__0\n",
		"[a]\nb = 1\n[a]\n", "k = nan\n", "d = 1979-05-27T07:32:00Z\n", "s = \"\"\"\nx\"\"\"\n",
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		plain, perr := tomlx.Decode(data)
		ordered, oerr := tomlx.DecodeOrdered(data)
		if (perr == nil) != (oerr == nil) {
			t.Fatalf("Decode err=%v, DecodeOrdered err=%v on %q", perr, oerr, data)
		}
		if perr != nil {
			return
		}
		if a, b := canonValue(plain), canonValue(ordered); a != b {
			t.Fatalf("decoders disagree on %q:\n%s\n%s", data, a, b)
		}
		doc, err := Parse(data, TOML)
		if err != nil {
			return // a value the config layer refuses, or an unindexable shape
		}
		ix := doc.Index
		for name, spans := range map[string]map[string]Span{
			"values": ix.values, "members": ix.members, "tables": ix.tables, "items": ix.items,
		} {
			for key, sp := range spans {
				if sp.Start < 0 || sp.Start > sp.End || sp.End > len(data) {
					t.Fatalf("%s span %q = %+v outside [0,%d] on %q", name, key, sp, len(data), data)
				}
			}
		}
		for _, sp := range ix.Comments() {
			if sp.Start < 0 || sp.Start > sp.End || sp.End > len(data) {
				t.Fatalf("comment span %+v outside [0,%d] on %q", sp, len(data), data)
			}
		}
	})
}
