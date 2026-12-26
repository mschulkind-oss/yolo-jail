package packload

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func writeStagedPack(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for rel, body := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestLoadDirForUseRefusesAPackDirThatCarriesTheRepoSourcesDir(t *testing.T) {
	root := t.TempDir()
	writeStagedPack(t, root, map[string]string{".yolo-repo-sources/tools/x.go": "package x"})

	_, problems := LoadDirForUse(root, "p")
	if !slices.ContainsFunc(problems, func(s string) bool { return strings.Contains(s, "reserved for repository sources") }) {
		t.Errorf("problems = %v; want the reserved-directory refusal", problems)
	}
}

func TestLoadDirStagedForUseAcceptsTheStagedRepoSourcesDir(t *testing.T) {
	root := t.TempDir()
	writeStagedPack(t, root, map[string]string{".yolo-repo-sources/tools/x.go": "package x"})

	_, problems := LoadDirStagedForUse(root, "p")
	if slices.ContainsFunc(problems, func(s string) bool { return strings.Contains(s, "reserved for repository sources") }) {
		t.Errorf("a staged tree was refused for its own repo-source dir: %v", problems)
	}
}

func TestPlanRepoSourcesFromRootReadsTheManifest(t *testing.T) {
	root := t.TempDir()
	writeStagedPack(t, root, map[string]string{"pack.toml": "name = \"demo\"\ndescription = \"demo\"\n\n[[files]]\nfrom = \"//skills/demo\"\nto = \"demo\"\n"})

	got := PlanRepoSourcesFromRoot(root)
	if !slices.Equal(got, []string{"skills/demo"}) {
		t.Errorf("PlanRepoSourcesFromRoot = %v; want [skills/demo]", got)
	}
}

// RSM-D2: the strict staged loader refuses an unknown manifest field, as LoadDir does, while
// accepting the .yolo-repo-sources/ directory it staged itself.
func TestLoadDirStagedRefusesUnknownFieldsAndAcceptsStagedDir(t *testing.T) {
	root := t.TempDir()
	writeStagedPack(t, root, map[string]string{
		"pack.toml":                 "name = \"demo\"\ndescription = \"demo\"\nnot_a_real_key = true\n",
		".yolo-repo-sources/x/a.go": "package x",
	})

	_, problems := LoadDirStaged(root, "demo")
	if len(problems) == 0 {
		t.Fatalf("LoadDirStaged accepted an unknown manifest field; want a refusal")
	}
	if slices.ContainsFunc(problems, func(s string) bool { return strings.Contains(s, "reserved for repository sources") }) {
		t.Errorf("LoadDirStaged refused its own staged dir: %v", problems)
	}
}

// RSM-D3: both staged use-read loaders accept the staged directory.
func TestLoadDirStagedForLocalUseAcceptsTheStagedRepoSourcesDir(t *testing.T) {
	root := t.TempDir()
	writeStagedPack(t, root, map[string]string{
		"pack.toml":                 "name = \"demo\"\ndescription = \"demo\"\n",
		".yolo-repo-sources/x/a.go": "package x",
	})

	_, problems := LoadDirStagedForLocalUse(root, "demo")
	if slices.ContainsFunc(problems, func(s string) bool { return strings.Contains(s, "reserved for repository sources") }) {
		t.Errorf("a staged tree was refused for its own repo-source dir: %v", problems)
	}
}

// RSM-D3: PlanRepoSourcesFromBytes plans the repo-relative paths of raw manifest bytes.
func TestPlanRepoSourcesFromBytesPlansTheManifest(t *testing.T) {
	body := []byte("name = \"demo\"\ndescription = \"demo\"\n\n[[files]]\nfrom = \"//skills/demo\"\nto = \"demo\"\n")
	got := PlanRepoSourcesFromBytes(body, "pack.toml")
	if !slices.Equal(got, []string{"skills/demo"}) {
		t.Errorf("PlanRepoSourcesFromBytes = %v; want [skills/demo]", got)
	}
}
