package entrypoint

import (
	"errors"
	"os"
	"testing"

	"golang.org/x/sys/unix"
)

// gotmpdirTestEnv clears the process GOTMPDIR for the test and restores it afterwards, and
// stubs the mount probe to answer with the given verdict, counting its calls.
func gotmpdirTestEnv(t *testing.T, separate bool) *int {
	t.Helper()
	t.Setenv("GOTMPDIR", "")
	_ = os.Unsetenv("GOTMPDIR")
	calls := 0
	prev := separateMountProbe
	separateMountProbe = func(_, _ string) bool { calls++; return separate }
	t.Cleanup(func() { separateMountProbe = prev })
	return &calls
}

func allowAccess(string, uint32) error { return nil }

func TestExportGoTmpDirDefaultsToVarTmpOnSeparateMount(t *testing.T) {
	calls := gotmpdirTestEnv(t, true)
	e := NewEnv(map[string]string{})

	ExportGoTmpDirEnv(e)

	if *calls != 1 {
		t.Fatalf("mount probe called %d times, want 1", *calls)
	}
	if got := e.Getenv("GOTMPDIR"); got != "/var/tmp" {
		t.Errorf("e.Vars GOTMPDIR = %q, want /var/tmp", got)
	}
	if got := os.Getenv("GOTMPDIR"); got != "/var/tmp" {
		t.Errorf("process GOTMPDIR = %q, want /var/tmp", got)
	}
}

func TestUsableSeparateMountNeedsADifferentDeviceAndAWritableVarTmp(t *testing.T) {
	tmp := dirProbe{dev: 1, ok: true}
	varTmp := dirProbe{dev: 2, ok: true}
	if !usableSeparateMount(tmp, varTmp, "/var/tmp", allowAccess) {
		t.Fatal("separate writable /var/tmp: want true")
	}
	if usableSeparateMount(tmp, dirProbe{dev: 1, ok: true}, "/var/tmp", allowAccess) {
		t.Error("same device as /tmp: want false")
	}
	if usableSeparateMount(tmp, dirProbe{}, "/var/tmp", allowAccess) {
		t.Error("missing /var/tmp: want false")
	}
	if usableSeparateMount(dirProbe{}, varTmp, "/var/tmp", allowAccess) {
		t.Error("missing /tmp: want false")
	}
	refuse := func(_ string, mode uint32) error {
		if mode == unix.W_OK {
			return errors.New("EROFS")
		}
		return nil
	}
	if usableSeparateMount(tmp, varTmp, "/var/tmp", refuse) {
		t.Error("read-only /var/tmp: want false")
	}
	noSearch := func(_ string, mode uint32) error {
		if mode == unix.X_OK {
			return errors.New("EACCES")
		}
		return nil
	}
	if usableSeparateMount(tmp, varTmp, "/var/tmp", noSearch) {
		t.Error("unsearchable /var/tmp: want false")
	}
}

func TestExportGoTmpDirLeavesGOTMPDIRUnsetOnSameMountOrUnwritableVarTmp(t *testing.T) {
	gotmpdirTestEnv(t, false)
	e := NewEnv(map[string]string{})

	ExportGoTmpDirEnv(e)

	if _, set := e.Lookup("GOTMPDIR"); set {
		t.Errorf("e.Vars GOTMPDIR set to %q, want unset", e.Getenv("GOTMPDIR"))
	}
	if got, set := os.LookupEnv("GOTMPDIR"); set {
		t.Errorf("process GOTMPDIR = %q, want unset", got)
	}
}

func TestExportGoTmpDirPreservesExplicitGOTMPDIR(t *testing.T) {
	for _, explicit := range []string{"/srv/gotmp", ""} {
		calls := gotmpdirTestEnv(t, true)
		e := NewEnv(map[string]string{"GOTMPDIR": explicit})

		ExportGoTmpDirEnv(e)

		if got := e.Getenv("GOTMPDIR"); got != explicit {
			t.Errorf("explicit GOTMPDIR=%q became %q", explicit, got)
		}
		if *calls != 0 {
			t.Errorf("explicit GOTMPDIR=%q still probed the mounts %d times", explicit, *calls)
		}
	}
}

func TestExportGoTmpDirStepIsWired(t *testing.T) {
	s := mustBootStep(t, "export_gotmpdir")
	if !isRun(s, exportGoTmpDirStep) {
		t.Fatal("export_gotmpdir no longer runs exportGoTmpDirStep")
	}
	if !s.noMark {
		t.Errorf("export_gotmpdir noMark = false, want true")
	}
	if s.excludedFrom(bootContainer) != "" || s.notSessionPass != "" {
		t.Errorf("export_gotmpdir must run on every container pass (excluded %q, notSessionPass %q)",
			s.excludedFrom(bootContainer), s.notSessionPass)
	}
	if s.excludedFrom(bootDarwin) == "" {
		t.Errorf("export_gotmpdir must be excluded from bootDarwin")
	}

	calls := gotmpdirTestEnv(t, true)
	e := NewEnv(map[string]string{})
	s.run(&bootRun{e: e})
	if *calls != 1 {
		t.Errorf("registered step probed mounts %d times, want 1", *calls)
	}
	if got := e.Getenv("GOTMPDIR"); got != "/var/tmp" {
		t.Errorf("registered step e.Vars GOTMPDIR = %q, want /var/tmp", got)
	}
	if got := os.Getenv("GOTMPDIR"); got != "/var/tmp" {
		t.Errorf("registered step process GOTMPDIR = %q, want /var/tmp", got)
	}
}
