package cli

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/reporoot"
	"github.com/mschulkind-oss/yolo-jail/internal/version"
)

// TestVersionHeaderNamesTheRunningVersion pins the header to the `--version` line: the same
// `yolo-jail <version>` string, resolved the same way, so a pasted log and `yolo --version` agree.
func TestVersionHeaderNamesTheRunningVersion(t *testing.T) {
	repoRes, _ := reporoot.Resolve(os.Getenv)
	want := "yolo-jail " + version.Get(repoRes.Root) + "\n"
	var buf bytes.Buffer
	writeVersionHeader(&buf)
	if got := buf.String(); got != want {
		t.Fatalf("header = %q, want %q", got, want)
	}
}

// TestPackPrepareStatusNamesTheVersionOnStderrOnly enters through packPrepare with the real argv:
// the header leads stderr, and stdout (the status the user reads) carries none of it.
func TestPackPrepareStatusNamesTheVersionOnStderrOnly(t *testing.T) {
	withHomeAndCwd(t)
	var out, errw bytes.Buffer
	if rc := packPrepare([]string{"status"}, &out, &errw, false); rc != 0 {
		t.Fatalf("status rc=%d: %s%s", rc, out.String(), errw.String())
	}
	if !strings.HasPrefix(errw.String(), "yolo-jail ") {
		t.Fatalf("stderr does not lead with the version header:\n%s", errw.String())
	}
	if strings.Contains(out.String(), "yolo-jail ") {
		t.Fatalf("version header leaked onto stdout:\n%s", out.String())
	}
}

// TestOperationalCommandsCallTheVersionHeader pins each call site by reading the command's own
// body: deleting the writeVersionHeader call from any of these entry points fails here, which a
// test of the helper alone would not catch. packPrepare is pinned inside its `status` case only.
func TestOperationalCommandsCallTheVersionHeader(t *testing.T) {
	fset := token.NewFileSet()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	bodies := map[string]*ast.BlockStmt{}
	var statusCase *ast.CaseClause
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			switch fn.Name.Name {
			case "runPrune", "hostApply", "packUpdate", "packUpgrade", "updateMain":
				bodies[fn.Name.Name] = fn.Body
			case "packPrepare":
				ast.Inspect(fn.Body, func(n ast.Node) bool {
					cc, ok := n.(*ast.CaseClause)
					if ok && len(cc.List) == 1 {
						if lit, ok := cc.List[0].(*ast.BasicLit); ok && lit.Kind == token.STRING {
							if s, _ := strconv.Unquote(lit.Value); s == "status" {
								statusCase = cc
							}
						}
					}
					return true
				})
			}
		}
	}
	for _, name := range []string{"runPrune", "hostApply", "packUpdate", "packUpgrade", "updateMain"} {
		body, ok := bodies[name]
		if !ok {
			t.Fatalf("%s not found in internal/cli", name)
		}
		if !callsWriteVersionHeader(body) {
			t.Errorf("%s does not call writeVersionHeader", name)
		}
	}
	if statusCase == nil {
		t.Fatal(`packPrepare has no "status" case`)
	}
	if !callsWriteVersionHeader(&ast.BlockStmt{List: statusCase.Body}) {
		t.Error(`packPrepare's "status" case does not call writeVersionHeader`)
	}
}

func callsWriteVersionHeader(n ast.Node) bool {
	found := false
	ast.Inspect(n, func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok {
			if id, ok := call.Fun.(*ast.Ident); ok && id.Name == "writeVersionHeader" {
				found = true
			}
		}
		return !found
	})
	return found
}
