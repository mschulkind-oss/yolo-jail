package paths

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestTempRootHonorsExplicitTMPDIR(t *testing.T) {
	td := t.TempDir()
	t.Setenv("TMPDIR", td)
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())

	got, err := TempRoot()
	if err != nil {
		t.Fatalf("TempRoot: %v", err)
	}
	if got != td {
		t.Errorf("TempRoot() = %q, want %q", got, td)
	}
}

func TestTempRootPrefersOSTempDirOverXDGRuntimeDir(t *testing.T) {
	xdg := t.TempDir()
	fallbackBase := t.TempDir()
	env := map[string]string{
		"XDG_RUNTIME_DIR": xdg,
	}
	got, err := tempRootWith(func(k string) string { return env[k] }, func() string { return fallbackBase })
	if err != nil {
		t.Fatalf("tempRootWith: %v", err)
	}
	want := filepath.Join(fallbackBase, "yolo-jail-"+strconv.Itoa(os.Geteuid()))
	if got != want {
		t.Errorf("tempRootWith() = %q, want %q (must not put large scratch in small $XDG_RUNTIME_DIR tmpfs)", got, want)
	}
	info, err := os.Lstat(got)
	if err != nil {
		t.Fatalf("Lstat(%s): %v", got, err)
	}
	if !info.IsDir() || info.Mode().Perm() != 0o700 {
		t.Errorf("mode = %v, want dir 0700", info.Mode())
	}
}

func TestTempRootFallsBackToXDGRuntimeDirWhenOSTempDirUnavailable(t *testing.T) {
	xdg := t.TempDir()
	missingBase := filepath.Join(t.TempDir(), "missing")
	env := map[string]string{
		"XDG_RUNTIME_DIR": xdg,
	}
	got, err := tempRootWith(func(k string) string { return env[k] }, func() string { return missingBase })
	if err != nil {
		t.Fatalf("tempRootWith: %v", err)
	}
	want := filepath.Join(xdg, "yolo-jail")
	if got != want {
		t.Errorf("tempRootWith() = %q, want %q", got, want)
	}
}

func TestTempRootFallsBackAndEnforcesModeAndSymlinkSafety(t *testing.T) {
	fallbackBase := t.TempDir()
	// Non-existent XDG_RUNTIME_DIR -> falls back to <osTempDir>/yolo-jail-<uid>.
	env := map[string]string{
		"XDG_RUNTIME_DIR": filepath.Join(t.TempDir(), "missing"),
	}
	got, err := tempRootWith(func(k string) string { return env[k] }, func() string { return fallbackBase })
	if err != nil {
		t.Fatalf("tempRootWith: %v", err)
	}
	want := filepath.Join(fallbackBase, "yolo-jail-"+strconv.Itoa(os.Geteuid()))
	if got != want {
		t.Errorf("tempRootWith() = %q, want %q", got, want)
	}
	// Pre-existing permissive mode 0755 is tightened to 0700.
	if err := os.Chmod(got, 0o755); err != nil {
		t.Fatalf("Chmod: %v", err)
	}
	if _, err := tempRootWith(func(k string) string { return env[k] }, func() string { return fallbackBase }); err != nil {
		t.Fatalf("tempRootWith re-check: %v", err)
	}
	info, err := os.Lstat(got)
	if err != nil {
		t.Fatalf("Lstat: %v", err)
	}
	if info.Mode().Perm() != 0o700 {
		t.Errorf("mode = %v, want 0700", info.Mode().Perm())
	}

	// Symlink at fallback path must be refused.
	symBase := t.TempDir()
	symPath := filepath.Join(symBase, "yolo-jail-"+strconv.Itoa(os.Geteuid()))
	if err := os.Symlink(t.TempDir(), symPath); err != nil {
		t.Fatalf("Symlink: %v", err)
	}
	if _, err := tempRootWith(func(string) string { return "" }, func() string { return symBase }); err == nil {
		t.Errorf("expected error when fallback path is a symlink, got nil")
	}
}

func TestMkdirTempAndCreateTemp(t *testing.T) {
	td := t.TempDir()
	t.Setenv("TMPDIR", td)

	dir, err := MkdirTemp("yolo-test-dir-*")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	defer os.RemoveAll(dir)
	if filepath.Dir(dir) != td {
		t.Errorf("MkdirTemp dir parent = %q, want %q", filepath.Dir(dir), td)
	}

	f, err := CreateTemp("yolo-test-file-*")
	if err != nil {
		t.Fatalf("CreateTemp: %v", err)
	}
	name := f.Name()
	_ = f.Close()
	defer os.Remove(name)
	if filepath.Dir(name) != td {
		t.Errorf("CreateTemp file parent = %q, want %q", filepath.Dir(name), td)
	}
}

// TestNoProductionBareYoloTempCalls guards against new bare os.MkdirTemp("", "yolo-...")
// or os.CreateTemp("", "yolo-...") calls in production code under cmd/ and internal/.
// Ephemeral host scratch must go through paths.MkdirTemp / paths.CreateTemp / paths.TempRoot.
func TestNoProductionBareYoloTempCalls(t *testing.T) {
	repoRoot := filepath.Clean(filepath.Join("..", ".."))
	fset := token.NewFileSet()
	var violations []string

	// Allowlist for files outside this task's scope (Item #22 owns embeddedcache.go)
	// or socket-length-constrained sites if any are ever needed.
	allowFiles := map[string]bool{
		"internal/packload/embeddedcache.go": true,
	}

	for _, top := range []string{"cmd", "internal"} {
		root := filepath.Join(repoRoot, top)
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, rerr := filepath.Rel(repoRoot, path)
			if rerr != nil {
				return rerr
			}
			relSlash := filepath.ToSlash(rel)
			if d.IsDir() {
				switch relSlash {
				case "internal/testtmp", "internal/testsupport", "internal/testutil":
					return filepath.SkipDir
				}
				if d.Name() == "testdata" {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(d.Name(), ".go") || strings.HasSuffix(d.Name(), "_test.go") {
				return nil
			}
			if allowFiles[relSlash] {
				return nil
			}
			file, perr := parser.ParseFile(fset, path, nil, 0)
			if perr != nil {
				return perr
			}
			ast.Inspect(file, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok || len(call.Args) < 2 {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				pkg, ok := sel.X.(*ast.Ident)
				if !ok || pkg.Name != "os" {
					return true
				}
				if sel.Sel.Name != "MkdirTemp" && sel.Sel.Name != "CreateTemp" {
					return true
				}
				lit, ok := call.Args[0].(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING || lit.Value != `""` {
					return true
				}
				pat, ok := call.Args[1].(*ast.BasicLit)
				if ok && pat.Kind == token.STRING {
					p := strings.Trim(pat.Value, `"`)
					if strings.HasPrefix(p, "yolo-") || strings.HasPrefix(p, ".yolo-") || strings.HasPrefix(p, "loophole-proof-") {
						pos := fset.Position(call.Pos())
						violations = append(violations, relSlash+":"+strconv.Itoa(pos.Line)+": bare os."+sel.Sel.Name+`("", `+pat.Value+`) — use paths.`+sel.Sel.Name)
					}
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatalf("WalkDir(%s): %v", top, err)
		}
	}
	if len(violations) > 0 {
		t.Errorf("found bare production os.MkdirTemp/os.CreateTemp calls:\n  %s", strings.Join(violations, "\n  "))
	}
}
