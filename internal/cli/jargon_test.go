package cli

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// jargonPattern matches a decision id (OQ-..., PREFIX-D<n>) or a design-doc
// path. Users never see the design corpus, so none of these belongs in text
// a command prints or an error carries.
var jargonPattern = regexp.MustCompile(`\bOQ-[A-Za-z0-9]+|\b[A-Z][A-Z0-9]{0,7}-D[0-9]+|docs/design/`)

// outputCalls are the selector names whose string arguments reach a user:
// formatted printing, error construction and logging.
var outputCalls = map[string]bool{
	"Print": true, "Printf": true, "Println": true,
	"Fprint": true, "Fprintf": true, "Fprintln": true,
	"Sprint": true, "Sprintf": true, "Sprintln": true,
	"Errorf": true, "New": true,
	"Fatal": true, "Fatalf": true, "Fatalln": true,
	"Panic": true, "Panicf": true,
	"Warn": true, "Warnf": true, "Info": true, "Infof": true,
	"WriteString": true,
}

// jargonAllowed lists permitted exceptions as "<file base name>: <literal>"
// with the reason each stays. It is empty: the swept tree has none.
var jargonAllowed = map[string]string{}

// jargonFindings returns "file:line: literal" for each string literal in src
// that is an argument of an output call and holds jargon.
func jargonFindings(t *testing.T, fset *token.FileSet, file *ast.File, name string) []string {
	t.Helper()
	var out []string
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || !outputCalls[sel.Sel.Name] {
			return true
		}
		for _, arg := range call.Args {
			ast.Inspect(arg, func(m ast.Node) bool {
				lit, ok := m.(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					return true
				}
				s, err := strconv.Unquote(lit.Value)
				if err != nil || !jargonPattern.MatchString(s) {
					return true
				}
				if _, ok := jargonAllowed[filepath.Base(name)+": "+s]; ok {
					return true
				}
				out = append(out, fset.Position(lit.Pos()).String()+": "+strconv.Quote(s))
				return true
			})
		}
		return true
	})
	return out
}

// jargonScan parses the non-test Go files directly in dir.
func jargonScan(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var all []string
	fset := token.NewFileSet()
	for _, e := range entries {
		n := e.Name()
		if e.IsDir() || !strings.HasSuffix(n, ".go") || strings.HasSuffix(n, "_test.go") {
			continue
		}
		path := filepath.Join(dir, n)
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, jargonFindings(t, fset, f, path)...)
	}
	return all
}

func TestJargonGuardIsRedOnAPlantedFixture(t *testing.T) {
	dir := t.TempDir()
	src := "package p\n\nimport (\n\t\"errors\"\n\t\"fmt\"\n)\n\n" +
		"func f() error {\n\tfmt.Println(\"see OQ-PE5 for why\")\n\tfmt.Printf(\"ruled in %s\", \"PD-13\")\n\t_ = fmt.Sprintf(\"read docs/design/x.md\")\n\treturn errors.New(\"refused (GB-D28)\")\n}\n"
	if err := os.WriteFile(filepath.Join(dir, "p.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	got := jargonScan(t, dir)
	if len(got) != 3 {
		// "PD-13" has no D<n> form; the other three literals must be caught.
		t.Fatalf("planted fixture: want 3 findings, got %d: %v", len(got), got)
	}
}

func TestJargonGuardIgnoresPlainText(t *testing.T) {
	dir := t.TempDir()
	src := "package p\n\nimport \"fmt\"\n\n// OQ-PE5 in a comment is fine.\nfunc f() { fmt.Println(\"Stop the jail and start it again.\") }\n"
	if err := os.WriteFile(filepath.Join(dir, "p.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := jargonScan(t, dir); len(got) != 0 {
		t.Fatalf("plain text flagged: %v", got)
	}
}

func TestJargonSweptCLI(t *testing.T) {
	var all []string
	for _, dir := range []string{".", "run", "check", "stores"} {
		all = append(all, jargonScan(t, dir)...)
	}
	if len(all) != 0 {
		t.Fatalf("decision ids or design paths in user-facing strings:\n%s", strings.Join(all, "\n"))
	}
}
