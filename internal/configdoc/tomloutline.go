package configdoc

// TOMLOutline is the row outline of a TOML document: the source positions of the
// rows and tables that a pack manifest decode looks up on a clean read. It is
// built by the same walker as the full Index, restricted by a reach predicate,
// so every position it holds equals the full Index's position for that path.
type TOMLOutline struct {
	ix *Index
}

// ParseTOMLOutline records the outline of TOML bytes. The bytes must already
// have passed ParseTOMLValues; a syntax error is returned as Parse returns it.
func ParseTOMLOutline(data []byte) (*TOMLOutline, error) {
	ix := &Index{data: append([]byte(nil), data...), values: map[string]Span{}, members: map[string]Span{}, tables: map[string]Span{}, items: map[string]Span{}, reach: tomlOutlineReachable}
	if err := ix.indexTOML(data); err != nil {
		return nil, err
	}
	return &TOMLOutline{ix: ix}, nil
}

// Item returns the exact range of an array element at a covered path.
func (o *TOMLOutline) Item(path ...Step) (Span, bool, error) { return o.ix.Item(path...) }

// Table returns the source extent of a table at a covered path.
func (o *TOMLOutline) Table(path ...Step) (Span, bool, error) { return o.ix.Table(path...) }

// Member returns the key/value assignment at a covered path.
func (o *TOMLOutline) Member(path ...Step) (Span, bool, error) { return o.ix.Member(path...) }

// Value returns the value range at a covered path.
func (o *TOMLOutline) Value(path ...Step) (Span, bool, error) { return o.ix.Value(path...) }

// Position converts a byte offset to a 1-based line and UTF-8 character column,
// exactly as Index.Position does.
func (o *TOMLOutline) Position(offset int) (line, col int) { return o.ix.Position(offset) }

// TOMLOutlineCovers reports whether the outline answers a lookup at path. A
// covered path that the outline does not hold has no position in the document,
// and the full Index agrees, so the caller must not consult the full Index for it.
//
// Covered paths are: a top-level key; `<key>[i]`, the row of a top-level array
// of tables or inline array; `<key>[i].<posture>.<launch|config>[j]`, the rows
// nested in an autonomy entry, where the posture is autonomous or guarded; and
// any path under `providers` that has no array position in it.
func TOMLOutlineCovers(path []Step) bool {
	if len(path) == 0 {
		return false
	}
	if isKeyStep(path[0], "providers") && !anyIndexStep(path) {
		return true
	}
	switch len(path) {
	case 1:
		return !path[0].IsIndex
	case 2:
		return path[1].IsIndex
	case 5:
		return path[1].IsIndex && isPostureStep(path[2]) && isRowsStep(path[3]) && path[4].IsIndex
	}
	return false
}

// tomlOutlineReachable is the set of paths whose ancestors and covered paths the
// outline needs to record. Every covered path is reachable.
func tomlOutlineReachable(path []Step) bool {
	if len(path) == 0 {
		return true
	}
	if isKeyStep(path[0], "providers") && !anyIndexStep(path) {
		return true
	}
	switch len(path) {
	case 1:
		return !path[0].IsIndex
	case 2:
		return path[1].IsIndex
	case 3:
		return path[1].IsIndex && isPostureStep(path[2])
	case 4:
		return path[1].IsIndex && isPostureStep(path[2]) && isRowsStep(path[3])
	case 5:
		return path[1].IsIndex && isPostureStep(path[2]) && isRowsStep(path[3]) && path[4].IsIndex
	}
	return false
}

func isKeyStep(step Step, key string) bool { return !step.IsIndex && step.Key == key }

func isPostureStep(step Step) bool {
	return !step.IsIndex && (step.Key == "autonomous" || step.Key == "guarded")
}

func isRowsStep(step Step) bool {
	return !step.IsIndex && (step.Key == "launch" || step.Key == "config")
}

func anyIndexStep(path []Step) bool {
	for _, step := range path {
		if step.IsIndex {
			return true
		}
	}
	return false
}
