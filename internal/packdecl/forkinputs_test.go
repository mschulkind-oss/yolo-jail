package packdecl

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// forkInputsTOML is a source fork declaring the per-binary input paths, in the spelling a pack
// author writes. Its source names the repository the inputs are relative to.
const forkInputsTOML = `
name = "pi-fork"

[[program]]
bin = "tillr"
via = "source"
fork_of = "tillr"
source = "git+https://github.com/example/tillr?ref=main"
build = "make install"
produces = [".local/bin/tillr"]
inputs = ["tools/tillr-view", "tools/tillr", "go.mod", "go.sum"]
`

func decodeForkInputsManifest(t *testing.T, data string) *Manifest {
	t.Helper()
	m, problems := DecodeTOML([]byte(data))
	if len(problems) > 0 {
		t.Fatalf("fixture refused: %v", problems)
	}
	return m
}

// TestForkInputsRoundTrip: the inputs a fork declares decode from TOML, encode back to TOML, and
// survive the receipt codec as the same value.
func TestForkInputsRoundTrip(t *testing.T) {
	want := []string{"tools/tillr-view", "tools/tillr", "go.mod", "go.sum"}
	m := decodeForkInputsManifest(t, forkInputsTOML)
	if got := m.Contributes[0].Inputs; !reflect.DeepEqual(got, want) {
		t.Fatalf("decoded inputs = %v, want %v", got, want)
	}

	encoded, err := EncodeTOML(m)
	if err != nil {
		t.Fatalf("EncodeTOML: %v", err)
	}
	again, problems := DecodeTOML(encoded)
	if len(problems) > 0 {
		t.Fatalf("re-decode of the encoded manifest refused: %v\n%s", problems, encoded)
	}
	if got := again.Contributes[0].Inputs; !reflect.DeepEqual(got, want) {
		t.Errorf("TOML round trip inputs = %v, want %v", got, want)
	}

	receipt, err := EncodeManifest(m)
	if err != nil {
		t.Fatalf("EncodeManifest: %v", err)
	}
	back, err := DecodeManifest(json.RawMessage(receipt))
	if err != nil {
		t.Fatalf("DecodeManifest: %v", err)
	}
	if !reflect.DeepEqual(back, m) {
		t.Errorf("receipt round trip changed the manifest:\n got %+v\nwant %+v", back, m)
	}
}

// TestForkInputsRefusals: every malformed inputs list is refused with a message naming the field,
// and inputs on a program that is not a source fork is refused where no consumer reads it.
func TestForkInputsRefusals(t *testing.T) {
	many := make([]string, maxForkInputs+1)
	for i := range many {
		many[i] = fmt.Sprintf("dir%d", i)
	}
	cases := []struct {
		name   string
		inputs []string
		want   string
	}{
		{"absolute", []string{"/etc/passwd"}, "must be relative"},
		{"dotdot", []string{"tools/../../secret"}, `must not contain ".."`},
		{"empty", []string{""}, "is empty"},
		{"dot", []string{"."}, "names the source root"},
		{"unclean", []string{"./go.mod"}, "must be a clean path"},
		{"trailing slash", []string{"tools/"}, "must be a clean path"},
		{"backslash", []string{`tools\x`}, `must use "/"`},
		{"duplicate", []string{"go.mod", "go.mod"}, "is already listed"},
		{"too many", many, "at most"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := goodFork()
			c.Inputs = tc.inputs
			joined := strings.Join(validateContribution("contributes[0]", c), "\n")
			if !strings.Contains(joined, tc.want) {
				t.Errorf("want a problem containing %q, got:\n%s", tc.want, joined)
			}
		})
	}

	t.Run("non-source program", func(t *testing.T) {
		c := Contribution{Kind: KindProgram, Bin: "pi", Via: "npm", Package: "pi",
			Inputs: []string{"go.mod"}}
		joined := strings.Join(validateContribution("contributes[0]", c), "\n")
		if !strings.Contains(joined, `takes "inputs"`) {
			t.Errorf("want a refusal of inputs on an npm program, got:\n%s", joined)
		}
	})

	t.Run("TOML on an installer program", func(t *testing.T) {
		_, problems := DecodeTOML([]byte(`
name = "x"

[[program]]
bin = "x"
via = "installer"
url = "https://example.com/install.sh"
inputs = ["go.mod"]
`))
		if joined := strings.Join(problems, "\n"); !strings.Contains(joined, `takes "inputs"`) {
			t.Errorf("want a refusal of inputs on an installer program, got:\n%s", joined)
		}
	})
}

// TestForkInputsAreAFieldOfTheRecipe: the recipe ignores the order inputs are written in, and moves
// when one is added or removed. A fork with no inputs keeps the recipe it had before the field
// existed, so no entry it built stops hitting.
func TestForkInputsAreAFieldOfTheRecipe(t *testing.T) {
	base := Install{Kind: InstallKindSource, Bin: "tillr", Source: "git+https://h/r?ref=main",
		Build: "make install", Produces: []string{".local/bin/tillr"}}

	ordered := base
	ordered.Inputs = []string{"go.mod", "tools/tillr", "go.sum"}
	reordered := base
	reordered.Inputs = []string{"go.sum", "go.mod", "tools/tillr"}
	if ordered.SourceRecipe() != reordered.SourceRecipe() {
		t.Errorf("reordering inputs moved the recipe: %s vs %s", ordered.SourceRecipe(), reordered.SourceRecipe())
	}

	if base.SourceRecipe() == ordered.SourceRecipe() {
		t.Errorf("declaring inputs did not move the recipe")
	}
	added := ordered
	added.Inputs = append(append([]string(nil), ordered.Inputs...), "tools/extra")
	removed := ordered
	removed.Inputs = []string{"go.mod", "tools/tillr"}
	if added.SourceRecipe() == ordered.SourceRecipe() || removed.SourceRecipe() == ordered.SourceRecipe() ||
		added.SourceRecipe() == removed.SourceRecipe() {
		t.Errorf("adding or removing an input did not give a distinct recipe")
	}

	if got, want := base.SourceRecipe(), ForkSourceRecipe(base.Source, base.Build, base.Produces, nil); got != want {
		t.Errorf("a fork without inputs has recipe %s, want the pre-inputs %s", got, want)
	}

	patched := ordered
	patched.Patches = "patches"
	patchedRemoved := patched
	patchedRemoved.Inputs = removed.Inputs
	if patched.PatchedSourceRecipe("d") == patchedRemoved.PatchedSourceRecipe("d") {
		t.Errorf("a patched fork's recipe ignored its inputs")
	}
}

func TestPackTreeInputsValidationAndRecipe(t *testing.T) {
	c := Contribution{
		Kind:   KindProgram,
		Bin:    "tillr",
		Via:    ViaPack,
		From:   "files/local/share/tillr",
		Build:  "go -C tillr-cli build -o ../.bin/tillr .",
		Run:    ".bin/tillr",
		Inputs: []string{"go.work", "tillr-cli", "tillr-store"},
	}
	if problems := validateContribution("contributes[0]", c); len(problems) > 0 {
		t.Fatalf("valid pack-tree inputs refused: %v", problems)
	}

	bad := c
	bad.Inputs = []string{"../escape"}
	if problems := validateContribution("contributes[0]", bad); len(problems) == 0 {
		t.Fatalf("expected refusal for ../escape in pack-tree inputs")
	}

	base := Install{Kind: InstallKindSource, Bin: "tillr", PackFrom: c.From, Build: c.Build, PackRun: c.Run}
	if got, want := base.PackTreeRecipe(), PackTreeRecipeWithCommit(c.From, c.Build, c.Run, ""); got != want {
		t.Fatalf("pack-tree without inputs changed recipe: %s vs %s", got, want)
	}

	ordered := base
	ordered.Inputs = []string{"tillr-cli", "go.work", "tillr-store"}
	reordered := base
	reordered.Inputs = []string{"tillr-store", "tillr-cli", "go.work"}
	if ordered.PackTreeRecipe() != reordered.PackTreeRecipe() {
		t.Fatalf("reordering pack-tree inputs changed recipe")
	}
	if base.PackTreeRecipe() == ordered.PackTreeRecipe() {
		t.Fatalf("adding pack-tree inputs did not change recipe")
	}
	added := ordered
	added.Inputs = append(append([]string(nil), ordered.Inputs...), "tillr-gate")
	if added.PackTreeRecipe() == ordered.PackTreeRecipe() {
		t.Fatalf("adding an input did not change pack-tree recipe")
	}
}
