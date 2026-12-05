package capture

import (
	"io/fs"
	"os"
	"path/filepath"
	"sort"
)

// TreeUsage is the logical size of one store object, with the honesty labels the
// store-GC accounting keeps: an unmeasurable tree is Unknown, never zero, and a tree
// with unreadable parts is a Partial lower bound. Symlinks are never followed.
type TreeUsage struct {
	Name    string
	Bytes   int64
	Unknown bool
	Partial bool
}

// EntryUsage describes one complete capture entry for accounting and planning.
type EntryUsage struct {
	TreeUsage
	// Legacy marks an entry outside the automatic namespace: retained, counted.
	Legacy bool
	// Protected is true for an active obligation, and for any obligation record that
	// cannot be read (P1: unknown means retain).
	Protected bool
	Pinned    bool
	Use       VerifiedUse
}

// StoreUsage is a point-in-time measurement of a capture store.
type StoreUsage struct {
	Entries []EntryUsage
	// Staging holds producer workspaces and other automatic-namespace staging trees.
	Staging []TreeUsage
	// Metadata is the GC bookkeeping directory (obligations, pins, use, retiring).
	Metadata TreeUsage
}

// Usage measures s. A store that does not exist measures empty. Pins that cannot be
// read protect every entry; an obligation record that cannot be read protects its entry.
func (s *Store) Usage() (StoreUsage, error) {
	keys, err := s.EntryKeys()
	if err != nil {
		return StoreUsage{}, err
	}
	pinned, pinErr := s.PinnedKeys()
	var u StoreUsage
	for _, key := range keys {
		legacy := s.IsLegacyEntry(key)
		dir := s.AutoEntryDir(key)
		if legacy {
			dir = s.LegacyEntryDir(key)
		}
		active, oerr := s.activeObligationsFor(key)
		u.Entries = append(u.Entries, EntryUsage{
			TreeUsage: measureTree(key, dir),
			Legacy:    legacy,
			Protected: active || oerr != nil,
			Pinned:    pinned[key] || pinErr != nil,
			Use:       s.ReadVerifiedUse(key),
		})
	}
	stagingRoot := filepath.Join(s.AutoDir(), stagingLeaf)
	if ents, err := os.ReadDir(stagingRoot); err == nil {
		for _, e := range ents {
			u.Staging = append(u.Staging, measureTree(e.Name(), filepath.Join(stagingRoot, e.Name())))
		}
	} else if !os.IsNotExist(err) {
		u.Staging = append(u.Staging, TreeUsage{Name: stagingLeaf, Unknown: true})
	}
	sort.Slice(u.Staging, func(i, j int) bool { return u.Staging[i].Name < u.Staging[j].Name })
	u.Metadata = measureTree(gcLeaf, s.gcDir())
	return u, nil
}

// measureTree sums regular-file lengths under root with lstat semantics. An absent
// root is a measured zero; a root that cannot be walked at all is Unknown.
func measureTree(name, root string) TreeUsage {
	u := TreeUsage{Name: name}
	if _, err := os.Lstat(root); err != nil {
		if !os.IsNotExist(err) {
			u.Unknown = true
		}
		return u
	}
	walked := false
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if path == root {
				return err
			}
			u.Partial = true
			return nil
		}
		walked = true
		if d.Type().IsRegular() {
			info, ierr := d.Info()
			if ierr != nil {
				u.Partial = true
				return nil
			}
			u.Bytes += info.Size()
		}
		return nil
	})
	if !walked {
		return TreeUsage{Name: name, Unknown: true}
	}
	return u
}
