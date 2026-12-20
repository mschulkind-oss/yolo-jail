package paths

import (
	"path/filepath"
	"testing"
)

func TestStagedPacksDirLivesBesideEmbeddedPacksOutsideCache(t *testing.T) {
	home := t.TempDir()
	staged := StagedPacksDirUnder(home)
	if want := filepath.Join(home, ".local", "share", "yolo-jail", "staged-packs"); staged != want {
		t.Fatalf("staged store = %s, want %s", staged, want)
	}
	if filepath.Dir(staged) != filepath.Dir(EmbeddedPacksDirUnder(home)) {
		t.Fatal("staged and embedded stores are not siblings")
	}
	t.Setenv("HOME", home)
	if got := StagedPacksDir(); got != staged {
		t.Fatalf("home-derived staged store = %s, want %s", got, staged)
	}
}
