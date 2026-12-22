package skillimports

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
	"github.com/mschulkind-oss/yolo-jail/internal/testsupport"
)

// TestMain points HOME at an empty directory for the whole package: paths.UserConfigPath is under
// $HOME, and this package's tests write or remove that user config, which used to land in the
// developer's real ~/.config/yolo-jail. A test that sets HOME itself still gets the home it set.
func TestMain(m *testing.M) {
	releaseHome := testsupport.IsolateHome()
	code := m.Run()
	releaseHome()
	os.Exit(code)
}

// TestUserConfigIsUnderTheIsolatedHome pins TestMain's HOME: the user config these tests read or
// write lives under the home TestMain made, never under the developer's real home.
func TestUserConfigIsUnderTheIsolatedHome(t *testing.T) {
	home := testsupport.IsolatedHome()
	if home == "" {
		t.Fatal("this package's TestMain must isolate HOME with testsupport.IsolateHome")
	}
	if got := paths.UserConfigPath(); !strings.HasPrefix(got, home+string(filepath.Separator)) {
		t.Fatalf("paths.UserConfigPath() = %q, outside the isolated home %q", got, home)
	}
}
