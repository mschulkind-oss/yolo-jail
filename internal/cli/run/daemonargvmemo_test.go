package run

// daemonargvmemo_test.go pins resolveDaemonArgv's memo (stableDaemonArgv): the template's expansion
// is reused for the same name, path, home and template, while the mutable tokens are still read
// from this launch on every call and the pinned yolo is still checked before every exec.

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
)

func TestRepeatedDaemonArgvResolutionReusesTheStableExpansion(t *testing.T) {
	f := newSupervisedFixture(t)
	f.o.Workspace = t.TempDir()
	pin := shellPin(t)
	f.o.helperPin = &pin
	spec := jsonx.NewOrderedMap()
	spec.Set("command", []any{"yolo", "internal", "daemon", "x", "{socket}"})
	first, ok := f.o.resolveDaemonArgv("x", spec, "/tmp/x.sock")
	if !ok {
		t.Fatalf("the daemon was refused:\n%s", f.terminal.String())
	}
	second, ok := f.o.resolveDaemonArgv("x", spec, "/tmp/x.sock")
	if !ok || !reflect.DeepEqual(first, second) {
		t.Fatalf("a repeated resolution gave %v (ok=%v), want %v", second, ok, first)
	}
	if len(f.o.daemonArgvStable) != 1 {
		t.Errorf("%d expansions are remembered, want the one template", len(f.o.daemonArgvStable))
	}
	if got := second[len(second)-1]; got != "/tmp/x.sock" {
		t.Errorf("the memoized expansion lost the endpoint: last word %q", got)
	}
	other, ok := f.o.resolveDaemonArgv("x", spec, "/tmp/other.sock")
	if !ok || other[len(other)-1] != "/tmp/other.sock" {
		t.Errorf("a changed path was not resolved: %v (ok=%v)", other, ok)
	}
	if len(f.o.daemonArgvStable) != 2 {
		t.Errorf("%d expansions are remembered, want one per path", len(f.o.daemonArgvStable))
	}
}

// The pinned yolo is checked before every exec: a memoized argv is not exec'd once the pin is gone.
func TestDaemonArgvMemoKeepsThePinCheck(t *testing.T) {
	f := newSupervisedFixture(t)
	f.o.Workspace = t.TempDir()
	pin := shellPin(t)
	f.o.helperPin = &pin
	spec := jsonx.NewOrderedMap()
	spec.Set("command", []any{"yolo", "internal", "daemon", "x", "{socket}"})
	if _, ok := f.o.resolveDaemonArgv("x", spec, "/tmp/x.sock"); !ok {
		t.Fatalf("the daemon was refused with its pin:\n%s", f.terminal.String())
	}
	f.o.helperPin = nil
	if argv, ok := f.o.resolveDaemonArgv("x", spec, "/tmp/x.sock"); ok {
		t.Fatalf("a memoized argv resolved %v with no pin", argv)
	}
	if out := f.terminal.String(); !strings.Contains(out, "Not starting host service") && !strings.Contains(out, "reinstall") {
		t.Errorf("the refusal on the memo hit names no step:\n%s", out)
	}
}

// A changed scope file is read fresh on every call, memo or not.
func TestDaemonArgvMemoPicksUpAChangedScopeFile(t *testing.T) {
	f := newSupervisedFixture(t)
	f.o.Workspace = t.TempDir()
	spec := jsonx.NewOrderedMap()
	spec.Set("command", []any{"/usr/bin/true", "--scope", "{repository_scope}"})
	first := filepath.Join(t.TempDir(), "first.json")
	second := filepath.Join(t.TempDir(), "second.json")
	f.o.scopeFiles = map[string]string{"x": first}
	argv, ok := f.o.resolveDaemonArgv("x", spec, "/tmp/x.sock")
	if !ok || argv[len(argv)-1] != first {
		t.Fatalf("the first scope was not substituted: %v (ok=%v)", argv, ok)
	}
	f.o.scopeFiles["x"] = second
	argv, ok = f.o.resolveDaemonArgv("x", spec, "/tmp/x.sock")
	if !ok || argv[len(argv)-1] != second {
		t.Fatalf("the changed scope file was not picked up: %v (ok=%v)", argv, ok)
	}
}

// A clean argv remembered for a template is not kept once {repository_scope} names a daemon program
// inside the workspace: the placement rule refuses it on the first call and on a repeated one.
func TestDaemonArgvMemoRefusesAScopeThatMovesTheProgramIntoTheWorkspace(t *testing.T) {
	f := newSupervisedFixture(t)
	f.o.Workspace = t.TempDir()
	spec := jsonx.NewOrderedMap()
	spec.Set("command", []any{"{repository_scope}", "{socket}"})
	f.o.scopeFiles = map[string]string{"x": filepath.Join(t.TempDir(), "true")}
	if _, ok := f.o.resolveDaemonArgv("x", spec, "/tmp/x.sock"); !ok {
		t.Fatalf("a clean program was refused:\n%s", f.terminal.String())
	}
	f.o.scopeFiles["x"] = filepath.Join(f.o.Workspace, "daemon.sh")
	for call := range 2 {
		if argv, ok := f.o.resolveDaemonArgv("x", spec, "/tmp/x.sock"); ok {
			t.Fatalf("call %d: a daemon program inside the workspace was started as %v", call+1, argv)
		}
	}
	if out := f.terminal.String(); !strings.Contains(out, "Refusing to start host service") {
		t.Errorf("the refusal names no step:\n%s", out)
	}
}

// A changed {launch_input} file path is picked up on the next call with the same template.
func TestDaemonArgvMemoPicksUpAChangedLaunchInputPath(t *testing.T) {
	f := newSupervisedFixture(t)
	f.o.Workspace = t.TempDir()
	spec := jsonx.NewOrderedMap()
	spec.Set("command", []any{"/usr/bin/true", "--input", "{launch_input}", "{socket}"})
	first := filepath.Join(t.TempDir(), "first.json")
	second := filepath.Join(t.TempDir(), "second.json")
	f.o.launchInputFiles = map[string]string{"x": first}
	argv, ok := f.o.resolveDaemonArgv("x", spec, "/tmp/x.sock")
	if !ok || argv[2] != first {
		t.Fatalf("the first launch input was not substituted: %v (ok=%v)", argv, ok)
	}
	f.o.launchInputFiles["x"] = second
	argv, ok = f.o.resolveDaemonArgv("x", spec, "/tmp/x.sock")
	if !ok || argv[2] != second {
		t.Fatalf("the changed launch input path was not picked up: %v (ok=%v)", argv, ok)
	}
}
