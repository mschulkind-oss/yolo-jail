package packdecl

import (
	"encoding/json"
	"io/fs"
	"os"
	"path"
	"reflect"
	"strings"
	"testing"
)

// filledManifest sets every exported field reachable from a Manifest to a non-zero value, so
// one round trip covers each json:"-" field and every wire kind, not only the ones a
// shipped pack happens to use. Pointers, slices and maps get one element, down to a depth
// bound, which keeps the type graph finite.
func filledManifest(t *testing.T) *Manifest {
	t.Helper()
	m := new(Manifest)
	fillValue(reflect.ValueOf(m).Elem(), 0)
	return m
}

const fillDepthLimit = 6

func fillValue(v reflect.Value, depth int) {
	switch v.Kind() {
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		v.SetInt(7)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		v.SetUint(7)
	case reflect.Float32, reflect.Float64:
		v.SetFloat(0.25)
	case reflect.String:
		v.SetString("x" + v.Type().String())
	case reflect.Pointer:
		if depth >= fillDepthLimit {
			return
		}
		p := reflect.New(v.Type().Elem())
		fillValue(p.Elem(), depth+1)
		v.Set(p)
	case reflect.Slice:
		if depth >= fillDepthLimit {
			return
		}
		if v.Type().Elem().Kind() == reflect.Uint8 {
			v.SetBytes([]byte("bytes"))
			return
		}
		s := reflect.MakeSlice(v.Type(), 1, 1)
		fillValue(s.Index(0), depth+1)
		v.Set(s)
	case reflect.Map:
		if depth >= fillDepthLimit || v.Type().Key().Kind() != reflect.String {
			return
		}
		m := reflect.MakeMap(v.Type())
		elem := reflect.New(v.Type().Elem()).Elem()
		fillValue(elem, depth+1)
		m.SetMapIndex(reflect.New(v.Type().Key()).Elem(), elem)
		v.Set(m)
	case reflect.Struct:
		t := v.Type()
		for i := range t.NumField() {
			if t.Field(i).IsExported() {
				fillValue(v.Field(i), depth)
			}
		}
		if t == autonomyPostureType {
			p := v.Addr().Interface().(*AutonomyPosture)
			p.configLocations = []ManifestLocation{{File: "pack.toml", Key: "autonomy", Line: 3, Column: 1}}
			p.configReplaces = []bool{true}
		}
	}
}

func roundTripManifest(t *testing.T, m *Manifest) *Manifest {
	t.Helper()
	b, err := EncodeManifest(m)
	if err != nil {
		t.Fatalf("EncodeManifest: %v", err)
	}
	got, err := DecodeManifest(b)
	if err != nil {
		t.Fatalf("DecodeManifest: %v\n%s", err, b)
	}
	return got
}

// roundTripWire runs one value through the codec's internal walk, for types that are not
// a Manifest of their own: Contribution, OptionDefault, and the test shapes below.
func roundTripWire[T any](t *testing.T, in T) T {
	t.Helper()
	tree, err := encodeWire(reflect.ValueOf(in))
	if err != nil {
		t.Fatalf("encodeWire(%T): %v", in, err)
	}
	b, err := json.Marshal(tree)
	if err != nil {
		t.Fatalf("marshal %T: %v", in, err)
	}
	var out T
	if err := decodeWireDocument(b, reflect.ValueOf(&out).Elem()); err != nil {
		t.Fatalf("decode %T: %v\n%s", in, err, b)
	}
	return out
}

func TestReceiptCodecRoundTripsEveryField(t *testing.T) {
	in := filledManifest(t)
	if in.Origin.File == "" || in.LegacySpellings == nil || in.MCPAuth == nil {
		t.Fatal("fixture: json:\"-\" fields were not filled")
	}
	got := roundTripManifest(t, in)
	if !reflect.DeepEqual(in, got) {
		t.Fatal("filled manifest did not round-trip to an equal value")
	}
}

func TestReceiptCodecKeepsDashFieldsOnContribution(t *testing.T) {
	in := Contribution{
		Origin:   ManifestOrigin{Format: ManifestFormatTOML, File: "pack.toml"},
		Location: ManifestLocation{File: "pack.toml", Key: "loophole", Line: 9, Column: 2},
		Replace:  true,
		SkillRow: 4,
	}
	if got := roundTripWire(t, in); !reflect.DeepEqual(in, got) {
		t.Fatalf("Contribution lost a json:\"-\" field: got %+v", got)
	}
}

func TestReceiptCodecKeepsAutonomyPostureUnexportedFields(t *testing.T) {
	in := AutonomyPosture{
		Config:          json.RawMessage(`{"agent":"claude"}`),
		configLocations: []ManifestLocation{{File: "a.toml", Key: "one", Line: 1}, {File: "a.toml", Key: "two", Line: 2}},
		configReplaces:  []bool{false, true},
	}
	got := roundTripWire(t, in)
	if !reflect.DeepEqual(in, got) {
		t.Fatalf("AutonomyPosture lost unexported fields: got %+v", got)
	}
	if len(got.configLocations) != 2 || got.configReplaces[1] != true {
		t.Fatalf("configLocations/configReplaces = %+v / %+v", got.configLocations, got.configReplaces)
	}
}

func TestReceiptCodecKeepsOptionDefault(t *testing.T) {
	cases := map[string]OptionDefault{
		"unset":        {},
		"empty string": {Defaulted: true, Value: ""},
		"string":       {Defaulted: true, Value: "auto"},
	}
	for name, in := range cases {
		t.Run(name, func(t *testing.T) {
			if got := roundTripWire(t, in); got != in {
				t.Fatalf("got %+v, want %+v", got, in)
			}
		})
	}
	m := map[string]OptionDefault{"model": {Defaulted: true, Value: "x"}, "effort": {}}
	if got := roundTripWire(t, m); !reflect.DeepEqual(m, got) {
		t.Fatalf("option map: got %+v, want %+v", got, m)
	}
}

// nilAndEmpty holds one of each shape the wire form must keep apart: a nil and an empty
// slice, map, and byte slice, a nil and a set pointer, and a zero and a set number.
type nilAndEmpty struct {
	NilList    []string
	EmptyList  []string
	NilMap     map[string]int
	EmptyMap   map[string]int
	NilBytes   []byte
	EmptyBytes []byte
	NilPtr     *int
	SetPtr     *int
	Zero       int
	Big        uint64
	Ratio      float32
	Flag       bool
	Nested     []nilAndEmpty
}

func TestReceiptCodecKeepsNilAndEmpty(t *testing.T) {
	seven := 7
	in := nilAndEmpty{
		EmptyList:  []string{},
		EmptyMap:   map[string]int{},
		EmptyBytes: []byte{},
		SetPtr:     &seven,
		Big:        1<<64 - 1,
		Ratio:      0.1,
		Nested:     []nilAndEmpty{{NilList: nil, EmptyList: []string{}}},
	}
	got := roundTripWire(t, in)
	if !reflect.DeepEqual(in, got) {
		t.Fatalf("nil and empty shapes changed:\n got %+v\nwant %+v", got, in)
	}
}

func TestReceiptCodecRefusesWhatItCannotKeep(t *testing.T) {
	type withUnexported struct {
		Shown  string
		hidden string //nolint:unused // the codec must refuse this field, not drop it
	}
	if _, err := encodeWire(reflect.ValueOf(withUnexported{Shown: "a", hidden: "b"})); err == nil {
		t.Fatal("an unexported field outside AutonomyPosture was encoded")
	}
	if _, err := encodeWire(reflect.ValueOf("bad \xff bytes")); err == nil {
		t.Fatal("invalid UTF-8 was encoded")
	}
	if _, err := encodeWire(reflect.ValueOf(map[int]string{1: "x"})); err == nil {
		t.Fatal("a map with a non-string key was encoded")
	}
	f := func() {}
	if _, err := encodeWire(reflect.ValueOf(&f).Elem()); err == nil {
		t.Fatal("a non-nil func was encoded")
	}
	if _, err := EncodeManifest(nil); err == nil {
		t.Fatal("a nil manifest was encoded")
	}
}

func TestReceiptCodecRefusesAMismatchedDocument(t *testing.T) {
	b, err := EncodeManifest(&Manifest{Name: "p"})
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(b, &fields); err != nil {
		t.Fatal(err)
	}
	delete(fields, "Name")
	short, _ := json.Marshal(fields)
	if _, err := DecodeManifest(short); err == nil {
		t.Fatal("a document missing a field decoded")
	}
	fields["Name"] = "p"
	fields["NoSuchField"] = true
	long, _ := json.Marshal(fields)
	if _, err := DecodeManifest(long); err == nil {
		t.Fatal("a document with an extra field decoded")
	}
	if _, err := DecodeManifest([]byte(`{} trailing`)); err == nil {
		t.Fatal("trailing data decoded")
	}
}

// TestReceiptCodecRoundTripsShippedPacks reads every pack the repository ships the way the
// loader does and checks each manifest against its own wire round trip.
func TestReceiptCodecRoundTripsShippedPacks(t *testing.T) {
	fsys := os.DirFS("../../packs")
	var dirs []string
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && (d.Name() == ManifestTOMLName || d.Name() == ManifestName) {
			dirs = append(dirs, path.Dir(p))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(dirs) == 0 {
		t.Fatal("found no shipped packs under ../../packs")
	}
	for _, dir := range dirs {
		t.Run(strings.ReplaceAll(dir, "/", "_"), func(t *testing.T) {
			m := decodeShippedPack(t, fsys, dir)
			if got := roundTripManifest(t, m); !reflect.DeepEqual(m, got) {
				t.Fatalf("%s did not round-trip to an equal manifest", dir)
			}
		})
	}
}
