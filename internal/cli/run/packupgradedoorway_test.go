package run

import (
	"bytes"
	"path/filepath"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/paths"
)

func TestPackUpgradeDoorwaySocketsDir(t *testing.T) {
	t.Run("macos-user uses servicesSession dir and satisfies session dir predicate", func(t *testing.T) {
		cname := "yolo-pack-upgrade-macos"
		sessDir := filepath.Join(t.TempDir(), "yolo-host-services-deadbeef-s-test1")
		o := &Options{
			Stderr:          &bytes.Buffer{},
			IsMacOS:         true,
			servicesSession: &servicesSession{dir: sessDir},
		}

		for _, passed := range []string{"", hostServiceSocketsDir(cname, true)} {
			got := o.packUpgradeSocketsDir("macos-user", passed)
			if got != sessDir {
				t.Fatalf("packUpgradeSocketsDir(macos-user, %q) = %q, want %q", passed, got, sessDir)
			}
			if !paths.IsHostServicesSessionDirName(filepath.Base(got)) {
				t.Fatalf("pack-upgrade sockets dir %q does not satisfy paths.IsHostServicesSessionDirName (Seatbelt would deny read)", got)
			}
		}
	})

	t.Run("macos-user without servicesSession refuses to publish into dot", func(t *testing.T) {
		o := &Options{Stderr: &bytes.Buffer{}, IsMacOS: true}
		if got := o.packUpgradeSocketsDir("macos-user", ""); got != "" {
			t.Fatalf("packUpgradeSocketsDir(macos-user, \"\") without session = %q, want empty", got)
		}
		if got := o.packUpgradeSocketsDir("macos-user", hostServiceSocketsDir("yolo-no-sess", true)); got != "" {
			t.Fatalf("packUpgradeSocketsDir(macos-user, non-session) without session = %q, want empty", got)
		}
	})

	t.Run("podman keeps caller socketsDir and rejects empty", func(t *testing.T) {
		o := &Options{Stderr: &bytes.Buffer{}}
		if got := o.packUpgradeSocketsDir("podman", ""); got != "" {
			t.Fatalf("packUpgradeSocketsDir(podman, \"\") = %q, want empty", got)
		}
		dir := hostServiceSocketsDir("yolo-podman-pu", false)
		if got := o.packUpgradeSocketsDir("podman", dir); got != dir {
			t.Fatalf("packUpgradeSocketsDir(podman, %q) = %q, want %q", dir, got, dir)
		}
	})
}
