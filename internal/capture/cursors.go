package capture

// Independent bounded fair cursors.
//
// Each class of thing a maintenance pass walks has its OWN persisted cursor, so a huge
// class never starves a small one and the progress of one never moves another. A page is
// the next `limit` names after the cursor in sorted order, wrapping to the start; the
// cursor advances past the page, so an entry that used its whole per-pass budget is
// revisited on a later pass after the others have had their turn — never skipped forever.
//
// Cursors are disposable metadata (gc/cursors/<class>.json). When one cannot be written
// (ENOSPC), the page is still returned and the position is kept in memory for this process,
// so a full disk never pins a pass to the same first page.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// CursorClass names one independently walked class.
type CursorClass string

const (
	// ClassComplete: entries with a completion marker in the managed namespace.
	ClassComplete CursorClass = "complete"
	// ClassPending: keys with an active publication obligation.
	ClassPending CursorClass = "pending"
	// ClassRetiring: keys with a durable retirement intent.
	ClassRetiring CursorClass = "retiring"
	// ClassMarkerless: managed entry directories with no completion marker.
	ClassMarkerless CursorClass = "markerless"
	// ClassStaging: capture staging directories.
	ClassStaging CursorClass = "staging"
	// ClassLegacy: entries in the legacy namespace, complete or not.
	ClassLegacy CursorClass = "legacy"
)

const cursorsLeaf = "cursors"

var (
	memCursorMu sync.Mutex
	memCursors  = map[string]string{}
)

func (s *Store) cursorPath(c CursorClass) string {
	return filepath.Join(s.gcDir(), cursorsLeaf, string(c)+".json")
}

func (s *Store) memCursorKey(c CursorClass) string { return s.Dir + "\x00" + string(c) }

type cursorRecord struct {
	After string `json:"after"`
}

func (s *Store) readCursor(c CursorClass) string {
	memCursorMu.Lock()
	mem, ok := memCursors[s.memCursorKey(c)]
	memCursorMu.Unlock()
	data, err := os.ReadFile(s.cursorPath(c))
	if err == nil {
		var rec cursorRecord
		if json.Unmarshal(data, &rec) == nil {
			if ok && mem > rec.After {
				return mem
			}
			return rec.After
		}
	}
	// Absent or malformed: start over, which is fair, never unsafe.
	if ok {
		return mem
	}
	return ""
}

func (s *Store) listClass(c CursorClass) ([]string, error) {
	dirNames := func(dir string, keep func(name string) bool) ([]string, error) {
		ents, err := os.ReadDir(dir)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil, nil
			}
			return nil, err
		}
		var out []string
		for _, e := range ents {
			if e.IsDir() && keep(e.Name()) {
				out = append(out, e.Name())
			}
		}
		return out, nil
	}
	hasMarker := func(base string) func(string) bool {
		return func(name string) bool {
			_, err := os.Stat(filepath.Join(base, name, completeMarker))
			return err == nil
		}
	}
	autoEntries := filepath.Join(s.AutoDir(), entriesLeaf)
	switch c {
	case ClassComplete:
		return dirNames(autoEntries, hasMarker(autoEntries))
	case ClassMarkerless:
		m := hasMarker(autoEntries)
		return dirNames(autoEntries, func(n string) bool { return !m(n) })
	case ClassStaging:
		return dirNames(filepath.Join(s.AutoDir(), stagingLeaf), func(string) bool { return true })
	case ClassLegacy:
		return dirNames(filepath.Join(s.Dir, entriesLeaf), func(string) bool { return true })
	case ClassRetiring:
		return s.RetiringKeys()
	case ClassPending:
		return s.pendingKeys()
	}
	return nil, fmt.Errorf("capture cursor: unknown class %q", c)
}

func (s *Store) pendingKeys() ([]string, error) {
	ents, err := os.ReadDir(s.obligationsDir())
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	seen := map[string]bool{}
	for _, e := range ents {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		data, rerr := os.ReadFile(filepath.Join(s.obligationsDir(), e.Name()))
		if rerr != nil {
			if errors.Is(rerr, fs.ErrNotExist) {
				continue
			}
			return nil, rerr
		}
		var rec obligationRecord
		if json.Unmarshal(data, &rec) != nil || rec.Key == "" {
			return nil, fmt.Errorf("malformed obligation record %s", e.Name())
		}
		if rec.Kind == ObligationPublication {
			seen[rec.Key] = true
		}
	}
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out, nil
}

// NextPage returns up to limit names of class c after its cursor (wrapping once, never
// repeating a name within a page) and advances the cursor. A cursor write failure is
// returned together with the page: the page is valid and the position is kept in memory.
func (s *Store) NextPage(c CursorClass, limit int) ([]string, error) {
	names, err := s.listClass(c)
	if err != nil {
		return nil, err
	}
	sort.Strings(names)
	if limit <= 0 || limit > len(names) {
		limit = len(names)
	}
	if limit == 0 {
		return nil, nil
	}
	after := s.readCursor(c)
	start := sort.SearchStrings(names, after)
	if start < len(names) && names[start] == after {
		start++
	}
	page := make([]string, 0, limit)
	for i := 0; i < limit; i++ {
		page = append(page, names[(start+i)%len(names)])
	}
	last := page[len(page)-1]
	memCursorMu.Lock()
	memCursors[s.memCursorKey(c)] = last
	memCursorMu.Unlock()
	data, merr := json.Marshal(cursorRecord{After: last})
	if merr != nil {
		return page, merr
	}
	if werr := s.writeMeta(s.cursorPath(c), data); werr != nil {
		return page, fmt.Errorf("capture cursor %s: position not persisted: %w", c, werr)
	}
	return page, nil
}

// PassOptions bound and parameterize one maintenance pass over the capture store.
type PassOptions struct {
	// Retire supplies protections; its Budget is replaced by PerEntryOps.
	Retire RetireOptions
	// PageSize is how many names of each class one pass visits (default 16).
	PageSize int
	// PerEntryOps bounds payload-removal operations spent on one entry per pass (default 512).
	PerEntryOps int
	// StagingAbandoned reports whether the producer of a staging directory is provably gone
	// (P2: never age alone). Nil retains every staging directory.
	StagingAbandoned func(id string) (bool, error)
	// Records reads an entry's receipts for optional verified-use backfill of complete
	// managed entries that lack gc/use/<key>.json.
	Records Records
}

// UnknownTree is a tree no protocol step explains. It is retained and labeled unknown (P1).
type UnknownTree struct {
	Class  CursorClass
	Name   string
	Reason string
}

// PassReport is what one pass did.
type PassReport struct {
	Completed      []string
	Continued      []string
	Retained       map[string]string
	Unknown        []UnknownTree
	StagingRemoved []string
	Pending        []string
	Scanned        map[CursorClass]int
	Errors         []error
}

// Pass runs one bounded, fair maintenance pass: it continues durable retirements, labels
// markerless trees no intent explains, clears staging whose producer is provably gone, and
// enumerates complete, pending and legacy entries for accounting. Every filesystem step is
// bounded by the options; nothing is skipped permanently because the cursors wrap.
func (s *Store) Pass(ctx context.Context, opts PassOptions) (PassReport, error) {
	if opts.PageSize <= 0 {
		opts.PageSize = 16
	}
	if opts.PerEntryOps <= 0 {
		opts.PerEntryOps = 512
	}
	rep := PassReport{Retained: map[string]string{}, Scanned: map[CursorClass]int{}}
	note := func(err error) {
		if err != nil {
			rep.Errors = append(rep.Errors, err)
		}
	}
	page := func(c CursorClass) []string {
		names, err := s.NextPage(c, opts.PageSize)
		note(err)
		rep.Scanned[c] = len(names)
		return names
	}

	ro := opts.Retire
	ro.Budget = opts.PerEntryOps
	for _, key := range page(ClassRetiring) {
		if err := ctx.Err(); err != nil {
			return rep, err
		}
		res, err := s.RetireEntryBudgeted(ctx, key, ro)
		switch {
		case err != nil:
			note(fmt.Errorf("%s: %w", key, err))
			rep.Retained[key] = "retirement could not continue: " + err.Error()
		case res.Done:
			rep.Completed = append(rep.Completed, key)
		case res.Authorized:
			rep.Continued = append(rep.Continued, key)
		default:
			rep.Retained[key] = "protected or re-admitted; the retirement did not continue"
		}
	}
	for _, name := range page(ClassMarkerless) {
		if _, found, _ := s.readRetiring(name); found {
			continue // the retiring cursor owns it
		}
		if _, err := os.Lstat(TreeDir(s.AutoEntryDir(name))); errors.Is(err, fs.ErrNotExist) {
			continue // metadata of an already retired entry
		}
		rep.Unknown = append(rep.Unknown, UnknownTree{ClassMarkerless, name,
			"payload with no completion marker and no retirement record"})
	}
	for _, id := range page(ClassStaging) {
		if opts.StagingAbandoned == nil {
			rep.Retained[id] = "staging producer not proven gone"
			continue
		}
		gone, err := opts.StagingAbandoned(id)
		if err != nil || !gone {
			note(err)
			rep.Retained[id] = "staging producer not proven gone"
			continue
		}
		if err := s.clearStaging(s.StagingDir(id)); err != nil {
			note(err)
			continue
		}
		rep.StagingRemoved = append(rep.StagingRemoved, id)
	}
	rep.Pending = page(ClassPending)
	complete := page(ClassComplete)
	if opts.Records != nil {
		for _, key := range complete {
			if err := ctx.Err(); err != nil {
				return rep, err
			}
			note(s.BackfillVerifiedUse(ctx, key, opts.Records))
		}
	}
	for _, name := range page(ClassLegacy) {
		rep.Unknown = append(rep.Unknown, UnknownTree{ClassLegacy, name, "legacy entry not migrated"})
	}
	return rep, nil
}
