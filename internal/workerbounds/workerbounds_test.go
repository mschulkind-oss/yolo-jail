// Package workerbounds pins GOOD-CITIZEN §4.5's CPU-quota rule: a default worker count comes from
// runtime.GOMAXPROCS(0), never runtime.NumCPU, and go.mod declares a Go that follows a container's
// CPU quota (Go 1.25+).
package workerbounds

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

// numCPUAllowed names each use of runtime.NumCPU that states the machine's size instead of sizing a
// job count. The key is "file::enclosing function", so a second use in the same file fails, and an
// entry that matches no use fails too.
var numCPUAllowed = map[string]string{
	// RealDeps passes runtime.NumCPU as HostCPUs, which caps a declared resources.cpus at this Mac's CPU count.
	"internal/macosuser/orchestrator.go::RealDeps": "cap on declared cpus (host capacity, not a default)",
	// cpuCount is the base of a cgroup cpu_pct percentage, which is a share of the host's CPUs.
	"internal/cgd/cgd.go::cpuCount": "cgroup cpu_pct base (host capacity, not a worker count)",
	// numCPU sizes the Apple Container virtual machine's default cpus (appliedResourceLimits in
	// backendcaps.go), a machine-size use that GOOD-CITIZEN §4.5.1 exempts; it is not a worker count.
	"internal/cli/run/helpers.go::numCPU": "Apple Container VM sizing in appliedResourceLimits (machine size, not a worker count)",
}

// machineSizeHelpers are the functions that wrap runtime.NumCPU for a machine-size use. Each may be
// called from exactly one function; a caller anywhere else could hand the machine's size to a worker count.
var machineSizeHelpers = map[string]string{
	"numCPU":   "internal/cli/run/backendcaps.go::appliedResourceLimits",
	"cpuCount": "internal/cgd/ops.go::prepareJob",
}

// useSite is one reference to a name, and the top-level function or package-level declaration around it.
type useSite struct {
	Line int
	Func string
}

// numCPUUses parses one Go source file and returns every reference to NumCPU from the package imported
// as "runtime": a selector under the default name, an alias or a dot import, called or used as a value.
// A mention in a comment or a string is not a reference. It fails on a file that does not parse.
func numCPUUses(name string, src []byte) ([]useSite, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	local := map[string]bool{}
	dot := false
	for _, imp := range f.Imports {
		path, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			return nil, err
		}
		if path != "runtime" {
			continue
		}
		switch {
		case imp.Name == nil:
			local["runtime"] = true
		case imp.Name.Name == ".":
			dot = true
		case imp.Name.Name == "_":
		default:
			local[imp.Name.Name] = true
		}
	}
	if len(local) == 0 && !dot {
		return nil, nil
	}
	var uses []useSite
	for _, decl := range f.Decls {
		owner := ""
		if fd, ok := decl.(*ast.FuncDecl); ok {
			owner = fd.Name.Name
		}
		selected := map[*ast.Ident]bool{}
		ast.Inspect(decl, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.FuncDecl:
				selected[x.Name] = true
			case *ast.SelectorExpr:
				selected[x.Sel] = true
				if id, ok := x.X.(*ast.Ident); ok && local[id.Name] && x.Sel.Name == "NumCPU" {
					uses = append(uses, useSite{fset.Position(x.Sel.Pos()).Line, owner})
				}
			case *ast.Ident:
				if dot && x.Name == "NumCPU" && !selected[x] {
					uses = append(uses, useSite{fset.Position(x.Pos()).Line, owner})
				}
			}
			return true
		})
	}
	return uses, nil
}

// helperCalls returns every reference to the package-level function callee in one Go source file, with
// the function around it. The declaration itself and selectors named callee are not references.
func helperCalls(name, callee string, src []byte) ([]useSite, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	var refs []useSite
	for _, decl := range f.Decls {
		owner := ""
		if fd, ok := decl.(*ast.FuncDecl); ok {
			owner = fd.Name.Name
		}
		selected := map[*ast.Ident]bool{}
		ast.Inspect(decl, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.FuncDecl:
				selected[x.Name] = true
			case *ast.SelectorExpr:
				selected[x.Sel] = true
			case *ast.Ident:
				if x.Name == callee && !selected[x] {
					refs = append(refs, useSite{fset.Position(x.Pos()).Line, owner})
				}
			}
			return true
		})
	}
	return refs, nil
}

// walkSources calls fn with the slash-separated path and source of each non-test Go file under internal/
// and cmd/, whatever its build tags.
func walkSources(t *testing.T, fn func(rel string, src []byte)) {
	t.Helper()
	root := filepath.Join("..", "..")
	for _, top := range []string{"internal", "cmd"} {
		err := filepath.WalkDir(filepath.Join(root, top), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			src, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			fn(filepath.ToSlash(rel), src)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestNoDefaultWorkerCountUsesNumCPU(t *testing.T) {
	used := map[string]bool{}
	var violations, callers []string
	walkSources(t, func(rel string, src []byte) {
		uses, err := numCPUUses(rel, src)
		if err != nil {
			t.Fatalf("%s does not parse, so the NumCPU search cannot check it: %v", rel, err)
		}
		for _, u := range uses {
			key := rel + "::" + u.Func
			if _, ok := numCPUAllowed[key]; ok {
				used[key] = true
				continue
			}
			violations = append(violations, key+":"+strconv.Itoa(u.Line))
		}
		for helper, allowed := range machineSizeHelpers {
			refs, err := helperCalls(rel, helper, src)
			if err != nil {
				t.Fatalf("%s does not parse: %v", rel, err)
			}
			for _, r := range refs {
				if key := rel + "::" + r.Func; key != allowed {
					callers = append(callers, key+":"+strconv.Itoa(r.Line)+" calls "+helper)
				}
			}
		}
	})
	for key := range numCPUAllowed {
		if !used[key] {
			violations = append(violations, "stale exemption "+key+" matches no runtime.NumCPU use")
		}
	}
	if len(violations) > 0 {
		t.Fatalf("runtime.NumCPU used outside the exempt list (use runtime.GOMAXPROCS(0) for a default worker count, "+
			"or add file::function to numCPUAllowed with its reason): %v", violations)
	}
	if len(callers) > 0 {
		t.Fatalf("a machine-size helper is called outside its one allowed caller (a worker count must not take the "+
			"machine's size): %v", callers)
	}
}

// TestNumCPUSearchFindsEveryFormOfTheRuntimeCall runs the same search on source for each form the guard
// must catch or pass. want lists the enclosing function of each reported use, in order.
func TestNumCPUSearchFindsEveryFormOfTheRuntimeCall(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want []string
	}{
		{"default import", `package p
import "runtime"
func f() int { return runtime.NumCPU() }
`, []string{"f"}},
		{"goruntime alias", `package p
import goruntime "runtime"
func f() int { return goruntime.NumCPU() }
`, []string{"f"}},
		{"another alias", `package p
import rt "runtime"
func f() int { return rt.NumCPU() }
`, []string{"f"}},
		{"dot import", `package p
import . "runtime"
func f() int { return NumCPU() }
`, []string{"f"}},
		{"used as a value", `package p
import "runtime"
var hostCPUs = runtime.NumCPU
`, []string{""}},
		{"closure inside a function", `package p
import "runtime"
func runDAG() { go func() { _ = runtime.NumCPU() }() }
`, []string{"runDAG"}},
		{"second use in one file", `package p
import "runtime"
func numCPU() int { return runtime.NumCPU() }
func other() int { return runtime.NumCPU() }
`, []string{"numCPU", "other"}},
		{"comment and string only", `package p
import "runtime"
// runtime.NumCPU is the machine's size
func f() string { _ = runtime.GOMAXPROCS(0); return "runtime.NumCPU" }
`, nil},
		{"NumCPU from another package", `package p
import "example.com/cpu"
func f() int { return cpu.NumCPU() }
`, nil},
		{"dot import with another NumCPU selector", `package p
import . "runtime"
import "example.com/cpu"
func f() int { return cpu.NumCPU() }
`, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			uses, err := numCPUUses("p.go", []byte(tc.src))
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, u := range uses {
				got = append(got, u.Func)
			}
			if strings.Join(got, ",") != strings.Join(tc.want, ",") {
				t.Fatalf("uses in %q: got %q, want %q", tc.name, got, tc.want)
			}
		})
	}
}

func TestNumCPUSearchFailsOnAFileThatDoesNotParse(t *testing.T) {
	if _, err := numCPUUses("bad.go", []byte("package p\nfunc f( {\n")); err == nil {
		t.Fatal("a file that does not parse was not reported")
	}
}

func TestOnlyTheAllowedCallerCallsAMachineSizeHelper(t *testing.T) {
	src := `package p
func numCPU() int { return 1 }
func appliedResourceLimits() int { return numCPU() }
func startWorkers() int { return numCPU() }
`
	refs, err := helperCalls("p.go", "numCPU", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range refs {
		got = append(got, r.Func)
	}
	if strings.Join(got, ",") != "appliedResourceLimits,startWorkers" {
		t.Fatalf("callers of numCPU: got %q", got)
	}
}

func TestGoDirectiveFollowsCPUQuota(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(line, "go "); ok {
			parts := strings.Split(strings.TrimSpace(v), ".")
			if len(parts) < 2 {
				t.Fatalf("go.mod go directive %q", line)
			}
			major, _ := strconv.Atoi(parts[0])
			minor, _ := strconv.Atoi(parts[1])
			if major < 1 || (major == 1 && minor < 25) {
				t.Fatalf("go.mod declares go %s; GOMAXPROCS follows the CPU quota only from Go 1.25", v)
			}
			return
		}
	}
	t.Fatal("go.mod has no go directive")
}
