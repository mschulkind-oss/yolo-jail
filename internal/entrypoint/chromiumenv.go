package entrypoint

import (
	"os"
	"path/filepath"
)

// PlaywrightChromiumExecutablePathEnv is Playwright's environment variable naming the Chromium
// executable to launch instead of downloading one into ~/.cache/ms-playwright.
const PlaywrightChromiumExecutablePathEnv = "PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH"

// PuppeteerExecutablePathEnv is Puppeteer's environment variable naming the Chromium executable
// to launch instead of downloading one into ~/.cache/puppeteer.
const PuppeteerExecutablePathEnv = "PUPPETEER_EXECUTABLE_PATH"

// ExportChromiumExecutableEnv exports default PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH and
// PUPPETEER_EXECUTABLE_PATH values in container jails that ship Chromium (store-delivered or
// baked), leaving minimal images without Chromium and any non-empty user/pack overrides alone.
func ExportChromiumExecutableEnv(e *Env) {
	exportChromiumExecutableEnvFrom(e, []string{
		filepath.Join(StorePackagesBin(), "chromium"),
		"/bin/chromium",
		"/usr/bin/chromium",
	})
}

// exportChromiumExecutableEnvStep is the boot step table's body for
// export_chromium_executable_env, named so a test can pin that the table really runs it.
func exportChromiumExecutableEnvStep(b *bootRun) { ExportChromiumExecutableEnv(b.e) }

func exportChromiumExecutableEnvFrom(e *Env, candidates []string) {
	resolved := ""
	for _, candidate := range candidates {
		// os.Stat follows symlinks: all three container locations link into /nix/store.
		if fi, err := os.Stat(candidate); err == nil && fi.Mode().IsRegular() && fi.Mode()&0o111 != 0 {
			resolved = candidate
			break
		}
	}
	if resolved == "" {
		return
	}
	for _, name := range []string{PlaywrightChromiumExecutablePathEnv, PuppeteerExecutablePathEnv} {
		if e.Getenv(name) == "" {
			setEnvBoth(e, name, resolved)
		}
	}
}
