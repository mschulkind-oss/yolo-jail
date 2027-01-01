package run

import (
	"bytes"
	"go/ast"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

// TestTheHostServicePlanIsComputedOncePerLaunch pins the call sites that hand a launch's host
// service plan to both its disclosure and its plan: the container launch (runContainer) and the
// macos-user keeper spawn (startMacosUserKeeper). Each computes hostServiceNames exactly once, into
// one variable, and that same variable is the argument both discloseLoopholes (as its plan) and
// plannedLoopholeNamesFrom receive. Passing nil to the disclosure, recomputing in the planner, or
// planning from a different value turns this red.
func TestTheHostServicePlanIsComputedOncePerLaunch(t *testing.T) {
	for _, c := range []struct{ file, fn string }{
		{"run.go", "runContainer"},
		{"keeperspawn.go", "startMacosUserKeeper"},
	} {
		fn := funcDecl(t, c.file, c.fn)
		var computedInto []string // names assigned from hostServiceNames(...)
		var computed, replanned int
		var disclosedWith, plannedFrom []string // identifier arguments handed to each consumer
		var disclosures, plans int
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.AssignStmt:
				if len(x.Lhs) == 1 && len(x.Rhs) == 1 && isCallTo(x.Rhs[0], "hostServiceNames") {
					if id, ok := x.Lhs[0].(*ast.Ident); ok {
						computedInto = append(computedInto, id.Name)
					}
				}
			case *ast.CallExpr:
				switch {
				case isCallTo(x, "hostServiceNames"):
					computed++
				case isCallTo(x, "plannedLoopholeNames"):
					replanned++
				case isCallTo(x, "discloseLoopholes"):
					disclosures++
					disclosedWith = append(disclosedWith, argIdents(x)...)
				case isCallTo(x, "plannedLoopholeNamesFrom"):
					plans++
					plannedFrom = append(plannedFrom, argIdents(x)...)
				}
			}
			return true
		})
		if computed != 1 || len(computedInto) != 1 {
			t.Fatalf("%s.%s computes hostServiceNames %d times (assigned into %v), want exactly once into one variable", c.file, c.fn, computed, computedInto)
		}
		if replanned != 0 {
			t.Errorf("%s.%s asks plannedLoopholeNames again (%d calls); it must plan from the value it computed", c.file, c.fn, replanned)
		}
		want := computedInto[0]
		if disclosures != 1 || !slices.Contains(disclosedWith, want) {
			t.Errorf("%s.%s hands discloseLoopholes %v (%d calls), want the computed %q", c.file, c.fn, disclosedWith, disclosures, want)
		}
		if plans != 1 || !slices.Contains(plannedFrom, want) {
			t.Errorf("%s.%s plans from %v (%d calls), want the computed %q", c.file, c.fn, plannedFrom, plans, want)
		}
	}
}

// isCallTo reports whether n is a call whose function is named name (as a selector or identifier).
func isCallTo(n ast.Node, name string) bool {
	var call *ast.CallExpr
	switch x := n.(type) {
	case *ast.CallExpr:
		call = x
	default:
		return false
	}
	switch f := call.Fun.(type) {
	case *ast.SelectorExpr:
		return f.Sel.Name == name
	case *ast.Ident:
		return f.Name == name
	}
	return false
}

// argIdents is the names of the identifier arguments of a call.
func argIdents(call *ast.CallExpr) []string {
	var names []string
	for _, a := range call.Args {
		if id, ok := a.(*ast.Ident); ok {
			names = append(names, id.Name)
		}
	}
	return names
}

// TestTheDisclosureNamesOnlyThePlanItIsHanded: discloseLoopholes reads the plan it is given and
// nothing else, so one computed plan is what both readers see. Two consecutive launches with the
// same config print identical disclosures: nothing is saved across launches.
func TestTheDisclosureNamesOnlyThePlanItIsHanded(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	emptyLoopholeDirs(t)
	isolatePackModules(t)

	on := writeRealLoopholePack(t, "acme", "acme-on", `{
		"name": "acme-on", "transport": "none",
		"host_daemon": {"cmd": ["python3", "{loophole_dir}/on-daemon.py"], "publishes": "socket"}
	}`)
	packs := []*packload.Pack{on}
	startingLoopholePacks(packs...)

	cfg := newConfig()
	disclose := func(starting []string) string {
		var buf bytes.Buffer
		o := &Options{}
		fillDefaults(o)
		o.Stderr = &buf
		o.Stdout = &buf
		o.PathExists = func(string) bool { return false }
		o.discloseLoopholes("podman", cfg, packs, starting, nil)
		return buf.String()
	}

	// The plan a launch computes once is the one its disclosure names.
	o := &Options{}
	fillDefaults(o)
	plan := o.hostServiceNames("podman", cfg)
	if len(plan) == 0 {
		t.Fatalf("the pack's daemon is not in this launch's plan: %v", plan)
	}
	if got := disclose(plan); !strings.Contains(got, "on-daemon.py") {
		t.Errorf("the disclosure does not name the plan it was handed:\n%s", got)
	}
	// Handed an empty plan, it names nothing: it does not recompute one behind the caller's back.
	if got := disclose(nil); strings.Contains(got, "on-daemon.py") {
		t.Errorf("the disclosure names a daemon outside the plan it was handed:\n%s", got)
	}
	// Two consecutive launches with the same config print the same disclosure.
	first, second := disclose(plan), disclose(o.hostServiceNames("podman", cfg))
	if first != second {
		t.Errorf("two launches disclosed differently:\nfirst:\n%s\nsecond:\n%s", first, second)
	}
}

// TestSealedLaunchPlansNoHostService: the sealed rule survives the hand-off. A sealed launch plans
// nothing, whatever plan it is handed; an unsealed one plans exactly the plan it computed.
func TestSealedLaunchPlansNoHostService(t *testing.T) {
	plan := []string{"acme-on"}
	sealed := &Options{Sealed: true}
	if got := sealed.plannedLoopholeNamesFrom(plan); got != nil {
		t.Errorf("a sealed launch plans %v, want none", got)
	}
	open := &Options{}
	if got := open.plannedLoopholeNamesFrom(plan); len(got) != 1 || got[0] != "acme-on" {
		t.Errorf("an unsealed launch plans %v, want the computed plan [acme-on]", got)
	}
}
