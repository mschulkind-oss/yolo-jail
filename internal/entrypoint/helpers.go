package entrypoint

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
)

// sha256Hex returns the hex sha256 of s (for history isolation keying).
func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// truthy — Python-style bool(v) for decoded JSON values — lived here until the credential
// harvest was deleted (pack-code-separation.md §5) took its last caller in this package. Two
// independent copies survive where they are still used, in internal/config and
// internal/storage; this one is not a shared helper anyone is missing.

// writeExecutable writes content to path (truncate-in-place via WriteInPlace
// to preserve inodes for bind-mounted files, per docs/reference/agent-briefings.md)
// then sets mode 0o755 explicitly. Used by shims and mcp_wrappers; other
// generators that emit executable scripts already chmod to 0o755 directly, so
// every generated executable now agrees on one mode.
func writeExecutable(path, content string) error {
	return writeExecutableIfChanged(path, content)
}

// writeExecutableIfChanged is writeExecutable that leaves an already-correct file (regular,
// 0o755, same bytes) untouched, so an unchanged boot performs zero writes.
func writeExecutableIfChanged(path, content string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	_, err := WriteInPlaceIfChanged(path, []byte(content), 0o755)
	return err
}

// writeInPlaceString writes content with mode 0o644, truncate-in-place. For
// non-executable config files that need no chmod, so the file keeps the mode it
// had (0o644 on first create).
func writeInPlaceString(path, content string) error {
	_, err := WriteInPlaceContentIfChanged(path, []byte(content), 0o644)
	return err
}

// pyStr renders a decoded JSON scalar as a string: bool -> "True"/"False",
// int -> decimal, float -> repr, str -> as-is. jsonx.Decode yields bool,
// string, jsonInt (via IntLiteral wrapper) or float64 for numbers; we render
// each accordingly.
func pyStr(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case bool:
		if t {
			return "True"
		}
		return "False"
	case float64:
		// Reuse jsonx's float formatting via DumpsCompact of the float.
		s, _ := jsonx.DumpsCompact(t)
		return s
	default:
		// jsonInt and any other numeric literal re-encode as their integer text.
		s, _ := jsonx.DumpsCompact(t)
		return s
	}
}

// writeBytesMode writes bytes truncate-in-place then forces mode.
func writeBytesMode(path string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	_, err := WriteInPlaceIfChanged(path, data, mode)
	return err
}

func pathExists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// stringValue returns the string value at key in m, and whether it is present
// AND a string.
func stringValue(m *jsonx.OrderedMap, key string) (string, bool) {
	v, ok := m.Get(key)
	if !ok {
		return "", false
	}
	s, isStr := v.(string)
	return s, isStr
}

// stringList returns the list at key as []string, dropping non-string elements.
// A missing key or non-list value yields nil or []` when
// callers treat absent as empty).
func stringList(m *jsonx.OrderedMap, key string) []string {
	v, ok := m.Get(key)
	if !ok {
		return nil
	}
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	var out []string
	for _, e := range arr {
		if s, isStr := e.(string); isStr {
			out = append(out, s)
		}
	}
	return out
}
