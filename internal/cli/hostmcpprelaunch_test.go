package cli

// hostmcpprelaunch_test.go pins HMA-D3 at the launch (docs/design/host-mcp-auth-delivery.md): the
// early canonical refresh hostOncePreLaunch starts before hostApplyGate, its inside-a-jail no-op,
// its wait-expiry behavior, and the call-site order in hostLaunch.

import (
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

// c2: inside a jail the early refresh never starts, so no provider is contacted and no record is
// read for a refresh. The fixture is a real expired record, so a started pass would reach the
// provider. Deleting the config.InJail() guard fails here.
func TestHostOncePreLaunchStartsNothingInsideAJail(t *testing.T) {
	t.Setenv("YOLO_VERSION", "")
	f := newHostOnceRenewFixture(t, "claude", false, hostOnceRotating)
	home := hostOnceHome(t, f)
	claude := loadHostOncePack(t, "claude")
	f.seed(t, home, claude, hostOnceExpired())

	t.Setenv("YOLO_VERSION", "jail-test")
	var errs strings.Builder
	pass, after := hostOncePreLaunch(&errs, nil, "claude")
	if pass != nil {
		t.Fatal("a jail started the early refresh; the jail must never refresh on the host")
	}
	after()
	if n := f.refreshes.Load(); n != 0 {
		t.Fatalf("the jail contacted the provider %d times, want none", n)
	}
	if errs.Len() != 0 {
		t.Errorf("the jail printed a pre-launch notice:\n%s", errs.String())
	}
}

// c2: a refresh still running after oncePreLaunchWait is named on stderr with the server and
// `yolo mcp-auth status`, carries no token, and is not cancelled: its 30-second context stays live
// until Finish, which returns nil and commits the rotated refresh token. The provider does not
// answer until the test releases it, so the pass is slow by construction, not by timing.
// Breaking the pass context (for example bounding it by oncePreLaunchWait) fails the Finish check.
func TestHostOncePreLaunchWaitExpiryKeepsThePassAndNamesIt(t *testing.T) {
	t.Setenv("YOLO_VERSION", "")
	prevWait := oncePreLaunchWait
	oncePreLaunchWait = 10 * time.Millisecond
	t.Cleanup(func() { oncePreLaunchWait = prevWait })
	release := make(chan struct{})
	f := newHostOnceRenewFixture(t, "claude", false, func(w http.ResponseWriter, r *http.Request) {
		<-release
		hostOnceRotating(w, r)
	})
	// Registered after the fixture's server close, so it runs first (cleanups are LIFO): a failure
	// before the explicit release must not leave the provider blocked, or the server close hangs.
	var releaseOnce sync.Once
	releaseProvider := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(releaseProvider)
	home := hostOnceHome(t, f)
	claude := loadHostOncePack(t, "claude")
	f.seed(t, home, claude, hostOnceExpired())

	var errs strings.Builder
	pass, after := hostOncePreLaunch(&errs, nil, "claude")
	if pass == nil {
		t.Fatal("no pre-launch pass for an expired record")
	}
	notice := errs.String()
	for _, want := range []string{"the refresh of slack is still running after", "the launch goes on", "`yolo mcp-auth status`"} {
		if !strings.Contains(notice, want) {
			t.Errorf("the wait-expiry notice lacks %q:\n%s", want, notice)
		}
	}
	for _, secret := range []string{"at-old", "rt-old", "at-new", "rt-rotated"} {
		if strings.Contains(notice, secret) {
			t.Errorf("the wait-expiry notice carries token %q", secret)
		}
	}

	releaseProvider()
	if err := pass.Finish(); err != nil {
		t.Fatalf("Finish = %v; the pass was cancelled instead of kept running", err)
	}
	after()
	if rec := f.record(t); rec.RefreshToken != "rt-rotated" {
		t.Fatalf("refresh token = %q after Finish, want the rotated one committed before exit", rec.RefreshToken)
	}
}

// c3: yolo host (hostLaunch) runs hostOncePreLaunch before hostApplyGate. The gate reads the
// canonical record, so a refresh that runs after it would strip the header route of a server the
// one sign-in covers. The test reads host.go's syntax tree, so deleting the call or moving it past
// the gate fails here, with no timing involved.
func TestHostOncePreLaunchRunsBeforeTheApplyGate(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "host.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var launch *ast.FuncDecl
	for _, decl := range file.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Name.Name == "hostLaunch" {
			launch = fn
		}
	}
	if launch == nil {
		t.Fatal("hostLaunch is not in host.go")
	}
	preLaunch, gate := token.NoPos, token.NoPos
	ast.Inspect(launch.Body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		ident, ok := call.Fun.(*ast.Ident)
		if !ok {
			return true
		}
		switch ident.Name {
		case "hostOncePreLaunch":
			if preLaunch == token.NoPos {
				preLaunch = call.Pos()
			}
		case "hostApplyGate":
			if gate == token.NoPos {
				gate = call.Pos()
			}
		}
		return true
	})
	if preLaunch == token.NoPos {
		t.Fatal("hostLaunch no longer calls hostOncePreLaunch; the gate would read a token the early refresh has not renewed")
	}
	if gate == token.NoPos {
		t.Fatal("hostLaunch no longer calls hostApplyGate")
	}
	if preLaunch > gate {
		t.Fatal("hostLaunch runs hostApplyGate before hostOncePreLaunch; the early refresh must come first")
	}
}

// c2: a pass still running when yolo host exits must be Finished before the process ends, or the
// rotated refresh token is lost. hostLaunch therefore defers preLaunch.Finish() as a top-level
// statement right after hostOncePreLaunch, so every later return runs it. The test reads host.go's
// syntax tree: deleting the defer, or moving it after hostApplyGate (whose refusal returns early),
// fails here. The helper TestHostOncePreLaunchWaitExpiryKeepsThePassAndNamesIt already calls
// Finish itself, so it cannot see the launch's call.
func TestHostLaunchFinishesThePreLaunchPassBeforeExit(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "host.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var launch *ast.FuncDecl
	for _, decl := range file.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Name.Name == "hostLaunch" {
			launch = fn
		}
	}
	if launch == nil {
		t.Fatal("hostLaunch is not in host.go")
	}
	callPos := func(name string) token.Pos {
		pos := token.NoPos
		for _, stmt := range launch.Body.List {
			ast.Inspect(stmt, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok || pos != token.NoPos {
					return pos == token.NoPos
				}
				if ident, ok := call.Fun.(*ast.Ident); ok && ident.Name == name {
					pos = call.Pos()
				}
				return true
			})
		}
		return pos
	}
	preLaunch := callPos("hostOncePreLaunch")
	gate := callPos("hostApplyGate")
	if preLaunch == token.NoPos || gate == token.NoPos {
		t.Fatal("hostLaunch no longer calls hostOncePreLaunch and hostApplyGate")
	}

	deferPos := token.NoPos
	for _, stmt := range launch.Body.List {
		def, ok := stmt.(*ast.DeferStmt)
		if !ok {
			continue
		}
		lit, ok := def.Call.Fun.(*ast.FuncLit)
		if !ok {
			continue
		}
		ast.Inspect(lit.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "Finish" {
				return true
			}
			if x, ok := sel.X.(*ast.Ident); ok && x.Name == "preLaunch" {
				deferPos = def.Pos()
			}
			return true
		})
	}
	if deferPos == token.NoPos {
		t.Fatal("hostLaunch does not defer preLaunch.Finish() at top level; a launch that exits during a slow refresh loses the rotated token")
	}
	if deferPos < preLaunch {
		t.Fatal("hostLaunch defers preLaunch.Finish() before hostOncePreLaunch creates the pass")
	}
	if deferPos > gate {
		t.Fatal("hostLaunch defers preLaunch.Finish() only after hostApplyGate, whose refusal returns early without finishing the pass")
	}
}
