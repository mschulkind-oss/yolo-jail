package entrypoint

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func unsetChromiumEnv(t *testing.T) {
	t.Helper()
	for _, name := range []string{PlaywrightChromiumExecutablePathEnv, PuppeteerExecutablePathEnv} {
		t.Setenv(name, "")
		_ = os.Unsetenv(name)
	}
}

func writeExecutableFile(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestExportChromiumExecutableEnvBakedAndIdempotent(t *testing.T) {
	unsetChromiumEnv(t)
	dir := t.TempDir()
	store := filepath.Join(dir, "store", "chromium")
	baked := filepath.Join(dir, "bin", "chromium")
	usrBin := filepath.Join(dir, "usr", "bin", "chromium")
	writeExecutableFile(t, baked)

	var stderr bytes.Buffer
	e := NewEnv(map[string]string{})
	e.Stderr = &stderr

	exportChromiumExecutableEnvFrom(e, []string{store, baked, usrBin})
	exportChromiumExecutableEnvFrom(e, []string{store, baked, usrBin})

	for _, name := range []string{PlaywrightChromiumExecutablePathEnv, PuppeteerExecutablePathEnv} {
		if got := e.Getenv(name); got != baked {
			t.Errorf("e.Vars %s = %q, want %q", name, got, baked)
		}
		if got := os.Getenv(name); got != baked {
			t.Errorf("process %s = %q, want %q", name, got, baked)
		}
	}
	if stderr.Len() != 0 {
		t.Errorf("unexpected stderr: %q", stderr.String())
	}
}

func TestExportChromiumExecutableEnvStorePrecedence(t *testing.T) {
	unsetChromiumEnv(t)
	dir := t.TempDir()
	store := filepath.Join(dir, "store", "chromium")
	baked := filepath.Join(dir, "bin", "chromium")
	usrBin := filepath.Join(dir, "usr", "bin", "chromium")
	writeExecutableFile(t, store)
	writeExecutableFile(t, baked)
	writeExecutableFile(t, usrBin)

	e := NewEnv(map[string]string{})
	exportChromiumExecutableEnvFrom(e, []string{store, baked, usrBin})

	for _, name := range []string{PlaywrightChromiumExecutablePathEnv, PuppeteerExecutablePathEnv} {
		if got := e.Getenv(name); got != store {
			t.Errorf("e.Vars %s = %q, want store candidate %q", name, got, store)
		}
		if got := os.Getenv(name); got != store {
			t.Errorf("process %s = %q, want store candidate %q", name, got, store)
		}
	}
}

func TestExportChromiumExecutableEnvUsrBinFallbackAndSymlink(t *testing.T) {
	unsetChromiumEnv(t)
	dir := t.TempDir()
	store := filepath.Join(dir, "store", "chromium")
	baked := filepath.Join(dir, "bin", "chromium")
	target := filepath.Join(dir, "nix", "store", "chromium-bin")
	usrBin := filepath.Join(dir, "usr", "bin", "chromium")
	writeExecutableFile(t, target)
	if err := os.MkdirAll(filepath.Dir(usrBin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, usrBin); err != nil {
		t.Fatal(err)
	}

	e := NewEnv(map[string]string{})
	exportChromiumExecutableEnvFrom(e, []string{store, baked, usrBin})

	for _, name := range []string{PlaywrightChromiumExecutablePathEnv, PuppeteerExecutablePathEnv} {
		if got := e.Getenv(name); got != usrBin {
			t.Errorf("e.Vars %s = %q, want %q", name, got, usrBin)
		}
		if got := os.Getenv(name); got != usrBin {
			t.Errorf("process %s = %q, want %q", name, got, usrBin)
		}
	}
}

func TestExportChromiumExecutableEnvSkipsMissingDirAndNonExecutable(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "missing", "chromium")
	asDir := filepath.Join(dir, "dir", "chromium")
	if err := os.MkdirAll(asDir, 0o755); err != nil {
		t.Fatal(err)
	}
	nonExec := filepath.Join(dir, "nonexec", "chromium")
	if err := os.MkdirAll(filepath.Dir(nonExec), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(nonExec, []byte("#!/bin/sh\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	unsetChromiumEnv(t)
	var stderr bytes.Buffer
	e := NewEnv(map[string]string{})
	e.Stderr = &stderr

	exportChromiumExecutableEnvFrom(e, []string{missing, asDir, nonExec})

	for _, name := range []string{PlaywrightChromiumExecutablePathEnv, PuppeteerExecutablePathEnv} {
		if v, ok := e.Vars[name]; ok {
			t.Errorf("e.Vars[%s] = %q, want unset", name, v)
		}
		if v, ok := os.LookupEnv(name); ok {
			t.Errorf("process %s = %q, want unset", name, v)
		}
	}
	if stderr.Len() != 0 {
		t.Errorf("unexpected stderr: %q", stderr.String())
	}
}

func TestExportChromiumExecutableEnvPreservesIndependentOverrides(t *testing.T) {
	dir := t.TempDir()
	baked := filepath.Join(dir, "bin", "chromium")
	writeExecutableFile(t, baked)
	custom := "/custom/chromium"

	t.Run("playwright preset", func(t *testing.T) {
		unsetChromiumEnv(t)
		t.Setenv(PlaywrightChromiumExecutablePathEnv, custom)
		var stderr bytes.Buffer
		e := NewEnv(map[string]string{PlaywrightChromiumExecutablePathEnv: custom})
		e.Stderr = &stderr

		exportChromiumExecutableEnvFrom(e, []string{baked})
		exportChromiumExecutableEnvFrom(e, []string{baked})

		if got := e.Getenv(PlaywrightChromiumExecutablePathEnv); got != custom {
			t.Errorf("e.Vars %s = %q, want %q", PlaywrightChromiumExecutablePathEnv, got, custom)
		}
		if got := os.Getenv(PlaywrightChromiumExecutablePathEnv); got != custom {
			t.Errorf("process %s = %q, want %q", PlaywrightChromiumExecutablePathEnv, got, custom)
		}
		if got := e.Getenv(PuppeteerExecutablePathEnv); got != baked {
			t.Errorf("e.Vars %s = %q, want %q", PuppeteerExecutablePathEnv, got, baked)
		}
		if got := os.Getenv(PuppeteerExecutablePathEnv); got != baked {
			t.Errorf("process %s = %q, want %q", PuppeteerExecutablePathEnv, got, baked)
		}
		if stderr.Len() != 0 {
			t.Errorf("unexpected stderr: %q", stderr.String())
		}
	})

	t.Run("puppeteer preset", func(t *testing.T) {
		unsetChromiumEnv(t)
		t.Setenv(PuppeteerExecutablePathEnv, custom)
		var stderr bytes.Buffer
		e := NewEnv(map[string]string{PuppeteerExecutablePathEnv: custom})
		e.Stderr = &stderr

		exportChromiumExecutableEnvFrom(e, []string{baked})
		exportChromiumExecutableEnvFrom(e, []string{baked})

		if got := e.Getenv(PuppeteerExecutablePathEnv); got != custom {
			t.Errorf("e.Vars %s = %q, want %q", PuppeteerExecutablePathEnv, got, custom)
		}
		if got := os.Getenv(PuppeteerExecutablePathEnv); got != custom {
			t.Errorf("process %s = %q, want %q", PuppeteerExecutablePathEnv, got, custom)
		}
		if got := e.Getenv(PlaywrightChromiumExecutablePathEnv); got != baked {
			t.Errorf("e.Vars %s = %q, want %q", PlaywrightChromiumExecutablePathEnv, got, baked)
		}
		if got := os.Getenv(PlaywrightChromiumExecutablePathEnv); got != baked {
			t.Errorf("process %s = %q, want %q", PlaywrightChromiumExecutablePathEnv, got, baked)
		}
		if stderr.Len() != 0 {
			t.Errorf("unexpected stderr: %q", stderr.String())
		}
	})
}

func TestExportChromiumExecutableEnvStepIsWired(t *testing.T) {
	s := mustBootStep(t, "export_chromium_executable_env")
	if !isRun(s, exportChromiumExecutableEnvStep) {
		t.Fatal("export_chromium_executable_env no longer runs exportChromiumExecutableEnvStep")
	}
	if !s.noMark {
		t.Errorf("export_chromium_executable_env noMark = false, want true")
	}
	if s.excludedFrom(bootContainer) != "" || s.notSessionPass != "" {
		t.Errorf("export_chromium_executable_env must run on every container pass (excluded %q, notSessionPass %q)",
			s.excludedFrom(bootContainer), s.notSessionPass)
	}
	if s.excludedFrom(bootDarwin) == "" {
		t.Errorf("export_chromium_executable_env must be excluded from bootDarwin")
	}
}
