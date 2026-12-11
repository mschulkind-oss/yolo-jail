package configmigrate

import (
	"fmt"
	"strings"

	"github.com/mschulkind-oss/yolo-jail/internal/configdoc"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
)

// comment is one comment of an old file: where it starts, and its lines as TOML comments.
type comment struct {
	start int
	lines []string
}

// oldComments is every comment of a JSONC document in document order, each converted to `#`
// lines. Changing the delimiter is format conversion; no comment is read as belonging to a key
// (config-migration.md §4 item 3).
func oldComments(doc *configdoc.Document) []comment {
	var out []comment
	for _, span := range doc.Index.Comments() {
		text := string(doc.Bytes[span.Start:span.End])
		var lines []string
		switch {
		case strings.HasPrefix(text, "//"):
			lines = []string{tomlCommentLine(strings.TrimPrefix(text, "//"))}
		case strings.HasPrefix(text, "/*"):
			body := strings.TrimSuffix(strings.TrimPrefix(text, "/*"), "*/")
			raw := strings.Split(body, "\n")
			// A block whose every continuation line opens with `*` uses the star as part of
			// its delimiter, which `#` replaces.
			starred := len(raw) > 1
			for _, line := range raw[1:] {
				trimmed := strings.TrimSpace(line)
				if trimmed != "" && !strings.HasPrefix(trimmed, "*") {
					starred = false
				}
			}
			for i, line := range raw {
				line = strings.TrimLeft(strings.TrimRight(line, "\r"), " \t")
				if starred && i > 0 {
					line = strings.TrimPrefix(line, "*")
				}
				if strings.TrimSpace(line) == "" && (len(lines) == 0) {
					continue
				}
				lines = append(lines, tomlCommentLine(line))
			}
			for len(lines) > 0 && lines[len(lines)-1] == "#" {
				lines = lines[:len(lines)-1]
			}
			if len(lines) == 0 {
				lines = []string{"#"}
			}
		default:
			lines = []string{tomlCommentLine(text)}
		}
		out = append(out, comment{start: span.Start, lines: lines})
	}
	return out
}

func tomlCommentLine(text string) string {
	text = strings.TrimRight(text, " \t\r")
	if text == "" {
		return "#"
	}
	if strings.HasPrefix(text, " ") {
		return "#" + text
	}
	return "# " + text
}

// rootObjectOpen returns the byte offset of the root `{` in a JSONC document, or -1 when none.
func rootObjectOpen(doc *configdoc.Document) int {
	if doc == nil {
		return -1
	}
	comments := doc.Index.Comments()
	ci := 0
	for i := 0; i < len(doc.Bytes); {
		for ci < len(comments) && comments[ci].End <= i {
			ci++
		}
		if ci < len(comments) && comments[ci].Start <= i && i < comments[ci].End {
			i = comments[ci].End
			continue
		}
		if doc.Bytes[i] == '{' {
			return i
		}
		i++
	}
	return -1
}

type slotKind uint8

const (
	slotHeader slotKind = iota
	slotScalar
	slotTableEnd
	slotFileHeader
	slotFileEnd
)

type slotKey struct {
	kind slotKind
	path string
}

type anchorItem struct {
	key  slotKey
	span configdoc.Span
}

type tableSpan struct {
	endKey slotKey
	span   configdoc.Span
}

// emitter writes a TOML document from new values, placing each old comment before the emitted item
// that followed it in the old document, so section comments stay with their tables even when
// top-level scalars and tables are reordered
// (docs/design/config-migration.md#4-what-yolo-config-migrate-does, "Keeps comments, in order").
type emitter struct {
	out      strings.Builder
	assigned map[slotKey][]comment
}

func (e *emitter) writeComments(key slotKey) {
	for _, c := range e.assigned[key] {
		for _, line := range c.lines {
			e.out.WriteString(line)
			e.out.WriteByte('\n')
		}
	}
}

// encodeTOML writes values as TOML with the comments of the old document. anchor gives the old
// byte span a new path came from, false when none. rootOpen is the byte offset of the root `{`
// in the old document (-1 when unknown), so file-header comments stay at the top of the file.
func encodeTOML(values *jsonx.OrderedMap, comments []comment, rootOpen int, anchor func([]string) (configdoc.Span, bool)) ([]byte, error) {
	var items []anchorItem
	var tables []tableSpan
	collectAnchors(values, nil, anchor, &items, &tables)
	assigned := assignComments(comments, rootOpen, items, tables)
	e := &emitter{assigned: assigned}
	e.writeComments(slotKey{kind: slotFileHeader})
	if err := e.table(values, nil); err != nil {
		return nil, err
	}
	e.writeComments(slotKey{kind: slotFileEnd})
	return []byte(e.out.String()), nil
}

func collectAnchors(t *jsonx.OrderedMap, path []string, anchor func([]string) (configdoc.Span, bool), items *[]anchorItem, tables *[]tableSpan) {
	if len(path) > 0 {
		pkey := strings.Join(path, "\x00")
		own, hasOwn := anchor(path)
		if hasOwn {
			*tables = append(*tables, tableSpan{endKey: slotKey{kind: slotTableEnd, path: pkey}, span: own})
		}
		if hasScalar(t) {
			if hasOwn {
				*items = append(*items, anchorItem{key: slotKey{kind: slotHeader, path: pkey}, span: own})
			} else if sp, ok := tableSpanAnchor(t, path, anchor); ok {
				*items = append(*items, anchorItem{key: slotKey{kind: slotHeader, path: pkey}, span: sp})
			}
		}
	}
	for _, k := range t.Keys() {
		v, _ := t.Get(k)
		if _, isTable := v.(*jsonx.OrderedMap); isTable {
			continue
		}
		child := append(append([]string(nil), path...), k)
		if sp, ok := anchor(child); ok {
			*items = append(*items, anchorItem{
				key:  slotKey{kind: slotScalar, path: strings.Join(child, "\x00")},
				span: sp,
			})
		}
	}
	for _, k := range t.Keys() {
		v, _ := t.Get(k)
		sub, isTable := v.(*jsonx.OrderedMap)
		if !isTable {
			continue
		}
		collectAnchors(sub, append(append([]string(nil), path...), k), anchor, items, tables)
	}
}

func assignComments(comments []comment, rootOpen int, items []anchorItem, tables []tableSpan) map[slotKey][]comment {
	assigned := make(map[slotKey][]comment)
	for _, c := range comments {
		if rootOpen >= 0 && c.start < rootOpen {
			key := slotKey{kind: slotFileHeader}
			assigned[key] = append(assigned[key], c)
			continue
		}
		bestIdx := -1
		for i, item := range items {
			if item.span.Start > c.start && (bestIdx < 0 || item.span.Start < items[bestIdx].span.Start) {
				bestIdx = i
			}
		}
		// A comment inside an old table object after all of that table's emitted children
		// stays at the end of the table rather than attaching to a later sibling.
		containerIdx := -1
		for i, tbl := range tables {
			if tbl.span.Start <= c.start && c.start < tbl.span.End {
				containerIdx = i
			}
		}
		if containerIdx >= 0 && (bestIdx < 0 || items[bestIdx].span.Start >= tables[containerIdx].span.End) {
			key := tables[containerIdx].endKey
			assigned[key] = append(assigned[key], c)
			continue
		}
		if bestIdx >= 0 {
			key := items[bestIdx].key
			assigned[key] = append(assigned[key], c)
			continue
		}
		key := slotKey{kind: slotFileEnd}
		assigned[key] = append(assigned[key], c)
	}
	return assigned
}

func (e *emitter) table(t *jsonx.OrderedMap, path []string) error {
	pkey := strings.Join(path, "\x00")
	if len(path) > 0 && hasScalar(t) {
		if e.out.Len() > 0 {
			e.out.WriteByte('\n')
		}
		e.writeComments(slotKey{kind: slotHeader, path: pkey})
		heading, err := keyPath(path)
		if err != nil {
			return err
		}
		e.out.WriteString("[" + heading + "]\n")
	}
	for _, k := range t.Keys() {
		v, _ := t.Get(k)
		if _, isTable := v.(*jsonx.OrderedMap); isTable {
			continue
		}
		child := append(append([]string(nil), path...), k)
		e.writeComments(slotKey{kind: slotScalar, path: strings.Join(child, "\x00")})
		key, err := tomlKey(k)
		if err != nil {
			return err
		}
		encoded, err := configdoc.EncodeValue(tomlReady(v), configdoc.TOML)
		if err != nil {
			return fmt.Errorf("%s: %w", dotted(child), err)
		}
		e.out.WriteString(key + " = " + string(encoded) + "\n")
	}
	for _, k := range t.Keys() {
		v, _ := t.Get(k)
		sub, isTable := v.(*jsonx.OrderedMap)
		if !isTable {
			continue
		}
		if err := e.table(sub, append(append([]string(nil), path...), k)); err != nil {
			return err
		}
	}
	if len(path) > 0 {
		e.writeComments(slotKey{kind: slotTableEnd, path: pkey})
	}
	return nil
}

// hasScalar says whether a table holds a key of its own; one holding only tables needs no header,
// and an empty one does (its header is all that says it is there).
func hasScalar(t *jsonx.OrderedMap) bool {
	if len(t.Keys()) == 0 {
		return true
	}
	for _, k := range t.Keys() {
		v, _ := t.Get(k)
		if _, isTable := v.(*jsonx.OrderedMap); !isTable {
			return true
		}
	}
	return false
}

// tableSpanAnchor is a table's earliest child span when the table itself is new.
func tableSpanAnchor(t *jsonx.OrderedMap, path []string, anchor func([]string) (configdoc.Span, bool)) (configdoc.Span, bool) {
	var best configdoc.Span
	found := false
	for _, k := range t.Keys() {
		v, _ := t.Get(k)
		child := append(append([]string(nil), path...), k)
		sp, ok := anchor(child)
		if sub, isTable := v.(*jsonx.OrderedMap); isTable && !ok {
			sp, ok = tableSpanAnchor(sub, child, anchor)
		}
		if ok && (!found || sp.Start < best.Start) {
			best = sp
			found = true
		}
	}
	return best, found
}

func keyPath(path []string) (string, error) {
	parts := make([]string, len(path))
	for i, k := range path {
		s, err := tomlKey(k)
		if err != nil {
			return "", err
		}
		parts[i] = s
	}
	return strings.Join(parts, "."), nil
}

func tomlKey(k string) (string, error) {
	bare := k != ""
	for _, r := range k {
		if !(r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_' || r == '-') {
			bare = false
			break
		}
	}
	if bare {
		return k, nil
	}
	quoted, err := configdoc.EncodeValue(k, configdoc.TOML)
	return string(quoted), err
}

// tomlReady turns every JSON integer into an int64 so the TOML encoder writes it as one.
func tomlReady(v any) any {
	switch t := v.(type) {
	case *jsonx.OrderedMap:
		out := jsonx.NewOrderedMap()
		for _, k := range t.Keys() {
			item, _ := t.Get(k)
			out.Set(k, tomlReady(item))
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, item := range t {
			out[i] = tomlReady(item)
		}
		return out
	case bool, string, nil:
		return t
	}
	if n, ok := jsonx.AsInt(v); ok {
		return n
	}
	return v
}

// countLines is the line count the transcript shows.
func countLines(data []byte) int {
	if len(data) == 0 {
		return 0
	}
	n := strings.Count(string(data), "\n")
	if data[len(data)-1] != '\n' {
		n++
	}
	return n
}
