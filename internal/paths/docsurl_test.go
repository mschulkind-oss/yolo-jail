package paths

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

var docsURLPattern = regexp.MustCompile(`https://docs\.yolo-jail\.mschulkind\.dev[^\s<>` + "`" + `]*`)

// TestRuntimeGuideURLs enforces DW-D3 offline across cmd/, internal/, and internal/cli/config_ref.txt:
// every published user-guide URL resolves to an existing regular file under userguide/,
// path-shaped deep links and second #section fragments are rejected, DocsPageURL calls take
// static constants, and no non-test runtime string mentions a bare userguide/ path.
func TestRuntimeGuideURLs(t *testing.T) {
	root := mustLocateUserguideRoot(t)
	violations, err := scanRuntimeGuideURLs(root)
	if err != nil {
		t.Fatalf("scanRuntimeGuideURLs(%q): %v", root, err)
	}
	for _, v := range violations {
		t.Error(v)
	}
}

func TestDocsURLScanner(t *testing.T) {
	t.Run("accepts valid references and ignores comments and tests", func(t *testing.T) {
		root := setupSyntheticDocsTree(t, map[string]string{
			"userguide/guides/macos.md":      "# macOS\n",
			"userguide/getting-started.md":   "# Getting Started\n",
			"cmd/yolo/main.go":               "package main\n",
			"internal/cli/config_ref.txt":    "See https://docs.yolo-jail.mschulkind.dev/#/guides/macos.md.\nRoot: https://docs.yolo-jail.mschulkind.dev\n",
			"internal/sample/sample_test.go": "package sample\nconst x = \"userguide/guides/missing.md\"\n",
			"internal/sample/sample.go": `package sample

import "github.com/mschulkind-oss/yolo-jail/internal/paths"

// userguide/guides/macos.md and https://docs.yolo-jail.mschulkind.dev/bad in a comment are ignored.
/* userguide/other.md in block comment is also ignored. */
const (
	rootURL     = "https://docs.yolo-jail.mschulkind.dev"
	proseConcat = "See " + paths.DocsBaseURL + "/#/getting-started.md); more."
	rootConcat  = "Guide: " + paths.DocsBaseURL + ", or help."
)

func links() []string {
	return []string{
		"https://docs.yolo-jail.mschulkind.dev/#/guides/macos.md.",
		"https://docs.yolo-jail.mschulkind.dev/#/guides/macos.md,",
		"https://docs.yolo-jail.mschulkind.dev/#/guides/macos.md)",
		"https://docs.yolo-jail.mschulkind.dev/#/guides/macos.md\"",
		"https://docs.yolo-jail.mschulkind.dev/#/guides/macos.md'",
		paths.DocsPageURL("guides/macos.md"),
		paths.DocsPageURL("guides/" + "macos.md"),
	}
}
`,
		})

		violations, err := scanRuntimeGuideURLs(root)
		if err != nil {
			t.Fatalf("scanRuntimeGuideURLs: %v", err)
		}
		if len(violations) > 0 {
			t.Fatalf("expected zero violations, got:\n%s", strings.Join(violations, "\n"))
		}
	})

	cases := []struct {
		name     string
		files    map[string]string
		wantSub  string
		wantLine string
	}{
		{
			name: "missing page literal",
			files: map[string]string{
				"internal/sample/sample.go": "package sample\nvar u = \"https://docs.yolo-jail.mschulkind.dev/#/guides/missing.md\"\n",
			},
			wantSub:  "userguide/guides/missing.md",
			wantLine: "internal/sample/sample.go:2:",
		},
		{
			name: "missing page DocsPageURL",
			files: map[string]string{
				"internal/sample/sample.go": "package sample\nimport \"github.com/mschulkind-oss/yolo-jail/internal/paths\"\nvar u = paths.DocsPageURL(\"guides/missing.md\")\n",
			},
			wantSub:  "userguide/guides/missing.md",
			wantLine: "internal/sample/sample.go:3:",
		},
		{
			name: "missing page DocsBaseURL concat",
			files: map[string]string{
				"internal/sample/sample.go": "package sample\nimport \"github.com/mschulkind-oss/yolo-jail/internal/paths\"\nconst u = paths.DocsBaseURL + \"/#/guides/missing.md\"\n",
			},
			wantSub:  "userguide/guides/missing.md",
			wantLine: "internal/sample/sample.go:3:",
		},
		{
			name: "path-shaped deep link literal",
			files: map[string]string{
				"internal/sample/sample.go": "package sample\nvar u = \"https://docs.yolo-jail.mschulkind.dev/guides/macos\"\n",
			},
			wantSub:  "path-shaped deep link",
			wantLine: "internal/sample/sample.go:2:",
		},
		{
			name: "path-shaped deep link DocsBaseURL concat",
			files: map[string]string{
				"internal/sample/sample.go": "package sample\nimport \"github.com/mschulkind-oss/yolo-jail/internal/paths\"\nconst u = paths.DocsBaseURL + \"/guides/macos\"\n",
			},
			wantSub:  "path-shaped deep link",
			wantLine: "internal/sample/sample.go:3:",
		},
		{
			name: "second section fragment literal",
			files: map[string]string{
				"internal/sample/sample.go": "package sample\nvar u = \"https://docs.yolo-jail.mschulkind.dev/#/guides/macos.md#storage\"\n",
			},
			wantSub:  "second #section fragment",
			wantLine: "internal/sample/sample.go:2:",
		},
		{
			name: "second section fragment DocsPageURL",
			files: map[string]string{
				"internal/sample/sample.go": "package sample\nimport \"github.com/mschulkind-oss/yolo-jail/internal/paths\"\nvar u = paths.DocsPageURL(\"guides/macos.md#storage\")\n",
			},
			wantSub:  "second #section fragment",
			wantLine: "internal/sample/sample.go:3:",
		},
		{
			name: "second section fragment DocsBaseURL concat",
			files: map[string]string{
				"internal/sample/sample.go": "package sample\nimport \"github.com/mschulkind-oss/yolo-jail/internal/paths\"\nconst u = paths.DocsBaseURL + \"/#/guides/macos.md#storage\"\n",
			},
			wantSub:  "second #section fragment",
			wantLine: "internal/sample/sample.go:3:",
		},
		{
			name: "non-constant DocsPageURL argument",
			files: map[string]string{
				"internal/sample/sample.go": "package sample\nimport \"github.com/mschulkind-oss/yolo-jail/internal/paths\"\nfunc f(p string) string { return paths.DocsPageURL(p) }\n",
			},
			wantSub:  "non-constant argument",
			wantLine: "internal/sample/sample.go:3:",
		},
		{
			name: "bare userguide path in Go string literal",
			files: map[string]string{
				"internal/sample/sample.go": "package sample\nvar s = \"see userguide/guides/macos.md\"\n",
			},
			wantSub:  "userguide/",
			wantLine: "internal/sample/sample.go:2:",
		},
		{
			name: "bare userguide path in config_ref.txt",
			files: map[string]string{
				"internal/cli/config_ref.txt": "line 1\nFull procedure: userguide/guides/macos.md\n",
			},
			wantSub:  "userguide/",
			wantLine: "internal/cli/config_ref.txt:2:",
		},
		{
			name: "path-shaped deep link in config_ref.txt",
			files: map[string]string{
				"internal/cli/config_ref.txt": "See https://docs.yolo-jail.mschulkind.dev/guides/macos\n",
			},
			wantSub:  "path-shaped deep link",
			wantLine: "internal/cli/config_ref.txt:1:",
		},
		{
			name: "missing page in config_ref.txt",
			files: map[string]string{
				"internal/cli/config_ref.txt": "See https://docs.yolo-jail.mschulkind.dev/#/guides/missing.md\n",
			},
			wantSub:  "userguide/guides/missing.md",
			wantLine: "internal/cli/config_ref.txt:1:",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{
				"userguide/guides/macos.md":   "# macOS\n",
				"cmd/yolo/main.go":            "package main\n",
				"internal/cli/config_ref.txt": "ok\n",
			}
			for k, v := range tc.files {
				files[k] = v
			}
			root := setupSyntheticDocsTree(t, files)
			violations, err := scanRuntimeGuideURLs(root)
			if err != nil {
				t.Fatalf("scanRuntimeGuideURLs: %v", err)
			}
			if len(violations) == 0 {
				t.Fatalf("expected violation containing %q and %q, got none", tc.wantLine, tc.wantSub)
			}
			joined := strings.Join(violations, "\n")
			if !strings.Contains(joined, tc.wantLine) || !strings.Contains(joined, tc.wantSub) {
				t.Fatalf("expected violation containing %q and %q, got:\n%s", tc.wantLine, tc.wantSub, joined)
			}
		})
	}
}

func setupSyntheticDocsTree(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for rel, content := range files {
		abs := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(abs, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func mustLocateUserguideRoot(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	dir := wd
	for {
		info, err := os.Stat(filepath.Join(dir, "userguide"))
		if err == nil && info.IsDir() {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatalf("could not locate userguide/ directory above %s", wd)
		}
		dir = parent
	}
}

func scanRuntimeGuideURLs(root string) ([]string, error) {
	userguideDir := filepath.Join(root, "userguide")
	info, err := os.Stat(userguideDir)
	if err != nil || !info.IsDir() {
		return nil, fmt.Errorf("missing userguide/ directory at %s", userguideDir)
	}

	var violations []string
	fset := token.NewFileSet()

	for _, top := range []string{"cmd", "internal"} {
		topDir := filepath.Join(root, top)
		if _, err := os.Stat(topDir); err != nil {
			return nil, fmt.Errorf("missing %s/ directory at %s: %w", top, topDir, err)
		}
		err := filepath.WalkDir(topDir, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() {
				return nil
			}
			if !strings.HasSuffix(d.Name(), ".go") || strings.HasSuffix(d.Name(), "_test.go") {
				return nil
			}
			relPath, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			relSlash := filepath.ToSlash(relPath)

			file, err := parser.ParseFile(fset, path, nil, 0)
			if err != nil {
				return fmt.Errorf("parse %s: %w", relSlash, err)
			}
			fileViolations := inspectGoFileForDocsURLs(fset, file, relSlash, userguideDir)
			violations = append(violations, fileViolations...)
			return nil
		})
		if err != nil {
			return nil, err
		}
	}

	configRefPath := filepath.Join(root, "internal", "cli", "config_ref.txt")
	configRefBytes, err := os.ReadFile(configRefPath)
	if err != nil {
		return nil, fmt.Errorf("read internal/cli/config_ref.txt: %w", err)
	}
	lines := strings.Split(string(configRefBytes), "\n")
	for i, line := range lines {
		lineNum := i + 1
		if strings.Contains(line, "userguide/") {
			violations = append(violations, fmt.Sprintf("internal/cli/config_ref.txt:%d: bare userguide/ path in config_ref.txt", lineNum))
		}
		violations = append(violations, validateDocsURLsInText("internal/cli/config_ref.txt", lineNum, line, userguideDir)...)
	}

	return violations, nil
}

func inspectGoFileForDocsURLs(fset *token.FileSet, file *ast.File, relSlash, userguideDir string) []string {
	var violations []string
	pathsAlias, hasPathsImport := resolvePathsImport(file)
	inPathsPkg := file.Name != nil && file.Name.Name == "paths"
	skipBaseConcat := relSlash == "internal/paths/docsurl.go"

	// Track binary expressions that are children of an outer '+' expression so each
	// maximal '+' concatenation chain is evaluated once from its root.
	innerAdd := make(map[*ast.BinaryExpr]bool)
	ast.Inspect(file, func(n ast.Node) bool {
		if bin, ok := n.(*ast.BinaryExpr); ok && bin.Op == token.ADD {
			if lx, ok := bin.X.(*ast.BinaryExpr); ok && lx.Op == token.ADD {
				innerAdd[lx] = true
			}
			if ry, ok := bin.Y.(*ast.BinaryExpr); ok && ry.Op == token.ADD {
				innerAdd[ry] = true
			}
		}
		return true
	})

	ast.Inspect(file, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.BasicLit:
			if node.Kind != token.STRING {
				return true
			}
			val, err := strconv.Unquote(node.Value)
			if err != nil {
				return true
			}
			line := fset.Position(node.Pos()).Line
			if strings.Contains(val, "userguide/") {
				violations = append(violations, fmt.Sprintf("%s:%d: bare userguide/ path in runtime string literal", relSlash, line))
			}
			violations = append(violations, validateDocsURLsInText(relSlash, line, val, userguideDir)...)

		case *ast.CallExpr:
			if !isDocsPageURLCall(node.Fun, pathsAlias, hasPathsImport, inPathsPkg) {
				return true
			}
			line := fset.Position(node.Pos()).Line
			if len(node.Args) != 1 {
				violations = append(violations, fmt.Sprintf("%s:%d: DocsPageURL expected 1 argument, got %d", relSlash, line, len(node.Args)))
				return true
			}
			relPage, ok := evalConstString(node.Args[0])
			if !ok {
				violations = append(violations, fmt.Sprintf("%s:%d: non-constant argument to DocsPageURL", relSlash, line))
				return true
			}
			if msg := validateGuideRelPath(relPage, userguideDir); msg != "" {
				violations = append(violations, fmt.Sprintf("%s:%d: %s", relSlash, line, msg))
			}

		case *ast.BinaryExpr:
			if skipBaseConcat || node.Op != token.ADD || innerAdd[node] {
				return true
			}
			var parts []ast.Expr
			flattenAdd(node, &parts)
			var sb strings.Builder
			hasBaseURL := false
			for _, part := range parts {
				if isDocsBaseURLRef(part, pathsAlias, hasPathsImport, inPathsPkg) {
					hasBaseURL = true
					sb.WriteString(DocsBaseURL)
					continue
				}
				if s, ok := evalConstString(part); ok {
					sb.WriteString(s)
					continue
				}
				// Break URL scanning across non-constant operands.
				sb.WriteByte(' ')
			}
			if hasBaseURL {
				line := fset.Position(node.Pos()).Line
				violations = append(violations, validateDocsURLsInText(relSlash, line, sb.String(), userguideDir)...)
			}
		}
		return true
	})

	return violations
}

func resolvePathsImport(file *ast.File) (alias string, ok bool) {
	const target = "github.com/mschulkind-oss/yolo-jail/internal/paths"
	for _, imp := range file.Imports {
		p, err := strconv.Unquote(imp.Path.Value)
		if err != nil || p != target {
			continue
		}
		if imp.Name != nil {
			return imp.Name.Name, true
		}
		return "paths", true
	}
	return "", false
}

func isDocsPageURLCall(fun ast.Expr, pathsAlias string, hasPathsImport, inPathsPkg bool) bool {
	switch f := fun.(type) {
	case *ast.SelectorExpr:
		if !hasPathsImport || pathsAlias == "_" || pathsAlias == "." {
			return false
		}
		ident, ok := f.X.(*ast.Ident)
		return ok && ident.Name == pathsAlias && f.Sel.Name == "DocsPageURL"
	case *ast.Ident:
		return (inPathsPkg || (hasPathsImport && pathsAlias == ".")) && f.Name == "DocsPageURL"
	default:
		return false
	}
}

func isDocsBaseURLRef(expr ast.Expr, pathsAlias string, hasPathsImport, inPathsPkg bool) bool {
	if paren, ok := expr.(*ast.ParenExpr); ok {
		return isDocsBaseURLRef(paren.X, pathsAlias, hasPathsImport, inPathsPkg)
	}
	switch e := expr.(type) {
	case *ast.SelectorExpr:
		if !hasPathsImport || pathsAlias == "_" || pathsAlias == "." {
			return false
		}
		ident, ok := e.X.(*ast.Ident)
		return ok && ident.Name == pathsAlias && e.Sel.Name == "DocsBaseURL"
	case *ast.Ident:
		return (inPathsPkg || (hasPathsImport && pathsAlias == ".")) && e.Name == "DocsBaseURL"
	default:
		return false
	}
}

func flattenAdd(expr ast.Expr, out *[]ast.Expr) {
	if bin, ok := expr.(*ast.BinaryExpr); ok && bin.Op == token.ADD {
		flattenAdd(bin.X, out)
		flattenAdd(bin.Y, out)
		return
	}
	*out = append(*out, expr)
}

func evalConstString(expr ast.Expr) (string, bool) {
	switch e := expr.(type) {
	case *ast.BasicLit:
		if e.Kind != token.STRING {
			return "", false
		}
		s, err := strconv.Unquote(e.Value)
		return s, err == nil
	case *ast.ParenExpr:
		return evalConstString(e.X)
	case *ast.BinaryExpr:
		if e.Op != token.ADD {
			return "", false
		}
		x, ok := evalConstString(e.X)
		if !ok {
			return "", false
		}
		y, ok := evalConstString(e.Y)
		if !ok {
			return "", false
		}
		return x + y, true
	default:
		return "", false
	}
}

func validateDocsURLsInText(relFile string, line int, text, userguideDir string) []string {
	matches := docsURLPattern.FindAllString(text, -1)
	if len(matches) == 0 {
		return nil
	}
	var violations []string
	for _, raw := range matches {
		trimmed := strings.TrimRight(raw, ".,)\"';")
		if trimmed == DocsBaseURL {
			continue
		}
		suffix := strings.TrimPrefix(trimmed, DocsBaseURL)
		if !strings.HasPrefix(suffix, "/#/") {
			violations = append(violations, fmt.Sprintf("%s:%d: path-shaped deep link %q (use %s/#/<relpath> or bare %s)", relFile, line, trimmed, DocsBaseURL, DocsBaseURL))
			continue
		}
		relPage := strings.TrimPrefix(suffix, "/#/")
		if msg := validateGuideRelPath(relPage, userguideDir); msg != "" {
			violations = append(violations, fmt.Sprintf("%s:%d: %s (from %q)", relFile, line, msg, trimmed))
		}
	}
	return violations
}

func validateGuideRelPath(relPage, userguideDir string) string {
	if relPage == "" {
		return "empty guide page path after /#/"
	}
	if strings.Contains(relPage, "#") {
		return fmt.Sprintf("second #section fragment in guide path %q (name section in prose instead)", relPage)
	}
	if strings.HasPrefix(relPage, "/") || strings.Contains(relPage, "..") {
		return fmt.Sprintf("invalid guide relative path %q", relPage)
	}
	target := filepath.Join(userguideDir, filepath.FromSlash(relPage))
	info, err := os.Stat(target)
	if err != nil || !info.Mode().IsRegular() {
		return fmt.Sprintf("guide page userguide/%s does not exist as a regular file", relPage)
	}
	return ""
}
