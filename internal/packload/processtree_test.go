package packload

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packstage"
)

func TestProcessPackDirSharesLeasesAndSurvivesRelease(t *testing.T) {
	ReleaseEmbedded()
	t.Cleanup(ReleaseEmbedded)
	source := t.TempDir()
	if err := os.WriteFile(filepath.Join(source, "file"), []byte("data"), 0644); err != nil {
		t.Fatal(err)
	}
	spec := packstage.Spec{Root: source}
	a, _, err := ProcessPackDir(spec, "mine", "", "")
	if err != nil {
		t.Fatal(err)
	}
	b, _, err := ProcessPackDir(spec, "mine", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if a != b || filepath.Base(a) != "mine" {
		t.Fatalf("snapshot paths: %s, %s", a, b)
	}
	root := filepath.Dir(a)
	state, unlock, err := ProbeLease(root)
	unlock()
	if state != LeaseHeld {
		t.Fatalf("lease: %s, %v", state, err)
	}
	// Two independently opened readers share a tree, not just the memoized fd.
	second, err := holdLease(filepath.Join(root, EmbeddedLeaseName))
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	ReleaseEmbedded()
	state, unlock, err = ProbeLease(root)
	unlock()
	if state != LeaseHeld {
		t.Fatalf("second reader lost its hold: %s, %v", state, err)
	}
	_ = second.Close()
	state, unlock, err = ProbeLease(root)
	unlock()
	if state != LeaseFree {
		t.Fatalf("release did not close staged lease: %s, %v", state, err)
	}
	if ProcessTreeLocation() != "" {
		t.Fatal("released store still reported")
	}
	c, _, err := ProcessPackDir(spec, "mine", "", "")
	if err != nil || c != a {
		t.Fatalf("readopt: %s, %v", c, err)
	}
}

func TestProcessPackDirReplacesATreeDeletedUnderneathIt(t *testing.T) {
	ReleaseEmbedded()
	t.Cleanup(ReleaseEmbedded)
	source := t.TempDir()
	spec := packstage.Spec{Root: source}
	a, _, err := ProcessPackDir(spec, "x", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Dir(a)); err != nil {
		t.Fatal(err)
	}
	b, _, err := ProcessPackDir(spec, "x", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(b); err != nil || !fi.IsDir() {
		t.Fatalf("replacement: %v", err)
	}
}
