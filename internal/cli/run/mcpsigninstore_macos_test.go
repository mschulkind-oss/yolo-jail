package run

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/entrypoint"
	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

// A macos-user launch hands its sandbox the user's mcp_sign_in_store in the launch environment, so
// the derive that writes Codex's config sees the store the user chose (MA-D19).
func TestMacosUserLaunchHandsItsSandboxTheMCPSignInStore(t *testing.T) {
	for _, tc := range []struct{ cfg, want string }{
		{`{}`, "agent"},
		{`{"mcp_sign_in_store": "file"}`, "file"},
	} {
		home := t.TempDir()
		t.Setenv("HOME", home)
		t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
		t.Setenv("YOLO_VERSION", "")
		p := paths.UserConfigPath()
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(tc.cfg), 0o644); err != nil {
			t.Fatal(err)
		}
		_, env := macosUserLaunchEnv(t)
		if env == nil {
			t.Fatalf("user config %s: the backend was handed no launch environment", tc.cfg)
		}
		got, ok := env.Get(entrypoint.MCPSignInStoreWireEnv)
		if !ok || got != tc.want {
			t.Errorf("user config %s: launch env %s = %v (present %v), want %q",
				tc.cfg, entrypoint.MCPSignInStoreWireEnv, got, ok, tc.want)
		}
	}
}
