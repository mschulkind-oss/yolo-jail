package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
)

// overrideJail points the jail environment at an empty home and pack root, so the programs surface
// sees a jail with no selected source-built programs. JAIL_HOME is set too: NewEnv reads it before HOME,
// so a HOME-only override would write records into the real home of the shell running the tests.
func overrideJail(t *testing.T) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("JAIL_HOME", os.Getenv("HOME"))
	t.Setenv("YOLO_PACK_ROOT", t.TempDir())
}

func TestProgramsOverrideClearIsIdempotent(t *testing.T) {
	overrideJail(t)
	var out, errw bytes.Buffer
	for range 2 {
		if rc := programsOverrideMain([]string{"clear", "mybin"}, &out, &errw, false); rc != 0 {
			t.Fatalf("clear mybin: rc=%d stderr=%q", rc, errw.String())
		}
	}
	if rc := programsOverrideMain([]string{"clear", "--all"}, &out, &errw, false); rc != 0 {
		t.Fatalf("clear --all: rc=%d stderr=%q", rc, errw.String())
	}
}

// TestProgramsOverrideSetRefusesUnselectedBin pins the set refusal: no selected pack builds mybin from
// source, so no override may be written for it.
func TestProgramsOverrideSetRefusesUnselectedBin(t *testing.T) {
	overrideJail(t)
	var out, errw bytes.Buffer
	rc := programsOverrideMain([]string{"set", "mybin", "/bin/sh"}, &out, &errw, false)
	if rc == 0 {
		t.Fatalf("set on an unselected bin succeeded; stdout=%q", out.String())
	}
	if !strings.Contains(errw.String(), "no selected pack builds mybin from source") {
		t.Fatalf("refusal does not name the cause: %q", errw.String())
	}
}

func TestProgramsOverrideLsWithNoRecords(t *testing.T) {
	overrideJail(t)
	var out, errw bytes.Buffer
	if rc := programsOverrideMain([]string{"ls"}, &out, &errw, false); rc != 0 {
		t.Fatalf("ls: rc=%d stderr=%q", rc, errw.String())
	}
	if !strings.Contains(out.String(), "no dev overrides") {
		t.Fatalf("ls with no records: %q", out.String())
	}
}

// TestDevOverrideResolveVerbRequiresBinAndOwner pins the resolver's argument contract: a call the
// launcher could not have made exits corrupt, never valid.
func TestDevOverrideResolveVerbRequiresBinAndOwner(t *testing.T) {
	overrideJail(t)
	var out, errw bytes.Buffer
	if rc := runDevOverrideResolve([]string{"--bin=mybin"}, &out, &errw); rc != entrypoint.DevOverrideResolveCorrupt {
		t.Fatalf("missing --owner: rc=%d, want %d", rc, entrypoint.DevOverrideResolveCorrupt)
	}
	if out.Len() != 0 {
		t.Fatalf("a refused resolve printed a target: %q", out.String())
	}
}

// overrideJailWithSourceBin is overrideJail plus one selected pack that builds mybin from source, so
// `set mybin` gets past the unselected-bin refusal and reaches the target checks. It returns the home.
func overrideJailWithSourceBin(t *testing.T) string {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	write := func(dir, manifest string) {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, dir, "pack.json"), []byte(manifest), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("mybin", `{"name":"mybin","contributes":[{"kind":"program","bin":"mybin","via":"npm","package":"mybin-pkg"}]}`)
	write("mypack", `{"name":"mypack","contributes":[{"kind":"program","bin":"mybin","via":"source",
		"fork_of":"mybin","source":"git+https://example.invalid/mybin?ref=main","build":"make install",
		"produces":[".local/bin/mybin"]}]}`)
	t.Setenv("HOME", home)
	t.Setenv("JAIL_HOME", home)
	t.Setenv("YOLO_PACK_ROOT", root)
	return home
}

// TestProgramsOverrideSetRefusesNonExecutableTarget pins that a target without an execute bit is refused
// at set time, so no record is written for it.
func TestProgramsOverrideSetRefusesNonExecutableTarget(t *testing.T) {
	overrideJailWithSourceBin(t)
	target := filepath.Join(t.TempDir(), "mybin")
	if err := os.WriteFile(target, []byte("#!/bin/sh\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var out, errw bytes.Buffer
	if rc := programsOverrideMain([]string{"set", "mybin", target}, &out, &errw, false); rc == 0 {
		t.Fatalf("set on a non-executable target succeeded; stdout=%q", out.String())
	}
	if !strings.Contains(errw.String(), "is not executable") {
		t.Fatalf("refusal does not name the cause: %q", errw.String())
	}
	if _, err := entrypoint.ReadDevOverrideFile(os.Getenv("HOME"), "mybin"); err == nil {
		t.Fatal("a refused set left a record behind")
	}
}

// TestProgramsOverrideSetRefusesTargetInsideGeneratedBin pins that a target inside ~/.yolo/bin is refused,
// because the launcher would exec back into itself.
func TestProgramsOverrideSetRefusesTargetInsideGeneratedBin(t *testing.T) {
	home := overrideJailWithSourceBin(t)
	binDir := filepath.Join(home, ".yolo", "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(binDir, "mybin")
	if err := os.WriteFile(target, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	var out, errw bytes.Buffer
	if rc := programsOverrideMain([]string{"set", "mybin", target}, &out, &errw, false); rc == 0 {
		t.Fatalf("set on a target inside ~/.yolo/bin succeeded; stdout=%q", out.String())
	}
	if !strings.Contains(errw.String(), "is inside") {
		t.Fatalf("refusal does not name the cause: %q", errw.String())
	}
}

// TestProgramsLsRendersDevOverrides pins the "Dev overrides" section of `yolo programs ls`: a record for a
// selected source-built bin shows its bin, health and target.
func TestProgramsLsRendersDevOverrides(t *testing.T) {
	home := overrideJailWithSourceBin(t)
	target := filepath.Join(t.TempDir(), "mybin")
	if err := os.WriteFile(target, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := entrypoint.WriteDevOverrideAtomic(home, entrypoint.NewDevOverrideRecord("mybin", "mypack", target, time.Unix(0, 0))); err != nil {
		t.Fatal(err)
	}
	var out, errw bytes.Buffer
	if rc := programsMain([]string{"ls"}, &out, &errw, false); rc != 0 {
		t.Fatalf("programs ls rc=%d: %s", rc, errw.String())
	}
	section := out.String()
	if i := strings.Index(section, "Dev overrides"); i < 0 {
		t.Fatalf("programs ls has no Dev overrides section:\n%s", section)
	} else {
		section = section[i:]
	}
	for _, want := range []string{"mybin", "ok", target} {
		if !strings.Contains(section, want) {
			t.Errorf("Dev overrides section missing %q:\n%s", want, section)
		}
	}
}
