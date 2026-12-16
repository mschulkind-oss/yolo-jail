package messagegallery

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// sourceIndexFixture is one package with a plain function, a multi-line call, a grouped var
// block whose second spec emits, and a grouped const block with two literals.
const sourceIndexFixture = `package sample

import (
	"fmt"
	"io"
	"os"
)

func Single(w io.Writer) {
	fmt.Fprintln(w, "single call wording here")
}

func Multi(w io.Writer) {
	fmt.Fprintf(w,
		"multi line call %s",
		"tail")
}

var (
	firstSpec  = fmt.Sprint("first spec wording text")
	secondSpec = fmt.Fprintln(os.Stderr, "second spec wording text")
)

const (
	constA = "const block first literal text"
	constB = "const block second literal text"
)
`

// lineOf returns the 1-based line of the first line of src that contains substr.
func lineOf(t *testing.T, src, substr string) int {
	t.Helper()
	for i, l := range strings.Split(src, "\n") {
		if strings.Contains(l, substr) {
			return i + 1
		}
	}
	t.Fatalf("%q not found in fixture", substr)
	return 0
}

func writeFixtureTree(t *testing.T, root string, files map[string]string) {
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

func TestBuildSourceIndexParsesOnlyNonTestGoUnderInternal(t *testing.T) {
	root := t.TempDir()
	writeFixtureTree(t, root, map[string]string{
		"internal/sample/emit.go":      sourceIndexFixture,
		"internal/sample/emit_test.go": "package sample\n\nconst x = \"only in a test file wording\"\n",
		"internal/vendor/v/v.go":       "package v\n\nconst y = \"vendored wording never indexed\"\n",
		"internal/testdata/td/td.go":   "package td\n\nconst z = \"testdata wording never indexed\"\n",
		"cmd/outside/outside.go":       "package outside\n\nconst w = \"outside internal never indexed\"\n",
	})

	idx, err := BuildSourceIndex(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{
		"only in a test file wording",
		"vendored wording never indexed",
		"testdata wording never indexed",
		"outside internal never indexed",
	} {
		if got := idx.MatchWording(text, nil); len(got) != 0 {
			t.Errorf("MatchWording(%q) = %+v, want no match", text, got)
		}
	}
	got := idx.MatchWording("second spec wording text", nil)
	if len(got) != 1 || got[0].File != "internal/sample/emit.go" {
		t.Fatalf("working-tree literal not indexed under internal/: %+v", got)
	}
}

func TestResolveEmitLineIsTheExactCallExpressionLine(t *testing.T) {
	src := []byte(sourceIndexFixture)
	file := "internal/sample/emit.go"

	// A single call: its own line, not the line where Single starts.
	want := lineOf(t, sourceIndexFixture, `fmt.Fprintln(w, "single call`)
	got, err := ResolveEmitLine(src, file, "sample.Single#1")
	if err != nil || got != want {
		t.Fatalf("sample.Single#1 = %d, %v; want %d", got, err, want)
	}
	if fn := lineOf(t, sourceIndexFixture, "func Single"); got == fn {
		t.Fatalf("resolved to the function's first line %d, not the call", fn)
	}

	// A multi-line call starts on the line that names fmt.Fprintf.
	want = lineOf(t, sourceIndexFixture, "fmt.Fprintf(w,")
	got, err = ResolveEmitLine(src, file, "sample.Multi#1")
	if err != nil || got != want {
		t.Fatalf("sample.Multi#1 = %d, %v; want %d", got, err, want)
	}

	if _, err := ResolveEmitLine(src, file, "sample.Single#2"); err == nil {
		t.Fatal("ordinal with no listed call resolved without error")
	}
	if _, err := ResolveEmitLine(src, file, "sample.Missing#1"); err == nil {
		t.Fatal("missing declaration resolved without error")
	}
}

func TestGroupedValueSpecsAttributeEachSpecAccurately(t *testing.T) {
	src := []byte(sourceIndexFixture)
	file := "internal/sample/emit.go"

	// The emitting call is in the second spec, so its site is secondSpec#1, not firstSpec.
	want := lineOf(t, sourceIndexFixture, `fmt.Fprintln(os.Stderr`)
	got, err := ResolveEmitLine(src, file, "sample.secondSpec#1")
	if err != nil || got != want {
		t.Fatalf("sample.secondSpec#1 = %d, %v; want %d", got, err, want)
	}
	// firstSpec has no listed call, so its ordinal 1 does not exist under that name.
	if _, err := ResolveEmitLine(src, file, "sample.firstSpec#1"); err == nil {
		t.Fatal("firstSpec#1 resolved to a call that is in secondSpec")
	}

	idx := &SourceIndex{}
	if err := idx.AddSource(file, src); err != nil {
		t.Fatal(err)
	}
	cases := map[string]string{
		"first spec wording text":         "sample.firstSpec",
		"second spec wording text":        "sample.secondSpec",
		"const block first literal text":  "sample.constA",
		"const block second literal text": "sample.constB",
	}
	for text, symbol := range cases {
		m := idx.MatchWording(text, nil)
		if len(m) != 1 || m[0].Symbol != symbol {
			t.Errorf("MatchWording(%q) = %+v, want one match with symbol %s", text, m, symbol)
		}
	}
}

func TestEmitSiteRoundTripAgreesWithEmitsiteResolution(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeFixtureTree(t, root, map[string]string{"go.mod": "module " + ModulePath + "\n\ngo 1.26\n"})
	writeFixtureTree(t, root, map[string]string{"internal/sample/emit.go": sourceIndexFixture})
	abs := filepath.Join(root, "internal", "sample", "emit.go")

	line := lineOf(t, sourceIndexFixture, `fmt.Fprintln(os.Stderr`)
	ref, err := ResolveEmitSite(root, abs, line)
	if err != nil {
		t.Fatal(err)
	}
	if ref.Site != "sample.secondSpec#1" {
		t.Fatalf("emitsite gave %q, want sample.secondSpec#1", ref.Site)
	}
	got, err := ResolveEmitLine([]byte(sourceIndexFixture), "internal/sample/emit.go", ref.Site)
	if err != nil || got != line {
		t.Fatalf("ResolveEmitLine(%s) = %d, %v; want %d", ref.Site, got, err, line)
	}
}

func TestStaticFragmentsSplitAtFormatVerbs(t *testing.T) {
	got := staticFragments("Repository scope changed for %s and then %d%% of total budget %[1]v remains")
	want := []string{"Repository scope changed for ", "% of total budget "}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("staticFragments = %q, want %q", got, want)
	}
	if got := staticFragments("short %s"); len(got) != 0 {
		t.Fatalf("fragments shorter than %d were kept: %q", minFragment, got)
	}
}

const wordingFixture = `package sample

import (
	"fmt"
	"io"
)

func A(w io.Writer) {
	fmt.Fprintln(w, "Repository scope changed for ")
}

func B(w io.Writer) {
	fmt.Fprintln(w, "Repository scope changed for %s and more")
}

func C(w io.Writer) {
	fmt.Fprintln(w, "Repository scope changed for the whole tree")
}
`

func wordingIndex(t *testing.T) *SourceIndex {
	t.Helper()
	idx := &SourceIndex{}
	if err := idx.AddSource("internal/sample/wording.go", []byte(wordingFixture)); err != nil {
		t.Fatal(err)
	}
	return idx
}

func TestMatchWordingLongestMatchWinsAndTiesAreAllReturned(t *testing.T) {
	idx := wordingIndex(t)

	// The longest fragment (C's whole sentence) wins outright over the shared prefix.
	got := idx.MatchWording("Repository scope changed for the whole tree now", nil)
	if len(got) != 1 || got[0].Symbol != "sample.C" {
		t.Fatalf("longest match: got %+v, want only sample.C", got)
	}

	// Only the shared 29-byte prefix matches: A and B tie and both are reported.
	got = idx.MatchWording("Repository scope changed for x", nil)
	if len(got) != 2 || got[0].Symbol != "sample.A" || got[1].Symbol != "sample.B" {
		t.Fatalf("tie: got %+v, want sample.A and sample.B", got)
	}

	if got := idx.MatchWording("nothing here matches", nil); len(got) != 0 {
		t.Fatalf("unrelated text matched: %+v", got)
	}
}

func TestMatchWordingHonorsPins(t *testing.T) {
	idx := wordingIndex(t)
	got := idx.MatchWording("Repository scope changed for x", []WordingPin{{Symbol: "sample.B"}})
	if len(got) != 1 || got[0].Symbol != "sample.B" {
		t.Fatalf("pinned to B: got %+v", got)
	}
	got = idx.MatchWording("Repository scope changed for x", []WordingPin{{Symbol: "sample.A", File: "other.go"}})
	if len(got) != 0 {
		t.Fatalf("pin with the wrong file matched: %+v", got)
	}
}

func TestCheckPinsReportsBrokenWorkingTreePins(t *testing.T) {
	idx := wordingIndex(t)
	if errs := idx.CheckPins([]WordingPin{{Symbol: "sample.B"}, {Symbol: "sample.A", File: "internal/sample/wording.go"}}); len(errs) != 0 {
		t.Fatalf("valid pins reported: %v", errs)
	}
	if err := idx.AddSource("internal/sample/short.go", []byte("package sample\n\nvar shortTag = \"%s\"\n")); err != nil {
		t.Fatal(err)
	}
	if errs := idx.CheckPins([]WordingPin{{Symbol: "sample.shortTag"}}); len(errs) != 1 {
		t.Fatalf("pin to a symbol with only unmatchable literals: got %d errors, want 1", len(errs))
	}
	for _, bad := range []WordingPin{
		{Symbol: "sample.Gone"},
		{Symbol: "sample.A", File: "internal/other/elsewhere.go"},
		{Symbol: ""},
	} {
		errs := idx.CheckPins([]WordingPin{bad})
		if len(errs) != 1 {
			t.Fatalf("pin %+v: got %d errors, want 1", bad, len(errs))
		}
		if !strings.Contains(errs[0].Error(), bad.Symbol) && bad.Symbol != "" {
			t.Errorf("error does not name the pin %q: %v", bad.Symbol, errs[0])
		}
	}
}

func TestDeclarationPresentForSiteFate(t *testing.T) {
	src := []byte(sourceIndexFixture)
	file := "internal/sample/emit.go"
	if _, err := ResolveEmitLine(src, file, "other.Single#1"); err == nil {
		t.Fatal("a site from another package resolved")
	}
	if _, err := ResolveEmitLine(src, file, ".Single#1"); err == nil {
		t.Fatal("a site with an empty package resolved")
	}
	if got, err := DeclarationPresent(src, file, "other.Single"); err != nil || got {
		t.Fatalf("DeclarationPresent for another package = %v, %v; want false", got, err)
	}
	for site, want := range map[string]bool{
		"sample.secondSpec#1": true,
		"sample.secondSpec":   true,
		"sample.constB":       true,
		"sample.Single#1":     true,
		"sample.Gone#1":       false,
	} {
		got, err := DeclarationPresent(src, file, site)
		if err != nil || got != want {
			t.Errorf("DeclarationPresent(%s) = %v, %v; want %v", site, got, err, want)
		}
	}
}

func TestEditorLinkTemplateAndCopyableRef(t *testing.T) {
	t.Setenv(EditorURLEnv, "")
	if got := EditorLink(EditorTemplate(), "/w/a.go", 7); got != "vscode://file/w/a.go:7" {
		t.Fatalf("default link = %q", got)
	}

	t.Setenv(EditorURLEnv, "idea://open?file={path}&line={line}")
	if got := EditorLink(EditorTemplate(), "/home/u/my dir/a.go", 12); got != "idea://open?file=/home/u/my%20dir/a.go&line=12" {
		t.Fatalf("override link = %q", got)
	}
	if got := EditorLink("file://{path}", "/w/a.go", 3); got != "file:///w/a.go" {
		t.Fatalf("file:// link = %q", got)
	}
	if got := EditorLink("", "/w/a.go", 3); got != "vscode://file/w/a.go:3" {
		t.Fatalf("empty template link = %q", got)
	}

	if got := CopyableRef("internal/x/a.go", 7); got != "internal/x/a.go:7" {
		t.Fatalf("copyable ref = %q", got)
	}
}
