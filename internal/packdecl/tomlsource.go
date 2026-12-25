package packdecl

import (
	"github.com/mschulkind-oss/yolo-jail/internal/configdoc"
	"github.com/mschulkind-oss/yolo-jail/internal/jsonx"
)

// tomlSource is one decode's view of a pack.toml: its ordered values, the row
// outline that answers the lookups a clean decode makes, and the full source
// index. The full index is built at most once, on first use, because a clean
// decode does not need it.
type tomlSource struct {
	Bytes  []byte
	Values *jsonx.OrderedMap

	outline   *configdoc.TOMLOutline
	full      *configdoc.Document
	fullTried bool
	// forceFull answers every lookup from the full index. Tests use it to check
	// that the outline gives the same answers.
	forceFull bool
}

// tomlLookup is the lookup surface shared by the outline and the full index.
type tomlLookup interface {
	Item(...configdoc.Step) (configdoc.Span, bool, error)
	Table(...configdoc.Step) (configdoc.Span, bool, error)
	Member(...configdoc.Step) (configdoc.Span, bool, error)
	Value(...configdoc.Step) (configdoc.Span, bool, error)
}

// openTOMLSource reads the ordered values and the row outline of TOML bytes. It
// returns the same errors configdoc.Parse returns for the same bytes.
func openTOMLSource(data []byte) (*tomlSource, error) {
	values, err := configdoc.ParseTOMLValues(data)
	if err != nil {
		return nil, err
	}
	outline, err := configdoc.ParseTOMLOutline(data)
	if err != nil {
		return nil, err
	}
	return &tomlSource{Bytes: append([]byte(nil), data...), Values: values, outline: outline}, nil
}

// fullIndex returns the full source index, building it on first use. It returns
// nil when the source has no bytes, as for a table decoded from ordered values.
func (s *tomlSource) fullIndex() *configdoc.Index {
	if !s.fullTried {
		s.fullTried = true
		if s.Bytes != nil {
			if doc, err := configdoc.Parse(s.Bytes, configdoc.TOML); err == nil {
				s.full = doc
			}
		}
	}
	if s.full == nil {
		return nil
	}
	return s.full.Index
}

// index picks the answering index for a path. The shape of the path decides,
// never whether a lookup succeeds: a covered path is final in the outline.
func (s *tomlSource) index(path []configdoc.Step) tomlLookup {
	if s.outline != nil && !s.forceFull && configdoc.TOMLOutlineCovers(path) {
		return s.outline
	}
	if ix := s.fullIndex(); ix != nil {
		return ix
	}
	return nil
}

// Item returns the array element range at path.
func (s *tomlSource) Item(path ...configdoc.Step) (configdoc.Span, bool, error) {
	if ix := s.index(path); ix != nil {
		return ix.Item(path...)
	}
	return configdoc.Span{}, false, nil
}

// Table returns the table range at path.
func (s *tomlSource) Table(path ...configdoc.Step) (configdoc.Span, bool, error) {
	if ix := s.index(path); ix != nil {
		return ix.Table(path...)
	}
	return configdoc.Span{}, false, nil
}

// Member returns the key/value assignment range at path.
func (s *tomlSource) Member(path ...configdoc.Step) (configdoc.Span, bool, error) {
	if ix := s.index(path); ix != nil {
		return ix.Member(path...)
	}
	return configdoc.Span{}, false, nil
}

// Value returns the value range at path.
func (s *tomlSource) Value(path ...configdoc.Step) (configdoc.Span, bool, error) {
	if ix := s.index(path); ix != nil {
		return ix.Value(path...)
	}
	return configdoc.Span{}, false, nil
}

// Position converts a byte offset to a 1-based line and column.
func (s *tomlSource) Position(offset int) (int, int) {
	if s.outline != nil {
		return s.outline.Position(offset)
	}
	if ix := s.fullIndex(); ix != nil {
		return ix.Position(offset)
	}
	return 1, 1
}
