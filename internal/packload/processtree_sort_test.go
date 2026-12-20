package packload

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packstage"
)

func TestProcessPackDirSiblingHyphenatedDirsSortOrder(t *testing.T) {
	// Regression test for YOLO-JAIL-130: filepath.WalkDir visits "tillr/a.txt"
	// before "tillr-bridge/b.txt", whereas packstage.Check sorts full slash
	// paths where '-' (0x2d) < '/' (0x2f). verifyProcessPackPayload must sort
	// walked paths before comparing against result.Staged.
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))

	src := t.TempDir()
	for _, rel := range []string{
		"pack.toml",
		"files/local/share/tillr/a.txt",
		"files/local/share/tillr-bridge/b.txt",
		"files/local/share/tillr-drain/c.txt",
	} {
		p := filepath.Join(src, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("name = \"tillr\"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	dest, res, err := ProcessPackDir(packstage.Spec{Root: src}, "tillr-test", src, "rev1")
	if err != nil {
		t.Fatalf("ProcessPackDir failed on hyphenated sibling dirs: %v", err)
	}
	if len(res.Staged) != 4 {
		t.Fatalf("staged count = %d, want 4", len(res.Staged))
	}
	if _, err := os.Stat(filepath.Join(dest, "files/local/share/tillr-bridge/b.txt")); err != nil {
		t.Fatalf("staged file missing: %v", err)
	}
}
