package messagegallery

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestBidirectionalOrphanGate verifies that every committed capture has a
// registered Scenario in its owning package and every registered Scenario has
// a committed capture (B9).
func TestBidirectionalOrphanGate(t *testing.T) {
	root, err := FindModuleRoot()
	if err != nil {
		t.Fatalf("find module root: %v", err)
	}
	if err := checkOrphanGate(root); err != nil {
		t.Fatal(err)
	}
}

// TestProductionImportGate verifies that no non-test Go file outside
// internal/messagegallery imports it and that `go list -deps ./cmd/yolo`
// excludes it (D6).
func TestProductionImportGate(t *testing.T) {
	root, err := FindModuleRoot()
	if err != nil {
		t.Fatalf("find module root: %v", err)
	}
	if err := checkProductionImportGate(root, true); err != nil {
		t.Fatal(err)
	}
}

func checkOrphanGate(repoRoot string) error {
	captures := make(map[string]Capture)
	capDir := filepath.Join(repoRoot, CapturesRelDir)
	if _, err := os.Stat(capDir); err == nil {
		err := filepath.WalkDir(capDir, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !strings.HasSuffix(d.Name(), ".json") {
				return nil
			}
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			c, err := ParseCapture(b)
			if err != nil {
				return fmt.Errorf("parse capture %s: %w", p, err)
			}
			if prev, dup := captures[c.ID]; dup {
				return fmt.Errorf("duplicate capture id %q in %s and %s", c.ID, prev.Domain, c.Domain)
			}
			captures[c.ID] = c
			return nil
		})
		if err != nil {
			return err
		}
	}

	registered := make(map[string]string) // id -> rel package dir
	fset := token.NewFileSet()
	err := walkRepoGoFiles(repoRoot, func(p, rel string) error {
		if !strings.HasSuffix(rel, "_test.go") {
			return nil
		}
		// Skip internal/messagegallery's own unit tests unless they register real scenarios.
		if strings.HasPrefix(rel, "internal/messagegallery/") {
			return nil
		}
		f, err := parser.ParseFile(fset, p, nil, parser.SkipObjectResolution)
		if err != nil {
			return fmt.Errorf("parse %s: %w", rel, err)
		}
		pkgRel := filepath.ToSlash(filepath.Dir(rel))
		for _, id := range extractRegisteredScenarioIDs(f) {
			if prev, dup := registered[id]; dup {
				return fmt.Errorf("duplicate scenario registration %q in %s and %s", id, prev, pkgRel)
			}
			registered[id] = pkgRel
		}
		return nil
	})
	if err != nil {
		return err
	}

	var errs []string
	for id, c := range captures {
		regPkg, ok := registered[id]
		if !ok {
			errs = append(errs, fmt.Sprintf("orphaned capture %s/%s.json: no registered Scenario in %s", c.Domain, id, c.OwnerPackage))
			continue
		}
		if c.OwnerPackage != regPkg {
			errs = append(errs, fmt.Sprintf("capture %q owner_package %q does not match registration package %q", id, c.OwnerPackage, regPkg))
		}
	}
	for id, pkgRel := range registered {
		if _, ok := captures[id]; !ok {
			errs = append(errs, fmt.Sprintf("uncaptured scenario registration %q in %s: no capture JSON found", id, pkgRel))
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("orphan gate failed: %s", strings.Join(errs, "; "))
	}
	return nil
}

func extractRegisteredScenarioIDs(f *ast.File) []string {
	var ids []string
	ast.Inspect(f, func(n ast.Node) bool {
		lit, ok := n.(*ast.CompositeLit)
		if !ok {
			return true
		}
		if !isScenarioTypeExpr(lit.Type) {
			return true
		}
		for _, elt := range lit.Elts {
			kv, ok := elt.(*ast.KeyValueExpr)
			if !ok {
				continue
			}
			key, ok := kv.Key.(*ast.Ident)
			if !ok || key.Name != "ID" {
				continue
			}
			bl, ok := kv.Value.(*ast.BasicLit)
			if !ok || bl.Kind != token.STRING {
				continue
			}
			if val, err := strconv.Unquote(bl.Value); err == nil && val != "" {
				ids = append(ids, val)
			}
		}
		return true
	})
	return ids
}

func isScenarioTypeExpr(expr ast.Expr) bool {
	switch t := expr.(type) {
	case *ast.Ident:
		return t.Name == "Scenario"
	case *ast.SelectorExpr:
		return t.Sel.Name == "Scenario"
	}
	return false
}

func checkProductionImportGate(repoRoot string, checkCmdYolo bool) error {
	targetImport := ModulePath + "/internal/messagegallery"
	fset := token.NewFileSet()
	var violations []string

	err := walkRepoGoFiles(repoRoot, func(p, rel string) error {
		if strings.HasSuffix(rel, "_test.go") {
			return nil
		}
		if strings.HasPrefix(rel, "internal/messagegallery/") {
			return nil
		}
		f, err := parser.ParseFile(fset, p, nil, parser.ImportsOnly)
		if err != nil {
			return fmt.Errorf("parse %s: %w", rel, err)
		}
		for _, imp := range f.Imports {
			val, err := strconv.Unquote(imp.Path.Value)
			if err == nil && val == targetImport {
				violations = append(violations, rel)
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if len(violations) > 0 {
		return fmt.Errorf("production-import gate failed: non-test files outside internal/messagegallery import it: %s", strings.Join(violations, ", "))
	}

	if checkCmdYolo {
		cmd := exec.Command("go", "list", "-deps", "./cmd/yolo")
		cmd.Dir = repoRoot
		out, err := cmd.Output()
		if err != nil {
			return fmt.Errorf("go list -deps ./cmd/yolo: %w", err)
		}
		for _, line := range strings.Split(string(out), "\n") {
			if strings.TrimSpace(line) == targetImport {
				return fmt.Errorf("production-import gate failed: ./cmd/yolo depends on %s", targetImport)
			}
		}
	}
	return nil
}

func walkRepoGoFiles(repoRoot string, fn func(absPath, relSlash string) error) error {
	return filepath.WalkDir(repoRoot, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			switch name {
			case ".git", "vendor", ".tillr", ".yolo", "node_modules":
				return filepath.SkipDir
			}
			if strings.HasPrefix(name, "dist") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(name, ".go") {
			return nil
		}
		rel, err := filepath.Rel(repoRoot, p)
		if err != nil {
			return err
		}
		return fn(p, filepath.ToSlash(rel))
	})
}

func TestOrphanGateDetectsOrphanAndUncaptured(t *testing.T) {
	tmp := t.TempDir()
	// Create minimal synthetic repo with a registered Scenario and no capture.
	testFile := filepath.Join(tmp, "internal", "sample", "sample_test.go")
	if err := os.MkdirAll(filepath.Dir(testFile), 0o755); err != nil {
		t.Fatal(err)
	}
	src := `package sample
import "github.com/mschulkind-oss/yolo-jail/internal/messagegallery"
var _ = messagegallery.Scenario{ID: "sample-one"}
`
	if err := os.WriteFile(testFile, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkOrphanGate(tmp); err == nil || !strings.Contains(err.Error(), "uncaptured scenario registration") {
		t.Fatalf("expected uncaptured scenario registration error, got: %v", err)
	}

	// Add matching capture -> should pass.
	capPath := CapturePath(tmp, "sample", "sample-one")
	if err := os.MkdirAll(filepath.Dir(capPath), 0o755); err != nil {
		t.Fatal(err)
	}
	cap := Capture{
		Schema:        Schema,
		ID:            "sample-one",
		Title:         "Sample",
		Domain:        "sample",
		Story:         "Sample story.",
		OwnerPackage:  "internal/sample",
		OwnerTest:     "TestSample",
		Entry:         "sample.Entry",
		EvidenceClass: EvidenceCaller,
		Support:       SupportSupported,
		Outcome:       OutcomeDoesNotAsk,
	}
	b, err := Encode(cap)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(capPath, b, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkOrphanGate(tmp); err != nil {
		t.Fatalf("expected matching registration and capture to pass, got: %v", err)
	}

	// Add an orphaned capture -> should fail.
	orphanPath := CapturePath(tmp, "sample", "orphan-two")
	cap.ID = "orphan-two"
	b2, err := Encode(cap)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(orphanPath, b2, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkOrphanGate(tmp); err == nil || !strings.Contains(err.Error(), "orphaned capture") {
		t.Fatalf("expected orphaned capture error, got: %v", err)
	}
}

func TestProductionImportGateDetectsNonTestImport(t *testing.T) {
	tmp := t.TempDir()
	badFile := filepath.Join(tmp, "internal", "bad", "bad.go")
	if err := os.MkdirAll(filepath.Dir(badFile), 0o755); err != nil {
		t.Fatal(err)
	}
	src := `package bad
import _ "github.com/mschulkind-oss/yolo-jail/internal/messagegallery"
`
	if err := os.WriteFile(badFile, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkProductionImportGate(tmp, false); err == nil || !strings.Contains(err.Error(), "internal/bad/bad.go") {
		t.Fatalf("expected production-import gate failure naming internal/bad/bad.go, got: %v", err)
	}
}
