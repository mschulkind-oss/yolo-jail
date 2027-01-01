package entrypoint

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mschulkind-oss/yolo-jail/internal/packload"
)

// A warm boot over unchanged inputs writes no surface file and no
// side file: the content check (CBT-D10) leaves an identical file's mtime alone. Every file under
// the home and the context root is aged first, so any rewrite shows up as a fresh mtime.
func TestWarmBootPackSurfacesRewriteNoFile(t *testing.T) {
	const seed = `{"apiKeyHelper":"/usr/local/bin/acme-key.sh"}` + "\n"
	e, surface := jailAdoptionHome(t, seed)
	root := t.TempDir()
	withCtxRoot(t, root, "acme")
	packs := []*packload.Pack{archiveJailPack(t)}

	ConfigurePackSurfaces(e, packs)
	if fails := e.GenFailures(); len(fails) != 0 {
		t.Fatalf("first render failed: %v", fails)
	}
	first, err := os.ReadFile(surface)
	if err != nil {
		t.Fatal(err)
	}

	old := time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)
	before := map[string]bool{}
	for _, dir := range []string{e.Home, root} {
		err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			before[p] = true
			return os.Chtimes(p, old, old)
		})
		if err != nil {
			t.Fatal(err)
		}
	}

	ConfigurePackSurfaces(e, packs)
	if fails := e.GenFailures(); len(fails) != 0 {
		t.Fatalf("warm render failed: %v", fails)
	}
	again, err := os.ReadFile(surface)
	if err != nil || string(again) != string(first) {
		t.Fatalf("warm render changed the surface: err=%v\n%s", err, again)
	}
	for _, dir := range []string{e.Home, root} {
		_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			// The gate records a surface only after its first unchanged write.
			if p == e.bootCachePath() {
				return nil
			}
			if !before[p] {
				t.Errorf("warm boot created %s", p)
				return nil
			}
			info, err := os.Stat(p)
			if err != nil {
				t.Fatal(err)
			}
			if !info.ModTime().Equal(old) {
				t.Errorf("warm boot rewrote %s (mtime %v)", p, info.ModTime())
			}
			return nil
		})
	}
}
