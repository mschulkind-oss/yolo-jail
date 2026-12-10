package packload

import (
	"fmt"
	"os"
	"sync"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/testtmp"
	"github.com/mschulkind-oss/yolo-jail/packs"
)

var (
	initialTempDir         string
	sharedEmbeddedOnce     sync.Once
	sharedEmbeddedDir      string
	sharedEmbeddedPacks    []*Pack
	sharedEmbeddedProblems []string
	sharedEmbeddedErr      error
)

func TestMain(m *testing.M) {
	initialTempDir = os.TempDir()
	code := m.Run()
	if sharedEmbeddedDir != "" {
		if err := testtmp.RemoveAll(sharedEmbeddedDir); err != nil {
			fmt.Fprintf(os.Stderr, "FAIL: removing shared embedded packs dir %s: %v\n", sharedEmbeddedDir, err)
			if code == 0 {
				code = 1
			}
		}
	}
	os.Exit(code)
}

// SharedEmbeddedPacks returns a read-only materialized copy of packs.FS shared across
// tests in this package, cleaned up when the test binary exits. Callers must not mutate
// the returned *Pack structs or the files under their Root directories.
func SharedEmbeddedPacks(t testing.TB) ([]*Pack, []string) {
	t.Helper()
	sharedEmbeddedOnce.Do(func() {
		base := initialTempDir
		if base == "" {
			base = os.TempDir()
		}
		dir, err := os.MkdirTemp(base, "packload-shared-embedded-")
		if err != nil {
			sharedEmbeddedErr = err
			return
		}
		sharedEmbeddedDir = dir
		sharedEmbeddedPacks, sharedEmbeddedProblems = MaterializeEmbedded(packs.FS, dir)
	})
	if sharedEmbeddedErr != nil {
		t.Fatalf("creating shared embedded packs dir: %v", sharedEmbeddedErr)
	}
	return sharedEmbeddedPacks, sharedEmbeddedProblems
}

func TestSharedEmbeddedPacksReusesOneReadOnlyTree(t *testing.T) {
	first, firstProbs := SharedEmbeddedPacks(t)
	if len(firstProbs) != 0 {
		t.Fatalf("SharedEmbeddedPacks problems: %v", firstProbs)
	}
	if len(first) == 0 {
		t.Fatal("SharedEmbeddedPacks returned no packs")
	}
	second, secondProbs := SharedEmbeddedPacks(t)
	if len(secondProbs) != 0 {
		t.Fatalf("second SharedEmbeddedPacks problems: %v", secondProbs)
	}
	if len(first) != len(second) {
		t.Fatalf("pack count changed: %d vs %d", len(first), len(second))
	}
	for i := range first {
		if first[i] != second[i] || first[i].Root != second[i].Root {
			t.Fatalf("pack %d not shared: %p (%s) vs %p (%s)", i, first[i], first[i].Root, second[i], second[i].Root)
		}
	}
}
