package packload

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"sort"
	"strconv"

	"github.com/mschulkind-oss/yolo-jail/internal/packdecl"
)

// The attach receipt stores a loaded pack and must read back as the same value. Most of a Pack
// is exported plain data, which this codec walks by Go field name, keeping nil and empty slices
// and maps apart and ignoring JSON tags (which drop or rename fields). The unexported fields are
// stored explicitly, and the codec refuses any state it cannot rebuild rather than dropping it:
// a projection or metadata source that is not a path-backed disk tree is refused, and so is any
// unexported field it was not told about.

// receiptContributionType is walked through a one-contribution manifest, because a Contribution
// holds interface values that only packdecl's codec reads back.
var receiptContributionType = reflect.TypeFor[packdecl.Contribution]()

// packReceiptWire is the top-level receipt document of one *Pack.
type packReceiptWire struct {
	Fields            map[string]any       `json:"fields"`
	Decl              json.RawMessage      `json:"decl"`
	OrigDecl          json.RawMessage      `json:"orig_decl"`
	SourcedSkills     any                  `json:"sourced_skills"`
	ProjectionFromDir bool                 `json:"projection_from_root"`
	EmbeddedMetadata  *embeddedBindingWire `json:"embedded_metadata"`
}

// embeddedBindingWire is a path-backed embeddedMetadataBinding: the selected view is rebuilt from
// its staged file list over the disk tree at SelectedRoot.
type embeddedBindingWire struct {
	SourceRoot     string   `json:"source_root"`
	SourceIdentity string   `json:"source_identity"`
	LoadedIdentity string   `json:"loaded_identity"`
	SelectedName   string   `json:"selected_name"`
	SelectedRoot   string   `json:"selected_root"`
	Only           []string `json:"only"`
	Exclude        []string `json:"exclude"`
	SelectedFiles  []string `json:"selected_files"`
}

// EncodePackReceipt returns the receipt document for p. It refuses a pack whose projection or
// metadata source it cannot rebuild exactly.
func EncodePackReceipt(p *Pack) (json.RawMessage, error) {
	if p == nil {
		return nil, fmt.Errorf("packload: encode pack receipt: nil pack")
	}
	fields, err := encodeReceiptStruct(reflect.ValueOf(p).Elem(), map[string]bool{
		"Decl": true, "projectionSource": true, "sourcedSkills": true, "origDecl": true, "embeddedMetadata": true,
	})
	if err != nil {
		return nil, fmt.Errorf("packload: encode pack %s: %w", p.Name, err)
	}
	wire := packReceiptWire{Fields: fields}
	if wire.Decl, err = encodeReceiptDecl(p.Decl); err != nil {
		return nil, fmt.Errorf("packload: encode pack %s manifest: %w", p.Name, err)
	}
	if wire.OrigDecl, err = encodeReceiptDecl(p.origDecl); err != nil {
		return nil, fmt.Errorf("packload: encode pack %s original manifest: %w", p.Name, err)
	}
	if wire.SourcedSkills, err = encodeReceiptValue(reflect.ValueOf(p.sourcedSkills)); err != nil {
		return nil, fmt.Errorf("packload: encode pack %s sourced skills: %w", p.Name, err)
	}
	if wire.ProjectionFromDir, err = receiptProjectionFromDir(p); err != nil {
		return nil, fmt.Errorf("packload: encode pack %s projection source: %w", p.Name, err)
	}
	if wire.EmbeddedMetadata, err = encodeReceiptBinding(p); err != nil {
		return nil, fmt.Errorf("packload: encode pack %s embedded metadata: %w", p.Name, err)
	}
	return json.Marshal(wire)
}

// DecodePackReceipt rebuilds the pack EncodePackReceipt wrote.
func DecodePackReceipt(data json.RawMessage) (*Pack, error) {
	var wire packReceiptWire
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(&wire); err != nil {
		return nil, fmt.Errorf("packload: decode pack receipt: %w", err)
	}
	p := &Pack{}
	if err := decodeReceiptStruct(wire.Fields, reflect.ValueOf(p).Elem(), map[string]bool{
		"Decl": true, "projectionSource": true, "sourcedSkills": true, "origDecl": true, "embeddedMetadata": true,
	}); err != nil {
		return nil, fmt.Errorf("packload: decode pack receipt: %w", err)
	}
	var err error
	if p.Decl, err = decodeReceiptDecl(wire.Decl); err != nil {
		return nil, fmt.Errorf("packload: decode pack receipt manifest: %w", err)
	}
	if p.origDecl, err = decodeReceiptDecl(wire.OrigDecl); err != nil {
		return nil, fmt.Errorf("packload: decode pack receipt original manifest: %w", err)
	}
	if wire.SourcedSkills != nil {
		sourced := reflect.New(reflect.TypeFor[map[int]SourcedSkill]()).Elem()
		if err := decodeReceiptValue(wire.SourcedSkills, sourced); err != nil {
			return nil, fmt.Errorf("packload: decode pack receipt sourced skills: %w", err)
		}
		p.sourcedSkills = sourced.Interface().(map[int]SourcedSkill)
	}
	if wire.ProjectionFromDir {
		p.projectionSource = os.DirFS(p.Root)
	}
	if wire.EmbeddedMetadata != nil {
		p.embeddedMetadata = decodeReceiptBinding(wire.EmbeddedMetadata, p.Decl)
	}
	return p, nil
}

func receiptProjectionFromDir(p *Pack) (bool, error) {
	if p.projectionSource == nil {
		return false, nil
	}
	if reflect.DeepEqual(p.projectionSource, os.DirFS(p.Root)) {
		return true, nil
	}
	return false, fmt.Errorf("source %T is not the pack's directory", p.projectionSource)
}

// encodeReceiptBinding keeps only a path-backed binding. The selected view must be exactly what
// its staged file list rebuilds, and its manifest must be the pack's own, so the decoded pack
// reads the same selection.
func encodeReceiptBinding(p *Pack) (*embeddedBindingWire, error) {
	b := p.embeddedMetadata
	if b == nil {
		return nil, nil
	}
	if b.selectedRoot == "" || b.loadedDecl != p.Decl {
		return nil, fmt.Errorf("embedded metadata is not a path-backed selection of this pack")
	}
	if !reflect.DeepEqual(b.fsys, os.DirFS(b.selectedRoot)) {
		return nil, fmt.Errorf("embedded metadata source is not the selected directory")
	}
	selected, ok := b.selectedFS.(*selectedPathFS)
	if !ok {
		return nil, fmt.Errorf("embedded metadata selection is %T, not a path-backed view", b.selectedFS)
	}
	files := make([]string, 0, len(selected.files))
	for file := range selected.files {
		files = append(files, file)
	}
	sort.Strings(files)
	if !reflect.DeepEqual(newSelectedPathFS(b.selectedRoot, files), selected) {
		return nil, fmt.Errorf("embedded metadata selection does not rebuild from its staged files")
	}
	return &embeddedBindingWire{
		SourceRoot: b.sourceRoot, SourceIdentity: b.sourceIdentity, LoadedIdentity: b.loadedIdentity,
		SelectedName: b.selectedName, SelectedRoot: b.selectedRoot, Only: b.only, Exclude: b.exclude, SelectedFiles: files,
	}, nil
}

func decodeReceiptBinding(w *embeddedBindingWire, decl *packdecl.Manifest) *embeddedMetadataBinding {
	return &embeddedMetadataBinding{
		fsys: os.DirFS(w.SelectedRoot), selectedFS: newSelectedPathFS(w.SelectedRoot, w.SelectedFiles),
		sourceRoot: w.SourceRoot, sourceIdentity: w.SourceIdentity, loadedIdentity: w.LoadedIdentity,
		loadedDecl: decl, selectedName: w.SelectedName, selectedRoot: w.SelectedRoot,
		only: w.Only, exclude: w.Exclude,
	}
}

func encodeReceiptDecl(m *packdecl.Manifest) (json.RawMessage, error) {
	if m == nil {
		return nil, nil
	}
	return packdecl.EncodeManifest(m)
}

func decodeReceiptDecl(raw json.RawMessage) (*packdecl.Manifest, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	return packdecl.DecodeManifest(raw)
}

// encodeReceiptStruct walks the exported fields of v, skipping the names in skip. An unexported
// field that is not skipped is an error, so new unexported state cannot be dropped silently.
func encodeReceiptStruct(v reflect.Value, skip map[string]bool) (map[string]any, error) {
	t := v.Type()
	out := make(map[string]any, t.NumField())
	for i := range t.NumField() {
		f := t.Field(i)
		if skip[f.Name] {
			continue
		}
		if !f.IsExported() {
			return nil, fmt.Errorf("%s.%s is unexported and not stored", t.Name(), f.Name)
		}
		val, err := encodeReceiptValue(v.Field(i))
		if err != nil {
			return nil, fmt.Errorf("%s.%s: %w", t.Name(), f.Name, err)
		}
		out[f.Name] = val
	}
	return out, nil
}

func decodeReceiptStruct(in map[string]any, dst reflect.Value, skip map[string]bool) error {
	t := dst.Type()
	for i := range t.NumField() {
		f := t.Field(i)
		if skip[f.Name] {
			continue
		}
		val, ok := in[f.Name]
		if !ok {
			return fmt.Errorf("%s.%s missing from receipt", t.Name(), f.Name)
		}
		if err := decodeReceiptValue(val, dst.Field(i)); err != nil {
			return fmt.Errorf("%s.%s: %w", t.Name(), f.Name, err)
		}
	}
	return nil
}

// encodeReceiptValue returns a JSON-ready tree. Nil slices, maps and pointers are null and empty
// ones are not, so the decoder can rebuild each exactly.
func encodeReceiptValue(v reflect.Value) (any, error) {
	if v.Type() == receiptContributionType {
		return encodeReceiptContribution(v.Interface().(packdecl.Contribution))
	}
	switch v.Kind() {
	case reflect.Bool:
		return v.Bool(), nil
	case reflect.String:
		return v.String(), nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return v.Int(), nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return v.Uint(), nil
	case reflect.Float32, reflect.Float64:
		return v.Float(), nil
	case reflect.Slice:
		if v.IsNil() {
			return nil, nil
		}
		if v.Type().Elem().Kind() == reflect.Uint8 {
			return base64.StdEncoding.EncodeToString(v.Bytes()), nil
		}
		out := make([]any, v.Len())
		for i := range out {
			item, err := encodeReceiptValue(v.Index(i))
			if err != nil {
				return nil, err
			}
			out[i] = item
		}
		return out, nil
	case reflect.Map:
		if v.IsNil() {
			return nil, nil
		}
		out := make(map[string]any, v.Len())
		iter := v.MapRange()
		for iter.Next() {
			key, err := encodeReceiptKey(iter.Key())
			if err != nil {
				return nil, err
			}
			val, err := encodeReceiptValue(iter.Value())
			if err != nil {
				return nil, err
			}
			out[key] = val
		}
		return out, nil
	case reflect.Pointer:
		if v.IsNil() {
			return nil, nil
		}
		return encodeReceiptValue(v.Elem())
	case reflect.Struct:
		return encodeReceiptStruct(v, nil)
	}
	return nil, fmt.Errorf("%s values cannot be stored in a receipt", v.Kind())
}

func encodeReceiptKey(k reflect.Value) (string, error) {
	switch k.Kind() {
	case reflect.String:
		return k.String(), nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return strconv.FormatInt(k.Int(), 10), nil
	}
	return "", fmt.Errorf("%s map keys cannot be stored in a receipt", k.Kind())
}

// decodeReceiptValue fills dst, which must be settable, from a tree that encodeReceiptValue wrote.
func decodeReceiptValue(in any, dst reflect.Value) error {
	if dst.Type() == receiptContributionType {
		c, err := decodeReceiptContribution(in)
		if err != nil {
			return err
		}
		dst.Set(reflect.ValueOf(c))
		return nil
	}
	if in == nil {
		switch dst.Kind() {
		case reflect.Slice, reflect.Map, reflect.Pointer:
			dst.SetZero()
			return nil
		}
		return fmt.Errorf("%s value is null", dst.Kind())
	}
	switch dst.Kind() {
	case reflect.Bool:
		b, ok := in.(bool)
		if !ok {
			return fmt.Errorf("want bool, got %T", in)
		}
		dst.SetBool(b)
	case reflect.String:
		s, ok := in.(string)
		if !ok {
			return fmt.Errorf("want string, got %T", in)
		}
		dst.SetString(s)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n, ok := in.(json.Number)
		if !ok {
			return fmt.Errorf("want number, got %T", in)
		}
		i, err := strconv.ParseInt(n.String(), 10, dst.Type().Bits())
		if err != nil {
			return err
		}
		dst.SetInt(i)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		n, ok := in.(json.Number)
		if !ok {
			return fmt.Errorf("want number, got %T", in)
		}
		u, err := strconv.ParseUint(n.String(), 10, dst.Type().Bits())
		if err != nil {
			return err
		}
		dst.SetUint(u)
	case reflect.Float32, reflect.Float64:
		n, ok := in.(json.Number)
		if !ok {
			return fmt.Errorf("want number, got %T", in)
		}
		f, err := n.Float64()
		if err != nil {
			return err
		}
		dst.SetFloat(f)
	case reflect.Slice:
		if dst.Type().Elem().Kind() == reflect.Uint8 {
			s, ok := in.(string)
			if !ok {
				return fmt.Errorf("want base64 string, got %T", in)
			}
			b, err := base64.StdEncoding.DecodeString(s)
			if err != nil {
				return err
			}
			dst.SetBytes(b)
			return nil
		}
		items, ok := in.([]any)
		if !ok {
			return fmt.Errorf("want list, got %T", in)
		}
		out := reflect.MakeSlice(dst.Type(), len(items), len(items))
		for i, item := range items {
			if err := decodeReceiptValue(item, out.Index(i)); err != nil {
				return err
			}
		}
		dst.Set(out)
	case reflect.Map:
		obj, ok := in.(map[string]any)
		if !ok {
			return fmt.Errorf("want object, got %T", in)
		}
		out := reflect.MakeMapWithSize(dst.Type(), len(obj))
		for k, item := range obj {
			key := reflect.New(dst.Type().Key()).Elem()
			if err := decodeReceiptKey(k, key); err != nil {
				return err
			}
			val := reflect.New(dst.Type().Elem()).Elem()
			if err := decodeReceiptValue(item, val); err != nil {
				return err
			}
			out.SetMapIndex(key, val)
		}
		dst.Set(out)
	case reflect.Pointer:
		ptr := reflect.New(dst.Type().Elem())
		if err := decodeReceiptValue(in, ptr.Elem()); err != nil {
			return err
		}
		dst.Set(ptr)
	case reflect.Struct:
		obj, ok := in.(map[string]any)
		if !ok {
			return fmt.Errorf("want object, got %T", in)
		}
		return decodeReceiptStruct(obj, dst, nil)
	default:
		return fmt.Errorf("%s values cannot be read from a receipt", dst.Kind())
	}
	return nil
}

func decodeReceiptKey(s string, dst reflect.Value) error {
	switch dst.Kind() {
	case reflect.String:
		dst.SetString(s)
		return nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		i, err := strconv.ParseInt(s, 10, dst.Type().Bits())
		if err != nil {
			return err
		}
		dst.SetInt(i)
		return nil
	}
	return fmt.Errorf("%s map keys cannot be read from a receipt", dst.Kind())
}

// encodeReceiptContribution stores one contribution as the only entry of a manifest, which is the
// shape packdecl's codec already round-trips.
func encodeReceiptContribution(c packdecl.Contribution) (any, error) {
	raw, err := packdecl.EncodeManifest(&packdecl.Manifest{Contributes: []packdecl.Contribution{c}})
	if err != nil {
		return nil, err
	}
	return json.RawMessage(raw), nil
}

func decodeReceiptContribution(in any) (packdecl.Contribution, error) {
	raw, err := json.Marshal(in)
	if err != nil {
		return packdecl.Contribution{}, err
	}
	m, err := packdecl.DecodeManifest(raw)
	if err != nil {
		return packdecl.Contribution{}, err
	}
	if len(m.Contributes) != 1 {
		return packdecl.Contribution{}, fmt.Errorf("contribution receipt holds %d entries", len(m.Contributes))
	}
	return m.Contributes[0], nil
}
