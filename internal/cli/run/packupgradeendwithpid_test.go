package run

// packupgradedoorway_test.go pins startPackUpgradeDoorway's call site (docs/reference/host-daemon-ownership.md,
// HD-R1): the pack-upgrade daemon it starts must be handed the keeper's pid with --end-with-pid, so a
// keeper killed outright ends its daemon. A test of the daemon alone cannot see this caller: deleting
// the flag here would leave every daemon test green.

import (
	"go/ast"
	"go/token"
	"strconv"
	"testing"
)

// TestStartPackUpgradeDoorwayHandsTheDaemonItsKeepersPid is the call-site pin: the selfExecArgv call
// that builds the pack-upgrade daemon's argv carries "--end-with-pid" followed by os.Getpid().
func TestStartPackUpgradeDoorwayHandsTheDaemonItsKeepersPid(t *testing.T) {
	var argvCall *ast.CallExpr
	ast.Inspect(funcDecl(t, "loopholesruntime.go", "startPackUpgradeDoorway"), func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || argvCall != nil {
			return true
		}
		if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "selfExecArgv" {
			argvCall = call
		}
		return true
	})
	if argvCall == nil || len(argvCall.Args) != 1 {
		t.Fatal("startPackUpgradeDoorway no longer builds the daemon argv with selfExecArgv; re-anchor this pin, do not delete it")
	}
	lit, ok := argvCall.Args[0].(*ast.CompositeLit)
	if !ok {
		t.Fatal("the daemon argv is no longer a literal; re-anchor this pin")
	}
	var flagAt, pidAt token.Pos
	for i, elt := range lit.Elts {
		bl, ok := elt.(*ast.BasicLit)
		if !ok {
			continue
		}
		if s, err := strconv.Unquote(bl.Value); err == nil && s == "--end-with-pid" && i+1 < len(lit.Elts) {
			flagAt = bl.Pos()
			pidAt = lit.Elts[i+1].Pos()
			if call, ok := lit.Elts[i+1].(*ast.CallExpr); ok && skelCallee(call) == "Itoa" {
				if inner, ok := call.Args[0].(*ast.CallExpr); ok && skelCallee(inner) == "Getpid" {
					return
				}
			}
		}
	}
	t.Fatalf("startPackUpgradeDoorway's daemon argv lacks \"--end-with-pid\" with the keeper's pid (flag at %v, value at %v); the daemon would outlive a killed keeper", flagAt, pidAt)
}

func TestLoopbackDoorwayPackUpgradeCompanionArgs(t *testing.T) {
	found := map[string]bool{}
	ast.Inspect(funcDecl(t, "loopholesruntime.go", "startPackUpgradeDoorway"), func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "selfExecArgv" {
			return true
		}
		lit, ok := call.Args[0].(*ast.CompositeLit)
		if !ok {
			t.Fatal("daemon argv is not literal")
		}
		for i, elt := range lit.Elts {
			bl, ok := elt.(*ast.BasicLit)
			if !ok {
				continue
			}
			flag, _ := strconv.Unquote(bl.Value)
			want := map[string]string{"--live-files-dir": "liveFilesDir", "--pack-tree": "packTreeDir"}[flag]
			if want != "" && i+1 < len(lit.Elts) {
				value, ok := lit.Elts[i+1].(*ast.Ident)
				found[flag] = ok && value.Name == want
			}
		}
		return true
	})
	for _, flag := range []string{"--live-files-dir", "--pack-tree"} {
		if !found[flag] {
			t.Errorf("doorway argv lacks %s with launch path", flag)
		}
	}
}
