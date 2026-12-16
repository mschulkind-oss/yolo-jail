package messagegallery

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// DefaultEditorURL is the editor link template when the environment does not override it (D-SMG5).
const DefaultEditorURL = "vscode://file/{path}:{line}"

// EditorURLEnv names the environment variable that overrides the editor link template.
const EditorURLEnv = "YOLO_MESSAGE_GALLERY_EDITOR_URL"

// Location is a resolved source position. It is computed at generation, never committed.
type Location struct {
	Symbol string `json:"symbol"`
	File   string `json:"file"`
	Line   int    `json:"line"`
	Link   string `json:"link,omitempty"`
}

// WordingMatch is one candidate wording site and the fragment that matched it.
type WordingMatch struct {
	Location
	Fragment string `json:"fragment"`
}

// SourceIndex is a parsed view of the non-test Go sources under one root, or of
// arbitrary named source bytes added with AddSource.
type SourceIndex struct {
	Root     string
	literals []literalSite
}

type literalSite struct {
	symbol   string
	file     string
	line     int
	value    string
	fragment []string
}

// verbAt matches one Go fmt verb at the start of its input (a doubled percent is handled apart).
var verbAt = regexp.MustCompile(`^%[-+# 0-9.*\[\]]*[a-zA-Z]`)

// minFragment is the shortest static fragment that may identify a wording site.
// Shorter fragments match too often to mean anything.
const minFragment = 12

// BuildSourceIndex parses every non-test .go file under root/internal and records the
// string literals of each attributable declaration, split at format verbs.
func BuildSourceIndex(root string) (*SourceIndex, error) {
	idx := &SourceIndex{Root: root}
	base := filepath.Join(root, "internal")
	err := filepath.WalkDir(base, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "vendor" || d.Name() == "testdata" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		return idx.addFile(path)
	})
	if err != nil {
		return nil, err
	}
	return idx, nil
}

func (idx *SourceIndex) addFile(path string) error {
	src, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return idx.AddSource(path, src)
}

// AddSource indexes the literals of one Go file given as bytes. name is the file's path
// (absolute, or relative to idx.Root); it is recorded relative to Root when it lies under it.
// Baseline callers use it to index source read from a Git commit (E9, E13).
func (idx *SourceIndex) AddSource(name string, src []byte) error {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
	if err != nil {
		return fmt.Errorf("parse %s: %w", name, err)
	}
	pkg := f.Name.Name
	file := filepath.ToSlash(name)
	if idx.Root != "" {
		if rel, err := filepath.Rel(idx.Root, name); err == nil {
			file = filepath.ToSlash(rel)
		}
	}
	for _, decl := range f.Decls {
		for _, unit := range declUnits(decl) {
			ast.Inspect(unit.node, func(n ast.Node) bool {
				lit, ok := n.(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					return true
				}
				v, err := strconv.Unquote(lit.Value)
				if err != nil {
					return true
				}
				idx.literals = append(idx.literals, literalSite{
					symbol:   pkg + "." + unit.name,
					file:     file,
					line:     fset.Position(lit.Pos()).Line,
					value:    v,
					fragment: staticFragments(v),
				})
				return true
			})
		}
	}
	return nil
}

// declUnit is one attributable declaration: a function, or a single ValueSpec. A grouped
// var or const block has one unit per spec, each named by its first identifier, which is
// the name emitsite.go gives an emit site inside it.
type declUnit struct {
	name string
	node ast.Node
}

func declUnits(decl ast.Decl) []declUnit {
	switch d := decl.(type) {
	case *ast.FuncDecl:
		return []declUnit{{name: formatFuncDeclName(d), node: d}}
	case *ast.GenDecl:
		var out []declUnit
		for _, s := range d.Specs {
			if vs, ok := s.(*ast.ValueSpec); ok && len(vs.Names) > 0 {
				out = append(out, declUnit{name: vs.Names[0].Name, node: vs})
			}
		}
		return out
	}
	return nil
}

// staticFragments splits a literal at its format verbs and keeps fragments long enough to
// matter. A doubled percent is a literal percent sign, not a verb.
func staticFragments(s string) []string {
	var out []string
	var cur strings.Builder
	flush := func() {
		if len(strings.TrimSpace(cur.String())) >= minFragment {
			out = append(out, cur.String())
		}
		cur.Reset()
	}
	for i := 0; i < len(s); {
		if s[i] == '%' {
			if i+1 < len(s) && s[i+1] == '%' {
				cur.WriteByte('%')
				i += 2
				continue
			}
			if loc := verbAt.FindStringIndex(s[i:]); loc != nil {
				flush()
				i += loc[1]
				continue
			}
		}
		cur.WriteByte(s[i])
		i++
	}
	flush()
	return out
}

// MatchWording returns the wording sites whose longest static fragment appears in text.
// The longest match wins; ties are all returned, sorted for stable output (A5).
// A non-empty pin list restricts candidates to the pinned symbols (and files, when given).
func (idx *SourceIndex) MatchWording(text string, pins []WordingPin) []WordingMatch {
	best := 0
	var found []WordingMatch
	for _, lit := range idx.literals {
		if !pinAllows(pins, lit) {
			continue
		}
		for _, frag := range lit.fragment {
			if !strings.Contains(text, frag) {
				continue
			}
			m := WordingMatch{Location: Location{Symbol: lit.symbol, File: lit.file, Line: lit.line}, Fragment: frag}
			switch {
			case len(frag) > best:
				best = len(frag)
				found = []WordingMatch{m}
			case len(frag) == best:
				found = append(found, m)
			}
		}
	}
	sort.SliceStable(found, func(i, j int) bool {
		if found[i].File != found[j].File {
			return found[i].File < found[j].File
		}
		return found[i].Line < found[j].Line
	})
	return dedupeMatches(found)
}

func pinAllows(pins []WordingPin, lit literalSite) bool {
	if len(pins) == 0 {
		return true
	}
	for _, p := range pins {
		if p.Symbol == lit.symbol && (p.File == "" || p.File == lit.file) {
			return true
		}
	}
	return false
}

func dedupeMatches(in []WordingMatch) []WordingMatch {
	type key struct {
		symbol, file, fragment string
		line                   int
	}
	seen := make(map[key]bool, len(in))
	var out []WordingMatch
	for _, m := range in {
		k := key{m.Symbol, m.File, m.Fragment, m.Line}
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, m)
	}
	return out
}

// CheckPins returns one error per working-tree wording pin that matches no wording literal
// (E10). A pin with no symbol is also an error. An empty result means every pin resolves.
func (idx *SourceIndex) CheckPins(pins []WordingPin) []error {
	var errs []error
	for _, p := range pins {
		if p.Symbol == "" {
			errs = append(errs, fmt.Errorf("wording pin has no symbol (file %q)", p.File))
			continue
		}
		hit := false
		for _, lit := range idx.literals {
			if len(lit.fragment) > 0 && pinAllows([]WordingPin{p}, lit) {
				hit = true
				break
			}
		}
		if !hit {
			errs = append(errs, fmt.Errorf("wording pin %s (file %q) matches no wording literal", p.Symbol, p.File))
		}
	}
	return errs
}

// splitSite splits a site identity "<pkg>.<Decl>#<N>" into its declaration part
// "<pkg>.<Decl>" and its ordinal. hasOrdinal is false for a bare declaration.
func splitSite(site string) (decl string, ordinal int, hasOrdinal bool, err error) {
	decl = site
	if hash := strings.LastIndex(site, "#"); hash >= 0 {
		ordinal, err = strconv.Atoi(site[hash+1:])
		if err != nil {
			return "", 0, false, fmt.Errorf("site %q ordinal: %w", site, err)
		}
		decl = site[:hash]
		hasOrdinal = true
	}
	if !strings.Contains(decl, ".") || strings.HasPrefix(decl, ".") {
		return "", 0, false, fmt.Errorf("site %q has no package", site)
	}
	return decl, ordinal, hasOrdinal, nil
}

// declNameOf returns the declaration name of a "<pkg>.<Decl>" identity: everything after the
// first dot, since a package name has none but a method name ("(*T).M") does.
func declNameOf(decl string) string {
	return decl[strings.Index(decl, ".")+1:]
}

// pkgOf returns the package part of a "<pkg>.<Decl>" identity.
func pkgOf(decl string) string {
	return decl[:strings.Index(decl, ".")]
}

// ResolveEmitLine maps a site identity "<pkg>.<Decl>#<N>" to the line of its call expression
// in file, reparsed from the source version idx was built from (A15). A grouped var or const
// spec is found by its own name, and its ordinals count only calls inside that spec.
func ResolveEmitLine(src []byte, file, site string) (int, error) {
	decl, ordinal, hasOrdinal, err := splitSite(site)
	if err != nil {
		return 0, err
	}
	if !hasOrdinal {
		return 0, fmt.Errorf("site %q has no ordinal", site)
	}
	declName := declNameOf(decl)

	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, file, src, parser.SkipObjectResolution)
	if err != nil {
		return 0, fmt.Errorf("parse %s: %w", file, err)
	}
	named := false
	if pkgOf(decl) != f.Name.Name {
		return 0, fmt.Errorf("site %s: file %s is package %s, not %s", site, file, f.Name.Name, pkgOf(decl))
	}
	for _, d := range f.Decls {
		for _, unit := range declUnits(d) {
			if unit.name != declName {
				continue
			}
			named = true
			for _, c := range collectListedEmitCalls(fset, unit.node) {
				if c.ordinal == ordinal {
					return c.startLine, nil
				}
			}
		}
	}
	if named {
		return 0, fmt.Errorf("site %s: no listed call with ordinal %d in %s", site, ordinal, file)
	}
	return 0, fmt.Errorf("site %s: declaration %s not found in %s", site, declName, file)
}

// DeclarationPresent reports whether the declaration named by site ("<pkg>.<Decl>", with or
// without "#<N>") still exists in src. It is the declaration half of site fate (E8): a site
// whose declaration is present but whose ordinal moved is renumbered; one whose declaration
// is absent is gone.
func DeclarationPresent(src []byte, file, site string) (bool, error) {
	decl, _, _, err := splitSite(site)
	if err != nil {
		return false, err
	}
	declName := declNameOf(decl)
	f, err := parser.ParseFile(token.NewFileSet(), file, src, parser.SkipObjectResolution)
	if err != nil {
		return false, fmt.Errorf("parse %s: %w", file, err)
	}
	if pkgOf(decl) != f.Name.Name {
		return false, nil
	}
	for _, d := range f.Decls {
		for _, unit := range declUnits(d) {
			if unit.name == declName {
				return true, nil
			}
		}
	}
	return false, nil
}

// EditorTemplate returns the editor link template: YOLO_MESSAGE_GALLERY_EDITOR_URL when it is
// set and non-empty, else DefaultEditorURL (D-SMG5).
func EditorTemplate() string {
	if t := os.Getenv(EditorURLEnv); t != "" {
		return t
	}
	return DefaultEditorURL
}

// EditorLink builds the editor link for an absolute path and line from a template (D-SMG5).
// An empty template means DefaultEditorURL. Path is percent-escaped so a space or fragment
// character cannot break the link.
func EditorLink(template, absPath string, line int) string {
	if template == "" {
		template = DefaultEditorURL
	}
	// A template that supplies one path-root slash right before {path} (vscode://file/{path})
	// takes the path without its leading slash. Any other template keeps it (idea://open?file=
	// {path}, file://{path}), so the link stays absolute.
	p := absPath
	if strings.Contains(template, "/{path}") && !strings.Contains(template, "//{path}") {
		p = strings.TrimPrefix(absPath, "/")
	}
	escaped := (&url.URL{Path: p}).EscapedPath()
	link := strings.ReplaceAll(template, "{path}", escaped)
	return strings.ReplaceAll(link, "{line}", strconv.Itoa(line))
}

// CopyableRef is the plain "path:line" text a pane shows beside its editor link.
func CopyableRef(relPath string, line int) string {
	return fmt.Sprintf("%s:%d", relPath, line)
}
