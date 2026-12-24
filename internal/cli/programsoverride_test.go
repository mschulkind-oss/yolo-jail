package cli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
)

// overrideJail points the jail environment at an empty home and pack root, so the programs surface
// sees a jail with no selected source-built programs.
func overrideJail(t *testing.T) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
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
