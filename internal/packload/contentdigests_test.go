package packload

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packsrc"
)

// TestContentDigestsAnswerPackTreeDigest: a build is keyed on PackTreeDigest and builds are already
// stored under it, so the digest taken while staging must be that same value.
func TestContentDigestsAnswerPackTreeDigest(t *testing.T) {
	root := t.TempDir()
	for rel, mode := range map[string]os.FileMode{
		"pack.toml": 0o644, packsrc.TreeCompleteMarker: 0o644, packsrc.TreeMetaFile: 0o644,
		"tools/x/build.sh": 0o755, "tools/x/src/main.go": 0o600, "tools/x/src-2/a": 0o644,
		"tools/x/.yolo/state": 0o644, "tools/x/.git": 0o644, "tools/x/src/.git": 0o644,
		"tools/xy/other": 0o644, "nested/repo/.git/HEAD": 0o644, "a-file": 0o644,
	} {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(rel), mode); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("build.sh", filepath.Join(root, "tools", "x", "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("x", filepath.Join(root, "tools", "alias")); err != nil {
		t.Fatal(err)
	}
	// "." and "nested" hold a .git directory, which the content digest does not read.
	unanswered := []string{".", "nested", "absent", "a-file", "tools/alias"}
	answered := []string{"tools/x", "tools", "tools/xy"}
	content, got, err := ContentDigests(root, append(unanswered, answered...))
	if err != nil {
		t.Fatal(err)
	}
	if plain, err := ContentDigest(root); err != nil || content != plain {
		t.Errorf("content digest %s, want %s (%v)", content, plain, err)
	}
	want := map[string]string{}
	for _, dir := range answered {
		if want[dir], err = PackTreeDigest(filepath.Join(root, dir)); err != nil {
			t.Fatal(err)
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("source digests = %v\nwant %v", got, want)
	}
	if err := os.RemoveAll(filepath.Join(root, "nested", "repo", ".git")); err != nil {
		t.Fatal(err)
	}
	whole, err := PackTreeDigest(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, got, err := ContentDigests(root, []string{"."}); err != nil || got["."] != whole {
		t.Errorf("the whole pack as a source = %v %v, want %s", got, err, whole)
	}
}
