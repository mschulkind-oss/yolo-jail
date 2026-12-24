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
