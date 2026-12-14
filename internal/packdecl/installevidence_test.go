package packdecl

import "testing"

// Every reader feeds the same dependency resolver: omitted package names must not become
// guessed recipes, including on programs that have their own declared delivery recipe.
func TestInstallHintsRequireDeclaredPackageEvidence(t *testing.T) {
	for name, decode := range map[string]func([]byte) (*Manifest, []string){
		"strict":   DecodeTOML,
		"use":      func(b []byte) (*Manifest, []string) { m, p, _ := DecodeTOMLForUse(b); return m, p },
		"tolerant": func(b []byte) (*Manifest, []string) { m, p, _ := DecodeTOMLTolerant(b); return m, p },
	} {
		t.Run(name, func(t *testing.T) {
			m, problems := decode([]byte(`[[program]]
bin = "unknown-tool"

[[program]]
bin = "declared-tool"
install = { apt = "actual-deb-package" }

[[program]]
bin = "recipe-tool"
via = "npm"
package = "actual-npm-package"
`))
			if len(problems) != 0 {
				t.Fatal(problems)
			}
			reqs := m.DepRequirements()
			if len(reqs) != 3 {
				t.Fatalf("requirements = %#v", reqs)
			}
			if len(reqs[0].Hints) != 0 || len(reqs[2].Hints) != 0 {
				t.Errorf("invented manager mappings: %#v", reqs)
			}
			if len(reqs[1].Hints) != 1 || reqs[1].Hints["apt"] != "actual-deb-package" {
				t.Errorf("explicit sparse mapping changed: %#v", reqs[1])
			}
			if reqs[2].SelfInstall != "npm install -g actual-npm-package" {
				t.Errorf("declared recipe changed: %#v", reqs[2])
			}
		})
	}
}
