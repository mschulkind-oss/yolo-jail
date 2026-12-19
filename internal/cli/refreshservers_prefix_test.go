package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestRefreshServersInstallsIntoTheGuestPrefix runs the real `yolo internal refresh-servers` entry
// (runRefreshServers) under a macos-user style environment: the inherited NPM_CONFIG_PREFIX names
// the read-only nix-store node prefix. The absent server's `npm install -g` must run with the
// guest's writable $HOME/.npm-global, not the inherited store prefix.
func TestRefreshServersInstallsIntoTheGuestPrefix(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(t.TempDir(), "npm.log")
	script := `#!/bin/sh
printf 'ARGS:%s\nPREFIX:%s\nEND\n' "$*" "$NPM_CONFIG_PREFIX" >> "$FAKE_NPM_LOG"
exit 0
`
	if err := os.WriteFile(filepath.Join(dir, "npm"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("FAKE_NPM_LOG", log)
	const nix = "/nix/store/read-only-nodejs/lib"
	t.Setenv("NPM_CONFIG_PREFIX", nix)
	t.Setenv("npm_config_prefix", nix)

	home := t.TempDir()
	if code := runRefreshServers([]string{"--home=" + home, "--npm=acme-mcp-pkg", "--updates=1", "--bin=acme"}); code != 0 {
		t.Fatalf("refresh-servers exited %d", code)
	}
	raw, err := os.ReadFile(log)
	if err != nil {
		t.Fatalf("npm never ran: %v", err)
	}
	want := filepath.Join(home, ".npm-global")
	var install string
	for _, block := range strings.Split(string(raw), "END\n") {
		if strings.HasPrefix(block, "ARGS:install -g") {
			install = block
		}
	}
	if install == "" {
		t.Fatalf("no npm install -g ran:\n%s", raw)
	}
	if !strings.Contains(install, "\nPREFIX:"+want+"\n") {
		t.Errorf("npm install ran with the wrong prefix; want %q:\n%s", want, install)
	}
}
