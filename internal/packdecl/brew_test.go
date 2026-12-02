package packdecl

import (
	"strings"
	"testing"
)

func TestBrewProgramTOMLAndJSONDecode(t *testing.T) {
	tomlSrc := `
[[program]]
bin = "swarf"
via = "brew"
formula = "mschulkind-oss/tap/swarf"
path = "bin/swarf"
`
	m, probs := DecodeTOML([]byte(tomlSrc))
	if len(probs) != 0 {
		t.Fatalf("DecodeTOML problems: %v", probs)
	}
	ins := m.InstallContributions()
	if len(ins) != 1 {
		t.Fatalf("InstallContributions = %d, want 1", len(ins))
	}
	in := ins[0]
	if in.Kind != InstallKindBrew || in.Bin != "swarf" || in.Formula != "mschulkind-oss/tap/swarf" || in.BrewPath != "bin/swarf" {
		t.Errorf("Install = %+v", in)
	}
	if in.InstallHints["brew"] != "mschulkind-oss/tap/swarf" {
		t.Errorf("derived InstallHints[brew] = %q, want formula (PT-D11)", in.InstallHints["brew"])
	}
	deps := m.DepRequirements()
	if len(deps) != 1 || deps[0].Hints["brew"] != "mschulkind-oss/tap/swarf" ||
		deps[0].SelfInstall != "brew install mschulkind-oss/tap/swarf" || deps[0].SelfInstallVia != ViaBrew {
		t.Errorf("DepRequirements = %+v", deps)
	}

	jsonSrc := `{"contributes":[{"kind":"program","bin":"swarf","via":"brew","formula":"mschulkind-oss/tap/swarf"}]}`
	jm, jprobs := Decode([]byte(jsonSrc))
	if len(jprobs) != 0 {
		t.Fatalf("Decode JSON problems: %v", jprobs)
	}
	jins := jm.InstallContributions()
	if len(jins) != 1 || jins[0].Kind != InstallKindBrew || jins[0].Formula != "mschulkind-oss/tap/swarf" || jins[0].BrewPath != "" {
		t.Errorf("JSON Install = %+v", jins)
	}
}

func TestBrewProgramValidation(t *testing.T) {
	cases := map[string]struct {
		c    Contribution
		want string
	}{
		"missing formula": {
			Contribution{Kind: KindProgram, Bin: "tool", Via: ViaBrew},
			`needs "formula"`,
		},
		"bare formula": {
			Contribution{Kind: KindProgram, Bin: "tool", Via: ViaBrew, Formula: "tool"},
			`owner/tap/name`,
		},
		"two segment formula": {
			Contribution{Kind: KindProgram, Bin: "tool", Via: ViaBrew, Formula: "org/tool"},
			`owner/tap/name`,
		},
		"formula with whitespace": {
			Contribution{Kind: KindProgram, Bin: "tool", Via: ViaBrew, Formula: "org/tap/tool name"},
			`whitespace`,
		},
		"formula with dotdot": {
			Contribution{Kind: KindProgram, Bin: "tool", Via: ViaBrew, Formula: "org/../tool"},
			`invalid segment`,
		},
		"absolute path": {
			Contribution{Kind: KindProgram, Bin: "tool", Via: ViaBrew, Formula: "org/tap/tool", Path: "/usr/bin/tool"},
			`relative path`,
		},
		"dotdot path": {
			Contribution{Kind: KindProgram, Bin: "tool", Via: ViaBrew, Formula: "org/tap/tool", Path: "../tool"},
			`".."`,
		},
		"uncleaned path": {
			Contribution{Kind: KindProgram, Bin: "tool", Via: ViaBrew, Formula: "org/tap/tool", Path: "bin//tool"},
			`cleaned relative path`,
		},
		"dot path": {
			Contribution{Kind: KindProgram, Bin: "tool", Via: ViaBrew, Formula: "org/tap/tool", Path: "."},
			`inside the archive`,
		},
		"install_hints refused beside formula": {
			Contribution{Kind: KindProgram, Bin: "tool", Via: ViaBrew, Formula: "org/tap/tool", InstallHints: map[string]string{"brew": "org/tap/tool"}},
			`does not take "install_hints"`,
		},
		"package refused": {
			Contribution{Kind: KindProgram, Bin: "tool", Via: ViaBrew, Formula: "org/tap/tool", Package: "pkg"},
			`does not take "package"`,
		},
		"url refused": {
			Contribution{Kind: KindProgram, Bin: "tool", Via: ViaBrew, Formula: "org/tap/tool", URL: "https://example.invalid/i.sh"},
			`does not take "url"`,
		},
		"formula on npm refused": {
			Contribution{Kind: KindProgram, Bin: "tool", Via: "npm", Package: "pkg", Formula: "org/tap/tool"},
			`"formula" is only read by a "program" delivered via "brew"`,
		},
		"formula on non-program refused": {
			Contribution{Kind: KindState, At: ".tool", Formula: "org/tap/tool"},
			`does not take "formula"`,
		},
		"path on npm refused": {
			Contribution{Kind: KindProgram, Bin: "tool", Via: "npm", Package: "pkg", Path: "bin/tool"},
			`does not take "path"`,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			probs := validateContribution("contributes[0]", tc.c)
			joined := strings.Join(probs, "\n")
			if !strings.Contains(joined, tc.want) {
				t.Errorf("problems = %v, want substring %q", probs, tc.want)
			}
		})
	}
}

func TestBrewProgramRefusedAtWorkspaceScope(t *testing.T) {
	m := &Manifest{
		Contributes: []Contribution{
			{Kind: KindProgram, Bin: "swarf", Via: ViaBrew, Formula: "mschulkind-oss/tap/swarf"},
		},
	}
	probs := CheckWorkspaceAdmission(m, nil)
	if len(probs) == 0 {
		t.Fatal("CheckWorkspaceAdmission admitted a via=brew program; must refuse (PT-D10, WP-D1)")
	}
	if !strings.Contains(probs[0].String(), `via "brew"`) {
		t.Errorf("problem = %q, want mention of via \"brew\"", probs[0].String())
	}
}
