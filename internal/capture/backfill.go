package capture

// Conservative legacy backfill.
//
// Entries an older binary admitted live outside the managed namespace (<root>/entries) and
// are counted but never mutated (P6). Backfill moves one into the managed namespace only
// when everything below is PROVEN under exclusion; anything else stays where it is and is
// reported as unknown (P1):
//
//  1. a receipt names this exact key (read through the caller's Records reader),
//  2. the manifest beside the tree reads,
//  3. the tree's canonical digest hashes to the key,
//  4. the caller's evidence (delivery, build and runtime state) is KNOWN for the key and
//     says no reader or builder is using it, and
//  5. no obligation, pin or retirement record names the key.
//
// Exclusion is the retirement fence plus the key's entry lock, held across the check and
// the rename.

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"

	"github.com/mschulkind-oss/yolo-jail/internal/pidlock"
)

// LegacyEvidence is what delivery, build and runtime state say about one legacy key.
type LegacyEvidence struct {
	// Known is false when that state could not be read; unknown never migrates.
	Known bool
	// Busy is true when a running jail was handed the key or a build holds it.
	Busy bool
}

// BackfillOptions parameterize BackfillLegacy.
type BackfillOptions struct {
	// Records reads an entry's receipts. Required.
	Records Records
	// Evidence answers per key. Required: no evidence means nothing migrates.
	Evidence func(key string) (LegacyEvidence, error)
	// VerifyTree overrides the key-versus-tree check (default KeyForTree); tests only.
	VerifyTree func(tree string) (string, error)
	// Limit bounds how many legacy entries one call examines (0 = all).
	Limit int
}

// BackfillReport is what one call did.
type BackfillReport struct {
	Migrated []string
	// Unknown maps each retained legacy key to why it was not proven safe.
	Unknown map[string]string
}

// BackfillLegacy migrates provably safe legacy entries and labels the rest unknown.
func (s *Store) BackfillLegacy(ctx context.Context, opts BackfillOptions) (BackfillReport, error) {
	rep := BackfillReport{Unknown: map[string]string{}}
	if opts.Records == nil || opts.Evidence == nil {
		return rep, errors.New("capture backfill: needs a receipt reader and runtime evidence; refusing to migrate without them")
	}
	ents, err := os.ReadDir(filepath.Join(s.Dir, entriesLeaf))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return rep, nil
		}
		return rep, err
	}
	var keys []string
	for _, e := range ents {
		if e.IsDir() && validSegment(e.Name()) == nil {
			keys = append(keys, e.Name())
		}
	}
	sort.Strings(keys)
	if opts.Limit > 0 && len(keys) > opts.Limit {
		keys = keys[:opts.Limit]
	}
	for _, key := range keys {
		if err := ctx.Err(); err != nil {
			return rep, err
		}
		reason, err := s.backfillOne(ctx, key, opts)
		switch {
		case err != nil:
			rep.Unknown[key] = "could not be examined: " + err.Error()
		case reason != "":
			rep.Unknown[key] = reason
		default:
			rep.Migrated = append(rep.Migrated, key)
		}
	}
	return rep, nil
}

// backfillOne returns "" when key was migrated, else the reason it was retained.
func (s *Store) backfillOne(ctx context.Context, key string, opts BackfillOptions) (string, error) {
	src := s.LegacyEntryDir(key)
	dst := s.AutoEntryDir(key)
	lock, err := pidlock.Acquire(s.entryLockPath(key), pidlock.NoWait, nil)
	if err != nil {
		if errors.Is(err, pidlock.ErrHeld) {
			return "an admission holds its lock", nil
		}
		return "", err
	}
	defer lock.Release()
	var reason string
	ferr := s.withFence(ctx, func() error {
		if _, err := os.Stat(filepath.Join(src, completeMarker)); err != nil {
			reason = "no completion marker"
			return nil
		}
		if _, err := os.Lstat(dst); err == nil {
			reason = "the managed namespace already holds this key"
			return nil
		}
		if active, err := s.activeObligationsFor(key); err != nil || active {
			reason = "an obligation names it"
			return err
		}
		if pinned, err := s.IsPinned(key); err != nil || pinned {
			reason = "pinned"
			return err
		}
		if _, found, err := s.readRetiring(key); err != nil || found {
			reason = "a retirement record names it"
			return err
		}
		recs, err := opts.Records(src)
		if err != nil {
			reason = "receipts unreadable"
			return nil
		}
		named := false
		for _, r := range recs {
			if r.Key == key {
				named = true
			}
		}
		if !named {
			reason = "no receipt names this key"
			return nil
		}
		if _, err := ReadManifest(src); err != nil {
			reason = "manifest unreadable"
			return nil
		}
		verify := opts.VerifyTree
		if verify == nil {
			verify = func(tree string) (string, error) { return KeyForTree(tree) }
		}
		if got, err := verify(TreeDir(src)); err != nil || got != key {
			reason = "tree does not hash to its key"
			return nil
		}
		ev, err := opts.Evidence(key)
		if err != nil || !ev.Known {
			reason = "runtime evidence unknown"
			return nil
		}
		if ev.Busy {
			reason = "in use by a running jail or build"
			return nil
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		if err := os.Rename(src, dst); err != nil {
			reason = fmt.Sprintf("could not be moved: %v", err)
			return nil
		}
		return nil
	})
	return reason, ferr
}
