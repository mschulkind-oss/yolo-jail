package packload

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packstage"
	"github.com/mschulkind-oss/yolo-jail/internal/testtmp"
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

// A real second process must adopt the same immutable tree while the first reader
// is alive. Comparing only repeated calls in one process would test the memo alone.
func TestProcessPackDirSharesAcrossProcessesWithoutTempWrites(t *testing.T) {
	const sourceEnv = "YOLO_TEST_STAGED_PACK_SOURCE"
	const expectedEnv = "YOLO_TEST_STAGED_PACK_EXPECTED"
	source := os.Getenv(sourceEnv)
	if source != "" {
		for range 20 {
			got, _, err := ProcessPackDir(packstage.Spec{Root: source, Exclude: []string{"absent"}}, "shared", "", "")
			if err != nil || got != os.Getenv(expectedEnv) {
				t.Fatalf("second reader: %s, %v", got, err)
			}
		}
		ReleaseEmbedded()
		return
	}
	ReleaseEmbedded()
	t.Cleanup(ReleaseEmbedded)
	source, tmp := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(source, "file"), []byte("shared content"), 0644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", tmp)
	base, err := stagedPackBase()
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadDir(base)
	if err != nil {
		t.Fatal(err)
	}
	first, _, err := ProcessPackDir(packstage.Spec{Root: source, Exclude: []string{"absent"}}, "shared", "", "")
	if err != nil {
		t.Fatal(err)
	}
	for range 20 {
		got, _, err := ProcessPackDir(packstage.Spec{Root: source, Exclude: []string{"absent"}}, "shared", "", "")
		if err != nil || got != first {
			t.Fatalf("first reader: %s, %v", got, err)
		}
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestProcessPackDirSharesAcrossProcessesWithoutTempWrites$", "-test.count=1")
	cmd.Env = testtmp.ChildEnv(append(os.Environ(), sourceEnv+"="+source, expectedEnv+"="+first))
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("second process: %v\n%s", err, output)
	}
	after, err := os.ReadDir(base)
	if err != nil || len(after) != len(before)+1 {
		t.Fatalf("store count %d -> %d, %v", len(before), len(after), err)
	}
	state, unlock, err := ProbeLease(filepath.Dir(first))
	unlock()
	if state != LeaseHeld {
		t.Fatalf("second reader released first reader's hold: %s, %v", state, err)
	}
	if entries, err := os.ReadDir(tmp); err != nil || len(entries) != 0 {
		t.Fatalf("TMPDIR contains %v, %v", entries, err)
	}
}

func TestProcessPackDirKeyIncludesSlugFiltersModesAndLinkedContent(t *testing.T) {
	ReleaseEmbedded()
	t.Cleanup(ReleaseEmbedded)
	root, target := t.TempDir(), filepath.Join(t.TempDir(), "target")
	if err := os.WriteFile(target, []byte("first"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(root, "linked")); err != nil {
		t.Fatal(err)
	}
	spec := packstage.Spec{Root: root, FollowSymlinks: true}
	stage := func(slug string) string {
		t.Helper()
		dir, _, err := ProcessPackDir(spec, slug, "", "")
		if err != nil {
			t.Fatal(err)
		}
		return filepath.Dir(dir)
	}
	first := stage("pack")
	if stage("other") == first {
		t.Fatal("slug did not affect key")
	}
	spec.Only = []string{"linked"}
	filtered := stage("pack")
	if filtered == first {
		t.Fatal("include spec did not affect key")
	}
	if err := os.Chmod(target, 0755); err != nil {
		t.Fatal(err)
	}
	executable := stage("pack")
	if executable == filtered {
		t.Fatal("executable mode did not affect key")
	}
	if err := os.WriteFile(target, []byte("other"), 0755); err != nil {
		t.Fatal(err)
	}
	if stage("pack") == executable {
		t.Fatal("linked content edit did not affect key")
	}
}

func TestProcessPackDirRejectsDamagedSharedSnapshot(t *testing.T) {
	ReleaseEmbedded()
	t.Cleanup(ReleaseEmbedded)
	source := t.TempDir()
	if err := os.WriteFile(filepath.Join(source, "file"), []byte("original"), 0644); err != nil {
		t.Fatal(err)
	}
	spec := packstage.Spec{Root: source}
	dir, _, err := ProcessPackDir(spec, "pack", "", "")
	if err != nil {
		t.Fatal(err)
	}
	ReleaseEmbedded()
	if err := os.Chmod(filepath.Join(dir, "file"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "file"), []byte("tampered"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ProcessPackDir(spec, "pack", "", ""); err == nil {
		t.Fatal("adopted damaged shared content")
	}
}

func TestProcessPackDirCommitIdentityIsStableAcrossSourcePaths(t *testing.T) {
	ReleaseEmbedded()
	t.Cleanup(ReleaseEmbedded)
	firstSource, secondSource := t.TempDir(), t.TempDir()
	for _, root := range []string{firstSource, secondSource} {
		if err := os.WriteFile(filepath.Join(root, "file"), []byte("commit content"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	first, _, err := ProcessPackDir(packstage.Spec{Root: firstSource}, "pinned", "repository/subdir", "commit-one")
	if err != nil {
		t.Fatal(err)
	}
	second, _, err := ProcessPackDir(packstage.Spec{Root: secondSource}, "pinned", "repository/subdir", "commit-one")
	if err != nil {
		t.Fatal(err)
	}
	if first != second {
		t.Fatalf("same immutable source staged twice: %s, %s", first, second)
	}
	changed, _, err := ProcessPackDir(packstage.Spec{Root: secondSource}, "pinned", "repository/subdir", "commit-two")
	if err != nil {
		t.Fatal(err)
	}
	if changed == first {
		t.Fatal("commit identity did not affect key")
	}
}
