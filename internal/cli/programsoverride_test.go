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
	for _, want := range []string{"mybin", "ok", target, "owner mypack"} {
		if !strings.Contains(section, want) {
			t.Errorf("Dev overrides section missing %q:\n%s", want, section)
		}
	}
}

// TestProgramsOverrideStatusAliasMatchesProgramsLs pins c4 and c5 together: `status` is an alias of `ls`,
// and both listings print the owner pack and health of each row through one renderer.
func TestProgramsOverrideStatusAliasMatchesProgramsLs(t *testing.T) {
	home := overrideJailWithSourceBin(t)
	target := filepath.Join(t.TempDir(), "mybin")
	if err := os.WriteFile(target, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := entrypoint.WriteDevOverrideAtomic(home, entrypoint.NewDevOverrideRecord("mybin", "otherpack", target, time.Unix(0, 0))); err != nil {
		t.Fatal(err)
	}
	var statusOut, statusErr bytes.Buffer
	if rc := programsOverrideMain([]string{"status"}, &statusOut, &statusErr, false); rc != 0 {
		t.Fatalf("override status rc=%d: %s", rc, statusErr.String())
	}
	for _, want := range []string{"mybin", "owner otherpack", "owner-mismatch", target} {
		if !strings.Contains(statusOut.String(), want) {
			t.Errorf("override status missing %q:\n%s", want, statusOut.String())
		}
	}
	var lsOut, lsErr bytes.Buffer
	if rc := programsMain([]string{"ls"}, &lsOut, &lsErr, false); rc != 0 {
		t.Fatalf("programs ls rc=%d: %s", rc, lsErr.String())
	}
	row := "mybin  owner otherpack  owner-mismatch  " + target
	if !strings.Contains(statusOut.String(), row) || !strings.Contains(lsOut.String(), row) {
		t.Errorf("override status and programs ls do not share the row %q:\nstatus:\n%s\nls:\n%s", row, statusOut.String(), lsOut.String())
	}
}

// TestProgramsOverrideClearAllRemovesEveryEntry pins that `clear --all` removes every entry under the
// override directory, including a non-empty directory, a stray file, a dangling symlink and a corrupt record.
func TestProgramsOverrideClearAllRemovesEveryEntry(t *testing.T) {
	overrideJail(t)
	dir := entrypoint.DevOverrideDir(os.Getenv("HOME"))
	if err := os.MkdirAll(filepath.Join(dir, "nested.json", "inner"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(t.TempDir(), "gone"), filepath.Join(dir, "dangling.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "corrupt.json"), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errw bytes.Buffer
	if rc := programsOverrideMain([]string{"clear", "--all"}, &out, &errw, false); rc != 0 {
		t.Fatalf("clear --all: rc=%d stderr=%q", rc, errw.String())
	}
	left, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if len(left) != 0 {
		var names []string
		for _, l := range left {
			names = append(names, l.Name())
		}
		t.Fatalf("clear --all left entries behind: %v", names)
	}
}

// TestProgramsOverrideClearRemovesDirectoryAndDanglingRecord pins that `clear <bin>` removes a record that
// is a directory or a dangling symlink, not only a regular file.
func TestProgramsOverrideClearRemovesDirectoryAndDanglingRecord(t *testing.T) {
	overrideJail(t)
	dir := entrypoint.DevOverrideDir(os.Getenv("HOME"))
	if err := os.MkdirAll(filepath.Join(dir, "a.json", "inner"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(t.TempDir(), "gone"), filepath.Join(dir, "b.json")); err != nil {
		t.Fatal(err)
	}
	var out, errw bytes.Buffer
	for _, bin := range []string{"a", "b"} {
		if rc := programsOverrideMain([]string{"clear", bin}, &out, &errw, false); rc != 0 {
			t.Fatalf("clear %s: rc=%d stderr=%q", bin, rc, errw.String())
		}
		if pathExistsLink(entrypoint.DevOverrideFile(os.Getenv("HOME"), bin)) {
			t.Fatalf("clear %s left its record behind", bin)
		}
	}
}

// TestProgramsOverrideOnHostExitsNonzero pins that the override subcommand refuses outside a jail with exit 1.
func TestProgramsOverrideOnHostExitsNonzero(t *testing.T) {
	overrideJail(t)
	t.Setenv("YOLO_PACK_ROOT", "")
	var out, errw bytes.Buffer
	if rc := programsOverrideMain([]string{"set", "mybin", "/bin/sh"}, &out, &errw, false); rc != 1 {
		t.Fatalf("set on the host: rc=%d, want 1; stdout=%q", rc, out.String())
	}
}

// TestProgramsOverrideSetNamesDeclaredKind pins that a refused npm program is named by its actual kind.
func TestProgramsOverrideSetNamesDeclaredKind(t *testing.T) {
	overrideJail(t)
	root := os.Getenv("YOLO_PACK_ROOT")
	if err := os.MkdirAll(filepath.Join(root, "npmpack"), 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := `{"name":"npmpack","contributes":[{"kind":"program","bin":"mybin","via":"npm","package":"mybin-pkg"}]}`
	if err := os.WriteFile(filepath.Join(root, "npmpack", "pack.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	var out, errw bytes.Buffer
	if rc := programsOverrideMain([]string{"set", "mybin", "/bin/sh"}, &out, &errw, false); rc == 0 {
		t.Fatalf("set on an npm program succeeded")
	}
	if !strings.Contains(errw.String(), `via "npm"`) {
		t.Fatalf("refusal does not name the npm kind: %q", errw.String())
	}
}
