package testsupport

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestIsolateHomeReplacesTheStartingHomeAndRestoresIt: the binary's home becomes a fresh
// empty directory, marked for helper children; a second call (what a helper child's TestMain
// makes) keeps the home it inherited; the cleanup restores the starting home and removes the
// directory.
func TestIsolateHomeReplacesTheStartingHomeAndRestoresIt(t *testing.T) {
	const startHome = "/the/real/home"
	t.Setenv("HOME", startHome)
	t.Setenv("GOCACHE", "off")
	t.Setenv(homeInheritEnv, "")

	cleanup := IsolateHome()
	home := os.Getenv("HOME")
	if home == startHome || home == "" {
		t.Fatalf("HOME = %q after IsolateHome, want a fresh directory", home)
	}
	if entries, err := os.ReadDir(home); err != nil || len(entries) != 0 {
		t.Errorf("the isolated home %s is not an empty directory (%d entries, err=%v)", home, len(entries), err)
	}
	if got := os.Getenv(homeInheritEnv); got != home {
		t.Errorf("%s = %q, want the isolated home %q for helper children", homeInheritEnv, got, home)
	}

	t.Setenv("HOME", "/a/test/set/this")
	inner := IsolateHome()
	if got := os.Getenv("HOME"); got != "/a/test/set/this" {
		t.Errorf("a helper child's IsolateHome replaced the HOME it inherited with %q", got)
	}
	inner()
	t.Setenv("HOME", home)

	cleanup()
	if got := os.Getenv("HOME"); got != startHome {
		t.Errorf("HOME = %q after the cleanup, want the starting %q", got, startHome)
	}
	if _, err := os.Stat(home); !os.IsNotExist(err) {
		t.Errorf("the cleanup left %s behind (err=%v)", home, err)
	}
}

func TestIsolateHomePreservesGoCache(t *testing.T) {
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Fatal(err)
	}
	for _, source := range []string{"xdg", "home", "explicit", "off"} {
		t.Run(source, func(t *testing.T) {
			home := t.TempDir()
			xdg := t.TempDir()
			cache := filepath.Join(home, ".cache", "go-build")
			if runtime.GOOS == "darwin" {
				cache = filepath.Join(home, "Library", "Caches", "go-build")
			}
			if source == "xdg" {
				cache = filepath.Join(xdg, "go-build")
			}
			if err := os.MkdirAll(cache, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(cache, "existing-cache"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("HOME", home)
			t.Setenv("XDG_CACHE_HOME", xdg)
			t.Setenv("XDG_CONFIG_HOME", "/dev/null")
			t.Setenv("GOTELEMETRY", "off")
			t.Setenv(homeInheritEnv, "")
			t.Setenv("GOCACHE", "")
			// A populated cache must not require invoking go to discover it.
			t.Setenv("PATH", "")
			switch source {
			case "explicit":
				cache = filepath.Join(t.TempDir(), "custom-cache")
				t.Setenv("GOCACHE", cache)
			case "off":
				cache = "off"
				t.Setenv("GOCACHE", cache)
			}

			cleanup := IsolateHome()
			defer cleanup()
			if got := os.Getenv("HOME"); got == home {
				t.Fatal("IsolateHome did not replace HOME")
			}
			if got := os.Getenv("GOCACHE"); got != cache {
				t.Fatalf("GOCACHE = %q, want shared cache %q", got, cache)
			}
			out, err := exec.Command(goBin, "env", "GOCACHE").Output()
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.TrimSpace(string(out)); got != cache {
				t.Errorf("go env GOCACHE = %q, want %q", got, cache)
			}
		})
	}
}

func TestIsolateHomeResolvesGoCacheBeforeChangingHome(t *testing.T) {
	home := t.TempDir()
	bin := t.TempDir()
	log := filepath.Join(t.TempDir(), "go-calls")
	cache := filepath.Join(home, "shared-build-cache")
	if err := os.WriteFile(filepath.Join(bin, "go"), []byte(`#!/bin/sh
printf '%s\n' "$HOME:$*" >> "$GO_CALL_LOG"
printf '%s\n' "$HOME/shared-build-cache"
`), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("GOCACHE", "")
	t.Setenv("PATH", bin)
	t.Setenv("GO_CALL_LOG", log)
	t.Setenv(homeInheritEnv, "")

	cleanup := IsolateHome()
	defer cleanup()
	if got := os.Getenv("GOCACHE"); got != cache {
		t.Fatalf("GOCACHE = %q, want %q resolved under starting HOME", got, cache)
	}
	calls, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	if want := home + ":env GOCACHE\n"; string(calls) != want {
		t.Errorf("go calls = %q, want exactly one call before HOME changes: %q", calls, want)
	}
}
