package config

import (
	"strconv"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
)

// pyReprValue renders a config value for a message in the config file's own
// syntax (the name is historical): true and false, null, double-quoted strings and
// bracketed lists. It is used where x may be non-string (journal, kvm,
// gpu.enabled, ephemeral_storage, an env var name that failed the type check).
func pyReprValue(v any) string {
	switch t := v.(type) {
	case nil:
		return "null"
	case bool:
		if t {
			return "true"
		}
		return "false"
	case string:
		return quoteValue(t)
	case float64:
		return jsonx.FormatFloatRepr(t)
	case []any:
		parts := make([]string, len(t))
		for i, e := range t {
			parts[i] = pyReprValue(e)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case *jsonx.OrderedMap:
		var parts []string
		for _, k := range t.Keys() {
			val, _ := t.Get(k)
			parts = append(parts, quoteValue(k)+": "+pyReprValue(val))
		}
		return "{" + strings.Join(parts, ", ") + "}"
	default:
		if lit, ok := jsonx.AsIntLiteral(v); ok {
			return lit
		}
		return "null"
	}
}

// quoteValue writes a string as the reader would have written it in the config
// file: in double quotes.
func quoteValue(s string) string {
	return strconv.Quote(s)
}
