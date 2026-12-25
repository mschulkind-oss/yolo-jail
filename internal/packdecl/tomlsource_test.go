package packdecl

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// tomlSourceModes are the three read modes decodeTOML serves.
var tomlSourceModes = []manifestReadMode{manifestStrict, manifestUse, manifestTolerant}

// shippedManifestTOML returns every packs/*/pack.toml in the repository.
func shippedManifestTOML(t testing.TB) map[string][]byte {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join("..", "..", "packs", "*", "pack.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) == 0 {
		t.Fatal("no shipped packs/*/pack.toml found")
	}
	out := make(map[string][]byte, len(paths))
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		out[path] = data
	}
	return out
}

// decodeTwice decodes data once through the row outline and once with every lookup
// answered by the full index, and returns both results.
func decodeTwice(data []byte, mode manifestReadMode) (outline, full decodeResult) {
	return decodeOnce(data, mode, false), decodeOnce(data, mode, true)
}

type decodeResult struct {
	m        *Manifest
	problems []string
	skipped  []string
	src      *tomlSource
	err      []string
}

func decodeOnce(data []byte, mode manifestReadMode, forceFull bool) decodeResult {
	src, err := openTOMLSource(data)
	if err != nil {
		return decodeResult{err: []string{err.Error()}}
	}
	src.forceFull = forceFull
	m, problems, skipped := decodeTOMLSource(src, mode)
	return decodeResult{m: m, problems: problems, skipped: skipped, src: src}
}

// TestTOMLOutlineDecodesLikeTheFullIndex is the differential check of the row
// outline: every manifest decodes to the same locations, order, problems and skips
// whether lookups use the outline or the full index.
func TestTOMLOutlineDecodesLikeTheFullIndex(t *testing.T) {
	inputs := map[string][]byte{
		"malformed":   []byte("name = \n"),
		"date":        []byte("name = \"x\"\nwhen = 1979-05-27\n"),
		"indented":    []byte("  name = \"indented\"\n  [[autonomy]]\n    autonomous.launch = [{ bin = \"x\" }]\n"),
		"nonascii":    []byte("# caf\u00e9 \u2713\nname = \"x\"\n[[launch]]\nbin = \"y\"\n"),
		"unknown_top": []byte("name = \"x\"\n[[nosuch]]\nfoo = 1\n"),
	}
	for path, data := range shippedManifestTOML(t) {
		inputs[path] = data
		inputs[path+"#preceded"] = append([]byte("# caf\u00e9\n"), data...)
	}
	for name, data := range inputs {
		for _, mode := range tomlSourceModes {
			t.Run(fmt.Sprintf("%s/mode%d", filepath.Base(filepath.Dir(name))+"/"+filepath.Base(name), mode), func(t *testing.T) {
				outline, full := decodeTwice(data, mode)
				if !reflect.DeepEqual(outline.err, full.err) {
					t.Fatalf("open errors differ: %v vs %v", outline.err, full.err)
				}
				if outline.err != nil {
					return
				}
				if !reflect.DeepEqual(outline.m, full.m) {
					t.Fatalf("manifests differ:\noutline: %+v\nfull:    %+v", outline.m, full.m)
				}
				if !reflect.DeepEqual(outline.problems, full.problems) {
					t.Fatalf("problems differ:\noutline: %q\nfull:    %q", outline.problems, full.problems)
				}
				if !reflect.DeepEqual(outline.skipped, full.skipped) {
					t.Fatalf("skips differ:\noutline: %q\nfull:    %q", outline.skipped, full.skipped)
				}
			})
		}
	}
}

// TestCleanDecodeLeavesTheFullIndexUnbuilt pins the lazy index: a clean decode of
// every shipped manifest never builds the full configdoc.Index.
func TestCleanDecodeLeavesTheFullIndexUnbuilt(t *testing.T) {
	for path, data := range shippedManifestTOML(t) {
		for _, mode := range tomlSourceModes {
			res := decodeOnce(data, mode, false)
			if res.err != nil {
				t.Fatalf("%s: open failed: %v", path, res.err)
			}
			if len(res.problems) > 0 || len(res.skipped) > 0 {
				continue
			}
			if res.src.fullTried || res.src.full != nil {
				t.Errorf("%s mode %d: clean decode built the full index", path, mode)
			}
		}
	}
}

// allocationFixture is a manifest with a large model catalog. The catalog is what an
// eager full index would visit leaf by leaf, so it makes the allocation gap clear.
func allocationFixture(t testing.TB) []byte {
	t.Helper()
	var b strings.Builder
	b.WriteString("name = \"alloc\"\n\n[providers.big]\nmodels = { ")
	for i := 0; i < 300; i++ {
		fmt.Fprintf(&b, "\"model-%03d\" = \"model-%03d\", ", i, i)
	}
	b.WriteString("\"last\" = \"last\" }\noptions.model = \"last\"\n\n")
	b.WriteString("[[autonomy]]\nautonomous.config = [{ managed = { defaultMode = \"acceptEdits\" }, name = \"settings\", path = \"~/.claude/settings.json\" }]\n")
	b.WriteString("autonomous.launch = [{ bin = \"claude\", flags = [\"--x\"] }]\n")
	return []byte(b.String())
}

// allocBudget is the ceiling on testing.AllocsPerRun for DecodeTOML on allocationFixture.
// It is the measured count plus 10%. The test also asserts it is below the count with
// the full index forced, so a return to eager indexing cannot fit in the margin.
const allocBudget = 18435

func TestDecodeTOMLAllocationBudget(t *testing.T) {
	data := allocationFixture(t)
	if m, problems := DecodeTOML(data); m == nil || len(problems) > 0 {
		t.Fatalf("fixture must decode cleanly, got problems %q", problems)
	}
	lazy := testing.AllocsPerRun(10, func() { DecodeTOML(data) })
	forced := testing.AllocsPerRun(10, func() {
		src, err := openTOMLSource(data)
		if err != nil {
			t.Fatal(err)
		}
		src.forceFull = true
		decodeTOMLSource(src, manifestStrict)
	})
	t.Logf("allocs per decode: lazy=%.0f forced-full=%.0f budget=%d", lazy, forced, allocBudget)
	if lazy > allocBudget {
		t.Fatalf("DecodeTOML allocates %.0f per run, over the budget of %d", lazy, allocBudget)
	}
	if allocBudget >= forced {
		t.Fatalf("budget %d is not below the forced full-index count %.0f", allocBudget, forced)
	}
}

func BenchmarkDecodeTOMLShipped(b *testing.B) {
	manifests := shippedManifestTOML(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for _, data := range manifests {
			DecodeTOML(data)
		}
	}
}

func BenchmarkDecodeTOMLForcedFull(b *testing.B) {
	manifests := shippedManifestTOML(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for _, data := range manifests {
			src, err := openTOMLSource(data)
			if err != nil {
				b.Fatal(err)
			}
			src.forceFull = true
			decodeTOMLSource(src, manifestStrict)
		}
	}
}
