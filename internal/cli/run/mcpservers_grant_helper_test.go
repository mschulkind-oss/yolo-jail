package run

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// grantMCPServersAlways writes a user config under home that grants the named sign_in = "once"
// servers to every workspace (`[allow.mcp_servers] always`). GS-D5 makes a plain once-server
// default-off, so a test that expects it shared must grant it on disk, where the grant is read.
func grantMCPServersAlways(t *testing.T, home string, servers ...string) {
	t.Helper()
	dir := filepath.Join(home, ".config", "yolo-jail")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	quoted := make([]string, len(servers))
	for i, s := range servers {
		quoted[i] = `"` + s + `"`
	}
	body := "[allow.mcp_servers]\nalways = [" + strings.Join(quoted, ", ") + "]\n"
	if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}
