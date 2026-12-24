package packload

import (
	"slices"
	"strings"
	"testing"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
)

func TestLoadDirRefusesAnUnstagedPackRootWithAPreExistingRepoSourcesDir(t *testing.T) {
	root := t.TempDir()
	writeStagedPack(t, root, map[string]string{
		"pack.toml":                              "name = \"demo\"\ndescription = \"demo\"\n",
		packdecl.StagedRepoSourcesDir + "/x.txt": "x",
	})

	for name, load := range map[string]func(string, string) (*Pack, []string){"LoadDir": LoadDir, "LoadDirForUse": LoadDirForUse} {
		p, problems := load(root, "demo")
		if p != nil && len(problems) == 0 {
			t.Errorf("%s accepted an unstaged pack root carrying %s", name, packdecl.StagedRepoSourcesDir)
		}
		if !slices.ContainsFunc(problems, func(s string) bool {
			return strings.Contains(s, "reserved for repository sources") && strings.Contains(s, packdecl.StagedRepoSourcesDir)
		}) {
			t.Errorf("%s problems = %v; want the reserved-directory refusal", name, problems)
		}
	}
}
