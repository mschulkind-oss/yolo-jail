package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/testsupport"
)

// TestUserConfigIsUnderTheIsolatedHome pins TestMain's HOME: the user config a test reads or writes
// lives under the empty home this package's TestMain made, never under the developer's real home.
func TestUserConfigIsUnderTheIsolatedHome(t *testing.T) {
	home := testsupport.IsolatedHome()
	if home == "" {
		t.Fatal("this package's TestMain must isolate HOME with testsupport.IsolateHome")
	}
	if got := paths.UserConfigPath(); !strings.HasPrefix(got, home+string(filepath.Separator)) {
		t.Fatalf("paths.UserConfigPath() = %q, outside the isolated home %q (real user config at risk)", got, home)
	}
	if got, _ := os.UserHomeDir(); got != home {
		t.Fatalf("os.UserHomeDir() = %q, want the isolated home %q", got, home)
	}
}
