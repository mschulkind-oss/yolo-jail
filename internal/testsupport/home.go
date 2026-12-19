package testsupport

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// IsolateHome points HOME at a fresh empty directory for the whole test binary and returns
// the cleanup that removes it and restores HOME. Call it from the TestMain of a package
// whose tests reach code that writes under the home (yolo's state dir, a daemon's logs),
// with the cleanup after m.Run.
//
// A test that sets HOME itself still gets the home it set: this only replaces the one the
// binary was started with, the developer's real home, so that a test that forgets its own
// writes into a directory nobody keeps rather than into ~/.local/share/yolo-jail.
//
// A helper child (a test that re-execs this binary) keeps the HOME it was handed, which is
// whatever its parent test had set: the parent's directory is marked in the environment,
// as IsolateHostSingletons marks its own.
func IsolateHome() (cleanup func()) {
	if os.Getenv(homeInheritEnv) != "" {
		return func() {}
	}
	dir, err := os.MkdirTemp("", "yolo-test-home-")
	if err != nil {
		panic("testsupport: creating a private home: " + err.Error())
	}
	// Keep subprocess builds on the starting home's shared cache, rather than
	// creating a cold cache inside each test binary's disposable home.
	if os.Getenv("GOCACHE") == "" {
		if cache := startingGoCache(); cache != "" {
			_ = os.Setenv("GOCACHE", cache)
		}
	}
	prev, had := os.LookupEnv("HOME")
	_ = os.Setenv("HOME", dir)
	_ = os.Setenv(homeInheritEnv, dir)
	return func() {
		if had {
			_ = os.Setenv("HOME", prev)
		} else {
			_ = os.Unsetenv("HOME")
		}
		_ = os.Unsetenv(homeInheritEnv)
		_ = os.RemoveAll(dir)
	}
}

// startingGoCache runs before HOME changes. Prefer a populated conventional cache
// so the common case does not need to start the go command at all.
func startingGoCache() string {
	var candidates []string
	if xdg := os.Getenv("XDG_CACHE_HOME"); xdg != "" {
		candidates = append(candidates, filepath.Join(xdg, "go-build"))
	}
	var homeCache string
	if home := os.Getenv("HOME"); home != "" {
		homeCache = filepath.Join(home, ".cache", "go-build")
		if runtime.GOOS == "darwin" {
			homeCache = filepath.Join(home, "Library", "Caches", "go-build")
		}
		candidates = append(candidates, homeCache)
	}
	for _, candidate := range candidates {
		dir, err := os.Open(candidate)
		if err != nil {
			continue
		}
		entries, _ := dir.ReadDir(1)
		_ = dir.Close()
		if len(entries) != 0 {
			return candidate
		}
	}
	if out, err := exec.Command("go", "env", "GOCACHE").Output(); err == nil {
		if cache := strings.TrimSpace(string(out)); cache != "" {
			return cache
		}
	}
	// Even without a go binary, preserve the platform's default cache location.
	if len(candidates) != 0 {
		return candidates[0]
	}
	return ""
}

// IsolatedHome is the home IsolateHome made for this binary, or "" when it made none, so a
// package can pin that its TestMain isolates.
func IsolatedHome() string { return os.Getenv(homeInheritEnv) }

// homeInheritEnv marks a binary whose home IsolateHome already replaced, so a helper child
// it re-execs keeps the HOME it inherits. Read here and nowhere else, never by production
// code, so it is not a yolo dial.
const homeInheritEnv = "TESTSUPPORT_ISOLATED_HOME"
