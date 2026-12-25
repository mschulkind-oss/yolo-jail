package configdoc

import "testing"

const outlineFixture = `name = "fx"
  [[autonomy]]
autonomous.launch = [{ bin = "a" }, { bin = "b" }]
guarded.config = [
  # first row
  { name = "s", path = "~/x" },
]

[providers.zed]
models = { "m1" = "m1" }
endpoints.openai.base_url = "https://x"

[[launch]]
bin = "top"

[[autonomy]]
guarded.launch = [{ bin = "c" }]

[providers.late]
[providers.late.models]
"m2" = "m2"
`

// outlineSteps are the covered paths the fixture holds, in both spellings.
var outlineSteps = [][]Step{
	{{Key: "name"}},
	{{Key: "autonomy"}, {Index: 0, IsIndex: true}},
	{{Key: "autonomy"}, {Index: 1, IsIndex: true}},
	{{Key: "autonomy"}, {Index: 0, IsIndex: true}, {Key: "autonomous"}, {Key: "launch"}, {Index: 1, IsIndex: true}},
	{{Key: "autonomy"}, {Index: 0, IsIndex: true}, {Key: "guarded"}, {Key: "config"}, {Index: 0, IsIndex: true}},
	{{Key: "autonomy"}, {Index: 1, IsIndex: true}, {Key: "guarded"}, {Key: "launch"}, {Index: 0, IsIndex: true}},
	{{Key: "launch"}, {Index: 0, IsIndex: true}},
	{{Key: "providers"}},
	{{Key: "providers"}, {Key: "zed"}},
	{{Key: "providers"}, {Key: "zed"}, {Key: "models"}},
	{{Key: "providers"}, {Key: "zed"}, {Key: "models"}, {Key: "m1"}},
	{{Key: "providers"}, {Key: "zed"}, {Key: "endpoints"}},
	{{Key: "providers"}, {Key: "late"}},
	{{Key: "providers"}, {Key: "late"}, {Key: "models"}, {Key: "m2"}},
}

// TestTOMLOutlineAgreesWithTheFullIndex pins each covered lookup to the full index.
func TestTOMLOutlineAgreesWithTheFullIndex(t *testing.T) {
	full, err := Parse([]byte(outlineFixture), TOML)
	if err != nil {
		t.Fatal(err)
	}
	outline, err := ParseTOMLOutline([]byte(outlineFixture))
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range outlineSteps {
		if !TOMLOutlineCovers(path) {
			t.Fatalf("path %v should be covered", path)
		}
		type lookup func(...Step) (Span, bool, error)
		pairs := map[string][2]lookup{
			"item":   {outline.Item, full.Index.Item},
			"table":  {outline.Table, full.Index.Table},
			"member": {outline.Member, full.Index.Member},
			"value":  {outline.Value, full.Index.Value},
		}
		for name, pair := range pairs {
			gotSpan, gotOK, gotErr := pair[0](path...)
			wantSpan, wantOK, wantErr := pair[1](path...)
			if gotSpan != wantSpan || gotOK != wantOK || (gotErr == nil) != (wantErr == nil) {
				t.Errorf("%s %v: outline (%v,%v) full (%v,%v)", name, path, gotSpan, gotOK, wantSpan, wantOK)
			}
		}
	}
}

func TestTOMLOutlineCoversOnlyTheClosedSet(t *testing.T) {
	cases := []struct {
		path []Step
		want bool
	}{
		{nil, false},
		{[]Step{{Key: "kind"}}, true},
		{[]Step{{Key: "kind"}, {Index: 0, IsIndex: true}}, true},
		{[]Step{{Key: "providers"}, {Key: "x"}, {Key: "models"}, {Key: "m"}}, true},
		{[]Step{{Key: "providers"}, {Key: "x"}, {Key: "variants"}, {Index: 0, IsIndex: true}}, false},
		{[]Step{{Key: "autonomy"}, {Index: 0, IsIndex: true}, {Key: "guarded"}}, false},
		{[]Step{{Key: "autonomy"}, {Index: 0, IsIndex: true}, {Key: "guarded"}, {Key: "config"}}, false},
		{[]Step{{Key: "autonomy"}, {Index: 0, IsIndex: true}, {Key: "guarded"}, {Key: "config"}, {Index: 0, IsIndex: true}}, true},
		{[]Step{{Key: "autonomy"}, {Index: 0, IsIndex: true}, {Key: "other"}, {Key: "launch"}, {Index: 0, IsIndex: true}}, false},
		{[]Step{{Key: "kind"}, {Key: "field"}}, false},
	}
	for _, c := range cases {
		if got := TOMLOutlineCovers(c.path); got != c.want {
			t.Errorf("TOMLOutlineCovers(%v) = %v, want %v", c.path, got, c.want)
		}
	}
}

// TestTOMLOutlineHoldsNoPathsOutsideItsSet checks the outline does not record rows
// that the closed set leaves to the full index.
func TestTOMLOutlineHoldsNoPathsOutsideItsSet(t *testing.T) {
	outline, err := ParseTOMLOutline([]byte(outlineFixture))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := outline.Item(Step{Key: "autonomy"}, Step{Index: 0, IsIndex: true}, Step{Key: "guarded"}, Step{Key: "config"}, Step{Index: 0, IsIndex: true}, Step{Key: "name"}); ok {
		t.Fatal("a leaf under a config row must not be in the outline")
	}
}

func BenchmarkParseTOMLFullIndex(b *testing.B) {
	data := []byte(outlineFixture)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := Parse(data, TOML); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkParseTOMLOutline(b *testing.B) {
	data := []byte(outlineFixture)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := ParseTOMLOutline(data); err != nil {
			b.Fatal(err)
		}
	}
}
