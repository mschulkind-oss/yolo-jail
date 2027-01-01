package entrypoint

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// executableinventory_test.go pins CBT-D9 (docs/design/container-boot-and-teardown-perf.md §2.9):
// the inventory answers exactly as lookPathIn does, keys by directory rather than by name, reads
// each held directory at most once per boot pass, and never holds a directory the boot writes.

// writeExecutableFixture puts a program (or a non-executable file when exec is false) at path.
func writeExecutableFixture(t *testing.T, path string, exec bool) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	mode := os.FileMode(0o644)
	if exec {
		mode = 0o755
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"), mode); err != nil {
		t.Fatal(err)
	}
}

// TestInventoryAgreesWithLookPathIn: the inventory is an optimisation, so for every path and name
// it must return what the live walk returns, including the empty entries and absent names.
func TestInventoryAgreesWithLookPathIn(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	writeExecutableFixture(t, filepath.Join(a, "tool"), true)
	writeExecutableFixture(t, filepath.Join(b, "tool"), false)
	writeExecutableFixture(t, filepath.Join(b, "other"), true)
	inv := newExecInventory(NewEnv(map[string]string{"JAIL_HOME": t.TempDir()}))

	paths := []string{a, b, b + ":" + a, a + "::" + b, "", filepath.Join(t.TempDir(), "missing")}
	for _, p := range paths {
		for _, bin := range []string{"tool", "other", "absent", ""} {
			if got, want := inv.lookPath(p, bin), lookPathIn(p, bin); got != want {
				t.Errorf("lookPath(%q, %q) = %q, lookPathIn says %q", p, bin, got, want)
			}
		}
	}
}

// TestInventoryKeysByDirectoryNotName: two callers with different PATHs ask for the same name and
// each gets its own answer. A single name-to-path map would merge them (CBT-D9 point 1).
func TestInventoryKeysByDirectoryNotName(t *testing.T) {
	dirA, dirB := t.TempDir(), t.TempDir()
	writeExecutableFixture(t, filepath.Join(dirA, "tool"), true)
	writeExecutableFixture(t, filepath.Join(dirB, "tool"), false)
	inv := newExecInventory(NewEnv(map[string]string{"JAIL_HOME": t.TempDir()}))

	if got := inv.lookPath(dirB, "tool"); got != "" {
		t.Errorf("a PATH holding only the non-executable tool found %q", got)
	}
	if got := inv.lookPath(dirA, "tool"); got != filepath.Join(dirA, "tool") {
		t.Errorf("a PATH holding the executable tool found %q", got)
	}
	if got := inv.lookPath(dirB+":"+dirA, "tool"); got != filepath.Join(dirA, "tool") {
		t.Errorf("the walk must skip the non-executable entry and find dirA's, got %q", got)
	}
}

// TestInventoryReadsEachHeldDirOnce: a held directory is listed on first need only, however many
// names and PATHs ask about it.
func TestInventoryReadsEachHeldDirOnce(t *testing.T) {
	dir := t.TempDir()
	writeExecutableFixture(t, filepath.Join(dir, "tool"), true)
	inv := newExecInventory(NewEnv(map[string]string{"JAIL_HOME": t.TempDir()}))

	for i := 0; i < 5; i++ {
		inv.lookPath(dir, "tool")
		inv.lookPath(dir, "absent")
		inv.lookPath(dir+":"+dir, "tool")
	}
	if got := inv.readsByDir[filepath.Clean(dir)]; got != 1 {
		t.Errorf("held directory was read %d times, want 1", got)
	}
}

// TestInventoryNeverHoldsABootWrittenDir: a directory the boot writes is checked live, so a program
// the boot installs there after the inventory opened is seen (CBT-D9 point 4).
func TestInventoryNeverHoldsABootWrittenDir(t *testing.T) {
	e := NewEnv(map[string]string{"JAIL_HOME": t.TempDir()})
	inv := newExecInventory(e)
	dir := e.LaunchDir()

	if got := inv.lookPath(dir, "yolo-fixture-late"); got != "" {
		t.Fatalf("nothing is installed yet, found %q", got)
	}
	writeExecutableFixture(t, filepath.Join(dir, "yolo-fixture-late"), true)
	if got := inv.lookPath(dir, "yolo-fixture-late"); got != filepath.Join(dir, "yolo-fixture-late") {
		t.Errorf("a launcher written after the inventory opened was not seen, got %q", got)
	}
	if n := inv.readsByDir[filepath.Clean(dir)]; n != 0 {
		t.Errorf("boot-written directory was held (%d reads), want none", n)
	}
}

// TestAssertRequiredBinsAndLaunchersSeeAHomeInstall: a program installed only in the home satisfies
// a `program` need (no warning), and the same program declared as an install still gets its
// launcher. The home is not on the image's probe path, so it must not shadow its own launcher.
func TestAssertRequiredBinsAndLaunchersSeeAHomeInstall(t *testing.T) {
	home := t.TempDir()
	packRoot := t.TempDir()
	packDir := filepath.Join(packRoot, "homeinstalls")
	if err := os.MkdirAll(packDir, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := `{"name":"homeinstalls","contributes":[` +
		`{"kind":"program","bin":"yolo-fixture-homeneed"},` +
		`{"kind":"program","bin":"yolo-fixture-homeprog","via":"installer","url":"https://example/x.sh"}]}`
	if err := os.WriteFile(filepath.Join(packDir, "pack.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	e := NewEnv(map[string]string{"JAIL_HOME": home, "YOLO_PACK_ROOT": packRoot})
	writeExecutableFixture(t, filepath.Join(e.LocalBin(), "yolo-fixture-homeneed"), true)
	writeExecutableFixture(t, filepath.Join(e.LocalBin(), "yolo-fixture-homeprog"), true)

	var warnings strings.Builder
	e.Stderr = &warnings
	beginLaunchDirFamily(e)
	if err := GenerateAgentLaunchers(e); err != nil {
		t.Fatal(err)
	}
	AssertRequiredBins(e)

	if strings.Contains(warnings.String(), "yolo-fixture-homeneed") {
		t.Errorf("a need installed in the home was reported missing:\n%s", warnings.String())
	}
	if _, err := os.Stat(filepath.Join(e.LaunchDir(), "yolo-fixture-homeprog")); err != nil {
		t.Errorf("a program installed only in the home lost its launcher: %v", err)
	}
}

// TestBootPassReadsEachHeldDirOnceAcrossTheChain: the whole launcher chain in one pass (shims, the
// launchers, the required-bins probe) reads every held directory at most once.
func TestBootPassReadsEachHeldDirOnceAcrossTheChain(t *testing.T) {
	home := t.TempDir()
	packRoot := t.TempDir()
	e := NewEnv(map[string]string{"JAIL_HOME": home, "YOLO_PACK_ROOT": packRoot})
	writeExecutableFixture(t, filepath.Join(e.LocalBin(), "yolo-fixture-held"), true)

	beginLaunchDirFamily(e)
	if err := GenerateShims(e); err != nil {
		t.Fatal(err)
	}
	if err := GenerateAgentLaunchers(e); err != nil {
		t.Fatal(err)
	}
	AssertRequiredBins(e)

	if len(e.execInv.readsByDir) == 0 {
		t.Fatal("the chain read no directory through the inventory")
	}
	for dir, n := range e.execInv.readsByDir {
		if n > 1 {
			t.Errorf("held directory %s was read %d times in one pass, want at most 1", dir, n)
		}
	}
}
