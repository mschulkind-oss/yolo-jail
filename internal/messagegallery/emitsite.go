package messagegallery

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// ErrCensusMiss is returned when an observed emit frame's line does not match
// any call expression on the fixed emit-call census list (A13).
var ErrCensusMiss = errors.New("emit-site census miss")

// FindModuleRoot locates the repository root (the directory containing go.mod).
func FindModuleRoot() (string, error) {
	if wd, err := os.Getwd(); err == nil {
		if root, ok := walkUpForGoMod(wd); ok {
			return root, nil
		}
	}
	if _, self, _, ok := runtime.Caller(0); ok {
		if !strings.HasPrefix(self, ModulePath+"/") {
			if root, ok := walkUpForGoMod(filepath.Dir(self)); ok {
				return root, nil
			}
		}
	}
	return "", errors.New("cannot locate module root containing go.mod")
}

func walkUpForGoMod(dir string) (string, bool) {
	cur := filepath.Clean(dir)
	for {
		if _, err := os.Stat(filepath.Join(cur, "go.mod")); err == nil {
			if resolved, err := filepath.EvalSymlinks(cur); err == nil {
				return resolved, true
			}
			return cur, true
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", false
		}
		cur = parent
	}
}

// NormalizeFramePath converts a runtime frame file path (absolute working-tree path,
// symlinked path, or -trimpath module-relative path) into a module-relative slash path
// and an absolute path on disk (U9).
func NormalizeFramePath(frameFile, repoRoot string) (relSlash, absPath string, ok bool) {
	if frameFile == "" {
		return "", "", false
	}
	// -trimpath produces paths starting with "<ModulePath>/...".
	if strings.HasPrefix(frameFile, ModulePath+"/") {
		rel := strings.TrimPrefix(frameFile, ModulePath+"/")
		abs := filepath.Join(repoRoot, filepath.FromSlash(rel))
		return rel, abs, true
	}

	cleaned := filepath.Clean(frameFile)
	if !filepath.IsAbs(cleaned) {
		// Under -trimpath, stdlib frames ("fmt/print.go") and external module
		// frames ("golang.org/x/...") are relative paths without ModulePath.
		// Only treat a relative path as in-repo when the file actually exists
		// under repoRoot.
		abs := filepath.Join(repoRoot, cleaned)
		if info, err := os.Stat(abs); err == nil && !info.IsDir() {
			return filepath.ToSlash(cleaned), abs, true
		}
		return "", "", false
	}

	// Resolve symlinks (e.g. /var -> /private/var on darwin) before comparing with repoRoot.
	resolved := cleaned
	if r, err := filepath.EvalSymlinks(cleaned); err == nil {
		resolved = r
	}
	resolvedRoot := repoRoot
	if r, err := filepath.EvalSymlinks(repoRoot); err == nil {
		resolvedRoot = r
	}

	rel, err := filepath.Rel(resolvedRoot, resolved)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", "", false
	}
	return filepath.ToSlash(rel), resolved, true
}

type listedCall struct {
	ordinal   int
	callForm  string
	startLine int
	endLine   int
	startPos  token.Pos
	endPos    token.Pos
}

// ResolveEmitSite maps an observed emitter frame's file and line to its AST
// emit-site identity <pkg>.<TopLevelDecl>#<N> against the fixed census list (D-SMG3).
//
// Closures fold into their enclosing top-level declaration (A14).
// Two listed calls on the same line return Ambiguous: true with both ordinals (A12).
// An unlisted call form returns ErrCensusMiss (A13).
func ResolveEmitSite(repoRoot, frameFile string, line int) (EmitSiteRef, error) {
	relSlash, absPath, ok := NormalizeFramePath(frameFile, repoRoot)
	if !ok {
		return EmitSiteRef{}, fmt.Errorf("%w: frame file %q is outside module root %q", ErrCensusMiss, frameFile, repoRoot)
	}

	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, absPath, nil, parser.SkipObjectResolution)
	if err != nil {
		return EmitSiteRef{}, fmt.Errorf("parse %s: %w", relSlash, err)
	}

	pkgName := f.Name.Name
	declName, declNode := findEnclosingTopLevelDecl(fset, f, line)
	if declNode == nil {
		return EmitSiteRef{}, fmt.Errorf("%w: no top-level declaration encloses %s:%d", ErrCensusMiss, relSlash, line)
	}

	calls := collectListedEmitCalls(fset, declNode)
	var matching []listedCall
	for _, c := range calls {
		if c.startLine <= line && line <= c.endLine {
			matching = append(matching, c)
		}
	}

	if len(matching) == 0 {
		return EmitSiteRef{}, fmt.Errorf("%w: %s:%d in %s.%s is not a listed emit call", ErrCensusMiss, relSlash, line, pkgName, declName)
	}

	// Keep only the innermost matching calls: drop any candidate that strictly encloses
	// another candidate in matching.
	var innermost []listedCall
	for i, c := range matching {
		enclosesAnother := false
		for j, other := range matching {
			if i == j {
				continue
			}
			if c.startPos <= other.startPos && other.endPos <= c.endPos && (c.startPos < other.startPos || other.endPos < c.endPos) {
				enclosesAnother = true
				break
			}
		}
		if !enclosesAnother {
			innermost = append(innermost, c)
		}
	}

	declSymbol := pkgName + "." + declName
	if len(innermost) > 1 {
		cands := make([]string, len(innermost))
		for i, c := range innermost {
			cands[i] = fmt.Sprintf("%s#%d", declSymbol, c.ordinal)
		}
		return EmitSiteRef{
			Site:       cands[0],
			CallForm:   innermost[0].callForm,
			File:       relSlash,
			Ambiguous:  true,
			Candidates: cands,
		}, nil
	}

	chosen := innermost[0]
	return EmitSiteRef{
		Site:     fmt.Sprintf("%s#%d", declSymbol, chosen.ordinal),
		CallForm: chosen.callForm,
		File:     relSlash,
	}, nil
}

func findEnclosingTopLevelDecl(fset *token.FileSet, f *ast.File, line int) (string, ast.Node) {
	for _, decl := range f.Decls {
		start := fset.Position(decl.Pos()).Line
		end := fset.Position(decl.End()).Line
		if line < start || line > end {
			continue
		}
		switch d := decl.(type) {
		case *ast.FuncDecl:
			return formatFuncDeclName(d), d
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				vs, ok := spec.(*ast.ValueSpec)
				if !ok {
					continue
				}
				vStart := fset.Position(vs.Pos()).Line
				vEnd := fset.Position(vs.End()).Line
				if line >= vStart && line <= vEnd && len(vs.Names) > 0 {
					return vs.Names[0].Name, vs
				}
			}
		}
	}
	return "", nil
}

func formatFuncDeclName(fn *ast.FuncDecl) string {
	if fn.Recv == nil || len(fn.Recv.List) == 0 {
		return fn.Name.Name
	}
	recv := formatExprType(fn.Recv.List[0].Type)
	return fmt.Sprintf("(%s).%s", recv, fn.Name.Name)
}

func formatExprType(e ast.Expr) string {
	switch t := e.(type) {
	case *ast.StarExpr:
		return "*" + formatExprType(t.X)
	case *ast.Ident:
		return t.Name
	case *ast.IndexExpr:
		return formatExprType(t.X)
	case *ast.IndexListExpr:
		return formatExprType(t.X)
	case *ast.SelectorExpr:
		return t.Sel.Name
	default:
		return "unknown"
	}
}

func collectListedEmitCalls(fset *token.FileSet, root ast.Node) []listedCall {
	var calls []listedCall
	ordinal := 0
	ast.Inspect(root, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		form, listed := classifyEmitCall(call)
		if !listed {
			return true
		}
		ordinal++
		calls = append(calls, listedCall{
			ordinal:   ordinal,
			callForm:  form,
			startLine: fset.Position(call.Pos()).Line,
			endLine:   fset.Position(call.End()).Line,
			startPos:  call.Pos(),
			endPos:    call.End(),
		})
		return true
	})
	return calls
}

// classifyEmitCall implements the fixed emit-call census list (D-SMG3):
//   - fmt.Fprint, fmt.Fprintf, fmt.Fprintln
//   - io.WriteString
//   - richtext.Printer methods (Print, Printf)
//   - launch console wrappers (print, printf, verbatim)
//   - direct Write / WriteTransient on a writer
func classifyEmitCall(call *ast.CallExpr) (string, bool) {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return "", false
	}
	if pkgIdent, ok := sel.X.(*ast.Ident); ok {
		switch pkgIdent.Name {
		case "fmt":
			switch sel.Sel.Name {
			case "Fprint", "Fprintf", "Fprintln":
				return "fmt." + sel.Sel.Name, true
			}
		case "io":
			if sel.Sel.Name == "WriteString" {
				return "io.WriteString", true
			}
		}
	}
	switch sel.Sel.Name {
	case "Print", "Printf":
		return "richtext.Printer." + sel.Sel.Name, true
	case "print", "printf", "verbatim":
		return "console." + sel.Sel.Name, true
	case "Write", "WriteTransient":
		return "io.Writer." + sel.Sel.Name, true
	}
	return "", false
}
