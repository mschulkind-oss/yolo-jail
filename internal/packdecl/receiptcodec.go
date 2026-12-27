package packdecl

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strconv"
	"unicode/utf8"
)

// The attach receipt stores a loaded pack's manifest and must read back as the same value.
// The authoring JSON tags cannot do that: they drop json:"-" fields, and the ones on
// AutonomyPosture's unexported fields are invisible to encoding/json. So this codec walks
// each value by its Go field names and keeps every exported field, plus AutonomyPosture's
// two unexported slices, and refuses anything it cannot keep rather than dropping it.
// It keeps nil and empty slices and maps apart, and it reads no MarshalJSON or
// UnmarshalJSON methods, so OptionDefault goes through its two plain fields.

var autonomyPostureType = reflect.TypeFor[AutonomyPosture]()

// wireDynamicTypes are the concrete types an interface-typed field may hold: the plain JSON
// model that config and loophole values are read into (jsonx.Plain). Each is written with its
// tag, so the reader knows which type to rebuild, and any other type is refused.
var wireDynamicTypes = []struct {
	tag string
	typ reflect.Type
}{
	{"string", reflect.TypeFor[string]()},
	{"bool", reflect.TypeFor[bool]()},
	{"number", reflect.TypeFor[float64]()},
	{"list", reflect.TypeFor[[]any]()},
	{"object", reflect.TypeFor[map[string]any]()},
}

// EncodeManifest returns m as JSON that DecodeManifest reads back to a reflect.DeepEqual value.
func EncodeManifest(m *Manifest) (json.RawMessage, error) {
	if m == nil {
		return nil, errors.New("packdecl: encode manifest: nil manifest")
	}
	tree, err := encodeWire(reflect.ValueOf(m).Elem())
	if err != nil {
		return nil, fmt.Errorf("packdecl: encode manifest: %w", err)
	}
	b, err := json.Marshal(tree)
	if err != nil {
		return nil, fmt.Errorf("packdecl: encode manifest: %w", err)
	}
	return b, nil
}

// DecodeManifest reads what EncodeManifest wrote. It refuses a document with a field missing
// or extra, so a receipt from a different shape of Manifest is an error, not a partial value.
func DecodeManifest(data json.RawMessage) (*Manifest, error) {
	m := new(Manifest)
	if err := decodeWireDocument(data, reflect.ValueOf(m).Elem()); err != nil {
		return nil, fmt.Errorf("packdecl: decode manifest: %w", err)
	}
	return m, nil
}

// decodeWireDocument parses one JSON document into dst, using numbers as text so that
// integers and floats come back exactly.
func decodeWireDocument(data []byte, dst reflect.Value) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var tree any
	if err := dec.Decode(&tree); err != nil {
		return err
	}
	if _, err := dec.Token(); err != io.EOF {
		return errors.New("trailing data after the document")
	}
	return decodeWire(tree, dst)
}

// encodeWire turns v into a tree of JSON-ready values: bool, int64, uint64, float64, string,
// []any, map[string]any, and nil. A nil slice, map, or pointer becomes nil, and an empty one
// becomes an empty list or object, so the two stay apart.
func encodeWire(v reflect.Value) (any, error) {
	switch v.Kind() {
	case reflect.Bool:
		return v.Bool(), nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return v.Int(), nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return v.Uint(), nil
	case reflect.Float32, reflect.Float64:
		return v.Float(), nil
	case reflect.String:
		if !utf8.ValidString(v.String()) {
			return nil, fmt.Errorf("%s is not valid UTF-8", v.Type())
		}
		return v.String(), nil
	case reflect.Pointer:
		if v.IsNil() {
			return nil, nil
		}
		return encodeWire(v.Elem())
	case reflect.Slice:
		if v.IsNil() {
			return nil, nil
		}
		if v.Type().Elem().Kind() == reflect.Uint8 {
			return base64.StdEncoding.EncodeToString(v.Bytes()), nil
		}
		return encodeWireList(v)
	case reflect.Array:
		return encodeWireList(v)
	case reflect.Map:
		if v.IsNil() {
			return nil, nil
		}
		if v.Type().Key().Kind() != reflect.String {
			return nil, fmt.Errorf("%s has a key that is not a string", v.Type())
		}
		out := make(map[string]any, v.Len())
		for it := v.MapRange(); it.Next(); {
			val, err := encodeWire(it.Value())
			if err != nil {
				return nil, err
			}
			out[it.Key().String()] = val
		}
		return out, nil
	case reflect.Struct:
		return encodeWireStruct(v)
	case reflect.Interface:
		if v.IsNil() {
			return nil, nil
		}
		return encodeWireDynamic(v.Elem())
	case reflect.Func, reflect.Chan, reflect.UnsafePointer:
		if v.IsNil() {
			return nil, nil
		}
		return nil, fmt.Errorf("%s holds a value the wire form cannot keep", v.Type())
	}
	return nil, fmt.Errorf("%s cannot be kept in the wire form", v.Type())
}

// encodeWireDynamic writes the value an interface holds, tagged with its type.
func encodeWireDynamic(v reflect.Value) (any, error) {
	for _, dt := range wireDynamicTypes {
		if v.Type() == dt.typ {
			body, err := encodeWire(v)
			if err != nil {
				return nil, err
			}
			return map[string]any{"type": dt.tag, "value": body}, nil
		}
	}
	return nil, fmt.Errorf("an interface holds %s, which the wire form cannot keep", v.Type())
}

// decodeWireDynamic rebuilds an interface value from its tag. dst must be an empty interface.
func decodeWireDynamic(in any, dst reflect.Value) error {
	if dst.NumMethod() != 0 {
		return fmt.Errorf("%s is not an empty interface", dst.Type())
	}
	obj, ok := in.(map[string]any)
	if !ok || len(obj) != 2 {
		return wireMismatch(in, dst.Type())
	}
	tag, _ := obj["type"].(string)
	for _, dt := range wireDynamicTypes {
		if dt.tag != tag {
			continue
		}
		val := reflect.New(dt.typ).Elem()
		if err := decodeWire(obj["value"], val); err != nil {
			return err
		}
		dst.Set(val)
		return nil
	}
	return fmt.Errorf("interface tag %q is not one the wire form keeps", tag)
}

func encodeWireList(v reflect.Value) ([]any, error) {
	out := make([]any, v.Len())
	for i := range out {
		val, err := encodeWire(v.Index(i))
		if err != nil {
			return nil, err
		}
		out[i] = val
	}
	return out, nil
}

// encodeWireStruct writes every field by its Go name. Unexported fields are read through
// reflect, which allows it, and only AutonomyPosture may have them.
func encodeWireStruct(v reflect.Value) (map[string]any, error) {
	t := v.Type()
	out := make(map[string]any, t.NumField())
	for i := range t.NumField() {
		f := t.Field(i)
		if !f.IsExported() && t != autonomyPostureType {
			return nil, fmt.Errorf("%s.%s is unexported and the wire form does not keep it", t, f.Name)
		}
		val, err := encodeWire(v.Field(i))
		if err != nil {
			return nil, fmt.Errorf("%s.%s: %w", t, f.Name, err)
		}
		out[f.Name] = val
	}
	return out, nil
}

// decodeWire fills dst, which must be settable, from a tree that encodeWire produced.
func decodeWire(in any, dst reflect.Value) error {
	t := dst.Type()
	switch dst.Kind() {
	case reflect.Bool:
		b, ok := in.(bool)
		if !ok {
			return wireMismatch(in, t)
		}
		dst.SetBool(b)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n, err := wireNumber(in, t)
		if err != nil {
			return err
		}
		i, err := strconv.ParseInt(n, 10, t.Bits())
		if err != nil {
			return fmt.Errorf("%s: %w", t, err)
		}
		dst.SetInt(i)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		n, err := wireNumber(in, t)
		if err != nil {
			return err
		}
		u, err := strconv.ParseUint(n, 10, t.Bits())
		if err != nil {
			return fmt.Errorf("%s: %w", t, err)
		}
		dst.SetUint(u)
	case reflect.Float32, reflect.Float64:
		n, err := wireNumber(in, t)
		if err != nil {
			return err
		}
		f, err := strconv.ParseFloat(n, t.Bits())
		if err != nil {
			return fmt.Errorf("%s: %w", t, err)
		}
		dst.SetFloat(f)
	case reflect.String:
		s, ok := in.(string)
		if !ok {
			return wireMismatch(in, t)
		}
		dst.SetString(s)
	case reflect.Pointer:
		if in == nil {
			dst.SetZero()
			return nil
		}
		p := reflect.New(t.Elem())
		if err := decodeWire(in, p.Elem()); err != nil {
			return err
		}
		dst.Set(p)
	case reflect.Slice:
		if in == nil {
			dst.SetZero()
			return nil
		}
		if t.Elem().Kind() == reflect.Uint8 {
			s, ok := in.(string)
			if !ok {
				return wireMismatch(in, t)
			}
			b, err := base64.StdEncoding.DecodeString(s)
			if err != nil {
				return fmt.Errorf("%s: %w", t, err)
			}
			dst.SetBytes(b)
			return nil
		}
		items, ok := in.([]any)
		if !ok {
			return wireMismatch(in, t)
		}
		out := reflect.MakeSlice(t, len(items), len(items))
		if err := decodeWireList(items, out); err != nil {
			return err
		}
		dst.Set(out)
	case reflect.Array:
		items, ok := in.([]any)
		if !ok || len(items) != dst.Len() {
			return wireMismatch(in, t)
		}
		return decodeWireList(items, dst)
	case reflect.Map:
		if in == nil {
			dst.SetZero()
			return nil
		}
		obj, ok := in.(map[string]any)
		if !ok || t.Key().Kind() != reflect.String {
			return wireMismatch(in, t)
		}
		out := reflect.MakeMapWithSize(t, len(obj))
		for k, val := range obj {
			elem := reflect.New(t.Elem()).Elem()
			if err := decodeWire(val, elem); err != nil {
				return err
			}
			out.SetMapIndex(reflect.ValueOf(k).Convert(t.Key()), elem)
		}
		dst.Set(out)
	case reflect.Struct:
		obj, ok := in.(map[string]any)
		if !ok {
			return wireMismatch(in, t)
		}
		return decodeWireStruct(obj, dst)
	case reflect.Interface:
		if in == nil {
			dst.SetZero()
			return nil
		}
		return decodeWireDynamic(in, dst)
	case reflect.Func, reflect.Chan, reflect.UnsafePointer:
		if in != nil {
			return wireMismatch(in, t)
		}
		dst.SetZero()
	default:
		return fmt.Errorf("%s cannot be read from the wire form", t)
	}
	return nil
}

func decodeWireList(items []any, dst reflect.Value) error {
	for i, item := range items {
		if err := decodeWire(item, dst.Index(i)); err != nil {
			return err
		}
	}
	return nil
}

// decodeWireStruct sets every exported field by name. For AutonomyPosture it also sets the two
// unexported slices, through the typed pointer, and it requires exactly the keys it writes.
func decodeWireStruct(obj map[string]any, dst reflect.Value) error {
	t := dst.Type()
	want := 0
	for i := range t.NumField() {
		f := t.Field(i)
		if !f.IsExported() {
			if t != autonomyPostureType {
				return fmt.Errorf("%s.%s is unexported and the wire form does not keep it", t, f.Name)
			}
			continue
		}
		want++
		in, ok := obj[f.Name]
		if !ok {
			return fmt.Errorf("%s: missing field %s", t, f.Name)
		}
		if err := decodeWire(in, dst.Field(i)); err != nil {
			return fmt.Errorf("%s.%s: %w", t, f.Name, err)
		}
	}
	if t == autonomyPostureType {
		p := dst.Addr().Interface().(*AutonomyPosture)
		var err error
		if p.configLocations, err = wireValue[[]ManifestLocation](obj, "configLocations"); err != nil {
			return err
		}
		if p.configReplaces, err = wireValue[[]bool](obj, "configReplaces"); err != nil {
			return err
		}
		want += 2
	}
	if len(obj) != want {
		return fmt.Errorf("%s: %d fields in the wire form, want %d", t, len(obj), want)
	}
	return nil
}

// wireValue decodes one unexported field's value, looked up by its Go name.
func wireValue[T any](obj map[string]any, name string) (T, error) {
	var out T
	in, ok := obj[name]
	if !ok {
		return out, fmt.Errorf("%s: missing field %s", reflect.TypeFor[AutonomyPosture](), name)
	}
	err := decodeWire(in, reflect.ValueOf(&out).Elem())
	return out, err
}

// wireNumber returns the text of a JSON number, which decodeWireDocument keeps exact.
func wireNumber(in any, t reflect.Type) (string, error) {
	n, ok := in.(json.Number)
	if !ok {
		return "", wireMismatch(in, t)
	}
	return n.String(), nil
}

func wireMismatch(in any, t reflect.Type) error {
	return fmt.Errorf("%s does not match the wire form (%T)", t, in)
}
