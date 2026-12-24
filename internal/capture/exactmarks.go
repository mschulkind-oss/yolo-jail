package capture

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// exactMarksLeaf is the directory beside the store's namespaces holding one mark per exact-lookup
// tuple (EXACT-MARK): the entry a full scan last chose as the newest exact match, with its record.
// Every admit removes them all (admit), so a mark that exists was the newest exact match when it
// was written and no capture has been admitted since. A reap only removes entries, so a mark whose
// entry still resolves is still the newest. A reader that finds no mark, or a mark it cannot trust,
// scans as before.
const exactMarksLeaf = "exact-marks"

// ExactMark is the selection a full scan made for one exact lookup.
type ExactMark struct {
	Key    string
	Record Record
}

// ExactMarkID names an exact lookup by its inputs, which is the tuple the scan matches on.
func ExactMarkID(parts ...string) string {
	h := sha256.New()
	for _, p := range parts {
		fmt.Fprintf(h, "%d:%s;", len(p), p)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (s *Store) exactMarkPath(id string) string {
	return filepath.Join(s.Dir, exactMarksLeaf, id+".json")
}

// ReadExactMark returns the mark for id. Any read or decode failure is no mark.
func (s *Store) ReadExactMark(id string) (ExactMark, bool) {
	data, err := os.ReadFile(s.exactMarkPath(id))
	if err != nil {
		return ExactMark{}, false
	}
	var m ExactMark
	if err := json.Unmarshal(data, &m); err != nil || m.Key == "" {
		return ExactMark{}, false
	}
	return m, true
}

// WriteExactMark records the selection for id, replacing any earlier mark.
func (s *Store) WriteExactMark(id string, m ExactMark) error {
	dir := filepath.Join(s.Dir, exactMarksLeaf)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, id+".*.tmp")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), s.exactMarkPath(id))
}

// clearExactMarks removes every exact mark. An admit calls it once the new entry is committed.
func (s *Store) clearExactMarks() error {
	return os.RemoveAll(filepath.Join(s.Dir, exactMarksLeaf))
}
